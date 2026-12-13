package main

import (
	"fmt"
	"log"
)

func main() {
	fmt.Println("Ledger service started")

	examples := []Transaction{
		{Amount: 125000, Category: "Доход", Description: "Подработка", Date: "2026-12-01"},
		{Amount: -459, Category: "Еда", Description: "Обед", Date: "2026-12-02"},
	}

	for _, tx := range examples {
		if err := AddTransaction(tx); err != nil {
			log.Fatalf("add transaction: %v", err)
		}
	}

	for _, tx := range ListTransactions() {
		fmt.Printf("ID: %d | Сумма: %d руб. | Категория: %s | Описание: %s | Дата: %s\n",
			tx.ID, tx.Amount, tx.Category, tx.Description, tx.Date)
	}
}