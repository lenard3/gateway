package auth

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

type Claims struct {
	jwt.RegisteredClaims
}

const refreshLength = 32
const issuer = "gateway"

func IssueAccessToken(userID string, secret string, ttl time.Duration) (string, error) {
	jti := uuid.NewString()
	t := time.Now()
	issued := jwt.NewNumericDate(t)
	expires := jwt.NewNumericDate(t.Add(ttl))
	claims := jwt.RegisteredClaims{Subject: userID, IssuedAt: issued, ExpiresAt: expires, ID: jti, Issuer: issuer}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)

	signed, err := token.SignedString([]byte(secret))
	if err != nil {
		return "", fmt.Errorf("auth_IssueAccessToken: failed to sign token")
	}

	return signed, nil
}

func GenerateRefreshToken() string {
	b := make([]byte, refreshLength)
	// read.Rand() can't fail since go 1.24. Throwing error wouldn't make sense (in my case)
	_, _ = rand.Read(b)
	return base64.RawStdEncoding.EncodeToString(b)
}
