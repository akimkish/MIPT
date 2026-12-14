// Package service применяет правила Ledger через интерфейсы хранилищ.
package service

import (
	"context"
	"fmt"
	"log"
	"math/big"
	"time"

	"ledger/internal/domain"
)

// ReportRepository читает категории и точные суммы в целых рублях за период.
type ReportRepository interface {
	// Categories перечисляет категории расходов, присутствующие в периоде.
	Categories(ctx context.Context, from, to string) ([]string, error)
	// CategoryTotal читает точную сумму расходов категории за период.
	CategoryTotal(ctx context.Context, from, to, category string) (int, error)
}

const budgetsTTL = 15 * time.Second

// Cache хранит суммы отчётов и списки бюджетов, отличая промах от ошибки.
type Cache interface {
	// Get отличает попадание, промах и ошибку чтения кеша.
	Get(ctx context.Context, key string) (rows []domain.CategoryTotal, hit bool, err error)
	// Set сохраняет готовый отчёт с переданным TTL.
	Set(ctx context.Context, key string, rows []domain.CategoryTotal, ttl time.Duration) error
	GetBudgets(ctx context.Context, key string) (rows []domain.Budget, hit bool, err error)
	SetBudgets(ctx context.Context, key string, rows []domain.Budget, ttl time.Duration) error
}

// Service выполняет бизнес-правила через репозитории и кеш, переданные конструктору.
type Service struct {
	repo domain.Repository
	// reports читает категории и суммы из хранилища.
	reports ReportRepository
	// При nil кеш отключён: оба чтения выполняет репозиторий.
	cache Cache
	// reportSlots ограничивает SQL-запросы сумм одновременно для всех отчётов этого сервиса.
	reportSlots chan struct{}
}

// New собирает сервис из интерфейсов и ограничивает число параллельных запросов сумм.
func New(repo domain.Repository, reports ReportRepository, cache Cache) *Service {
	return &Service{repo: repo, reports: reports, cache: cache, reportSlots: make(chan struct{}, 4)}
}

// SetBudget сохраняет лимит в репозитории. Кеш списка обновляется по TTL.
func (s *Service) SetBudget(ctx context.Context, b domain.Budget) error {
	if err := b.Validate(); err != nil {
		return domain.ValidationError{Cause: err}
	}
	return s.repo.UpsertBudget(ctx, b)
}

// CreateTransaction проверяет поля и бюджет в одной операции записи и возвращает подтверждённый ID.
func (s *Service) CreateTransaction(ctx context.Context, expense domain.Transaction) (domain.Transaction, error) {
	if err := expense.Validate(); err != nil {
		return domain.Transaction{}, domain.ValidationError{Cause: err}
	}
	var saved domain.Transaction
	err := s.repo.WithinCategory(ctx, expense.Category, func(ctx context.Context, tx domain.CategoryTx) error {
		budget, found, err := tx.FindBudget(ctx, expense.Category)
		if err != nil {
			return err
		}
		if found {
			total, err := tx.SumByCategory(ctx, expense.Category)
			if err != nil {
				return err
			}
			remainingBeforeNewExpense := int64(budget.Limit) - int64(expense.Amount)
			if total.Cmp(big.NewInt(remainingBeforeNewExpense)) > 0 {
				return fmt.Errorf("%w: категория %q", domain.ErrBudgetExceeded, expense.Category)
			}
		}
		saved, err = tx.InsertExpense(ctx, expense)
		return err
	})
	if err != nil {
		return domain.Transaction{}, err
	}
	return saved, nil
}

// ListBudgets кеширует список владельца; PostgreSQL остаётся источником данных.
func (s *Service) ListBudgets(ctx context.Context) ([]domain.Budget, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key := "budgets:all:v1:" + domain.Owner(ctx)
	if s.cache != nil {
		rows, hit, err := s.cache.GetBudgets(ctx, key)
		if cause := ctx.Err(); cause != nil {
			return nil, cause
		}
		if err != nil {
			log.Printf("budget cache read failed: %v", err)
		} else if hit {
			return rows, nil
		}
	}

	rows, err := s.repo.ListBudgets(ctx)
	if cause := ctx.Err(); cause != nil {
		return nil, cause
	}
	if err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []domain.Budget{}
	}
	if s.cache != nil {
		if err := s.cache.SetBudgets(ctx, key, rows, budgetsTTL); err != nil {
			log.Printf("budget cache write failed: %v", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return rows, nil
}

// ListTransactions передаёт чтение расходов настроенному репозиторию.
func (s *Service) ListTransactions(ctx context.Context) ([]domain.Transaction, error) {
	return s.repo.ListTransactions(ctx)
}
