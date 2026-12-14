package ledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"ledger/internal/auth"
	rediscache "ledger/internal/cache/redis"
	"ledger/internal/repository/pg"
	"ledger/internal/service"
	"log"
	"net"
	"net/url"
	"os"
	"strconv"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // Регистрирует драйвер pgx для database/sql.
	"github.com/redis/go-redis/v9"
)

const (
	// sqlTimeout ограничивает ожидание PostgreSQL, сохраняя более ранний дедлайн вызывающего кода.
	sqlTimeout = 5 * time.Second
	// cacheTimeout ограничивает ожидание сетевых операций при подключении к Redis.
	cacheTimeout = time.Second
)

// NewService собирает Ledger из настроек окружения. Вызывающий код вызывает closeFn
// после успешного запуска. Ошибка Redis не мешает использовать PostgreSQL.
func NewService(ctx context.Context) (ReportService, func() error, error) {
	svc, _, closeFn, err := Open(ctx)
	return svc, closeFn, err
}

func Open(ctx context.Context) (ReportService, *auth.Server, func() error, error) {
	db, err := sql.Open("pgx", postgresDSN())
	if err != nil {
		return nil, nil, nil, errors.New("PostgreSQL: неверная строка подключения, проверь DATABASE_URL или DB_*")
	}
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	pingCtx, cancel := context.WithTimeout(ctx, sqlTimeout)
	pingErr := db.PingContext(pingCtx)
	pingCause := pingCtx.Err()
	cancel()
	if pingErr != nil {
		_ = db.Close()
		if pingCause != nil {
			return nil, nil, nil, fmt.Errorf("PostgreSQL: проверка соединения прервана: %w", pingCause)
		}
		return nil, nil, nil, errors.New("PostgreSQL: не удалось подключиться, проверь доступность сервера, базу и учётные данные")
	}
	log.Print("PostgreSQL connected")
	client := openCache(ctx)
	closeFn := func() error {
		var cacheErr error
		if client != nil {
			cacheErr = client.Close()
		}
		return errors.Join(cacheErr, db.Close())
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, nil, errors.Join(err, closeFn())
	}
	issuer, err := auth.New(db)
	if err != nil {
		return nil, nil, nil, errors.Join(err, closeFn())
	}
	repo := pg.New(db)
	var cache service.Cache
	if client != nil {
		cache = rediscache.New(client)
	}
	return service.New(repo, repo, cache), issuer, closeFn, nil
}

// postgresDSN берёт DATABASE_URL или собирает URL из отдельных настроек PostgreSQL.
func postgresDSN() string {
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		return dsn
	}
	dbName := envOr("DB_NAME", "cashapp")
	dsn := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(envOr("DB_USER", "postgres"), os.Getenv("DB_PASS")),
		Host:     net.JoinHostPort(envOr("DB_HOST", "localhost"), envOr("DB_PORT", "5432")),
		Path:     "/" + dbName,
		RawPath:  "/" + url.PathEscape(dbName),
		RawQuery: "sslmode=disable",
	}
	return dsn.String()
}

// envOr возвращает значение переменной окружения или запасное значение для пустой переменной.
func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

// openCache проверяет Redis при запуске. Ошибка соединения оставляет доступным чтение через SQL.
func openCache(ctx context.Context) *redis.Client {
	db, err := strconv.Atoi(envOr("REDIS_DB", "0"))
	if err != nil || db < 0 {
		log.Print("Redis disabled: REDIS_DB must be a non-negative integer")
		return nil
	}
	client := redis.NewClient(&redis.Options{
		Addr:                  envOr("REDIS_ADDR", "localhost:6379"),
		DB:                    db,
		Password:              os.Getenv("REDIS_PASSWORD"),
		DialTimeout:           cacheTimeout,
		ReadTimeout:           cacheTimeout,
		WriteTimeout:          cacheTimeout,
		ContextTimeoutEnabled: true,
		MaxRetries:            -1,
	})
	pingCtx, cancel := context.WithTimeout(ctx, cacheTimeout)
	defer cancel()
	if err := client.Ping(pingCtx).Err(); err != nil {
		log.Printf("Redis ping failed, Ledger will use PostgreSQL if cache is unavailable: %v", err)
	} else {
		log.Print("Redis connected")
	}
	return client
}
