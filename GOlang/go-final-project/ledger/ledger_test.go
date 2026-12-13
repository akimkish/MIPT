package ledger

import (
	"context"

	"errors"
	"ledger/internal/service"
	"net/url"
	"strings"
	"testing"
	"testing/iotest"
)

// Таблица правил для Transaction. Каждый отрицательный случай меняет одно поле корректной записи.
func TestTransactionValidate(t *testing.T) {
	valid := Transaction{Amount: 450, Category: "еда", Date: "2025-09-10"}
	for _, tc := range []struct {
		name string
		edit func(*Transaction)
		want string
	}{
		{name: "ok"},
		{"zero_amount", func(tx *Transaction) { tx.Amount = 0 }, "сумма"},
		{"negative_amount", func(tx *Transaction) { tx.Amount = -1 }, "сумма"},
		{"empty_category", func(tx *Transaction) { tx.Category = "" }, "категория"},
		{"blank_category", func(tx *Transaction) { tx.Category = " \t" }, "категория"},
		{"bad_date_format", func(tx *Transaction) { tx.Date = "10.09.2025" }, "дата"},
		{"impossible_date", func(tx *Transaction) { tx.Date = "2025-02-29" }, "дата"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Копия структуры принадлежит подтесту, поэтому параллельные проверки не меняют общие данные.
			tx := valid
			if tc.edit != nil {
				tc.edit(&tx)
			}
			checkValidationError(t, tx.Validate(), tc.want)
		})
	}
}

// Подтесты проверяют независимые значения и могут выполняться одновременно через t.Parallel.
func TestBudgetValidate(t *testing.T) {
	valid := Budget{Category: "еда", Limit: 500}
	for _, tc := range []struct {
		name string
		edit func(*Budget)
		want string
	}{
		{name: "ok"},
		{"zero_limit", func(b *Budget) { b.Limit = 0 }, "лимит"},
		{"negative_limit", func(b *Budget) { b.Limit = -1 }, "лимит"},
		{"empty_category", func(b *Budget) { b.Category = "" }, "категория"},
		{"blank_category", func(b *Budget) { b.Category = " \t" }, "категория"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			b := valid
			if tc.edit != nil {
				tc.edit(&b)
			}
			checkValidationError(t, b.Validate(), tc.want)
		})
	}
}

