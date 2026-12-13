// Package redis хранит JSON отчёта, а политику кеширования оставляет сервису.
package redis

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"ledger/internal/domain"
	"github.com/redis/go-redis/v9"
)

// Cache хранит сериализованные отчёты через клиент Redis.
type Cache struct{ client *redis.Client }

// New создаёт адаптер поверх клиента, которым владеет фабрика Ledger.
func New(client *redis.Client) *Cache { return &Cache{client: client} }

// Get декодирует отчёт и отличает отсутствие ключа от сбоя Redis.
func (c *Cache) Get(ctx context.Context, key string) ([]domain.CategoryTotal, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	raw, err := c.client.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var rows []domain.CategoryTotal
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, false, err
	}
	if rows == nil {
		return nil, false, errors.New("invalid cached report: expected an array")
	}
	return rows, true, nil
}

// Set кодирует готовый отчёт и сохраняет его с переданным TTL.
func (c *Cache) Set(ctx context.Context, key string, rows []domain.CategoryTotal, ttl time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	return c.client.Set(ctx, key, raw, ttl).Err()
}
