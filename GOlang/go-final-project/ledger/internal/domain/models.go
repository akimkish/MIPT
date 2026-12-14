// Package domain задаёт модели, валидацию и контракты хранения Ledger.
package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// maxWholeRubles задаёт верхнюю границу для целых рублей в колонке NUMERIC(14,2).
const maxWholeRubles = 999_999_999_999

// Budget задаёт лимит расходов категории в целых рублях.
type Budget struct {
	// Category содержит название категории.
	Category string `json:"category"`
	Limit    int    `json:"limit"` // В целых рублях.
}

// Validate проверяет, что категория непустая, а лимит положителен и помещается в денежную колонку БД.
func (b Budget) Validate() error {
	if b.Limit <= 0 {
		return errors.New("лимит бюджета должен быть больше нуля")
	}
	if int64(b.Limit) > maxWholeRubles {
		return fmt.Errorf("значение превышает максимум %d руб.", int64(maxWholeRubles))
	}
	if strings.TrimSpace(b.Category) == "" {
		return errors.New("категория бюджета не должна быть пустой")
	}
	return nil
}

// Transaction описывает расход в целых рублях. Дата задаётся строкой YYYY-MM-DD.
type Transaction struct {
	// ID содержит идентификатор сохранённой записи.
	ID     int
	Amount int // В целых рублях.
	// Category содержит название категории.
	Category string
	// Description содержит необязательное описание расхода.
	Description string
	// Date хранит календарную дату в формате YYYY-MM-DD.
	Date string
}

// Validate проверяет сумму, категорию и календарную дату расхода.
func (tx Transaction) Validate() error {
	if tx.Amount <= 0 {
		return errors.New("сумма транзакции должна быть больше нуля")
	}
	if int64(tx.Amount) > maxWholeRubles {
		return fmt.Errorf("значение превышает максимум %d руб.", int64(maxWholeRubles))
	}
	if strings.TrimSpace(tx.Category) == "" {
		return errors.New("категория транзакции не должна быть пустой")
	}
	if _, err := time.Parse(time.DateOnly, tx.Date); err != nil {
		return fmt.Errorf("дата транзакции %q должна быть календарной датой в формате YYYY-MM-DD: %w", tx.Date, err)
	}
	return nil
}

// ErrBudgetExceeded обозначает отказ из-за превышения лимита категории.
var ErrBudgetExceeded = errors.New("budget exceeded")

// CategoryTotal содержит сумму расходов категории в целых рублях.
type CategoryTotal struct {
	// Category содержит название категории.
	Category string `json:"category"`
	// Amount хранит сумму в целых рублях.
	Amount int `json:"amount"`
}

// ValidationError обозначает невалидные поля до обращения к хранилищу.
type ValidationError struct{ Cause error }

func (e ValidationError) Error() string { return e.Cause.Error() }
func (e ValidationError) Unwrap() error { return e.Cause }

// Report содержит суммы за период и доли текущих лимитов.
type Report struct {
	Totals      map[string]int64
	Total       int64
	Percentages map[string]float64
}
