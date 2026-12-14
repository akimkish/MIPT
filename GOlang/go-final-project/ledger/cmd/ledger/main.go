// Command ledger запускает gRPC-сервер, демонстрацию в памяти или отчёт PostgreSQL.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"

	"ledger"
	"ledger/internal/domain"
)

// main запускает команду и сообщает об ошибке верхнего уровня.
func main() {
	serve := flag.Bool("serve", false, "запустить gRPC-сервер Ledger")
	healthcheck := flag.Bool("healthcheck", false, "проверить готовность gRPC-сервера")
	from := flag.String("from", "", "начальная дата отчёта YYYY-MM-DD")
	to := flag.String("to", "", "конечная дата отчёта YYYY-MM-DD")
	flag.Parse()
	if *serve || *healthcheck {
		port, err := ledgerPort()
		if err == nil {
			if *healthcheck {
				err = checkLedger(port)
			} else {
				err = serveLedger(port)
			}
		}
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	if *from != "" || *to != "" {
		if err := printReport(*from, *to); err != nil {
			log.Fatal(err)
		}
		return
	}
	demo()
}

// printReport строит отчёт за заданные даты и печатает массив записей в stdout.
func printReport(from, to string) error {
	ctx := context.Background()
	svc, closeFn, err := ledger.NewService(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if err := closeFn(); err != nil {
			log.Printf("close Ledger: %v", err)
		}
	}()
	id := os.Getenv("LEDGER_OWNER_ID")
	if id == "" {
		return fmt.Errorf("LEDGER_OWNER_ID required for local SQL report")
	}
	ctx = domain.WithOwner(ctx, id)
	report, err := svc.GetReportSummary(ctx, from, to)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(report)
}

// demo показывает валидацию и проверку бюджета на отдельном хранилище в памяти.
func demo() {
	fmt.Println("Ledger service started")

	file, err := os.Open("budgets.json")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Не удалось открыть budgets.json: %v\n", err)
		return
	}

	store := ledger.NewStore()
	loadErr := store.LoadBudgets(bufio.NewReader(file))
	closeErr := file.Close()
	if loadErr != nil {
		fmt.Fprintf(os.Stderr, "Не удалось загрузить budgets.json: %v\n", loadErr)
		return
	}
	if closeErr != nil {
		fmt.Fprintf(os.Stderr, "Не удалось закрыть budgets.json: %v\n", closeErr)
		return
	}

	examples := []ledger.Transaction{
		{Amount: 3000, Category: "еда", Description: "Продукты", Date: "2026-12-01"},
		{Amount: 2000, Category: "еда", Description: "Заказ", Date: "2026-12-02"},
		{Amount: 1, Category: "еда", Description: "Добавка", Date: "2026-12-03"},
	}

	for _, item := range []ledger.Validatable{examples[0], ledger.Budget{Category: "еда", Limit: 0}} {
		if err := ledger.CheckValid(item); err != nil {
			fmt.Printf("Проверка %T: %v\n", item, err)
			continue
		}
		fmt.Printf("Проверка %T: OK\n", item)
	}

	for _, tx := range examples {
		if err := store.AddTransaction(tx); err != nil {
			fmt.Printf("Отклонено %d руб.: %v\n", tx.Amount, err)
			continue
		}
		fmt.Printf("Добавлено %d руб.\n", tx.Amount)
	}

	fmt.Println("Сохранённые транзакции:")
	for _, tx := range store.ListTransactions() {
		fmt.Printf("ID: %d | Сумма: %d руб. | Категория: %s | Описание: %s | Дата: %s\n",
			tx.ID, tx.Amount, tx.Category, tx.Description, tx.Date)
	}
}
