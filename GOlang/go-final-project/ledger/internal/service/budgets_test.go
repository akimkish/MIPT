package service

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"ledger/internal/domain"
)

type budgetReads struct {
	domain.Repository
	calls int
	list  func(context.Context) ([]domain.Budget, error)
}

func (r *budgetReads) ListBudgets(ctx context.Context) ([]domain.Budget, error) {
	r.calls++
	return r.list(ctx)
}

func TestListBudgetsCache(t *testing.T) {
	food := []domain.Budget{{Category: "еда", Limit: 200}}
	cache := &cacheStub{}
	repo := &budgetReads{list: func(ctx context.Context) ([]domain.Budget, error) {
		if domain.Owner(ctx) == "a" {
			return food, nil
		}
		return nil, nil
	}}
	s := New(repo, nil, cache)

	for _, step := range []struct {
		owner string
		want  []domain.Budget
		calls int
	}{{"a", food, 1}, {"a", food, 1}, {"b", []domain.Budget{}, 2}, {"b", []domain.Budget{}, 2}, {"a", food, 2}} {
		got, err := s.ListBudgets(domain.WithOwner(context.Background(), step.owner))
		if err != nil || !reflect.DeepEqual(got, step.want) || repo.calls != step.calls {
			t.Fatalf("owner %s: got %v, err %v, reads %d; want %v, %d reads", step.owner, got, err, repo.calls, step.want, step.calls)
		}
	}
	if cache.budgetTTL != 15*time.Second || cache.budgetWrites != 2 ||
		!reflect.DeepEqual(cache.budgets["budgets:all:v1:a"], food) ||
		!reflect.DeepEqual(cache.budgets["budgets:all:v1:b"], []domain.Budget{}) {
		t.Fatalf("unexpected cached budgets: %+v", cache)
	}
}

func TestListBudgetsCacheFailure(t *testing.T) {
	cacheErr := errors.New("Redis unavailable")
	dbErr := errors.New("PostgreSQL unavailable")
	ctx := domain.WithOwner(context.Background(), "a")
	for _, tt := range []struct {
		name    string
		readErr error
		saveErr error
		dbErr   error
		writes  int
	}{
		{name: "redis read error refills", readErr: cacheErr, writes: 1},
		{name: "redis write error keeps SQL result", saveErr: cacheErr, writes: 1},
		{name: "SQL error is not cached", readErr: cacheErr, dbErr: dbErr},
	} {
		t.Run(tt.name, func(t *testing.T) {
			want := []domain.Budget{{Category: "еда", Limit: 200}}
			cache := &cacheStub{budgetGetErr: tt.readErr, budgetSetErr: tt.saveErr}
			repo := &budgetReads{list: func(got context.Context) ([]domain.Budget, error) {
				if got != ctx {
					t.Fatal("lost request context")
				}
				if tt.dbErr != nil {
					return nil, tt.dbErr
				}
				return want, nil
			}}
			got, err := New(repo, nil, cache).ListBudgets(ctx)
			if !errors.Is(err, tt.dbErr) || repo.calls != 1 || cache.budgetWrites != tt.writes {
				t.Fatalf("result %v, %v; reads %d, writes %d", got, err, repo.calls, cache.budgetWrites)
			}
			if tt.dbErr == nil && !reflect.DeepEqual(got, want) {
				t.Fatalf("SQL result lost: %v", got)
			}
		})
	}
}

func TestListBudgetsCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cache := &cacheStub{}
	repo := &budgetReads{list: func(context.Context) ([]domain.Budget, error) {
		cancel()
		return []domain.Budget{{Category: "еда", Limit: 200}}, nil
	}}
	s := New(repo, nil, cache)
	for i := 0; i < 2; i++ {
		got, err := s.ListBudgets(ctx)
		if got != nil || !errors.Is(err, context.Canceled) || cache.budgetWrites != 0 || repo.calls != 1 {
			t.Fatalf("result %v, %v; reads %d, writes %d", got, err, repo.calls, cache.budgetWrites)
		}
	}
}
