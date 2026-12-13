package domain

import (
	"context"
	"math/big"
)

// BudgetLookup возвращает found=false и err=nil, если для категории нет бюджета.
type BudgetLookup interface {
	// FindBudget возвращает found=false при отсутствии бюджета и отдельную ошибку при сбое чтения.
	FindBudget(ctx context.Context, category string) (budget Budget, found bool, err error)
}

// BudgetRepository объединяет запись, поиск и чтение списка бюджетов.
type BudgetRepository interface {
	BudgetLookup
	// UpsertBudget создаёт или заменяет бюджет категории.
	UpsertBudget(ctx context.Context, budget Budget) error
	// ListBudgets возвращает бюджеты в порядке категорий.
	ListBudgets(ctx context.Context) ([]Budget, error)
}

// ExpenseWriter объединяет вставку расхода и чтение точной суммы категории для проверки лимита.
type ExpenseWriter interface {
	// InsertExpense вставляет расход и возвращает запись с назначенным ID.
	InsertExpense(ctx context.Context, expense Transaction) (Transaction, error)
	// SumByCategory возвращает точную сумму в целых рублях, даже если она не помещается в int.
	SumByCategory(ctx context.Context, category string) (*big.Int, error)
}

// ExpenseRepository дополняет операции записи чтением списка расходов.
type ExpenseRepository interface {
	ExpenseWriter
	// ListTransactions возвращает снимок списка расходов.
	ListTransactions(ctx context.Context) ([]Transaction, error)
}

// CategoryTx предоставляет операции для проверки бюджета и записи расхода.
type CategoryTx interface {
	BudgetLookup
	ExpenseWriter
}

// CategoryTransactions выполняет переданную функцию под той же блокировкой категории,
// что и UpsertBudget. Контекст и репозиторий действуют только внутри вызова этой функции.
type CategoryTransactions interface {
	// WithinCategory передаёт функции операции под общей блокировкой категории.
	WithinCategory(ctx context.Context, category string, fn func(context.Context, CategoryTx) error) error
}
