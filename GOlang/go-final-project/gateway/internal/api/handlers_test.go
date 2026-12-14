package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"gateway/internal/ledgerclient"
)

// failedReads подменяет операции чтения, чтобы проверить HTTP-ответ при сбое БД.
type failedReads struct {
	ledgerclient.Service
}

// ListTransactions имитирует сбой чтения расходов.
func (failedReads) ListTransactions(context.Context) ([]ledgerclient.Transaction, error) {
	return nil, errors.New("private database error")
}

// ListBudgets имитирует сбой чтения бюджетов.
func (failedReads) ListBudgets(context.Context) ([]ledgerclient.Budget, error) {
	return nil, errors.New("private database error")
}

// Передаём запрос реальному обработчику и записываем ответ в память. Сетевой порт не нужен.
func request(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w
}

// Для коротких ответов проверяем точное тело, например [] или JSON-строку "pong".
func checkResponse(t *testing.T, w *httptest.ResponseRecorder, status int, body string) {
	t.Helper()
	if w.Code != status || w.Body.String() != body {
		t.Fatalf("got %d %s, want %d %s", w.Code, w.Body, status, body)
	}
	if got := w.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("unexpected Content-Type: %q", got)
	}
}

// TestRoutesAndEmptyLists проверяет пустые списки, JSON-ответ ping и заголовок Allow.
func TestRoutesAndEmptyLists(t *testing.T) {
	h := newRoutes(reportStub{Service: newTestService()}, 2*time.Second)
	for _, tc := range []struct {
		method, path, body, allow string
		code                      int
	}{
		{"GET", "/api/transactions", "[]", "", 200},
		{"GET", "/api/budgets", "[]", "", 200},
		{"GET", "/ping", `"pong"`, "", 200},
		{"GET", "/missing", `{"error":"not found"}`, "", 404},
		{"GET", "/api/budgets/", `{"error":"not found"}`, "", 404},
		{"PUT", "/api/transactions", `{"error":"method not allowed"}`, "GET, POST", 405},
		{"DELETE", "/api/budgets", `{"error":"method not allowed"}`, "GET, POST", 405},
		{"POST", "/ping", `{"error":"method not allowed"}`, "GET", 405},
		{"POST", "/api/reports/summary", `{"error":"method not allowed"}`, "GET", 405},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			w := request(h, tc.method, tc.path, "")
			checkResponse(t, w, tc.code, tc.body)
			// Для 405 сверяем разрешённые методы. В остальных сценариях заголовка быть не должно.
			if got := w.Header().Get("Allow"); got != tc.allow {
				t.Fatalf("Allow = %q, want %q", got, tc.allow)
			}
		})
	}
}

// decodeResponse сначала проверяет статус и заголовок, затем разбирает JSON в тип T.
func decodeResponse[T any](t *testing.T, w *httptest.ResponseRecorder, status int) T {
	t.Helper()
	if w.Code != status || w.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatalf("got status %d, Content-Type %q, body %s; want status %d and JSON",
			w.Code, w.Header().Get("Content-Type"), w.Body, status)
	}
	// Тип выбирает вызывающий тест. Это может быть отдельная запись, список или объект ошибки.
	var result T
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatalf("response is not valid JSON: %v; body %s", err, w.Body)
	}
	return result
}

// Готовим бюджет через HTTP API и сразу проверяем, что POST вернул ожидаемые поля.
func setFoodBudget(t *testing.T, h http.Handler, limit int64) BudgetDTO {
	t.Helper()
	body, err := json.Marshal(BudgetDTO{Category: "еда", Limit: limit})
	if err != nil {
		t.Fatal(err)
	}
	got := decodeResponse[BudgetDTO](t, request(h, "POST", "/api/budgets", string(body)), 201)
	want := BudgetDTO{Category: "еда", Limit: limit}
	if got != want {
		t.Fatalf("POST budget: got %+v, want %+v", got, want)
	}
	return want
}

