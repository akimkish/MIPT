package api

import (
	"crypto/ed25519"
	"net/http"
	"os"
	"strings"
	"time"

	pb "gateway/gen/ledger/v1"
	"gateway/internal/ledgerclient"
	"github.com/golang-jwt/jwt/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func NewHandler(client *ledgerclient.Client, timeout time.Duration, key ed25519.PublicKey) http.Handler {
	return protect(newRoutes(client, timeout), client.Auth, timeout, key)
}
func protect(next http.Handler, auth pb.AuthClient, timeout time.Duration, key ed25519.PublicKey) http.Handler {
	login := func(w http.ResponseWriter, r *http.Request) {
		r, cancel := requestWithTimeout(r, timeout)
		defer cancel()
		var c struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if readJSON(w, r, &c) != nil {
			writeError(w, 400, "invalid credentials")
			return
		}
		req := &pb.Credentials{Username: c.Username, Password: c.Password}
		var err error
		if r.URL.Path == "/auth/register" {
			_, err = auth.Register(r.Context(), req)
			if err == nil {
				writeJSON(w, 201, struct{}{})
				return
			}
		} else {
			var token *pb.AccessToken
			token, err = auth.Login(r.Context(), req)
			if err == nil {
				w.Header().Set("Cache-Control", "no-store")
				writeJSON(w, 200, map[string]string{"token": token.Token})
				return
			}
		}
		if requestStopped(w, r.Context(), err) {
			return
		}
		switch status.Code(err) {
		case codes.AlreadyExists:
			writeError(w, 409, "username unavailable")
		case codes.Unauthenticated:
			writeError(w, 401, "invalid credentials")
		default:
			writeLedgerError(w, err)
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == "/ping" {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method == "POST" && (r.URL.Path == "/auth/register" || r.URL.Path == "/auth/login") {
			login(w, r)
			return
		}
		values := r.Header.Values("Authorization")
		if len(values) == 1 {
			scheme, raw, ok := strings.Cut(values[0], " ")
			if ok && strings.EqualFold(scheme, "Bearer") && len(raw) <= 4096 && verify(raw, key) {
				ctx := metadata.AppendToOutgoingContext(r.Context(), "authorization", raw)
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}
		}
		unauthorized(w)
	})
}
func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	writeError(w, 401, "unauthorized")
}
func verify(raw string, key ed25519.PublicKey) bool {
	var claims jwt.RegisteredClaims
	_, err := jwt.ParseWithClaims(raw, &claims, func(*jwt.Token) (any, error) { return key, nil }, jwt.WithValidMethods([]string{"EdDSA"}), jwt.WithExpirationRequired(), jwt.WithIssuer(jwtSetting("JWT_ISSUER", "cashapp-auth")), jwt.WithAudience(jwtSetting("JWT_AUDIENCE", "cashapp")))
	return err == nil && strings.TrimSpace(claims.Subject) != ""
}

func jwtSetting(name, fallback string) string {
	if value, ok := os.LookupEnv(name); ok {
		return value
	}
	return fallback
}
