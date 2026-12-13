package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"gateway/internal/ledgerclient"
)

// bulkTransactionsPath обозначает путь импорта и используется при обработке раннего таймаута.
const bulkTransactionsPath = "/api/transactions/bulk"

// importTransactions разбирает весь пакет до записи и возвращает итоговую или частичную сводку.
func (h *handler) importTransactions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if bulkStopped(w, ctx, nil, &ledgerclient.BulkImportSummary{}) {
		return
	}
	workers, err := importWorkers(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// Проверяем форму всех элементов до первого вызова Ledger.
	txs, err := readBulkTransactions(w, r)
	if bulkStopped(w, ctx, nil, &ledgerclient.BulkImportSummary{}) {
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// Таймаут охватывает весь пакет, а сервис получает контекст текущего запроса.
	summary, err := h.store.ImportTransactions(ctx, txs, workers)
	if bulkStopped(w, ctx, err, summary) {
		return
	}
	if err != nil {
		writeLedgerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, importResponse(*summary))
}

// importWorkers читает один параметр workers, проверяет диапазон и подставляет значение по умолчанию.
func importWorkers(rawQuery string) (int, error) {
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return 0, errors.New("invalid query parameters")
	}
	values, specified := query["workers"]
	if !specified {
		return ledgerclient.DefaultImportWorkers, nil
	}
	if len(values) != 1 {
		return 0, ledgerclient.ErrInvalidImportWorkers
	}
	workers, err := strconv.Atoi(values[0])
	if err != nil || workers < 1 || workers > ledgerclient.MaxImportWorkers {
		return 0, ledgerclient.ErrInvalidImportWorkers
	}
	return workers, nil
}

// readBulkTransactions декодирует массив поэлементно, сохраняя исходные позиции для сообщений об ошибках.
func readBulkTransactions(w http.ResponseWriter, r *http.Request) ([]ledgerclient.Transaction, error) {
	body, err := readJSONBody(w, r)
	if err != nil {
		return nil, err
	}
	var items []json.RawMessage
	if err := json.Unmarshal(body, &items); err != nil || items == nil {
		return nil, errors.New("expected one JSON array of transactions")
	}
	txs := make([]ledgerclient.Transaction, len(items))
	for index, item := range items {
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		var req CreateTransactionRequest
		if err := decodeJSONObject(item, &req); err != nil {
			return nil, fmt.Errorf("transaction at index %d: %w", index, err)
		}
		txs[index] = req.toTransaction()
	}
	return txs, nil
}

// bulkStopped возвращает 504 с известными исходами при дедлайне и прекращает ответ при отмене клиентом.
func bulkStopped(w http.ResponseWriter, ctx context.Context, err error, summary *ledgerclient.BulkImportSummary) bool {
	cause := ctx.Err()
	switch {
	case errors.Is(cause, context.Canceled):
		return true
	case errors.Is(cause, context.DeadlineExceeded), deadlineExceeded(err):
		if summary == nil {
			writeError(w, http.StatusGatewayTimeout, "request timeout")
			return true
		}
		response := importResponse(*summary)
		response.Error = "request timeout"
		writeJSON(w, http.StatusGatewayTimeout, response)
		return true
	default:
		return requestCanceled(err)
	}
}
