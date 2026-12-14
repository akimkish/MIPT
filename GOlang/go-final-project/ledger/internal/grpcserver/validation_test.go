package grpcserver

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	pb "ledger/gen/ledger/v1"
	"ledger/internal/repository/memory"
	"ledger/internal/service"
)

func TestValidationBeforeCanceledContext(t *testing.T) {
	repo := memory.New()
	svc := service.New(repo, nil, nil)
	server := New(svc)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, req := range []*pb.CreateTransactionRequest{
		{Amount: 0, Category: "food", Date: "2025-09-10"},
		{Amount: 1, Category: "food", Date: "2025-02-29"},
		{Amount: 1, Category: "", Date: "2025-09-10"},
		{Amount: 1_000_000_000_000, Category: "food", Date: "2025-09-10"},
	} {
		_, err := server.AddTransaction(ctx, req)
		if status.Code(err) != codes.InvalidArgument {
			t.Fatalf("got %v", err)
		}
	}
	_, err := server.SetBudget(ctx, &pb.CreateBudgetRequest{Category: "food", Limit: 0})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatal(err)
	}
	rows, err := svc.ListTransactions(context.Background())
	if err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}
