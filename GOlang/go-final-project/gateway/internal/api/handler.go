package api

import (
	"log"
	"net/http"
	"strings"
	"time"

	"gateway/internal/ledgerclient"
)

// handler хранит сервис, общий для всех HTTP-запросов этого маршрутизатора.
type handler struct {
	// store получает команды и запросы от обработчиков через интерфейс.
	store ledgerclient.Service
}

// NewHandler возвращает маршрутизатор Gateway с журналированием запросов.
// Переданное хранилище обслуживает операции с бюджетами и расходами.
func NewHandler(store ledgerclient.Service, timeout time.Duration) http.Handler {
	h := &handler{store: store}
	route := http.HandlerFunc(h.route)
	timed := withRequestTimeout(timeout)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Для bulk даже ранний 504 включает пустую сводку.
		if (r.URL.Path == bulkTransactionsPath && r.Method == http.MethodPost) ||
			!requestStopped(w, r.Context(), nil) {
			route.ServeHTTP(w, r)
		}
	}))
	return logRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
			timed.ServeHTTP(w, r)
			return
		}
		route.ServeHTTP(w, r)
	}))
}

// logRequests записывает метод, путь и длительность запроса после работы обработчика.
func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		defer func() {
			log.Printf("%s %q %s", r.Method, r.URL.Path, time.Since(start))
		}()
		next.ServeHTTP(w, r)
	})
}

// route сначала выбирает путь, затем проверяет, разрешён ли HTTP-метод.
func (h *handler) route(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/ping":
		if r.Method == http.MethodGet {
			writeJSON(w, http.StatusOK, "pong")
			return
		}
		methodNotAllowed(w, "GET")
	case "/api/reports/summary":
		if r.Method == http.MethodGet {
			h.reportSummary(w, r)
			return
		}
		methodNotAllowed(w, "GET")
	case bulkTransactionsPath:
		if r.Method == http.MethodPost {
			h.importTransactions(w, r)
			return
		}
		methodNotAllowed(w, "POST")
	case "/api/transactions":
		switch r.Method {
		case http.MethodGet:
			h.listTransactions(w, r)
		case http.MethodPost:
			h.createTransaction(w, r)
		default:
			methodNotAllowed(w, "GET, POST")
		}
	case "/api/budgets":
		switch r.Method {
		case http.MethodGet:
			h.listBudgets(w, r)
		case http.MethodPost:
			h.createBudget(w, r)
		default:
			methodNotAllowed(w, "GET, POST")
		}
	default:
		writeError(w, http.StatusNotFound, "not found")
	}
}

// methodNotAllowed возвращает 405 и перечисляет доступные методы в заголовке Allow.
func methodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	writeError(w, http.StatusMethodNotAllowed, "method not allowed")
}

// createTransaction проверяет запрос и отдаёт сохранённую транзакцию с назначенным ID.
func (h *handler) createTransaction(w http.ResponseWriter, r *http.Request) {
	var req CreateTransactionRequest
	if err := readJSON(w, r, &req); err != nil {
		if !requestStopped(w, r.Context(), err) {
			writeError(w, http.StatusBadRequest, err.Error())
		}
		return
	}

	tx := req.toTransaction()

	saved, err := h.store.CreateTransaction(r.Context(), tx)
	if requestStopped(w, r.Context(), err) {
		return
	}
	if err != nil {
		writeLedgerError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, transactionResponse(saved))
}

// listTransactions преобразует снимок расходов Ledger в HTTP-ответ.
func (h *handler) listTransactions(w http.ResponseWriter, r *http.Request) {
	snapshot, err := h.store.ListTransactions(r.Context())
	if requestStopped(w, r.Context(), err) {
		return
	}
	if err != nil {
		writeLedgerError(w, err)
		return
	}
	response := make([]TransactionResponse, len(snapshot))
	for i, tx := range snapshot {
		response[i] = transactionResponse(tx)
	}
	if !requestStopped(w, r.Context(), nil) {
		writeJSON(w, http.StatusOK, response)
	}
}

// createBudget проверяет новый лимит и передаёт его в Ledger для записи по категории.
func (h *handler) createBudget(w http.ResponseWriter, r *http.Request) {
	var req CreateBudgetRequest
	if err := readJSON(w, r, &req); err != nil {
		if !requestStopped(w, r.Context(), err) {
			writeError(w, http.StatusBadRequest, err.Error())
		}
		return
	}

	budget := req.toBudget()
	err := h.store.SetBudget(r.Context(), budget)
	if requestStopped(w, r.Context(), err) {
		return
	}
	if err != nil {
		writeLedgerError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, budgetResponse(budget))
}

// listBudgets преобразует сохранённые бюджеты в HTTP-ответ.
func (h *handler) listBudgets(w http.ResponseWriter, r *http.Request) {
	snapshot, err := h.store.ListBudgets(r.Context())
	if requestStopped(w, r.Context(), err) {
		return
	}
	if err != nil {
		writeLedgerError(w, err)
		return
	}
	response := make([]BudgetResponse, len(snapshot))
	for i, budget := range snapshot {
		response[i] = budgetResponse(budget)
	}
	if !requestStopped(w, r.Context(), nil) {
		writeJSON(w, http.StatusOK, response)
	}
}
