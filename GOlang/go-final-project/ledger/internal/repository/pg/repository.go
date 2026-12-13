// Package pg реализует контракты хранения Ledger поверх PostgreSQL.
package pg

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	"ledger/internal/domain"
)

// sqlTimeout ограничивает ожидание PostgreSQL, сохраняя более ранний дедлайн вызывающего кода.
const sqlTimeout = 5 * time.Second

// executor объединяет SQL-операции, доступные через пул и через отдельную транзакцию.
type executor interface {
	// ExecContext выполняет SQL-команду с учётом отмены контекста.
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	// QueryRowContext запрашивает одну строку с учётом отмены контекста.
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// queries привязывает запросы к переданному SQL-исполнителю.
type queries struct{ db executor }

// Repository работает с PostgreSQL через пул, предоставленный фабрикой Ledger.
type Repository struct {
	queries
	// db открывает транзакции и выполняет запросы списка через общий пул.
	db *sql.DB
}

// New создаёт репозиторий поверх готового пула. Владельцем пула остаётся вызывающий код.
func New(db *sql.DB) *Repository {
	return &Repository{queries: queries{db: db}, db: db}
}

// Проверяем при компиляции, что репозиторий реализует контракты домена.
var (
	_ domain.BudgetRepository     = (*Repository)(nil)
	_ domain.ExpenseRepository    = (*Repository)(nil)
	_ domain.CategoryTransactions = (*Repository)(nil)
	_ domain.CategoryTx           = (*queries)(nil)
)

// WithinCategory выполняет операции под блокировкой категории в одной SQL-транзакции.
func (s *Repository) WithinCategory(ctx context.Context, category string, fn func(context.Context, domain.CategoryTx) error) error {
	return s.withinCategory(ctx, category, func(ctx context.Context, q *queries) error {
		return fn(ctx, q)
	})
}

// withinCategory начинает транзакцию, берёт блокировку и фиксирует результат обратного вызова.
func (s *Repository) withinCategory(ctx context.Context, category string, fn func(context.Context, *queries) error) error {
	ctx, cancel := context.WithTimeout(ctx, sqlTimeout)
	defer cancel()

	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return fmt.Errorf("начать транзакцию категории: %w", err)
	}
	defer tx.Rollback()

	// Блокировка отдельным запросом: при READ COMMITTED последующие SELECT
	// увидят изменения запроса, который удерживал эту категорию перед нами.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1::text, 0))`, category); err != nil {
		return fmt.Errorf("заблокировать категорию: %w", err)
	}
	if err := fn(ctx, &queries{db: tx}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		// Потеря подтверждения COMMIT не доказывает, что запись откатилась.
		return fmt.Errorf("%w: подтвердить транзакцию категории: %w", domain.ErrCommitUnconfirmed, err)
	}
	return nil
}

// FindBudget различает найденный бюджет, отсутствие строки и ошибку запроса.
func (q queries) FindBudget(ctx context.Context, category string) (domain.Budget, bool, error) {
	var raw string
	err := q.db.QueryRowContext(ctx, `SELECT limit_amount::text FROM budgets WHERE category = $1`, category).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Budget{}, false, nil
	}
	if err != nil {
		return domain.Budget{}, false, fmt.Errorf("запросить бюджет категории: %w", err)
	}
	limit, err := wholeRubles(raw)
	if err != nil {
		return domain.Budget{}, false, fmt.Errorf("прочитать лимит: %w", err)
	}
	return domain.Budget{Category: category, Limit: limit}, true, nil
}

