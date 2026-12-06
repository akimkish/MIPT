package main

import "testing"

func TestTransactions(t *testing.T) {
	transactions = nil
	t.Cleanup(func() { transactions = nil })

	first := Transaction{ID: 99, Amount: 125000, Category: "Доход"}
	second := Transaction{Amount: -4590, Category: "Еда"}

	if err := AddTransaction(first); err != nil {
		t.Fatal(err)
	}
	if err := AddTransaction(Transaction{Amount: 0}); err == nil {
		t.Fatal("expected an error for zero amount")
	}
	if got := len(ListTransactions()); got != 1 {
		t.Fatalf("after rejecting zero amount: got %d records, want 1", got)
	}
	if err := AddTransaction(second); err != nil {
		t.Fatal(err)
	}

	got := ListTransactions()
	first.ID, second.ID = 1, 2
	if len(got) != 2 || got[0] != first || got[1] != second {
		t.Fatalf("got %+v, want [%+v %+v]", got, first, second)
	}

	got[0].Amount = 999
	if saved := ListTransactions()[0]; saved != first {
		t.Fatalf("stored record changed: got %+v, want %+v", saved, first)
	}
}