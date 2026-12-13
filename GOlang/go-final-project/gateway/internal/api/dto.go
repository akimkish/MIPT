// Package api связывает HTTP-запросы Gateway с операциями Ledger.
package api

import "gateway/internal/ledgerclient"

// CreateTransactionRequest описывает JSON для создания расхода в целых рублях.
type CreateTransactionRequest struct {
	// Amount хранит сумму в целых рублях.
	Amount int64 `json:"amount"`
	// Category содержит название категории.
	Category string `json:"category"`
	// Description содержит необязательное описание расхода.
	Description string `json:"description"`
	// Date хранит календарную дату в формате YYYY-MM-DD.
	Date string `json:"date"`
}

// TransactionResponse описывает JSON сохранённого расхода с назначенным ID.
type TransactionResponse struct {
	// ID содержит идентификатор сохранённой записи.
	ID int64 `json:"id"`
	// Amount хранит сумму в целых рублях.
	Amount int64 `json:"amount"`
	// Category содержит название категории.
	Category string `json:"category"`
	// Description содержит необязательное описание расхода.
	Description string `json:"description"`
	// Date хранит календарную дату в формате YYYY-MM-DD.
	Date string `json:"date"`
}

// CreateBudgetRequest описывает JSON для записи лимита категории в целых рублях.
type CreateBudgetRequest struct {
	// Category содержит название категории.
	Category string `json:"category"`
	// Limit измеряется в целых рублях и задаёт предел расходов категории.
	Limit int64 `json:"limit"`
}

// BudgetResponse описывает JSON сохранённого бюджета.
type BudgetResponse struct {
	// Category содержит название категории.
	Category string `json:"category"`
	// Limit измеряется в целых рублях и задаёт предел расходов категории.
	Limit int64 `json:"limit"`
}

// toTransaction переносит поля запроса в модель Ledger без присвоения ID.
func (req CreateTransactionRequest) toTransaction() ledgerclient.Transaction {
	return ledgerclient.Transaction{
		Amount: req.Amount, Category: req.Category,
		Description: req.Description, Date: req.Date,
	}
}

// transactionResponse переносит поля сохранённой записи, включая её ID, в DTO ответа.
func transactionResponse(tx ledgerclient.Transaction) TransactionResponse {
	return TransactionResponse{
		ID: tx.ID, Amount: tx.Amount, Category: tx.Category,
		Description: tx.Description, Date: tx.Date,
	}
}

// toBudget переносит категорию и лимит в доменную модель.
func (req CreateBudgetRequest) toBudget() ledgerclient.Budget {
	return ledgerclient.Budget{Category: req.Category, Limit: req.Limit}
}

// budgetResponse преобразует сохранённый бюджет в DTO ответа.
func budgetResponse(b ledgerclient.Budget) BudgetResponse {
	return BudgetResponse{Category: b.Category, Limit: b.Limit}
}

// bulkImportErrorResponse показывает причину отказа и позицию элемента в исходном массиве.
type bulkImportErrorResponse struct {
	// Index указывает позицию элемента в исходном массиве, начиная с нуля.
	Index int64 `json:"index"`
	// Error содержит сообщение об ошибке для клиента.
	Error string `json:"error"`
}

// bulkImportResponse описывает сводку пакета. При 504 она также содержит ошибку запроса.
type bulkImportResponse struct {
	// Error содержит общую ошибку запроса при таймауте и опускается при обычной сводке.
	Error string `json:"error,omitempty"`
	// Accepted считает подтверждённые записи.
	Accepted int64 `json:"accepted"`
	// Rejected считает подтверждённые отказы.
	Rejected int64 `json:"rejected"`
	// Errors содержит подтверждённые отказы с исходными индексами.
	Errors []bulkImportErrorResponse `json:"errors"`
}

// importResponse преобразует сводку Ledger и сохраняет пустой массив ошибок вместо null.
func importResponse(summary ledgerclient.BulkImportSummary) bulkImportResponse {
	errors := make([]bulkImportErrorResponse, len(summary.Errors))
	for i, entry := range summary.Errors {
		errors[i] = bulkImportErrorResponse{Index: entry.Index, Error: entry.Message}
	}
	return bulkImportResponse{Accepted: summary.Accepted, Rejected: summary.Rejected, Errors: errors}
}