// SumByCategory суммирует расходы точно, даже когда результат не помещается в int.
func (q queries) SumByCategory(ctx context.Context, category string) (*big.Int, error) {
	var raw string
	err := q.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount), 0)::text FROM expenses WHERE category = $1`, category).Scan(&raw)
	if err != nil {
		return nil, fmt.Errorf("запросить сумму расходов: %w", err)
	}
	integer, err := wholePart(raw)
	if err != nil {
		return nil, err
	}
	total, ok := new(big.Int).SetString(integer, 10)
	if !ok {
		return nil, fmt.Errorf("некорректная сумма расходов %q", raw)
	}
	return total, nil
}

// InsertExpense вставляет расход и заполняет ID, полученный через RETURNING.
func (q queries) InsertExpense(ctx context.Context, expense domain.Transaction) (domain.Transaction, error) {
	err := q.db.QueryRowContext(ctx, `
  INSERT INTO expenses (amount, category, description, date)
  VALUES ($1::text::numeric, $2, NULLIF($3, ''), $4::text::date)
  RETURNING id`, strconv.Itoa(expense.Amount), expense.Category, expense.Description, expense.Date).Scan(&expense.ID)
	if err != nil {
		return domain.Transaction{}, fmt.Errorf("записать расход: %w", err)
	}
	return expense, nil
}

// wholePart извлекает целую часть точного NUMERIC и отклоняет ненулевые копейки.
func wholePart(value string) (string, error) {
	integer, fraction, _ := strings.Cut(value, ".")
	if strings.Trim(fraction, "0") != "" {
		return "", fmt.Errorf("значение %q содержит дробные рубли", value)
	}
	return integer, nil
}

// UpsertBudget сохраняет лимит под той же блокировкой категории, что и запись расходов.
func (s *Repository) UpsertBudget(ctx context.Context, b domain.Budget) error {
	return s.withinCategory(ctx, b.Category, func(ctx context.Context, tx *queries) error {
		_, err := tx.db.ExecContext(ctx, `
		INSERT INTO budgets (category, limit_amount) VALUES ($1, $2::text::numeric)
		ON CONFLICT (category) DO UPDATE SET limit_amount = EXCLUDED.limit_amount`,
			b.Category, strconv.Itoa(b.Limit))
		if err != nil {
			return fmt.Errorf("записать бюджет: %w", err)
		}
		return nil
	})
}

// ListBudgets читает бюджеты, отсортированные по категории.
func (s *Repository) ListBudgets(ctx context.Context) ([]domain.Budget, error) {
	ctx, cancel := context.WithTimeout(ctx, sqlTimeout)
	defer cancel()
	rows, err := s.db.QueryContext(ctx, `SELECT category, limit_amount::text FROM budgets ORDER BY category`)
	if err != nil {
		return nil, fmt.Errorf("запросить бюджеты: %w", err)
	}
	defer rows.Close()

	result := make([]domain.Budget, 0)
	for rows.Next() {
		var b domain.Budget
		var amount string
		if err := rows.Scan(&b.Category, &amount); err != nil {
			return nil, fmt.Errorf("прочитать бюджет: %w", err)
		}
		b.Limit, err = wholeRubles(amount)
		if err != nil {
			return nil, fmt.Errorf("прочитать лимит: %w", err)
		}
		result = append(result, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("перебрать бюджеты: %w", err)
	}
	return result, nil
}

// ListTransactions читает расходы по убыванию даты и ID, преобразуя NULL в пустое описание.
func (s *Repository) ListTransactions(ctx context.Context) ([]domain.Transaction, error) {
	ctx, cancel := context.WithTimeout(ctx, sqlTimeout)
	defer cancel()
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, amount::text, category, description, to_char(date, 'YYYY-MM-DD')
		FROM expenses ORDER BY date DESC, id DESC`)
	if err != nil {
		return nil, fmt.Errorf("запросить расходы: %w", err)
	}
	defer rows.Close()

	result := make([]domain.Transaction, 0)
	for rows.Next() {
		var expense domain.Transaction
		var amount string
		var description sql.NullString
		if err := rows.Scan(&expense.ID, &amount, &expense.Category, &description, &expense.Date); err != nil {
			return nil, fmt.Errorf("прочитать расход: %w", err)
		}
		expense.Description = description.String // SQL NULL становится пустой строкой.
		expense.Amount, err = wholeRubles(amount)
		if err != nil {
			return nil, fmt.Errorf("прочитать сумму расхода: %w", err)
		}
		result = append(result, expense)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("перебрать расходы: %w", err)
	}
	return result, nil
}

// Categories возвращает категории расходов в выбранном периоде.
func (s *Repository) Categories(ctx context.Context, from, to string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, sqlTimeout)
	defer cancel()
	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT category FROM expenses
		WHERE date BETWEEN $1::text::date AND $2::text::date
		ORDER BY category`, from, to)
	if err != nil {
		return nil, fmt.Errorf("запросить категории отчёта: %w", err)
	}
	defer rows.Close()

	result := make([]string, 0)
	for rows.Next() {
		var category string
		if err := rows.Scan(&category); err != nil {
			return nil, fmt.Errorf("прочитать категорию отчёта: %w", err)
		}
		result = append(result, category)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("перебрать категории отчёта: %w", err)
	}
	return result, nil
}

// CategoryTotal считает точную сумму одной категории за период включительно.
func (s *Repository) CategoryTotal(ctx context.Context, from, to, category string) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, sqlTimeout)
	defer cancel()
	var raw string
	err := s.db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(amount), 0)::text FROM expenses
		WHERE date BETWEEN $1::text::date AND $2::text::date AND category = $3`,
		from, to, category).Scan(&raw)
	if err != nil {
		return 0, fmt.Errorf("запросить сумму категории: %w", err)
	}
	return wholeRubles(raw)
}

// wholeRubles разбирает NUMERIC::text точно. HTTP-контракт принимает целые рубли.
func wholeRubles(value string) (int, error) {
	integer, err := wholePart(value)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(integer)
	if err != nil {
		return 0, fmt.Errorf("сумма вне диапазона int: %w", err)
	}
	return n, nil
}