// TestBudgets проверяет создание, обновление и последующее чтение бюджета.
func TestBudgets(t *testing.T) {
	t.Run("create_and_update", func(t *testing.T) {
		h := newRoutes(reportStub{Service: newTestService()}, 2*time.Second)
		// Повторный POST с той же категорией обновляет лимит. GET должен вернуть один бюджет.
		for _, limit := range []int64{1000, 500} {
			want := setFoodBudget(t, h, limit)
			got := decodeResponse[[]BudgetDTO](t, request(h, "GET", "/api/budgets", ""), 200)
			if len(got) != 1 || got[0] != want {
				t.Fatalf("GET budgets: got %+v, want only %+v", got, want)
			}
		}
	})
}

// TestTransactions проверяет сохранение и чтение расходов, включая поведение после отказа.
func TestTransactions(t *testing.T) {
	const purchase = `{"amount":450,"category":"еда","description":"Обед","date":"2025-09-10"}`
	for _, scenario := range []string{"ok", "exceeded"} {
		t.Run(scenario, func(t *testing.T) {
			// В каждом подтесте отдельный роутер с пустым хранилищем, поэтому первый ID равен 1.
			h := newRoutes(reportStub{Service: newTestService()}, 2*time.Second)
			setFoodBudget(t, h, 500)
			saved := decodeResponse[TransactionResponse](t, request(h, "POST", "/api/transactions", purchase), 201)
			want := TransactionResponse{ID: 1, Amount: 450, Category: "еда", Description: "Обед", Date: "2025-09-10"}
			if saved != want {
				t.Fatalf("POST transaction: got %+v, want %+v", saved, want)
			}
			// Вместе с первой тратой вторая даёт 501 рубль при бюджете 500.
			if scenario == "exceeded" {
				const second = `{"amount":51,"category":"еда","date":"2025-09-10"}`
				got := decodeResponse[errorResponse](t, request(h, "POST", "/api/transactions", second), 409)
				if got.Error != "budget exceeded" {
					t.Fatalf("unexpected conflict: %+v", got)
				}
			}
			// Один GET проверяет, что ID и поля совпадают с POST и что лишней записи нет.
			got := decodeResponse[[]TransactionResponse](t, request(h, "GET", "/api/transactions", ""), 200)
			if len(got) != 1 || got[0] != saved {
				t.Fatalf("GET transactions: got %+v, want only %+v", got, saved)
			}
		})
	}
}

// TestBadRequests проверяет ошибки разбора и валидации, а также пустое хранилище после отказа.
func TestBadRequests(t *testing.T) {
	for _, tc := range []struct {
		name, path, body string
	}{
		{"transaction_empty_body", "/api/transactions", ""},
		{"transaction_bad_json", "/api/transactions", `{"amount":`},
		{"transaction_bad_type", "/api/transactions", `{"amount":"450","category":"food","date":"2025-09-10"}`},
		{"transaction_multiple_values", "/api/transactions", `{"amount":450,"category":"food","date":"2025-09-10"} {}`},
		{"transaction_zero_amount", "/api/transactions", `{"amount":0,"category":"food","date":"2025-09-10"}`},
		{"transaction_bad_date", "/api/transactions", `{"amount":1,"category":"food","date":"2025-02-29"}`},
		{"budget_bad_json", "/api/budgets", `{"category":`},
		{"budget_null_body", "/api/budgets", `null`},
		{"budget_null_limit", "/api/budgets", `{"category":"food","limit":null}`},
		{"budget_zero_limit", "/api/budgets", `{"category":"food","limit":0}`},
		{"budget_negative_limit", "/api/budgets", `{"category":"food","limit":-1}`},
		{"budget_blank_category", "/api/budgets", `{"category":" ","limit":500}`},
		{"body_too_large", "/api/budgets", strings.Repeat(" ", (1<<20)+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newRoutes(reportStub{Service: newTestService()}, 2*time.Second)
			// После каждого ответа 400 проверяем оба списка. Ошибочный запрос не должен ничего сохранить.
			got := decodeResponse[errorResponse](t, request(h, "POST", tc.path, tc.body), 400)
			if strings.TrimSpace(got.Error) == "" {
				t.Fatal("expected a non-empty error message")
			}
			checkResponse(t, request(h, "GET", "/api/transactions", ""), 200, "[]")
			checkResponse(t, request(h, "GET", "/api/budgets", ""), 200, "[]")
		})
	}
}

