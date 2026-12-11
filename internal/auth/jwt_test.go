package auth

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestIssueAccessToken(t *testing.T) {
	userID := "20d0f745-8bb1-4f25-a4f9-3df9f0c3d685"
	secret := os.Getenv("JWT_SECRET")
	ttl := time.Hour

	token, err := IssueAccessToken(userID, secret, ttl)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println(token)

}

func TestAccessTokenRoundTrip(t *testing.T) {
	baseUserID := "20d0f745-8bb1-4f25-a4f9-3df9f0c3d685"
	secretA := "aeda5756717c4ff6bb734ee99986dfafb5867e788111d2980ce1636d27bd4509e56329ad426346110a4d0c559b27ea68ca4bc866b10f4db1c694e9fe1140d631"
	secretB := "41ec90d37cf6016761761c7a02301081720426e26d71c6ced57ab4e58da59de7adab00104ce1009b61df513c9cbcf842b62fffc433389960d49f41736ea56c68"
	tests := []struct {
		name         string
		userID       string
		secret       string // issue with this
		verifySecret string // empty = same as secret
		ttl          time.Duration
		rawToken     string // if set, verify this instead of issuing
		wantErr      bool
	}{
		{name: "happy path", userID: baseUserID, secret: secretA, ttl: time.Hour},
		{name: "wrong secret", userID: baseUserID, secret: secretA, verifySecret: secretB, ttl: time.Hour, wantErr: true},
		{name: "expired", userID: baseUserID, secret: secretA, ttl: -time.Minute, wantErr: true},
		{name: "garbage", rawToken: "not-a-token", secret: secretA, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			token := tt.rawToken
			if token == "" {
				var err error
				token, err = IssueAccessToken(tt.userID, tt.secret, tt.ttl)
				if err != nil {
					t.Fatal(err)
				}
			}

			verifySecret := tt.verifySecret
			if verifySecret == "" {
				verifySecret = tt.secret
			}

			claims, err := VerifyAccessToken(token, verifySecret)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error, got none")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if claims == nil {
				t.Fatal("claims nil without error")
			}

			if claims.Subject != tt.userID {
				t.Errorf("got %q, want %q", claims.Subject, tt.userID)
			}
			if claims.Issuer != issuer {
				t.Errorf("got %q, want %q", claims.Issuer, issuer)
			}
			if claims.ID == "" {
				t.Errorf("jti empty")
			}
			if claims.IssuedAt == nil {
				t.Errorf("issuedAt empty")
			}
			if claims.ExpiresAt == nil {
				t.Errorf("expiresAt empty")
			}

			claimDuration := claims.ExpiresAt.Time.Sub(claims.IssuedAt.Time)
			if claimDuration != tt.ttl {
				t.Errorf("claimDuration: got %v, want %v", claimDuration, tt.ttl)
			}
		})
	}
}

// TestGenerateRefreshToken only checks the validity of the returned string with a regex for base64
func TestGenerateRefreshToken(t *testing.T) {
	refreshChars := int(math.Ceil((refreshLength*8 + 5) / 6))
	rx := fmt.Sprintf("^[A-Za-z0-9+/]{%d}$", refreshChars)
	want := regexp.MustCompile(rx)

	got := GenerateRefreshToken()
	if !want.MatchString(got) {
		t.Errorf("got %q, want %q", got, rx)
	}
}

func TestVerifyRejectAlgNone(t *testing.T) {
	secret := "fixed-secret"
	claims := jwt.RegisteredClaims{Subject: "x", Issuer: issuer}
	tok := jwt.NewWithClaims(jwt.SigningMethodNone, claims)
	signed, _ := tok.SignedString(jwt.UnsafeAllowNoneSignatureType)

	_, err := VerifyAccessToken(signed, secret)
	if err == nil {
		t.Error("expected error, got none")
	}
}

func TestVerifyAcceptsExpiryLessToken(t *testing.T) {
	secret := "fixed-secret"
	claims := jwt.RegisteredClaims{Subject: "x", Issuer: issuer, ID: "jti-fixed"}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, _ := tok.SignedString([]byte(secret))

	got, err := VerifyAccessToken(signed, secret)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got == nil || got.Subject != "x" {
		t.Errorf("got %v, want subject %q", got, "x")
	}
}
