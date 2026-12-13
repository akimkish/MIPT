package service

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"ledger/internal/domain"
)

// fromDate задаёт начало фиксированного периода в тестах отчёта.
const fromDate = "2025-09-10"

// toDate задаёт конец фиксированного периода в тестах отчёта.
const toDate = "2025-09-11"

// reportRepo подаёт заданные категории и управляемый расчёт суммы в тестах отчёта.
type reportRepo struct {
	// categories задаёт список категорий для расчёта.
	categories []string
	// total позволяет тесту задержать расчёт или вернуть ошибку.
	total func(context.Context, string) (int, error)
}

// Categories возвращает подготовленный тестом список категорий.
func (r reportRepo) Categories(context.Context, string, string) ([]string, error) {
	return r.categories, nil
}

// CategoryTotal передаёт расчёт подконтрольной тесту функции.
func (r reportRepo) CategoryTotal(ctx context.Context, _, _, category string) (int, error) {
	return r.total(ctx, category)
}

// cacheStub хранит отчёт и метаданные последней записи для проверок кеширования.
type cacheStub struct {
	// rows хранит массив последней сохранённой сводки.
	rows []domain.CategoryTotal
	// key помогает тесту проверить ключ записи.
	key string
	// ttl помогает тесту проверить срок хранения.
	ttl time.Duration
	// writes считает записи для различения промаха и попадания.
	writes int
}

// Get считает наличие сохранённого массива попаданием в кеш.
func (c *cacheStub) Get(context.Context, string) ([]domain.CategoryTotal, bool, error) {
	return c.rows, c.rows != nil, nil
}

// Set запоминает строки отчёта, ключ и срок хранения для проверки.
func (c *cacheStub) Set(_ context.Context, key string, rows []domain.CategoryTotal, ttl time.Duration) error {
	c.rows, c.key, c.ttl = rows, key, ttl
	c.writes++
	return nil
}

// TestReportTotalsAndCache проверяет расчёт, пустой период и повторное чтение с прежним ключом и TTL.
func TestReportTotalsAndCache(t *testing.T) {
	for _, categories := range [][]string{{"еда", "транспорт"}, {}} {
		cache := &cacheStub{}
		want := make(map[string]int)
		for i, category := range categories {
			want[category] = 100 + i
		}
		s := New(nil, nil, nil, reportRepo{categories, func(_ context.Context, category string) (int, error) {
			return want[category], nil
		}}, cache)
		got, err := s.GetReportTotals(context.Background(), fromDate, toDate)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("report = %v, %v; want %v", got, err, want)
		}
		s.reports = nil // Успешный второй вызов возможен только из кеша.
		got, err = s.GetReportTotals(context.Background(), fromDate, toDate)
		if err != nil || !reflect.DeepEqual(got, want) || cache.writes != 1 ||
			cache.ttl != 30*time.Second || cache.key != "report:summary:"+fromDate+":"+toDate {
			t.Fatalf("cached report = %v, %v; cache = %+v", got, err, cache)
		}
	}
}

// TestReportWorkersAndHeartbeatJoin проверяет завершение всех горутин при успехе, отмене и ошибке SQL.
func TestReportWorkersAndHeartbeatJoin(t *testing.T) {
	for _, mode := range []string{"success", "cancel", "repository_error"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			started := make(chan string, 2)
			finished := make(chan string, 2)
			release := make(chan struct{})
			heartbeatDone := make(chan struct{}, 1)
			workerErr := errors.New("db unavailable")
			repo := reportRepo{[]string{"a", "b"}, func(ctx context.Context, category string) (int, error) {
				started <- category
				defer func() { finished <- category }()
				if mode == "repository_error" && category == "b" {
					<-ctx.Done()
					return 0, ctx.Err()
				}
				select {
				case <-ctx.Done():
					return 0, ctx.Err()
				case <-release:
					if mode == "repository_error" {
						return 0, workerErr
					}
					return 100, nil
				}
			}}
			s := New(nil, nil, nil, repo, nil)
			type outcome struct {
				rows []domain.CategoryTotal
				err  error
			}
			done := make(chan outcome, 1)
			go func() {
				rows, err := s.calculateReport(ctx, fromDate, toDate, func(message string, _ ...any) {
					if message == "report heartbeat stopped" {
						heartbeatDone <- struct{}{}
					}
				})
				done <- outcome{rows, err}
			}()
			for i := 0; i < 2; i++ {
				select {
				case <-started:
				case <-ctx.Done():
					t.Fatal("both independent queries did not start")
				}
			}
			if mode == "cancel" {
				cancel()
			} else {
				close(release)
			}
			var got outcome
			select {
			case got = <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("report did not finish")
			}
			select {
			case <-heartbeatDone:
			default:
				t.Fatal("report returned before heartbeat stopped")
			}
			if len(finished) != 2 {
				t.Fatal("report returned before both queries finished")
			}
			switch mode {
			case "success":
				if got.err != nil || len(got.rows) != 2 {
					t.Fatalf("unexpected report %+v", got)
				}
			case "cancel":
				if !errors.Is(got.err, context.Canceled) || got.rows != nil {
					t.Fatalf("unexpected result %+v", got)
				}
			case "repository_error":
				if !errors.Is(got.err, workerErr) || got.rows != nil {
					t.Fatalf("original error lost: %+v", got)
				}
			}
		})
	}
}

// TestFailedReportIsNotCached проверяет, что ошибка или отмена не оставляет частичный отчёт в кеше.
func TestFailedReportIsNotCached(t *testing.T) {
	for _, mode := range []string{"error", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cache := &cacheStub{}
			s := New(nil, nil, nil, reportRepo{[]string{"a"}, func(_ context.Context, _ string) (int, error) {
				if mode == "cancel" {
					cancel()
					return 100, nil
				}
				return 0, errors.New("calculation failed")
			}}, cache)
			if rows, err := s.GetReportSummary(ctx, fromDate, toDate); rows != nil || err == nil || cache.writes != 0 {
				t.Fatalf("partial report or cache write: rows=%v err=%v cache=%+v", rows, err, cache)
			}
		})
	}
}
