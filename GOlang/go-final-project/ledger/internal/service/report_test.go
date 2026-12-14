package service

import (
	"context"
	"errors"
	"math"
	"reflect"
	"testing"
	"time"

	"ledger/internal/domain"
	"ledger/internal/repository/memory"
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

// cacheStub хранит отчёт, бюджеты по ключам и параметры записей.
type cacheStub struct {
	// rows хранит массив последней сохранённой сводки.
	rows []domain.CategoryTotal
	// key помогает тесту проверить ключ записи.
	key string
	// ttl помогает тесту проверить срок хранения.
	ttl time.Duration
	// writes считает записи для различения промаха и попадания.
	writes       int
	budgets      map[string][]domain.Budget
	budgetTTL    time.Duration
	budgetWrites int
	budgetGetErr error
	budgetSetErr error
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

func (c *cacheStub) GetBudgets(_ context.Context, key string) ([]domain.Budget, bool, error) {
	rows, hit := c.budgets[key]
	return rows, hit, c.budgetGetErr
}

func (c *cacheStub) SetBudgets(_ context.Context, key string, rows []domain.Budget, ttl time.Duration) error {
	c.budgetWrites++
	if c.budgetSetErr != nil {
		return c.budgetSetErr
	}
	if c.budgets == nil {
		c.budgets = make(map[string][]domain.Budget)
	}
	c.budgets[key], c.budgetTTL = rows, ttl
	return nil
}

// TestReportTotalsAndCache проверяет независимое обновление сумм и лимитов.
func TestReportTotalsAndCache(t *testing.T) {
	for _, categories := range [][]string{{"еда", "транспорт"}, {}} {
		cache := &cacheStub{}
		want := make(map[string]int64)
		for i, category := range categories {
			want[category] = int64(150 + i)
		}
		s := New(memory.New(), reportRepo{categories, func(_ context.Context, category string) (int, error) {
			return int(want[category]), nil
		}}, cache)
		ctx := domain.WithOwner(context.Background(), "owner")
		for _, step := range []struct {
			write, visible int
			expired        bool
		}{{200, 200, false}, {300, 200, false}, {300, 300, true}} {
			if err := s.SetBudget(ctx, domain.Budget{Category: "еда", Limit: step.write}); err != nil {
				t.Fatal(err)
			}
			if step.expired {
				delete(cache.budgets, "budgets:all:v1:owner") // Имитируем естественное истечение.
			}
			got, err := s.DetailedReport(ctx, fromDate, toDate)
			if err != nil || !reflect.DeepEqual(got.Totals, want) {
				t.Fatalf("report = %v, %v; want %v", got, err, want)
			}
			if len(categories) == 0 {
				if got.Total != 0 || len(got.Percentages) != 0 {
					t.Fatalf("empty report: %+v", got)
				}
			} else if got.Total != 301 || len(got.Percentages) != 1 || got.Percentages["еда"] != 15000/float64(step.visible) {
				t.Fatalf("report at expected limit %d: %+v", step.visible, got)
			}
			s.reports = nil // Успешный второй вызов возможен только из кеша.
		}
		if cache.writes != 1 || cache.ttl != 30*time.Second || cache.key != "report:summary:v2:owner:"+fromDate+":"+toDate {
			t.Fatalf("cache = %+v", cache)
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
			s := New(nil, repo, nil)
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
			s := New(nil, reportRepo{[]string{"a"}, func(_ context.Context, _ string) (int, error) {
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

func TestMetrics(t *testing.T) {
	total, p, err := reportMetrics(map[string]int64{"food": 150, "travel": 20}, []domain.Budget{{Category: "food", Limit: 200}})
	if err != nil || total != 170 || len(p) != 1 || p["food"] != 75 {
		t.Fatal(total, p, err)
	}
	_, p, err = reportMetrics(map[string]int64{"x": 1}, []domain.Budget{{Category: "x", Limit: 32}})
	if err != nil || p["x"] != 3.13 {
		t.Fatal(p, err)
	}
	total, p, err = reportMetrics(nil, nil)
	if err != nil || total != 0 || len(p) != 0 {
		t.Fatal(total, p, err)
	}
}

// Неудачное чтение лимитов не превращает полный отчёт в успешный ответ.
// Кеш сумм остаётся пригодным для следующего запроса.
type failingBudgetReads struct {
	domain.Repository
}

func (failingBudgetReads) ListBudgets(context.Context) ([]domain.Budget, error) {
	return nil, errors.New("budgets unavailable")
}
func TestDetailedReportBudgetReadFailure(t *testing.T) {
	cache := &cacheStub{}
	s := New(failingBudgetReads{}, reportRepo{[]string{"food"}, func(context.Context, string) (int, error) { return 150, nil }}, cache)
	if _, err := s.DetailedReport(context.Background(), fromDate, toDate); err == nil {
		t.Fatal("budget read error hidden")
	}
	if cache.writes != 1 {
		t.Fatalf("sum cache writes=%d", cache.writes)
	}
	repo := memory.New()
	s.repo = repo
	s.reports = nil
	if err := s.SetBudget(context.Background(), domain.Budget{Category: "food", Limit: 200}); err != nil {
		t.Fatal(err)
	}
	got, err := s.DetailedReport(context.Background(), fromDate, toDate)
	if err != nil || got.Total != 150 || got.Percentages["food"] != 75 || cache.writes != 1 {
		t.Fatalf("report=%+v err=%v", got, err)
	}
}

func TestMetricsOverflow(t *testing.T) {
	if _, _, err := reportMetrics(map[string]int64{"a": math.MaxInt64, "b": 1}, nil); err == nil {
		t.Fatal("overflow accepted")
	}
}
