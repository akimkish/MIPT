// Package memory предоставляет отдельное хранилище для демонстрации и тестов.
package memory

import (
	"context"
	"math/big"
	"sort"
	"sync"

	"ledger/internal/domain"
)

// Repository хранит учебные данные под одним мьютексом.
type Repository struct {
	// mu защищает бюджеты и расходы одной блокировкой.
	mu sync.Mutex
	// budgets индексирует лимиты по названию категории.
	budgets map[string]domain.Budget
	// expenses содержит расходы в порядке присвоения ID.
	expenses []domain.Transaction
}

// New создаёт пустой репозиторий в памяти.
func New() *Repository { return &Repository{budgets: make(map[string]domain.Budget)} }

// categoryOps выполняет операции под мьютексом, который удерживает WithinCategory.
type categoryOps struct{ repo *Repository }

// FindBudget ищет лимит по категории и отдельно сообщает, найден ли он.
func (q categoryOps) FindBudget(_ context.Context, category string) (domain.Budget, bool, error) {
	b, found := q.repo.budgets[category]
	return b, found, nil
}

// SumByCategory суммирует целые рубли одной категории без переполнения int.
func (q categoryOps) SumByCategory(_ context.Context, category string) (*big.Int, error) {
	total := new(big.Int)
	for _, e := range q.repo.expenses {
		if e.Category == category {
			total.Add(total, big.NewInt(int64(e.Amount)))
		}
	}
	return total, nil
}

// InsertExpense добавляет расход и назначает следующий учебный ID.
func (q categoryOps) InsertExpense(_ context.Context, e domain.Transaction) (domain.Transaction, error) {
	e.ID = len(q.repo.expenses) + 1
	q.repo.expenses = append(q.repo.expenses, e)
	return e, nil
}

// WithinCategory держит мьютекс до завершения операции и убирает вставки при ошибке.
func (r *Repository) WithinCategory(ctx context.Context, _ string, fn func(context.Context, domain.CategoryTx) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	before := len(r.expenses)
	if err := fn(ctx, categoryOps{repo: r}); err != nil {
		r.expenses = r.expenses[:before]
		return err
	}
	return nil
}

// FindBudget ищет лимит по категории и отдельно сообщает, найден ли он.
func (r *Repository) FindBudget(ctx context.Context, category string) (domain.Budget, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return (categoryOps{repo: r}).FindBudget(ctx, category)
}

// SumByCategory суммирует целые рубли одной категории без переполнения int.
func (r *Repository) SumByCategory(ctx context.Context, category string) (*big.Int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return (categoryOps{repo: r}).SumByCategory(ctx, category)
}

// InsertExpense добавляет расход и назначает следующий учебный ID.
func (r *Repository) InsertExpense(ctx context.Context, e domain.Transaction) (domain.Transaction, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return (categoryOps{repo: r}).InsertExpense(ctx, e)
}

// UpsertBudget обновляет лимит категории под мьютексом.
func (r *Repository) UpsertBudget(ctx context.Context, b domain.Budget) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	r.budgets[b.Category] = b
	return nil
}

// ApplyBudgets применяет проверенный пакет бюджетов под одним мьютексом.
func (r *Repository) ApplyBudgets(budgets []domain.Budget) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, b := range budgets {
		r.budgets[b.Category] = b
	}
}

// ListBudgets копирует бюджеты и сортирует их по категории.
func (r *Repository) ListBudgets(ctx context.Context) ([]domain.Budget, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rows := make([]domain.Budget, 0, len(r.budgets))
	for _, b := range r.budgets {
		rows = append(rows, b)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Category < rows[j].Category })
	return rows, nil
}

// ListTransactions возвращает независимую копию расходов в порядке добавления.
func (r *Repository) ListTransactions(ctx context.Context) ([]domain.Transaction, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return append(make([]domain.Transaction, 0, len(r.expenses)), r.expenses...), nil
}
