package main

import (
	"context"
	"errors"
	"gateway/internal/auth"
	"gateway/internal/config"
	"gateway/internal/httperr"
	"gateway/internal/logger"
	"gateway/internal/middleware"
	"gateway/internal/routing"
	"gateway/internal/store"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
)

func main() {
	// Load .env file
	cfg, err := config.Load()
	if err != nil {
		slog.Error("Failed to load env")
		os.Exit(1)
	}

	// Start logger
	lgr := logger.New(cfg.Server.LogLevel)
	slog.SetDefault(lgr)
	slog.Info("gateway starting", "addr", cfg.Server.Addr, "log_level", cfg.Server.LogLevel)

	slog.Info("Config loaded with access_ttl: ", cfg.JWT.AccessTTL, "refresh_ttl", cfg.JWT.RefreshTTL)

	pool, err := store.Open(context.Background(), cfg.DatabaseURL)
	if err != nil {
		slog.Error("Failed to open postgres pool", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	err = store.Migrate("migrations", cfg.DatabaseURL)
	if err != nil {
		slog.Error("Failed to apply migrations", "error", err)
		os.Exit(1)
	}
	slog.Info("database connected")

	rdb, err := store.OpenRedis(context.Background(), cfg.RedisURL)
	if err != nil {
		slog.Error("Failed to start redis client", "error", err)
		os.Exit(1)
	}
	defer rdb.Close()
	tokenStore := store.NewTokenStore(rdb)
	slog.Info("redis connected")

	userStore := store.NewUserStore(pool)

	// Load config file
	cfgyml, err := routing.LoadFile(cfg.ConfigFile)
	if err != nil {
		slog.Error("Failed to load config")
		os.Exit(1)
	}

	table, err := routing.NewTable(cfgyml)
	if err != nil {
		slog.Error("Failed to build routing table")
		os.Exit(1)
	}

	// Requests get checked against the set global Request Timeout
	requestTimeout, err := time.ParseDuration(cfg.Server.RequestTimeout)
	if err != nil {
		slog.Error("Request Timeout not parsable", "error", err)
		os.Exit(1)
	}
	table.CheckTimeouts(requestTimeout)

	// build new gin router
	router := gin.New()

	// registers middleware
	router.Use(middleware.Recovery())
	router.Use(middleware.Logging())
	router.Use(middleware.Timeout(requestTimeout))

	public := router.Group(routing.RoutePrefix)
	protected := router.Group(routing.RoutePrefix)
	protected.Use(middleware.Auth(cfg.JWTSecret, tokenStore))

	// Loop through Routes and check if proxy is present.
	// Change context so the timeout gets baked in directly.
	for _, route := range table.Routes {
		var target *gin.RouterGroup
		if route.Public {
			target = public
		} else {
			target = protected
		}

		target.Handle(route.Method, route.Path, func(ctx *gin.Context) {
			entry, ok := table.ProxyFor(route.Backend)
			if !ok {
				httperr.Respond(ctx, http.StatusBadGateway, "bad_gateway", "backend not found")
				return
			}

			// We do not handle timeouts. Proxy does.
			// Returns new context with an auto-cancel baked in.
			// Also returns cancel func early timeout cancel if request was fulfilled
			reqCtx, cancel := context.WithTimeout(ctx.Request.Context(), entry.Timeout)
			// Cancels timer after request was fulfilled
			defer cancel()
			// Shallow copy of the original request with the timeout attached
			ctx.Request = ctx.Request.WithContext(reqCtx)

			// Serve HTTP-Server for each proxy entry in routes
			entry.Proxy.ServeHTTP(ctx.Writer, ctx.Request)
		})
	}
	router.NoRoute(func(ctx *gin.Context) {
		httperr.Respond(ctx, http.StatusNotFound, "not_found", "route not found")
	})

	router.GET("/healthz", func(ctx *gin.Context) {
		ctx.JSON(http.StatusOK, gin.H{"status": "healthy"})
	})
	router.POST("/register", func(ctx *gin.Context) {
		type Request struct {
			Email    string
			Password string
		}
		var req Request

		if err := ctx.ShouldBindJSON(&req); err != nil {
			httperr.Respond(ctx, http.StatusBadRequest, "invalid_input", "can't parse request")
			slog.Error("Error in Request Body", "error", err)
			return
		}
		if req.Email == "" {
			httperr.Respond(ctx, http.StatusBadRequest, "invalid_input", "email field cannot be empty")
			return
		}
		// WARN: only basic pw rules
		// Move to module later; maybe
		if req.Password == "" || len(req.Password) < 8 {
			httperr.Respond(ctx, http.StatusBadRequest, "invalid_input", "password not in the correct format")
			return
		}

		pwHash, err := auth.Hash(req.Password)
		if err != nil {
			httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", "internal server error")
			slog.Error("PW hashing failed", "error", err)
			return
		}
		newUser, err := userStore.Create(ctx.Request.Context(), req.Email, pwHash)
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
	})
	router.POST("/login", func(ctx *gin.Context) {
		type Request struct {
			Email    string
			Password string
		}
		var req Request

		if err := ctx.ShouldBindJSON(&req); err != nil {
			httperr.Respond(ctx, http.StatusBadRequest, "invalid_input", "can't parse request")
			slog.Error("Error in Request Body", "error", err)
			return
		}

		user, err := userStore.GetByEmail(ctx.Request.Context(), req.Email)
		if err != nil {
			httperr.Respond(ctx, http.StatusUnauthorized, "invalid_credentials", "credentials are incorrect")
			slog.Error("User retrieval failed: %w", "error", err)
			return
		}
		ok, err := auth.Verify(req.Password, user.PasswordHash)
		if !ok {
			httperr.Respond(ctx, http.StatusUnauthorized, "invalid_credentials", "credentials are incorrect")
			slog.Error("User verification failed: %w", "error", err)
			return
		}
		if err != nil {
			httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", "login failed")
			slog.Error("PW verification failed: %w", "error", err)
			return
		}

		accessTTL, err := time.ParseDuration(cfg.JWT.AccessTTL)
		if err != nil {
			httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", "login failed")
			slog.Error("Time parsing failed. access_ttl bad: %w", "error", err)
			return
		}

		accessToken, err := auth.IssueAccessToken(user.ID, cfg.JWTSecret, accessTTL)
		if err != nil {
			httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", "login failed")
			slog.Error("Token issue failed: %w", "error", err)
			return
		}

		refreshToken, err := auth.GenerateRefreshToken()
		if err != nil {
			httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", "login failed")
			slog.Error("Token issue failed: %w", "error", err)
			return
		}

		refreshTTL, err := time.ParseDuration(cfg.JWT.RefreshTTL)
		if err != nil {
			httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", "login failed")
			slog.Error("TokenTTL duration parsing failed: %w", "error", err)
			return
		}
		if err := tokenStore.StoreRefresh(ctx.Request.Context(), refreshToken, user.ID, refreshTTL); err != nil {
			httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", "login failed")
			slog.Error("Token issue failed: %w", "error", err)
			return
		}

		ctx.JSON(http.StatusOK, gin.H{"access_token": accessToken, "refresh_token": refreshToken, "token_type": "Bearer"})
	})
	router.POST("/refresh", func(ctx *gin.Context) {
		type Request struct {
			RefreshToken string `json:"refresh_token"`
		}
		var req Request

		if err := ctx.ShouldBindJSON(&req); err != nil {
			httperr.Respond(ctx, http.StatusBadRequest, "invalid_input", "can't parse request")
			slog.Error("Error in Request Body", "error", err)
			return
		}

		userID, err := tokenStore.GetRefresh(ctx.Request.Context(), req.RefreshToken)
		if err != nil {
			if errors.Is(err, store.ErrTokenNotFound) {
				httperr.Respond(ctx, http.StatusUnauthorized, "invalid_refresh_token", "invalid token")
				slog.Error("refresh token doesn't exist", "error", err)
				return
			}
			httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", "refresh failed")
			slog.Error("refresh token doesn't exist", "error", err)
			return
		}

		if err := tokenStore.DeleteRefresh(ctx.Request.Context(), req.RefreshToken); err != nil {
			httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", "refresh failed")
			slog.Error("refresh token can't be deleted", "error", err)
			return
		}

		newRefresh, err := auth.GenerateRefreshToken()
		if err != nil {
			httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", "refresh failed")
			slog.Error("refresh token can't be generated", "error", err)
			return
		}

		refreshTTL, err := time.ParseDuration(cfg.JWT.RefreshTTL)
		if err != nil {
			httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", "login failed")
			slog.Error("TokenTTL duration parsing failed: %w", "error", err)
			return
		}
		if err := tokenStore.StoreRefresh(ctx, newRefresh, userID, refreshTTL); err != nil {
			httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", "refresh failed")
			slog.Error("refresh token can't be stored", "error", err)
			return
		}

		accessTTL, err := time.ParseDuration(cfg.JWT.AccessTTL)
		if err != nil {
			httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", "login failed")
			slog.Error("Time parsing failed. access_ttl bad: %w", "error", err)
			return
		}
		newAccess, err := auth.IssueAccessToken(userID, cfg.JWTSecret, accessTTL)
		if err != nil {
			httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", "login failed")
			slog.Error("access token issue failed: %w", "error", err)
			return
		}

		ctx.JSON(http.StatusOK, gin.H{"access_token": newAccess, "refresh_token": newRefresh, "token_type": "Bearer"})

	})
	router.POST("/logout", func(ctx *gin.Context) {
		type Request struct {
			RefreshToken string `json:"refresh_token"`
		}
		var req Request
		if err := ctx.ShouldBindJSON(&req); err != nil {
			if !errors.Is(err, io.EOF) {
				httperr.Respond(ctx, http.StatusBadRequest, "invalid_input", "can't parse request")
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

		claims, err := auth.VerifyAccessToken(parts[1], cfg.JWTSecret)
		if err != nil {
			httperr.Respond(ctx, http.StatusUnauthorized, "invalid_token", "token verification failed")
			slog.Debug("token verification failed", "error", err)
			return
		}

		ttl := time.Until(claims.ExpiresAt.Time)
		if ttl > 0 {
			blockErr := tokenStore.BlocklistAccess(ctx.Request.Context(), claims.ID, ttl)
			if blockErr != nil {
				httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", "blocklist not accessible")
				slog.Debug("blocklist can't be accessed", "error", blockErr)
				return
			}
		}

		delErr := tokenStore.DeleteRefresh(ctx.Request.Context(), req.RefreshToken)
		if delErr != nil {
			httperr.Respond(ctx, http.StatusInternalServerError, "internal_error", "refresh token can't be deleted")
			slog.Debug("refresh token can't be deleted", "error", delErr)
			return
		}
		ctx.JSON(http.StatusOK, gin.H{"status": "logged out"})
	})

	readTimeout, err := time.ParseDuration(cfg.Server.ReadTimeout)
	if err != nil {
		slog.Error("Read Timeout", "error", err)
		os.Exit(1)
	}
	writeTimeout, err := time.ParseDuration(cfg.Server.WriteTimeout)
	if err != nil {
		slog.Error("Write Timeout", "error", err)
		os.Exit(1)
	}
	shutdownTimeout, err := time.ParseDuration(cfg.Server.ShutdownTimeout)
	if err != nil {
		slog.Error("Write Timeout", "error", err)
		os.Exit(1)
	}

	server := &http.Server{
		Addr:           cfg.Server.Addr,
		Handler:        router,
		ReadTimeout:    readTimeout,
		WriteTimeout:   writeTimeout,
		MaxHeaderBytes: 1 << 20, // 1MB (1 * 20**20)
	}

	// Buffered signal channel — capacity 1 so a signal is not dropped
	// if the receiver is not ready the instant it arrives.
	sigCh := make(chan os.Signal, 1)

	// Route SIGINT/SIGTERM to sigCh
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	// Run the server in a goroutine so the main goroutine is free to
	// wait for a signal. ListenAndServe blocks until the server stops.
	go func() {
		err := server.ListenAndServe()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server failed", "error", err)
			os.Exit(1)
		}
	}()

	// Block here until a signal arrives on sigCh.
	// Main goroutine waits.
	<-sigCh
	slog.Info("shutdown signal received")

	// Give in-flight handlers a deadline to finish. shutdownTimeout
	// comes from config. defer cancel() releases the timer resources
	// even if Shutdown returns early.
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	// Shutdown stops accepting new requests and waits for active
	// ones to finish (only to deadline)
	shErr := server.Shutdown(ctx)
	if shErr != nil {
		// Shutdown timed out or failed — some connections were dropped.
		slog.Error("shutdown error", "error", shErr)
		os.Exit(1)
	} else {
		// All in-flight requests completed within the deadline.
		slog.Info("shutdown complete")
		pool.Close()
		os.Exit(0)
	}
}