// TestParallelTransactionsRespectBudget сверяет итоги двух одновременных запросов к сервису в памяти.
func TestParallelTransactionsRespectBudget(t *testing.T) {
	h := newRoutes(reportStub{Service: newTestService()}, 2*time.Second)
	checkResponse(t, request(h, "POST", "/api/budgets", `{"category":"food","limit":500}`),
		201, `{"category":"food","limit":500}`)

	// Обе горутины ждут закрытия start, после которого запросы могут пойти одновременно.
	start := make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, 2)
	for i := 0; i < 2; i++ {
		go func() {
			<-start
			responses <- request(h, "POST", "/api/transactions",
				`{"amount":300,"category":"food","date":"2026-12-07"}`)
		}()
	}
	close(start)

	codes := make(map[int]int)
	for i := 0; i < 2; i++ {
		codes[(<-responses).Code]++
	}
	// Порядок завершения не важен. Ожидаем один успех и один отказ.
	if codes[201] != 1 || codes[409] != 1 {
		t.Fatalf("got statuses %v, want one 201 and one 409", codes)
	}
	checkResponse(t, request(h, "GET", "/api/transactions", ""), 200,
		`[{"id":1,"amount":300,"category":"food","description":"","date":"2026-12-07"}]`)
}

// TestStorageReadFailure проверяет нейтральный JSON-ответ 500 при сбое чтения.
func TestStorageReadFailure(t *testing.T) {
	h := newRoutes(reportStub{Service: failedReads{newTestService()}}, 2*time.Second)
	for _, path := range []string{"/api/budgets", "/api/transactions"} {
		t.Run(path, func(t *testing.T) {
			checkResponse(t, request(h, "GET", path, ""), 500, `{"error":"internal server error"}`)
		})
	}
}

// reportStub передаёт расчёт отчёта функции, которую задаёт текущий тест.
type reportStub struct {
	ledgerclient.Service
	// report определяет поведение отчёта в конкретном тесте.
	report func(context.Context, string, string) (map[string]int64, error)
}

// DetailedReport делегирует работу функции, заданной в тесте.
func (s reportStub) DetailedReport(ctx context.Context, from, to string) (ledgerclient.Report, error) {
	totals, err := s.report(ctx, from, to)
	return ledgerclient.Report{Totals: totals}, err
}

// reportPath задаёт фиксированный период для HTTP-тестов отчёта.
const reportPath = "/api/reports/summary?from=2025-09-10&to=2025-09-11"

// TestReportHTTP проверяет форму отчёта и преобразование ошибок в HTTP-ответы.
func TestReportHTTP(t *testing.T) {
	for _, tc := range []struct {
		name, path, body string
		result           map[string]int64
		err              error
		code             int
		wantCall         bool
	}{
		{"multiple", reportPath, `{"еда":450,"транспорт":200}`, map[string]int64{"еда": 450, "транспорт": 200}, nil, 200, true},
		{"empty", reportPath, "{}", map[string]int64{}, nil, 200, true},
		{"missing_date", "/api/reports/summary?from=2025-09-10", `{"error":"to is required and must be a date in YYYY-MM-DD format"}`, nil, nil, 400, false},
		{"invalid_date", "/api/reports/summary?from=2025-02-29&to=2025-09-11", `{"error":"from is required and must be a date in YYYY-MM-DD format"}`, nil, nil, 400, false},
		{"reversed", "/api/reports/summary?from=2025-09-12&to=2025-09-11", `{"error":"from must be on or before to"}`, nil, nil, 400, false},
		{"repository_error", reportPath, `{"error":"internal server error"}`, nil, errors.New("private report error"), 500, true},
		{"wrapped_deadline", reportPath, `{"error":"request timeout"}`, nil, fmt.Errorf("wrapped: %w", context.DeadlineExceeded), 504, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			h := newRoutes(reportStub{report: func(_ context.Context, from, to string) (map[string]int64, error) {
				called = true
				if from != "2025-09-10" || to != "2025-09-11" {
					t.Fatalf("unexpected range %s..%s", from, to)
				}
				return tc.result, tc.err
			}}, 2*time.Second)
			checkResponse(t, request(h, "GET", tc.path, ""), tc.code, tc.body)
			if called != tc.wantCall {
				t.Fatalf("report called = %v", called)
			}
		})
	}
}

