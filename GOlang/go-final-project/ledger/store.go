package ledger

import (
	"context"

	"ledger/internal/repository/memory"
	"ledger/internal/service"
)

// Store сохраняет прежний учебный API в памяти. Правила применяет общий сервис.
type Store struct {
	// repo хранит данные и применяет проверенный пакет бюджетов.
	repo *memory.Repository
	// service выполняет общие с PostgreSQL бизнес-правила.
	service Service
}

// NewMemoryService создаёт изолированный сервис без внешней инфраструктуры.
func NewMemoryService() Service { return NewStore().service }

// NewStore создаёт пустое демонстрационное хранилище.
func NewStore() *Store {
	repo := memory.New()
	return &Store{repo: repo, service: service.New(repo, repo, repo, nil, nil)}
}

// defaultStore поддерживает прежние учебные функции пакета с общим хранилищем в памяти.
var defaultStore = NewStore()

// SetBudget обновляет бюджет в общем демонстрационном хранилище.
func SetBudget(b Budget) error { return defaultStore.SetBudget(b) }

// ListBudgets возвращает снимок общего демонстрационного хранилища.
func ListBudgets() []Budget { return defaultStore.ListBudgets() }

// AddTransaction добавляет расход в общее демонстрационное хранилище.
func AddTransaction(tx Transaction) error { return defaultStore.AddTransaction(tx) }

// CreateTransaction добавляет расход в общее хранилище и возвращает его ID.
func CreateTransaction(tx Transaction) (Transaction, error) {
	return defaultStore.CreateTransaction(tx)
}

// ListTransactions возвращает снимок расходов общего хранилища.
func ListTransactions() []Transaction { return defaultStore.ListTransactions() }

// SetBudget проверяет и сохраняет бюджет.
func (s *Store) SetBudget(b Budget) error { return s.service.SetBudget(context.Background(), b) }

// ListBudgets возвращает снимок бюджетов по возрастанию категории.
func (s *Store) ListBudgets() []Budget {
	rows, _ := s.service.ListBudgets(context.Background()) // Чтение из памяти с фоновым контекстом не возвращает ошибок.
	return rows
}

// AddTransaction сохраняет расход и возвращает только ошибку.
func (s *Store) AddTransaction(tx Transaction) error {
	_, err := s.CreateTransaction(tx)
	return err
}

// CreateTransaction сохраняет расход и возвращает его с назначенным ID.
func (s *Store) CreateTransaction(tx Transaction) (Transaction, error) {
	return s.service.CreateTransaction(context.Background(), tx)
}

// ListTransactions возвращает снимок расходов в порядке добавления.
func (s *Store) ListTransactions() []Transaction {
	rows, _ := s.service.ListTransactions(context.Background())
	return rows
}
