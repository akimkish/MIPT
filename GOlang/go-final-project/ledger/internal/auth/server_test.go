package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"github.com/golang-jwt/jwt/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"strings"
	"testing"
	"time"
)

func TestOwnerRequiresJWT(t *testing.T) {
	configure(t)
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, md := range []metadata.MD{nil, metadata.Pairs("owner_id", "test"), metadata.Pairs("authorization", "invalid")} {
		if _, err = s.Authorize(metadata.NewIncomingContext(context.Background(), md)); status.Code(err) != codes.Unauthenticated {
			t.Fatal("missing rejection")
		}
	}
}

func configure(t *testing.T) {
	t.Helper()
	seed := make([]byte, 32)
	if _, err := rand.Read(seed); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JWT_SIGNING_SEED", base64.StdEncoding.EncodeToString(seed))
	t.Setenv("JWT_ISSUER", "test-issuer")
	t.Setenv("JWT_AUDIENCE", "test-audience")
	t.Setenv("JWT_TTL", "2m")
}

func TestConfiguration(t *testing.T) {
	for _, tc := range []struct{ name, value string }{
		{"JWT_SIGNING_SEED", ""}, {"JWT_SIGNING_SEED", "private-invalid"},
		{"JWT_SIGNING_SEED", base64.StdEncoding.EncodeToString([]byte("short"))},
		{"JWT_ISSUER", " "}, {"JWT_AUDIENCE", ""},
		{"JWT_TTL", "bad"}, {"JWT_TTL", "0s"}, {"JWT_TTL", "500ms"}, {"JWT_TTL", "25h"},
	} {
		t.Run(tc.name+tc.value, func(t *testing.T) {
			configure(t)
			t.Setenv(tc.name, tc.value)
			if _, err := New(nil); err == nil || strings.Contains(err.Error(), "private-invalid") {
				t.Fatal("expected redacted configuration error")
			}
		})
	}
}

// Имитирует повторный запуск Auth и проверяет сохранность ключа и границы JWT.
func TestStableKeyAndClaims(t *testing.T) {
	configure(t)
	first, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	if first.ttl != 2*time.Minute {
		t.Fatal("TTL not loaded")
	}
	for _, tc := range []string{"valid", "issuer", "audience", "expired", "signature"} {
		t.Run(tc, func(t *testing.T) {
			claims := jwt.RegisteredClaims{Issuer: first.issuer, Audience: jwt.ClaimStrings{first.audience}, Subject: "owner", ExpiresAt: jwt.NewNumericDate(time.Now().Add(first.ttl))}
			key := first.private
			switch tc {
			case "issuer":
				claims.Issuer = "other"
			case "audience":
				claims.Audience = jwt.ClaimStrings{"other"}
			case "expired":
				claims.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Minute))
			case "signature":
				configure(t)
				other, e := New(nil)
				if e != nil {
					t.Fatal(e)
				}
				key = other.private
			}
			raw, e := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims).SignedString(key)
			if e != nil {
				t.Fatal(e)
			}
			_, e = second.Authorize(metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", raw)))
			if (e == nil) != (tc == "valid") {
				t.Fatalf("authorize: %v", e)
			}
		})
	}
}