// TestReportDeadline проверяет 504 по дедлайну даже при позднем результате или ошибке драйвера.
func TestReportDeadline(t *testing.T) {
	for _, err := range []error{errors.New("driver-specific cancellation"), nil} {
		t.Run(fmt.Sprint(err), func(t *testing.T) {
			h := newRoutes(reportStub{report: func(ctx context.Context, _, _ string) (map[string]int64, error) {
				<-ctx.Done()
				return map[string]int64{"еда": 450}, err
			}}, 5*time.Millisecond)
			checkResponse(t, request(h, "GET", reportPath, ""), 504, `{"error":"request timeout"}`)
		})
	}
}

// TestClientCancellation проверяет, что обработчик не пишет тело после отмены клиентом.
func TestClientCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := newRoutes(reportStub{report: func(ctx context.Context, _, _ string) (map[string]int64, error) {
		cancel()
		<-ctx.Done()
		return nil, ctx.Err()
	}}, 2*time.Second)
	r := httptest.NewRequest("GET", reportPath, nil).WithContext(ctx)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Body.Len() != 0 || w.Header().Get("Content-Type") != "" {
		t.Fatalf("response after client cancellation: %v %s", w.Header(), w.Body)
	}
}

// TestBulkImportHTTP проверяет смешанный пакет, пустой массив и ошибки ввода до записи.
func TestBulkImportHTTP(t *testing.T) {
	const path = "/api/transactions/bulk"
	const valid = `{"amount":450,"category":"еда","date":"2025-09-10"}`
	const over = `{"amount":51,"category":"еда","date":"2025-09-10"}`
	const zero = `{"amount":0,"category":"еда","date":"2025-09-10"}`
	t.Run("mixed", func(t *testing.T) {
		h := newRoutes(reportStub{Service: newTestService()}, 2*time.Second)
		setFoodBudget(t, h, 500)
		checkResponse(t, request(h, "POST", path+"?workers=1", "["+valid+","+over+","+zero+"]"), 200,
			`{"accepted":1,"rejected":2,"errors":[{"index":1,"error":"budget exceeded"},{"index":2,"error":"сумма транзакции должна быть больше нуля"}]}`)
		got := decodeResponse[[]TransactionResponse](t, request(h, "GET", "/api/transactions", ""), 200)
		if len(got) != 1 || got[0].Amount != 450 || got[0].Category != "еда" {
			t.Fatalf("stored: %+v", got)
		}
	})
	t.Run("empty", func(t *testing.T) {
		h := newRoutes(reportStub{Service: newTestService()}, time.Second)
		checkResponse(t, request(h, "POST", path, "[]"), 200, `{"accepted":0,"rejected":0,"errors":[]}`)
	})
	for _, tc := range []struct{ query, body string }{
		{"?workers=0", "[]"}, {"?workers=11", "[]"}, {"?workers=bad", "[]"}, {"?workers=", "[]"},
		{"?workers=2&workers=3", "[]"}, {"", ""}, {"", "null"}, {"", "{}"}, {"", "[null]"},
		{"", "[" + valid + ",]"}, {"", "[" + valid + ",{\"amount\":\"1\"}]"}, {"", "[" + valid + ",{\"date\":null}]"}, {"", "[] []"},
	} {
		t.Run(tc.query+tc.body, func(t *testing.T) {
			// Встроенный сервис равен nil: неожиданный вызов импорта приведёт к падению теста.
			h := newRoutes(reportStub{}, time.Second)
			got := decodeResponse[errorResponse](t, request(h, "POST", path+tc.query, tc.body), 400)
			if got.Error == "" {
				t.Fatal("missing error message")
			}
		})
	}
}

