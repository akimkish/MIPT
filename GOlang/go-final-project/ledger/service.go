// Package ledger предоставляет модели и публичную точку входа сервиса расходов.
package ledger

import (
	"context"

	"ledger/internal/domain"
)

// Transaction — та же модель, которую проверяет домен.
type Transaction = domain.Transaction

// Budget — доменный лимит категории в целых рублях.
type Budget = domain.Budget

// CategoryTotal — сумма расходов категории в отчёте.
type CategoryTotal = domain.CategoryTotal

// Report содержит суммы за период и доли текущих лимитов.
type Report = domain.Report

// ErrBudgetExceeded обозначает отказ из-за превышения лимита категории.
var ErrBudgetExceeded = domain.ErrBudgetExceeded

// BulkImportSummary содержит подтверждённые результаты пакетной записи.
type BulkImportSummary = domain.BulkImportSummary

// BulkImportError описывает отказ с индексом исходного элемента.
type BulkImportError = domain.BulkImportError

// ErrInvalidImportWorkers обозначает число воркеров вне диапазона.
var ErrInvalidImportWorkers = domain.ErrInvalidImportWorkers

const (
	// DefaultImportWorkers задаёт число воркеров, если клиент не указал workers.
	DefaultImportWorkers = domain.DefaultImportWorkers
	// MaxImportWorkers ограничивает число воркеров одного пакета.
	MaxImportWorkers = domain.MaxImportWorkers
)

// Service описывает операции Ledger, доступные Gateway.
type Service interface {
	// SetBudget проверяет и сохраняет лимит категории.
	SetBudget(context.Context, Budget) error
	// ListBudgets возвращает бюджеты в порядке категорий.
	ListBudgets(context.Context) ([]Budget, error)
	// CreateTransaction сохраняет допустимый расход и возвращает подтверждённый ID.
	CreateTransaction(context.Context, Transaction) (Transaction, error)
	// ImportTransactions импортирует пакет и при отмене возвращает подтверждённые итоги.
	ImportTransactions(context.Context, []Transaction, int) (BulkImportSummary, error)
	// ListTransactions возвращает снимок списка расходов.
	ListTransactions(context.Context) ([]Transaction, error)
}

// ReportService дополнительно даёт доступ к отчёту с включительными границами дат.
type ReportService interface {
	Service
	// GetReportSummary возвращает привычный для CLI массив сумм по категориям.
	GetReportSummary(ctx context.Context, from, to string) ([]CategoryTotal, error)
	// DetailedReport возвращает суммы и доли лимитов за период с включительными границами.
	DetailedReport(ctx context.Context, from, to string) (Report, error)
}
