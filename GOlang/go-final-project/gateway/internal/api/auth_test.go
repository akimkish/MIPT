package api

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gateway/internal/ledgerclient"
	"github.com/golang-jwt/jwt/v5"
)

func TestBearerBoundary(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, other, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	h := protect(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; w.WriteHeader(204) }), nil, time.Second, pub)
	claims := jwt.RegisteredClaims{Issuer: "cashapp-auth", Subject: "test", Audience: jwt.ClaimStrings{"cashapp"}, ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))}
	sign := func(c jwt.RegisteredClaims, k ed25519.PrivateKey) string {
		raw, err := jwt.NewWithClaims(jwt.SigningMethodEdDSA, c).SignedString(k)
		if err != nil {
			t.Fatal(err)
		}
		return "Bearer " + raw
	}
	bad := []string{"", "Bearer invalid", sign(claims, other)}
	wrong, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(pub))
	if err != nil {
		t.Fatal(err)
	}
	bad = append(bad, "Bearer "+wrong)
	for _, change := range []func(*jwt.RegisteredClaims){
		func(c *jwt.RegisteredClaims) { c.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Hour)) },
		func(c *jwt.RegisteredClaims) { c.ExpiresAt = nil }, func(c *jwt.RegisteredClaims) { c.Subject = "" }, func(c *jwt.RegisteredClaims) { c.Issuer = "other" }, func(c *jwt.RegisteredClaims) { c.Audience = nil }, func(c *jwt.RegisteredClaims) { c.NotBefore = jwt.NewNumericDate(time.Now().Add(time.Hour)) },
	} {
		c := claims
		change(&c)
		bad = append(bad, sign(c, key))
	}
	for _, route := range []string{"GET /api/transactions", "POST /api/transactions", "POST /api/transactions/bulk", "GET /api/transactions/csv", "POST /api/transactions/csv", "GET /api/budgets", "POST /api/budgets", "GET /api/reports/summary", "GET /ping/", "POST /ping"} {
		method, path, _ := strings.Cut(route, " ")
		for i, header := range bad {
			r := httptest.NewRequest(method, path, nil)
			if header != "" {
				r.Header.Set("Authorization", header)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if calls != 0 || w.Code != 401 || w.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Fatalf("%s case %d reached handler or wrong denial", route, i)
			}
		}
	}
	r := httptest.NewRequest("GET", "/api/budgets", nil)
	r.Header.Set("Authorization", sign(claims, key))
	h.ServeHTTP(httptest.NewRecorder(), r)
	if calls != 1 {
		t.Fatal("valid token rejected")
	}
	if request(h, "GET", "/ping", "").Code != 204 {
		t.Fatal("health check rejected")
	}
}

// Просроченный родительский контекст не отменяет проверку JWT и форму раннего 504.
func TestProtectedRequestDeadline(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	claims := jwt.RegisteredClaims{Issuer: "cashapp-auth", Subject: "test", Audience: jwt.ClaimStrings{"cashapp"}, ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))}
	raw, err := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims).SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	// Без RPC-клиента: любое выполнение бизнес-операции уронит тест.
	h := NewHandler(&ledgerclient.Client{}, time.Second, pub)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	for _, tc := range []struct {
		method, path, token string
		code                int
		body                string
	}{
		{"GET", reportPath, "", 401, `{"error":"unauthorized"}`},
		{"GET", reportPath, raw, 504, `{"error":"request timeout"}`},
		{"POST", bulkTransactionsPath, raw, 504, `{"error":"request timeout","accepted":0,"rejected":0,"errors":[]}`},
		{"GET", "/ping", "", 200, `"pong"`},
	} {
		r := httptest.NewRequest(tc.method, tc.path, nil).WithContext(ctx)
		if tc.token != "" {
			r.Header.Set("Authorization", "Bearer "+tc.token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		checkResponse(t, w, tc.code, tc.body)
	}
}

func TestConfiguredClaims(t *testing.T) {
	t.Setenv("JWT_ISSUER", "custom-issuer")
	t.Setenv("JWT_AUDIENCE", "custom-audience")
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	claims := jwt.RegisteredClaims{Issuer: "custom-issuer", Audience: jwt.ClaimStrings{"custom-audience"}, Subject: "owner", ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute))}
	for _, good := range []bool{true, false} {
		if !good {
			claims.Issuer = "cashapp-auth"
		}
		raw, err := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims).SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		if verify(raw, pub) != good {
			t.Fatal("configured issuer/audience not enforced")
		}
	}
}
