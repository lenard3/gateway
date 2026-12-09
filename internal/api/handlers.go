package api

import (
	"errors"
	"fmt"
	"gateway/internal/auth"
	"gateway/internal/httperr"
	"gateway/internal/store"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

type Handler struct {
	userStore  *store.UserStore
	tokenStore *store.TokenStore
	jwtSecret  string
	accessTTL  time.Duration
	refreshTTL time.Duration
}

const failedRequest = "can't parse request"
const failedLogin = "login failed"
const failedRefresh = "failed refresh"

// NewHandler fills the Handler struct with the necessary data before calling the gin route methods
// Returns a new Handler or error
func NewHandler(userStore *store.UserStore, tokenStore *store.TokenStore, secret string, accessTTL string, refreshTTL string) (*Handler, error) {
	var handler Handler
	var err error

	handler.userStore = userStore
	handler.tokenStore = tokenStore
	handler.jwtSecret = secret
	handler.accessTTL, err = time.ParseDuration(accessTTL)
	if err != nil {
		return nil, fmt.Errorf("failed to parse accessTTL: %w", err)
	}
	handler.refreshTTL, err = time.ParseDuration(refreshTTL)
	if err != nil {
		return nil, fmt.Errorf("failed to parse refreshTTL: %w", err)
	}
	return &handler, nil
}

func (h *Handler) Healthz(ctx *gin.Context) {
	ctx.JSON(http.StatusOK, gin.H{"status": "healthy"})
}

// Register takes gin context and registers a new user in UserStore
// Only returns information directly to user. Logs errors and returns doing nothing
func (h *Handler) Register(ctx *gin.Context) {
	type request struct {
		Email    string
		Password string
	}
	var req request

	if err := ctx.ShouldBindJSON(&req); err != nil {
		httperr.Respond(ctx, http.StatusBadRequest, "invalid_input", failedRequest)
		slog.Error("Error in request body", "error", err)
		return
	}
	if req.Email == "" {
		httperr.Respond(ctx, http.StatusBadRequest, "invalid_input", "email is required")
		return
	}
	if req.Password == "" || len(req.Password) < 8 {
		httperr.Respond(ctx, http.StatusBadRequest, "invalid_input", "password is not in the correct format")
		return
	}
	// WARN: only basic pw rules for now
	// move to module later; maybe
	pwHash, err := auth.Hash(req.Password)
	if err != nil {
		httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", "internal server error")
		slog.Error("PW hashing failed", "error", err)
		return
	}
	newUser, err := h.userStore.Create(ctx.Request.Context(), req.Email, pwHash)
	if err != nil {
		if errors.Is(err, store.ErrEmailExists) {
			httperr.Respond(ctx, http.StatusConflict, "email_exists", "email already registered")
			return
		}
		httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", "registration failed")
		slog.Error("User creation failed", "error", err)
		return
	}
	ctx.JSON(http.StatusCreated, gin.H{"id": newUser.ID, "email": newUser.Email})
}

// Login lets a user login with email and password and return an access-/refresh token to the user
func (h *Handler) Login(ctx *gin.Context) {
	type Request struct {
		Email    string
		Password string
	}
	var req Request

	if err := ctx.ShouldBindJSON(&req); err != nil {
		httperr.Respond(ctx, http.StatusBadRequest, "invalid_input", failedRequest)
		slog.Error("Error in Request Body", "error", err)
		return
	}

	user, err := h.userStore.GetByEmail(ctx.Request.Context(), req.Email)
	if err != nil {
		httperr.Respond(ctx, http.StatusUnauthorized, "invalid_credentials", "credentials are incorrect")
		slog.Error("User retrieval failed: %w", "error", err)
		return
	}
	ok, err := auth.Verify(req.Password, user.PasswordHash)
	if err != nil {
		httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", failedLogin)
		slog.Error("PW verification failed: %w", "error", err)
		return
	}
	if !ok {
		httperr.Respond(ctx, http.StatusUnauthorized, "invalid_credentials", "credentials are incorrect")
		slog.Error("User verification failed: %w", "error", err)
		return
	}

	accessToken, err := auth.IssueAccessToken(user.ID, h.jwtSecret, h.accessTTL)
	if err != nil {
		httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", failedLogin)
		slog.Error("Token issue failed: %w", "error", err)
		return
	}

	refreshToken, err := auth.GenerateRefreshToken()
	if err != nil {
		httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", failedLogin)
		slog.Error("Token issue failed: %w", "error", err)
		return
	}

	if err := h.tokenStore.StoreRefresh(ctx.Request.Context(), refreshToken, user.ID, h.refreshTTL); err != nil {
		httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", failedLogin)
		slog.Error("Token issue failed: %w", "error", err)
		return
	}

	ctx.JSON(http.StatusOK, gin.H{"access_token": accessToken, "refresh_token": refreshToken, "token_type": "Bearer"})
}

// Refresh can be called to refresh the tokens given to the user on login
func (h *Handler) Refresh(ctx *gin.Context) {
	type Request struct {
		RefreshToken string `json:"refresh_token"`
	}
	var req Request

	if err := ctx.ShouldBindJSON(&req); err != nil {
		httperr.Respond(ctx, http.StatusBadRequest, "invalid_input", failedRequest)
		slog.Error("Error in Request Body", "error", err)
		return
	}

	userID, err := h.tokenStore.GetRefresh(ctx.Request.Context(), req.RefreshToken)
	if err != nil {
		if errors.Is(err, store.ErrTokenNotFound) {
			httperr.Respond(ctx, http.StatusUnauthorized, "invalid_refresh_token", "invalid token")
			slog.Error("refresh token doesn't exist", "error", err)
			return
		}
		httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", failedRefresh)
		slog.Error("refresh token doesn't exist", "error", err)
		return
	}

	if err := h.tokenStore.DeleteRefresh(ctx.Request.Context(), req.RefreshToken); err != nil {
		httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", failedRefresh)
		slog.Error("refresh token can't be deleted", "error", err)
		return
	}

	newRefresh, err := auth.GenerateRefreshToken()
	if err != nil {
		httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", failedRefresh)
		slog.Error("refresh token can't be generated", "error", err)
		return
	}

	if err := h.tokenStore.StoreRefresh(ctx, newRefresh, userID, h.refreshTTL); err != nil {
		httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", failedRefresh)
		slog.Error("refresh token can't be stored", "error", err)
		return
	}

	newAccess, err := auth.IssueAccessToken(userID, h.jwtSecret, h.accessTTL)
	if err != nil {
		httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", failedLogin)
		slog.Error("access token issue failed: %w", "error", err)
		return
	}

	ctx.JSON(http.StatusOK, gin.H{"access_token": newAccess, "refresh_token": newRefresh, "token_type": "Bearer"})
}

// Logout blacklists the access-/refresh-token for the given user
// Users are determined by the token they supply to the service
func (h *Handler) Logout(ctx *gin.Context) {
	type Request struct {
		RefreshToken string `json:"refresh_token"`
	}
	var req Request
	if err := ctx.ShouldBindJSON(&req); err != nil {
		if !errors.Is(err, io.EOF) {
			httperr.Respond(ctx, http.StatusBadRequest, "invalid_input", failedRequest)
			slog.Error("Error in Request Body", "error", err)
			return
		}
	}

	const tokenType = "Bearer"

	authHeader := ctx.GetHeader("Authorization")
	// we don't allow empty auth headers since every request needs a token anyway
	if authHeader == "" {
		httperr.Respond(ctx, http.StatusUnauthorized, "missing_token", "authorization header required")
		return
	}

	// check token type and error out if necessary
	parts := strings.SplitN(authHeader, " ", 2)
	if ok := strings.EqualFold(parts[0], tokenType); !ok {
		httperr.Respond(ctx, http.StatusUnauthorized, "invalid_auth_header", "auth header invalid")
		return
	}

	if len(parts) != 2 || parts[1] == "" {
		httperr.Respond(ctx, http.StatusUnauthorized, "invalid_auth_header", "auth header invalid")
		return
	}

	claims, err := auth.VerifyAccessToken(parts[1], h.jwtSecret)
	if err != nil {
		httperr.Respond(ctx, http.StatusUnauthorized, "invalid_token", "token verification failed")
		slog.Debug("token verification failed", "error", err)
		return
	}

	if claims.ExpiresAt != nil {
		ttl := time.Until(claims.ExpiresAt.Time)
		if ttl > 0 {
			blockErr := h.tokenStore.BlocklistAccess(ctx.Request.Context(), claims.ID, ttl)
			if blockErr != nil {
				httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", "blocklist not accessible")
				slog.Debug("blocklist can't be accessed", "error", blockErr)
				return
			}
		}
	}

	delErr := h.tokenStore.DeleteRefresh(ctx.Request.Context(), req.RefreshToken)
	if delErr != nil {
		httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", "refresh token can't be deleted")
		slog.Debug("refresh token can't be deleted", "error", delErr)
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"status": "logged out"})
}
