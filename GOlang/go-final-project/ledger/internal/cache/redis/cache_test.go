package redis

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"ledger/internal/domain"
)

// Требует выделенного Redis: тест удаляет только созданный им уникальный ключ.
func TestRedisCache(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("set TEST_REDIS_ADDR to an isolated Redis")
	}
	client := goredis.NewClient(&goredis.Options{Addr: addr, DB: 3, ContextTimeoutEnabled: true, MaxRetries: -1})
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := client.Ping(ctx).Err(); err != nil {
		t.Fatal(err)
	}
	key := "test:ledger-cache:" + time.Now().Format("20060102150405.000000000")
	defer client.Del(context.Background(), key)
	cache := New(client)
	if _, hit, err := cache.GetBudgets(ctx, key); err != nil || hit {
		t.Fatalf("miss: %v %v", hit, err)
	}
	for _, want := range [][]domain.Budget{{}, {{Category: "еда", Limit: 999999999999}}} {
		if err := cache.SetBudgets(ctx, key, want, 15*time.Second); err != nil {
			t.Fatal(err)
		}
		got, hit, err := cache.GetBudgets(ctx, key)
		if err != nil || !hit || !reflect.DeepEqual(got, want) {
			t.Fatalf("round trip: %v %v %v", got, hit, err)
		}
		ttl := client.TTL(ctx, key).Val()
		if ttl < 12*time.Second || ttl > 15*time.Second {
			t.Fatalf("TTL %v", ttl)
		}
	}
	for _, raw := range []string{"{broken", "null", "{}", `[{"category":"еда"}]`} {
		if err := client.Set(ctx, key, raw, time.Second).Err(); err != nil {
			t.Fatal(err)
		}
		if _, hit, err := cache.GetBudgets(ctx, key); hit || err == nil || !strings.Contains(err.Error(), "decode cache value") {
			t.Fatalf("invalid JSON %q: %v %v", raw, hit, err)
		}
	}
	if err := client.Del(ctx, key).Err(); err != nil {
		t.Fatal(err)
	}
	if err := client.RPush(ctx, key, "wrong type").Err(); err != nil {
		t.Fatal(err)
	}
	if _, hit, err := cache.GetBudgets(ctx, key); hit || err == nil || !strings.Contains(err.Error(), "WRONGTYPE") {
		t.Fatalf("Redis error: %v %v", hit, err)
	}
	rows := []domain.CategoryTotal{{Category: "еда", Amount: 999999999999}}
	if err := cache.Set(ctx, key, rows, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	got, hit, err := cache.Get(ctx, key)
	if err != nil || !hit || !reflect.DeepEqual(got, rows) {
		t.Fatalf("report: %v %v %v", got, hit, err)
	}
	canceled, stop := context.WithCancel(ctx)
	stop()
	if _, _, err := cache.GetBudgets(canceled, key); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel read: %v", err)
	}
	if err := cache.SetBudgets(canceled, key, nil, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel write: %v", err)
	}
}
