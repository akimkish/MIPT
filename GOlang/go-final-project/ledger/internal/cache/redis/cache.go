// Package redis хранит отчёты и списки бюджетов в JSON, а политику кеширования оставляет сервису.
package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"ledger/internal/domain"

	"github.com/redis/go-redis/v9"
)

// Cache хранит сериализованные отчёты и бюджеты через клиент Redis.
type Cache struct{ client *redis.Client }

// New создаёт адаптер поверх клиента, которым владеет фабрика Ledger.
func New(client *redis.Client) *Cache { return &Cache{client: client} }

// Get декодирует отчёт и отличает отсутствие ключа от сбоя Redis.
func (c *Cache) Get(ctx context.Context, key string) ([]domain.CategoryTotal, bool, error) {
	return getSlice[domain.CategoryTotal](ctx, c.client, key)
}

// Set сохраняет готовый отчёт с переданным TTL.
func (c *Cache) Set(ctx context.Context, key string, rows []domain.CategoryTotal, ttl time.Duration) error {
	return setSlice(ctx, c.client, key, rows, ttl)
}

// GetBudgets читает список бюджетов. Пустой список считается попаданием.
func (c *Cache) GetBudgets(ctx context.Context, key string) ([]domain.Budget, bool, error) {
	rows, hit, err := getSlice[domain.Budget](ctx, c.client, key)
	if err != nil || !hit {
		return nil, false, err
	}
	for _, row := range rows {
		if err := row.Validate(); err != nil {
			return nil, false, fmt.Errorf("decode cache value: invalid budget: %w", err)
		}
	}
	return rows, true, nil
}

// SetBudgets сохраняет список бюджетов с переданным TTL.
func (c *Cache) SetBudgets(ctx context.Context, key string, rows []domain.Budget, ttl time.Duration) error {
	return setSlice(ctx, c.client, key, rows, ttl)
}

func getSlice[T any](ctx context.Context, client *redis.Client, key string) ([]T, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	raw, err := client.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var rows []T
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, false, fmt.Errorf("decode cache value: %w", err)
	}
	if rows == nil {
		return nil, false, errors.New("decode cache value: expected a JSON array, got null")
	}
	return rows, true, nil
}

func setSlice[T any](ctx context.Context, client *redis.Client, key string, rows []T, ttl time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	return client.Set(ctx, key, raw, ttl).Err()
}
