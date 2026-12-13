package domain

import "errors"

const (
	// DefaultImportWorkers задаёт число воркеров, если HTTP-клиент не передал workers.
	DefaultImportWorkers = 4
	// MaxImportWorkers ограничивает число одновременных записей в одном пакете.
	MaxImportWorkers = 10
)

// ErrInvalidImportWorkers означает, что число воркеров вне допустимого диапазона.
var ErrInvalidImportWorkers = errors.New("workers must be an integer from 1 to 10")

// ErrCommitUnconfirmed означает, что вызывающий код не получил подтверждение COMMIT.
var ErrCommitUnconfirmed = errors.New("transaction commit was not confirmed")

// BulkImportError описывает отказ с индексом элемента в исходном массиве, начиная с нуля.
type BulkImportError struct {
	// Index указывает позицию элемента в исходном массиве, начиная с нуля.
	Index int
	// Message объясняет причину отказа.
	Message string
}

// BulkImportSummary содержит только подтверждённые исходы операций.
type BulkImportSummary struct {
	// Accepted считает подтверждённые записи.
	Accepted int64
	// Rejected считает подтверждённые отказы.
	Rejected int64
	// Errors содержит подтверждённые отказы с исходными индексами.
	Errors []BulkImportError
}