// checkValidationError отличает успешную проверку от ошибки с ожидаемым текстом.
func checkValidationError(t *testing.T, err error, want string) {
	// При ошибке Go покажет строку вызова помощника в тесте.
	t.Helper()
	if want == "" {
		if err != nil {
			t.Errorf("unexpected validation error: %v", err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("got %v, want an error mentioning %q", err, want)
	}
}

// Проверяем выдачу ID, состояние после отказа и независимость снимка транзакций.
func TestTransactions(t *testing.T) {
	store := NewStore()

	first := Transaction{ID: 99, Amount: 1250, Category: "Доход", Date: "2026-12-01"}
	second := Transaction{Amount: 46, Category: "Еда", Date: "2026-12-02"}

	if err := store.AddTransaction(first); err != nil {
		t.Fatal(err)
	}
	if err := store.AddTransaction(Transaction{Amount: 0}); err == nil {
		t.Fatal("expected an error for zero amount")
	}
	if got := len(store.ListTransactions()); got != 1 {
		t.Fatalf("after rejecting zero amount: got %d records, want 1", got)
	}
	if err := store.AddTransaction(second); err != nil {
		t.Fatal(err)
	}

	got := store.ListTransactions()
	first.ID, second.ID = 1, 2
	if len(got) != 2 || got[0] != first || got[1] != second {
		t.Fatalf("got %+v, want [%+v %+v]", got, first, second)
	}

	// Меняем возвращённый список и повторно читаем хранилище, чтобы проверить, что запись прежняя.
	got[0].Amount = 999
	if saved := store.ListTransactions()[0]; saved != first {
		t.Fatalf("stored record changed: got %+v, want %+v", saved, first)
	}
}

// Каждый тест хранилища создаёт свой Store. Общий сброс состояния не нужен.
func TestValidationBeforeSaving(t *testing.T) {
	store := NewStore()

	valid := Transaction{Amount: 1, Category: "еда", Date: "2024-02-29"}
	if err := CheckValid(valid); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tx      Transaction
		message string
	}{
		{Transaction{Amount: -1, Category: valid.Category, Date: valid.Date}, "сумма"},
		{Transaction{Amount: 1, Category: " ", Date: valid.Date}, "категория"},
		{Transaction{Amount: 1, Category: valid.Category, Date: "2026-02-29"}, "дата"},
	} {
		if err := store.AddTransaction(tc.tx); err == nil || !strings.Contains(err.Error(), tc.message) {
			t.Fatalf("ожидалась ошибка поля %q, получено %v", tc.message, err)
		}
	}
	if len(store.ListTransactions()) != 0 {
		t.Fatal("некорректная запись попала в хранилище")
	}

	b := Budget{Category: valid.Category, Limit: 10}
	if err := CheckValid(b); err != nil {
		t.Fatal(err)
	}
	if err := store.SetBudget(b); err != nil {
		t.Fatal(err)
	}
	if err := store.SetBudget(Budget{Category: b.Category, Limit: 0}); err == nil {
		t.Fatal("ожидалась ошибка лимита")
	}
	if err := store.SetBudget(Budget{Category: " ", Limit: 10}); err == nil {
		t.Fatal("ожидалась ошибка категории")
	}
	if budgets := store.ListBudgets(); len(budgets) != 1 || budgets[0] != b {
		t.Fatalf("карта бюджетов изменилась: %+v", budgets)
	}
}

// Сумма ровно по лимиту допустима. Следующая положительная сумма должна быть отклонена.
func TestBudgetBoundary(t *testing.T) {
	store := NewStore()
	if err := store.LoadBudgets(strings.NewReader(`[{"category":"еда","limit":5000}]`)); err != nil {
		t.Fatal(err)
	}
	for _, amount := range []int{3000, 2000} {
		if err := store.AddTransaction(Transaction{Category: "еда", Amount: amount, Date: "2026-12-01"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.AddTransaction(Transaction{Category: "еда", Amount: 1, Date: "2026-12-01"}); err == nil {
		t.Fatal("ожидался отказ при превышении лимита")
	}
	got := store.ListTransactions()
	if len(got) != 2 || got[0].ID != 1 || got[0].Amount != 3000 ||
		got[1].ID != 2 || got[1].Amount != 2000 {
		t.Fatalf("неожиданный список: %+v", got)
	}
}

// Лимит одной категории не применяется к другой категории.
func TestWithoutBudget(t *testing.T) {
	store := NewStore()
	if err := store.SetBudget(Budget{Category: "еда", Limit: 1}); err != nil {
		t.Fatal(err)
	}
	if err := store.AddTransaction(Transaction{Category: "книги", Amount: 9000, Date: "2026-12-01"}); err != nil {
		t.Fatal(err)
	}
}

// TestBudgetUpdate проверяет, что при уменьшении лимита прежние записи сохраняются.
func TestBudgetUpdate(t *testing.T) {
	store := NewStore()
	if err := store.SetBudget(Budget{Category: "еда", Limit: 5000}); err != nil {
		t.Fatal(err)
	}
	first := Transaction{Category: "еда", Amount: 3000, Date: "2025-09-10", Description: "Обед"}
	if err := store.AddTransaction(first); err != nil {
		t.Fatal(err)
	}
	// Вторая трата укладывается в лимит сама по себе, но вместе с первой даёт 5500.
	second := Transaction{Category: "еда", Amount: 2500, Date: "2025-09-10"}
	if err := store.AddTransaction(second); !errors.Is(err, ErrBudgetExceeded) {
		// Проверяем конкретную бизнес-ошибку, которую errors.Is находит даже после оборачивания.
		t.Fatalf("got %v, want ErrBudgetExceeded for cumulative total 5500", err)
	}
	first.ID = 1
	if got := store.ListTransactions(); len(got) != 1 || got[0] != first {
		t.Fatalf("after rejection got %+v, want only %+v", got, first)
	}

	if err := store.SetBudget(Budget{Category: "еда", Limit: 2500}); err != nil {
		t.Fatal(err)
	}
	second.Amount = 1
	if err := store.AddTransaction(second); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("got %v, want ErrBudgetExceeded after lowering limit", err)
	}
	if got := store.ListTransactions(); len(got) != 1 || got[0] != first {
		t.Fatalf("after lowering limit got %+v, want only %+v", got, first)
	}
}

// Если любой элемент списка неверен, загрузчик должен сохранить прежнюю карту бюджетов.
func TestInvalidBudgetJSON(t *testing.T) {
	for _, input := range []string{
		`[{"category":"еда","limit":2}, {"category":"книги","limit":"ошибка"}]`,
		`[{"category":"еда","limit":2}] []`,
		`[{"category":"еда","limit":2}, {"category":"книги","limit":0}]`,
		`null`,
		`[null]`,
	} {
		t.Run(input, func(t *testing.T) {
			store := NewStore()
			if err := store.SetBudget(Budget{Category: "еда", Limit: 5000}); err != nil {
				t.Fatal(err)
			}
			if err := store.LoadBudgets(strings.NewReader(input)); err == nil {
				t.Fatal("ожидалась ошибка JSON")
			}
			if budgets := store.ListBudgets(); len(budgets) != 1 || budgets[0].Category != "еда" || budgets[0].Limit != 5000 {
				t.Fatalf("бюджеты изменились: %+v", budgets)
			}
		})
	}
}

// TestLoadBudgetsReadError проверяет сохранность текущих бюджетов при сбое чтения JSON.
func TestLoadBudgetsReadError(t *testing.T) {
	store := NewStore()
	want := Budget{Category: "еда", Limit: 500}
	if err := store.SetBudget(want); err != nil {
		t.Fatal(err)
	}
	// Этот Reader сразу возвращает ошибку, поэтому сбой чтения можно проверить без файла.
	readErr := errors.New("read failed")
	if err := store.LoadBudgets(iotest.ErrReader(readErr)); !errors.Is(err, readErr) {
		t.Fatalf("got %v, want wrapped read error", err)
	}
	if got := store.ListBudgets(); len(got) != 1 || got[0] != want {
		t.Fatalf("after read failure got %+v, want only %+v", got, want)
	}
}

// Проверяем порядок по категории и независимость возвращённого среза.
func TestListBudgetsSnapshot(t *testing.T) {
	store := NewStore()
	for _, b := range []Budget{{Category: "transport", Limit: 200}, {Category: "food", Limit: 500}} {
		if err := store.SetBudget(b); err != nil {
			t.Fatal(err)
		}
	}
	got := store.ListBudgets()
	if len(got) != 2 || got[0].Category != "food" || got[1].Category != "transport" {
		t.Fatalf("unexpected budget order: %+v", got)
	}
	got[0].Limit = 1
	if saved := store.ListBudgets()[0].Limit; saved != 500 {
		t.Fatalf("changing snapshot changed stored limit: %d", saved)
	}
}

// TestPostgresDSN проверяет кодирование компонентов подключения и приоритет DATABASE_URL.
func TestPostgresDSN(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("DB_HOST", "::1")
	t.Setenv("DB_PORT", "15432")
	t.Setenv("DB_USER", "пользователь")
	t.Setenv("DB_PASS", "a:@ /?#%")
	t.Setenv("DB_NAME", "учебная/база")
	parsed, err := url.Parse(postgresDSN())
	if err != nil {
		t.Fatal("configured DSN cannot be parsed")
	}
	pass, _ := parsed.User.Password()
	if parsed.Hostname() != "::1" || parsed.Port() != "15432" ||
		parsed.User.Username() != "пользователь" || pass != "a:@ /?#%" ||
		parsed.Path != "/учебная/база" || parsed.Query().Get("sslmode") != "disable" {
		t.Fatal("DSN components did not round-trip")
	}
	const override = "postgres://localhost/example"
	t.Setenv("DATABASE_URL", override)
	if got := postgresDSN(); got != override {
		t.Fatal("DATABASE_URL must take priority")
	}
}

// TestInvalidReportDates проверяет, что неверный диапазон отклоняется до обращения к репозиторию.
func TestInvalidReportDates(t *testing.T) {
	store := service.New(nil, nil, nil, nil, nil)
	for _, bounds := range [][2]string{
		{"not-a-date", "2025-09-10"},
		{"2025-09-10", "2025-02-29"},
		{"2025-09-11", "2025-09-10"},
	} {
		// Пустой SQLStore показывает, что плохие даты отклоняются до обращения к БД.
		if _, err := store.GetReportSummary(context.Background(), bounds[0], bounds[1]); err == nil {
			t.Fatalf("accepted invalid bounds %v", bounds)
		}
	}
}
