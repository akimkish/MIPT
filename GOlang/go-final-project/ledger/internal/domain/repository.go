package domain

import (
	"context"
	"math/big"
)

// Repository предоставляет операции вне транзакции категории.
type Repository interface {
	UpsertBudget(context.Context, Budget) error
	ListBudgets(context.Context) ([]Budget, error)
	ListTransactions(context.Context) ([]Transaction, error)
	WithinCategory(context.Context, string, func(context.Context, CategoryTx) error) error
}

// CategoryTx доступен только под блокировкой категории в одной транзакции.
type CategoryTx interface {
	FindBudget(context.Context, string) (Budget, bool, error)
	SumByCategory(context.Context, string) (*big.Int, error)
	InsertExpense(context.Context, Transaction) (Transaction, error)
}
