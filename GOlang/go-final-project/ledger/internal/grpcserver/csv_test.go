package grpcserver

import (
	"bytes"
	"context"
	"encoding/csv"
	"ledger"
	pb "ledger/gen/ledger/v1"
	"ledger/internal/repository/memory"
	"ledger/internal/service"
	"testing"
)

func TestCSV(t *testing.T) {
	repo := memory.New()
	svc := service.New(repo, nil, nil)
	s := New(svc)
	ctx := context.Background()
	if err := svc.SetBudget(ctx, ledger.Budget{Category: "x", Limit: 100}); err != nil {
		t.Fatal(err)
	}
	data := "amount,category,description,date\n100,x,\"a,\"\"b\"\"\nc\",2025-09-11\nwrong\n0,x,,2025-09-11\n1,x,,2025-09-11\n"
	if _, err := s.ImportCSV(ctx, &pb.CSVFile{Data: []byte(data + `"`)}); err == nil {
		t.Fatal("malformed CSV accepted")
	}
	res, err := s.ImportCSV(ctx, &pb.CSVFile{Data: []byte(data)})
	if err != nil || res.Accepted != 1 || res.Rejected != 3 || res.Errors[0].Index != 4 || res.Errors[0].Error != "invalid transaction" ||
		res.Errors[1].Index != 5 || res.Errors[1].Error != "invalid transaction" ||
		res.Errors[2].Index != 6 || res.Errors[2].Error != "budget exceeded" {
		t.Fatal(res, err)
	}
	out, err := s.ExportCSV(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(bytes.NewReader(out.Data)).ReadAll()
	if err != nil || len(rows) != 2 || rows[1][2] != "a,\"b\"\nc" {
		t.Fatal(rows, err)
	}
}
