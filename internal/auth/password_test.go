package auth

import (
	"encoding/base64"
	"fmt"
	"math"
	"regexp"
	"strings"
	"testing"
)

func TestHashFormat(t *testing.T) {
	password := "password"
	saltChars := int(math.Ceil((saltLength*8 + 5) / 6))
	hashChars := int(math.Ceil((keyLength*8 + 5) / 6))
	rx := fmt.Sprintf("^\\$argon2id\\$v=19\\$m=%d,t=%d,p=%d\\$[A-Za-z0-9+/]{%d}\\$[A-Za-z0-9+/]{%d}$", memory, iterations, parallelism, saltChars, hashChars)
	want := regexp.MustCompile(rx)

	hash, err := Hash(password)
	if err != nil {
		t.Fatal(err)
	}
	if !want.MatchString(hash) {
		t.Errorf("Hash(%q) = %q, want match for %q", password, hash, rx)
	}
}

func TestRoundTrip(t *testing.T) {
	basePassword := "password"
	baseHash, _ := Hash(basePassword)
	tests := []struct {
		name       string
		mutation   func(string) string // nil = use base unchanged
		verifyWith string              // empty = base password
		wantOK     bool
		wantErr    bool
	}{
		// controls
		{name: "intact, right password", wantOK: true},
		{name: "intact, wrong password", verifyWith: "wordpass", wantOK: false},

		// segment count (index 0 is the empty leading segment)
		{name: "too few segments",
			mutation: func(b string) string { s := strings.Split(b, "$"); return strings.Join(s[:5], "$") },
			wantErr:  true},
		{name: "too many segments",
			mutation: func(b string) string { return b + "$x" },
			wantErr:  true},

		// algorithm (segment 1)
		{name: "argon2i rejected",
			mutation: func(b string) string { return withSegment(b, 1, "argon2i") }, wantErr: true},
		{name: "argon2d rejected",
			mutation: func(b string) string { return withSegment(b, 1, "argon2d") }, wantErr: true},
		{name: "unknown algorithm",
			mutation: func(b string) string { return withSegment(b, 1, "sha256") }, wantErr: true},
		{name: "empty algorithm",
			mutation: func(b string) string { return withSegment(b, 1, "") }, wantErr: true},

		// version (segment 2)
		{name: "wrong version",
			mutation: func(b string) string { return withSegment(b, 2, "v=18") }, wantErr: true},

		// params (segment 3)
		{name: "param empty key",
			mutation: func(b string) string { return withSegment(b, 3, "=1,t=3,p=2") }, wantErr: true},
		{name: "param empty value",
			mutation: func(b string) string { return withSegment(b, 3, "m=,t=3,p=2") }, wantErr: true},
		{name: "memory non-numeric",
			mutation: func(b string) string { return withSegment(b, 3, "m=abc,t=3,p=2") }, wantErr: true},
		{name: "memory mismatch",
			mutation: func(b string) string {
				return withSegment(b, 3, fmt.Sprintf("m=%d,t=%d,p=%d", memory+1, iterations, parallelism))
			}, wantErr: true},
		{name: "iterations non-numeric",
			mutation: func(b string) string { return withSegment(b, 3, "m=65536,t=abc,p=2") }, wantErr: true},
		{name: "iterations mismatch",
			mutation: func(b string) string {
				return withSegment(b, 3, fmt.Sprintf("m=%d,t=%d,p=%d", memory, iterations+1, parallelism))
			}, wantErr: true},
		{name: "parallelism non-numeric",
			mutation: func(b string) string { return withSegment(b, 3, "m=65536,t=3,p=abc") }, wantErr: true},
		{name: "parallelism mismatch",
			mutation: func(b string) string {
				return withSegment(b, 3, fmt.Sprintf("m=%d,t=%d,p=%d", memory, iterations, parallelism+1))
			}, wantErr: true},
		{name: "unrecognized param key",
			mutation: func(b string) string { return withSegment(b, 3, "q=1,m=65536,t=3,p=2") }, wantErr: true},
		{name: "memory param absent",
			mutation: func(b string) string { return withSegment(b, 3, fmt.Sprintf("t=%d,p=%d", iterations, parallelism)) }, wantErr: true},
		{name: "iterations param absent",
			mutation: func(b string) string { return withSegment(b, 3, fmt.Sprintf("m=%d,p=%d", memory, parallelism)) }, wantErr: true},
		{name: "parallelism param absent",
			mutation: func(b string) string { return withSegment(b, 3, fmt.Sprintf("m=%d,t=%d", memory, iterations)) }, wantErr: true},
		{name: "param without equals sign",
			mutation: func(b string) string { return withSegment(b, 3, "m,t=3,p=2") }, wantErr: true},

		// salt (segment 4)
		{name: "salt not base64",
			mutation: func(b string) string { return withSegment(b, 4, "!!!") }, wantErr: true},
		{name: "salt empty",
			mutation: func(b string) string { return withSegment(b, 4, "") }, wantErr: true},

		// hash (segment 5)
		{name: "hash not base64",
			mutation: func(b string) string { return withSegment(b, 5, "###") }, wantErr: true},
		{name: "hash wrong decoded length",
			mutation: func(b string) string {
				return withSegment(b, 5, base64.RawStdEncoding.EncodeToString(make([]byte, keyLength-1)))
			}, wantErr: true},
		{name: "hash empty",
			mutation: func(b string) string { return withSegment(b, 5, "") }, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			phc := baseHash
			if tt.mutation != nil {
				phc = tt.mutation(baseHash)
			}
			plain := tt.verifyWith
			if plain == "" {
				plain = basePassword
			}

			got, err := Verify(plain, phc)
			if tt.wantErr && err == nil {
				t.Errorf("Verify(%q, %q): expected error", plain, phc)
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("Verify(%q, %q): unexpected error: %v", plain, phc, err)
			}
			if got != tt.wantOK {
				t.Errorf("Verify(%q, %q): got %v, want %v", plain, phc, got, tt.wantOK)
			}
		})
	}

}

func withSegment(base string, i int, replacement string) string {
	s := strings.Split(base, "$")
	s[i] = replacement
	return strings.Join(s, "$")
}
