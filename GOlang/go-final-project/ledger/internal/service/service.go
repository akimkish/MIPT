// Package service применяет правила Ledger через интерфейсы хранилищ.
package service

import (
	"context"
	"fmt"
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

// ReportCache отличает отсутствие ключа от сбоя кеша.
type ReportCache interface {
	// Get отличает попадание, промах и ошибку чтения кеша.
	Get(ctx context.Context, key string) (rows []domain.CategoryTotal, hit bool, err error)
	// Set сохраняет готовый отчёт с переданным TTL.
	Set(ctx context.Context, key string, rows []domain.CategoryTotal, ttl time.Duration) error
}

// Service выполняет бизнес-правила через репозитории и кеш, переданные конструктору.
type Service struct {
	// budgets обслуживает запись и чтение бюджетов.
	budgets domain.BudgetRepository
	// expenses читает список расходов вне транзакции проверки бюджета.
	expenses domain.ExpenseRepository
	// categories выполняет проверку и вставку под общей блокировкой категории.
	categories domain.CategoryTransactions
	// reports читает категории и суммы из хранилища.
	reports ReportRepository
	// cache может быть nil, тогда отчёт всегда читает репозиторий.
	cache ReportCache
	// reportSlots ограничивает SQL-запросы сумм одновременно для всех отчётов этого сервиса.
	reportSlots chan struct{}
}

// New собирает сервис из интерфейсов и ограничивает число параллельных запросов сумм.
func New(budgets domain.BudgetRepository, expenses domain.ExpenseRepository, categories domain.CategoryTransactions, reports ReportRepository, cache ReportCache) *Service {
	return &Service{budgets: budgets, expenses: expenses, categories: categories, reports: reports, cache: cache, reportSlots: make(chan struct{}, 4)}
}

// SetBudget проверяет поля бюджета перед передачей в репозиторий.
func (s *Service) SetBudget(ctx context.Context, b domain.Budget) error {
	if err := b.Validate(); err != nil {
		return err
	}
	return s.budgets.UpsertBudget(ctx, b)
}

// transactionValidationError сохраняет текст ошибки для клиента и обозначает отказ
// до обращения к базе данных.
type transactionValidationError struct{ err error }

// Error сохраняет сообщение доменной валидации для ответа клиенту.
func (e transactionValidationError) Error() string { return e.err.Error() }

// Unwrap открывает исходную ошибку для errors.Is и errors.As.
func (e transactionValidationError) Unwrap() error { return e.err }

// CreateTransaction проверяет поля и бюджет в одной операции записи и возвращает подтверждённый ID.
func (s *Service) CreateTransaction(ctx context.Context, expense domain.Transaction) (domain.Transaction, error) {
	if err := expense.Validate(); err != nil {
		return domain.Transaction{}, transactionValidationError{err: err}
	}
	var saved domain.Transaction
	err := s.categories.WithinCategory(ctx, expense.Category, func(ctx context.Context, tx domain.CategoryTx) error {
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

// ListBudgets передаёт чтение бюджетов настроенному репозиторию.
func (s *Service) ListBudgets(ctx context.Context) ([]domain.Budget, error) {
	return s.budgets.ListBudgets(ctx)
}

// ListTransactions передаёт чтение расходов настроенному репозиторию.
func (s *Service) ListTransactions(ctx context.Context) ([]domain.Transaction, error) {
	return s.expenses.ListTransactions(ctx)
}
