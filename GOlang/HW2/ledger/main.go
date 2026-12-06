package main

import (
	"fmt"
	"log"
)

func main() {
	fmt.Println("Ledger service started")

	examples := []Transaction{
		{Amount: 12500000, Category: "Доход", Description: "Подработка", Date: "2026-12-01"},
		{Amount: -45900, Category: "Еда", Description: "Обед", Date: "2026-12-02"},
	}

	for _, tx := range examples {
		if err := AddTransaction(tx); err != nil {
			log.Fatalf("add transaction: %v", err)
		}
	}

	for _, tx := range ListTransactions() {
		fmt.Printf("ID: %d | Сумма: %d коп. | Категория: %s | Описание: %s | Дата: %s\n",
			tx.ID, tx.Amount, tx.Category, tx.Description, tx.Date)
	}
}