package service

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"ledger/internal/domain"
	"ledger/internal/repository/memory"
)

// TestImportTransactions проверяет смешанный пакет, правила бюджета и диапазон числа воркеров.
func TestImportTransactions(t *testing.T) {
	ctx := context.Background()
	repo := memory.New()
	s := New(repo, repo, repo, nil, nil)
	if err := s.SetBudget(ctx, domain.Budget{Category: "еда", Limit: 500}); err != nil {
		t.Fatal(err)
	}
	txs := []domain.Transaction{
		{Amount: 450, Category: "еда", Date: "2025-09-10"},
		{Amount: 51, Category: "еда", Date: "2025-09-10"},
		{Amount: 0, Category: "еда", Date: "2025-09-10"},
	}
	got, err := s.ImportTransactions(ctx, txs, 1)
	want := domain.BulkImportSummary{Accepted: 1, Rejected: 2, Errors: []domain.BulkImportError{
		{Index: 1, Message: "budget exceeded"},
		{Index: 2, Message: "сумма транзакции должна быть больше нуля"},
	}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v; want %+v", got, err, want)
	}
	rows, err := s.ListTransactions(ctx)
	if err != nil || len(rows) != 1 || rows[0].Amount != 450 {
		t.Fatalf("stored: %+v, %v", rows, err)
	}

	for _, n := range []int{0, 11} {
		if _, err := s.ImportTransactions(ctx, txs, n); !errors.Is(err, domain.ErrInvalidImportWorkers) {
			t.Fatalf("workers=%d: %v", n, err)
		}
	}
	empty, err := s.ImportTransactions(ctx, nil, 4)
	if err != nil || empty.Accepted != 0 || empty.Rejected != 0 || empty.Errors == nil || len(empty.Errors) != 0 {
		t.Fatalf("empty summary: %+v, %v", empty, err)
	}
}

// TestImportCancellationKeepsConfirmedResult проверяет сохранение известного исхода и остановку конвейера после отмены.
func TestImportCancellationKeepsConfirmedResult(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan int, 3)
	exited := make(chan int, 2)
	confirmed := make(chan struct{})
	type outcome struct {
		summary domain.BulkImportSummary
		err     error
	}
	done := make(chan outcome, 1)

	go func() {
		txs := []domain.Transaction{{Amount: 1}, {Amount: 2}, {Amount: 3}}
		got, err := runImport(ctx, txs, 2, func(ctx context.Context, tx domain.Transaction) (domain.Transaction, error) {
			started <- tx.Amount
			defer func() { exited <- tx.Amount }()
			<-ctx.Done()
			if tx.Amount == 1 {
				// БД подтвердила COMMIT до отмены. Тест задерживает передачу результата воркеру.
				<-confirmed
				return tx, nil
			}
			return domain.Transaction{}, errors.Join(domain.ErrCommitUnconfirmed, ctx.Err())
		})
		done <- outcome{got, err}
	}()

	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			close(confirmed)
			t.Fatal("two workers did not start")
		}
	}
	cancel()
	close(confirmed)
	select {
	case got := <-done:
		if !errors.Is(got.err, context.Canceled) || got.summary.Accepted != 1 ||
			got.summary.Rejected != 0 || len(got.summary.Errors) != 0 {
			t.Fatalf("got %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pipeline did not finish")
	}
	if len(exited) != 2 || len(started) != 0 {
		t.Fatal("a worker leaked or another transaction started")
	}
}

// TestImportRedactsStorageErrors проверяет, что клиент получает безопасное сообщение вместо ошибки SQL.
func TestImportRedactsStorageErrors(t *testing.T) {
	ctx := context.Background()
	got, err := runImport(ctx, []domain.Transaction{{}}, 1, func(context.Context, domain.Transaction) (domain.Transaction, error) {
		return domain.Transaction{}, errors.New("private SQL details")
	})
	if err != nil || got.Rejected != 1 || len(got.Errors) != 1 || got.Errors[0].Message != "could not save transaction" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

// TestImportDoesNotCountUnconfirmedCommit проверяет, что потеря подтверждения COMMIT не считается отказом.
func TestImportDoesNotCountUnconfirmedCommit(t *testing.T) {
	got, err := runImport(context.Background(), []domain.Transaction{{Amount: 1}, {Amount: 2}}, 1,
		func(_ context.Context, tx domain.Transaction) (domain.Transaction, error) {
			if tx.Amount == 2 {
				return domain.Transaction{}, errors.Join(domain.ErrCommitUnconfirmed, errors.New("connection dropped"))
			}
			return tx, nil
		})
	if !errors.Is(err, domain.ErrCommitUnconfirmed) || got.Accepted != 1 || got.Rejected != 0 || len(got.Errors) != 0 {
		t.Fatalf("got %+v, %v", got, err)
	}
}
