// Package auth отвечает за учётные записи и выдачу краткоживущих JWT.
package auth

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
	pb "ledger/gen/ledger/v1"
	"ledger/internal/domain"
)

type Server struct {
	pb.UnimplementedAuthServer
	db       *sql.DB
	public   ed25519.PublicKey
	private  ed25519.PrivateKey
	issuer   string
	audience string
	ttl      time.Duration
}

func New(db *sql.DB) (*Server, error) {
	seed, err := base64.StdEncoding.DecodeString(os.Getenv("JWT_SIGNING_SEED"))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("JWT_SIGNING_SEED must be base64 encoding of 32 random bytes")
	}
	issuer, audience := envOr("JWT_ISSUER", "cashapp-auth"), envOr("JWT_AUDIENCE", "cashapp")
	if strings.TrimSpace(issuer) == "" || strings.TrimSpace(audience) == "" {
		return nil, errors.New("JWT_ISSUER and JWT_AUDIENCE must not be blank")
	}
	ttl, err := time.ParseDuration(envOr("JWT_TTL", "15m"))
	if err != nil || ttl < time.Second || ttl > 24*time.Hour {
		return nil, errors.New("JWT_TTL must be a duration from 1s to 24h")
	}
	key := ed25519.NewKeyFromSeed(seed)
	return &Server{db: db, public: key.Public().(ed25519.PublicKey), private: key, issuer: issuer, audience: audience, ttl: ttl}, nil
}
func (s *Server) VerificationKey(context.Context, *emptypb.Empty) (*pb.Key, error) {
	return &pb.Key{PublicKey: s.public}, nil
}

var unavailable = status.Error(codes.Internal, "authentication unavailable")
var denied = status.Error(codes.Unauthenticated, "unauthorized")

func valid(c *pb.Credentials) bool {
	return len(c.Username) > 0 && len(c.Username) <= 100 && strings.TrimSpace(c.Username) == c.Username && len(c.Password) >= 12 && len(c.Password) <= 72
}
func (s *Server) Register(ctx context.Context, c *pb.Credentials) (*emptypb.Empty, error) {
	if !valid(c) {
		return nil, status.Error(codes.InvalidArgument, "expected username (1-100 bytes) and password (12-72 bytes)")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(c.Password), bcrypt.DefaultCost)
	if err != nil {
		return nil, unavailable
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO accounts(username,password_hash) VALUES ($1,$2) ON CONFLICT DO NOTHING`, c.Username, hash)
	if err != nil {
		return nil, unavailable
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, status.Error(codes.AlreadyExists, "username unavailable")
	}
	return &emptypb.Empty{}, nil
}
func (s *Server) Login(ctx context.Context, c *pb.Credentials) (*pb.AccessToken, error) {
	if !valid(c) {
		return nil, denied
	}
	var id string
	var hash []byte
	err := s.db.QueryRowContext(ctx, `SELECT id::text,password_hash FROM accounts WHERE username=$1`, c.Username).Scan(&id, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, denied
	}
	if err != nil {
		return nil, unavailable
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(c.Password)) != nil {
		return nil, denied
	}
	claims := jwt.RegisteredClaims{Issuer: s.issuer, Audience: jwt.ClaimStrings{s.audience}, Subject: id, ExpiresAt: jwt.NewNumericDate(time.Now().Add(s.ttl))}
	token, err := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims).SignedString(s.private)
	if err != nil {
		return nil, unavailable
	}
	return &pb.AccessToken{Token: token}, nil
}

// Проверяем подпись повторно, в том числе при прямом RPC без Gateway.
func (s *Server) Authorize(ctx context.Context) (context.Context, error) {
	values := metadata.ValueFromIncomingContext(ctx, "authorization")
	if len(values) != 1 {
		return nil, denied
	}
	var claims jwt.RegisteredClaims
	_, err := jwt.ParseWithClaims(values[0], &claims, func(*jwt.Token) (any, error) { return s.public, nil }, jwt.WithValidMethods([]string{"EdDSA"}), jwt.WithIssuer(s.issuer), jwt.WithAudience(s.audience), jwt.WithExpirationRequired())
	if err != nil || strings.TrimSpace(claims.Subject) == "" {
		return nil, denied
	}
	return domain.WithOwner(ctx, claims.Subject), nil
}

// envOr сохраняет defaults только для отсутствующих переменных; пустое значение считается ошибкой.
func envOr(name, fallback string) string {
	if value, ok := os.LookupEnv(name); ok {
		return value
	}
	return fallback
}
