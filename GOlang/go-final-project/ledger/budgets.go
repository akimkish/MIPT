package ledger

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// LoadBudgets загружает JSON-массив в общее демонстрационное хранилище.
func LoadBudgets(r io.Reader) error { return defaultStore.LoadBudgets(r) }

// LoadBudgets сначала проверяет весь JSON-массив и затем применяет бюджеты одной операцией.
// При ошибке чтения, разбора или валидации хранилище сохраняет прежние данные.
func (s *Store) LoadBudgets(r io.Reader) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return fmt.Errorf("чтение бюджетов: %w", err)
	}

	var entries []json.RawMessage
	if err := json.Unmarshal(data, &entries); err != nil {
		return fmt.Errorf("разбор массива бюджетов: %w", err)
	}
	if entries == nil {
		return errors.New("разбор бюджетов: ожидался JSON-массив")
	}

	loaded := make([]Budget, len(entries))
	for i, entry := range entries {
		if entry[0] != '{' {
			return fmt.Errorf("разбор бюджета №%d: ожидался JSON-объект", i+1)
		}
		if err := json.Unmarshal(entry, &loaded[i]); err != nil {
			return fmt.Errorf("разбор бюджета №%d: %w", i+1, err)
		}
		if err := loaded[i].Validate(); err != nil {
			return fmt.Errorf("проверка бюджета №%d: %w", i+1, err)
		}
	}

	s.repo.ApplyBudgets(loaded)
	return nil
}
