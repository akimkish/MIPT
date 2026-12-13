package service

import (
	"context"
	"errors"
	"log"
	"sort"
	"sync"
	"sync/atomic"

	"ledger/internal/domain"
)

// importJob хранит транзакцию и позицию, которую ей присвоил производитель.
type importJob struct {
	// index сохраняет позицию элемента независимо от порядка выполнения.
	index int
	// tx передаёт модель в обычную операцию записи.
	tx domain.Transaction
}

// importResult передаёт коллектору подтверждённый исход или пометку о неподтверждённом COMMIT.
type importResult struct {
	// index сохраняет позицию элемента независимо от порядка выполнения.
	index   int
	message string // Пустая строка без unconfirmed означает, что запись подтверждена.
	// unconfirmed указывает на потерю подтверждения COMMIT.
	unconfirmed bool
}

// ImportTransactions обрабатывает пакет отдельными операциями записи.
// При отмене метод возвращает только известные исходы и ошибку контекста.
func (s *Service) ImportTransactions(ctx context.Context, txs []domain.Transaction, workers int) (domain.BulkImportSummary, error) {
	empty := domain.BulkImportSummary{Errors: []domain.BulkImportError{}}
	if workers < 1 || workers > domain.MaxImportWorkers {
		return empty, domain.ErrInvalidImportWorkers
	}
	if len(txs) == 0 || ctx.Err() != nil {
		return empty, ctx.Err()
	}
	return runImport(ctx, txs, min(workers, len(txs)), s.CreateTransaction)
}

// runImport запускает производителя, воркеров и коллектор и ждёт завершения конвейера.
func runImport(ctx context.Context, txs []domain.Transaction, workers int, create func(context.Context, domain.Transaction) (domain.Transaction, error)) (domain.BulkImportSummary, error) {
	// Небуферизованный jobs передаёт элемент только готовому воркеру.
	jobs := make(chan importJob)
	results := make(chan importResult)
	producerDone := make(chan struct{})
	// collection передаёт сводку и признак неподтверждённого COMMIT.
	type collection struct {
		summary     domain.BulkImportSummary
		unconfirmed bool
	}
	collected := make(chan collection)

	go func() {
		defer close(producerDone)
		// Только производитель отправляет задания, поэтому он закрывает jobs.
		defer close(jobs)
		for index, tx := range txs {
			select {
			case <-ctx.Done():
				return
			case jobs <- importJob{index: index, tx: tx}:
			}
		}
	}()

	var workersDone sync.WaitGroup
	// Регистрируем работников до запуска, чтобы Wait видел их все.
	workersDone.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer workersDone.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case job, ok := <-jobs:
					if !ok || ctx.Err() != nil {
						return
					}
					// Используем тот же путь, что и одиночный POST, с исходным контекстом.
					_, err := create(ctx, job.tx)
					if message, known := importOutcome(ctx, job.index, err); known {
						// Коллектор работает до закрытия results, даже после отмены.
						results <- importResult{index: job.index, message: message}
					} else if errors.Is(err, domain.ErrCommitUnconfirmed) {
						results <- importResult{unconfirmed: true}
					}
				}
			}
		}()
	}

	go func() {
		// После Wait никто больше не может отправить результат.
		workersDone.Wait()
		close(results)
	}()

	go func() {
		// Атомарные счётчики нужны по условию задания. Срез ошибок принадлежит коллектору.
		var accepted, rejected atomic.Int64
		failures := make([]domain.BulkImportError, 0)
		var unconfirmed bool
		// Дочитываем подтверждённые результаты даже после отмены запроса.
		for result := range results {
			if result.unconfirmed {
				unconfirmed = true
				continue
			}
			if result.message == "" {
				accepted.Add(1)
			} else {
				rejected.Add(1)
				failures = append(failures, domain.BulkImportError{Index: result.index, Message: result.message})
			}
		}
		sort.Slice(failures, func(i, j int) bool { return failures[i].Index < failures[j].Index })
		collected <- collection{domain.BulkImportSummary{Accepted: accepted.Load(), Rejected: rejected.Load(), Errors: failures}, unconfirmed}
	}()

	// Дожидаемся сводки коллектора и сигнала завершения производителя.
	result := <-collected
	<-producerDone
	if err := ctx.Err(); err != nil {
		return result.summary, err
	}
	if result.unconfirmed {
		return result.summary, domain.ErrCommitUnconfirmed
	}
	return result.summary, nil
}

// importOutcome отличает подтверждённые отказы от неизвестных исходов и скрывает детали SQL.
func importOutcome(ctx context.Context, index int, err error) (message string, known bool) {
	var invalid transactionValidationError
	switch {
	case err == nil:
		return "", true
	case errors.As(err, &invalid):
		return invalid.Error(), true
	case errors.Is(err, domain.ErrBudgetExceeded):
		return "budget exceeded", true
	default:
		log.Printf("bulk transaction index %d: %v", index, err)
		if ctx.Err() != nil || errors.Is(err, domain.ErrCommitUnconfirmed) {
			return "", false
		}
		return "could not save transaction", true
	}
}