// bulkStub позволяет тесту управлять завершением импорта и содержимым сводки.
type bulkStub struct {
	reportStub
	// call определяет поведение импорта в конкретном тесте.
	call func(context.Context, []ledgerclient.Transaction, int) (*ledgerclient.BulkImportSummary, error)
}

// ImportTransactions делегирует импорт функции, заданной в тесте.
func (s bulkStub) ImportTransactions(ctx context.Context, txs []ledgerclient.Transaction, workers int) (*ledgerclient.BulkImportSummary, error) {
	return s.call(ctx, txs, workers)
}

// TestBulkDeadline проверяет 504 с подтверждёнными результатами из заглушки импорта.
func TestBulkDeadline(t *testing.T) {
	started := make(chan struct{})
	h := newRoutes(bulkStub{call: func(ctx context.Context, txs []ledgerclient.Transaction, workers int) (*ledgerclient.BulkImportSummary, error) {
		if workers != 4 || len(txs) != 3 {
			t.Errorf("workers=%d, txs=%v", workers, txs)
		}
		close(started)
		<-ctx.Done()
		return &ledgerclient.BulkImportSummary{Accepted: 1, Rejected: 1, Errors: []ledgerclient.BulkImportError{
			{Index: 1, Message: "budget exceeded"},
		}}, ctx.Err()
	}}, 200*time.Millisecond)
	got := request(h, "POST", "/api/transactions/bulk", `[{},{},{}]`)
	select {
	case <-started:
	default:
		t.Fatal("import did not start")
	}
	checkResponse(t, got, 504, `{"error":"request timeout","accepted":1,"rejected":1,"errors":[{"index":1,"error":"budget exceeded"}]}`)
}

// testService позволяет проверять HTTP-контракты без зависимости от модуля Ledger.
type testService struct {
	ledgerclient.Service
	mu      sync.Mutex
	budgets map[string]ledgerclient.Budget
	rows    []ledgerclient.Transaction
}

func newTestService() *testService {
	return &testService{budgets: make(map[string]ledgerclient.Budget)}
}

func (s *testService) SetBudget(_ context.Context, b ledgerclient.Budget) error {
	if b.Limit <= 0 || strings.TrimSpace(b.Category) == "" {
		return status.Error(codes.InvalidArgument, "invalid budget")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.budgets[b.Category] = b
	return nil
}

func (s *testService) ListBudgets(context.Context) ([]ledgerclient.Budget, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows := make([]ledgerclient.Budget, 0, len(s.budgets))
	for _, b := range s.budgets {
		rows = append(rows, b)
	}
	return rows, nil
}

func (s *testService) ListTransactions(context.Context) ([]ledgerclient.Transaction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]ledgerclient.Transaction(nil), s.rows...), nil
}

func (s *testService) CreateTransaction(_ context.Context, tx ledgerclient.Transaction) (ledgerclient.Transaction, error) {
	if tx.Amount <= 0 {
		return ledgerclient.Transaction{}, status.Error(codes.InvalidArgument, "сумма транзакции должна быть больше нуля")
	}
	if _, err := time.Parse(time.DateOnly, tx.Date); err != nil {
		return ledgerclient.Transaction{}, status.Error(codes.InvalidArgument, "invalid date")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if b, ok := s.budgets[tx.Category]; ok {
		total := tx.Amount
		for _, old := range s.rows {
			if old.Category == tx.Category {
				total += old.Amount
			}
		}
		if total > b.Limit {
			return ledgerclient.Transaction{}, status.Error(codes.FailedPrecondition, "budget exceeded")
		}
	}
	tx.ID = int64(len(s.rows) + 1)
	s.rows = append(s.rows, tx)
	return tx, nil
}

func (s *testService) ImportTransactions(ctx context.Context, txs []ledgerclient.Transaction, _ int) (*ledgerclient.BulkImportSummary, error) {
	out := &ledgerclient.BulkImportSummary{}
	for i, tx := range txs {
		if _, err := s.CreateTransaction(ctx, tx); err != nil {
			out.Rejected++
			out.Errors = append(out.Errors, ledgerclient.BulkImportError{Index: int64(i), Message: status.Convert(err).Message()})
		} else {
			out.Accepted++
		}
	}
	return out, nil
}
