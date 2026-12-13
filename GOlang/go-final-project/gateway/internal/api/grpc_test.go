package api

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"

	pb "gateway/gen/ledger/v1"
	"gateway/internal/ledgerclient"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

type rpcStub struct {
	pb.UnimplementedLedgerServiceServer
	add  func(context.Context, *pb.CreateTransactionRequest) (*pb.Transaction, error)
	bulk func(context.Context, *pb.BulkImportTransactionsRequest) (*pb.BulkImportResponse, error)
}

func (s rpcStub) AddTransaction(ctx context.Context, req *pb.CreateTransactionRequest) (*pb.Transaction, error) {
	return s.add(ctx, req)
}

func (s rpcStub) BulkImportTransactions(ctx context.Context, req *pb.BulkImportTransactionsRequest) (*pb.BulkImportResponse, error) {
	return s.bulk(ctx, req)
}

func rpcClient(t *testing.T, stub rpcStub) *ledgerclient.Client {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	pb.RegisterLedgerServiceServer(server, stub)
	go server.Serve(listener)
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///test",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return ledgerclient.New(conn)
}

func TestHTTPMapsGRPCStatus(t *testing.T) {
	for _, tc := range []struct {
		code             codes.Code
		http             int
		rpcMessage, body string
	}{
		{codes.InvalidArgument, 400, "сумма транзакции должна быть больше нуля", `{"error":"сумма транзакции должна быть больше нуля"}`},
		{codes.FailedPrecondition, 409, "budget exceeded", `{"error":"budget exceeded"}`},
		{codes.DeadlineExceeded, 504, "expired", `{"error":"request timeout"}`},
		{codes.Internal, 500, "private SQL details", `{"error":"internal server error"}`},
	} {
		t.Run(tc.code.String(), func(t *testing.T) {
			c := rpcClient(t, rpcStub{add: func(_ context.Context, req *pb.CreateTransactionRequest) (*pb.Transaction, error) {
				if req.GetAmount() != 450 || req.GetDate() != "2025-09-10" {
					return nil, status.Error(codes.Unknown, fmt.Sprintf("invalid wire request %v", req))
				}
				return nil, status.Error(tc.code, tc.rpcMessage)
			}})
			h := NewHandler(c, time.Second)
			checkResponse(t, request(h, "POST", "/api/transactions", `{"amount":450,"category":"еда","date":"2025-09-10"}`), tc.http, tc.body)
		})
	}
}

func TestBulkTimeoutAcrossRPC(t *testing.T) {
	for _, soft := range []bool{true, false} {
		t.Run(fmt.Sprint(soft), func(t *testing.T) {
			c := rpcClient(t, rpcStub{bulk: func(ctx context.Context, req *pb.BulkImportTransactionsRequest) (*pb.BulkImportResponse, error) {
				if req.GetResponseReserve().AsDuration() <= 0 || req.GetWorkers() != 4 {
					return nil, status.Error(codes.InvalidArgument, "missing workers or reserve")
				}
				if !soft {
					<-ctx.Done()
					return nil, ctx.Err()
				}
				// Возвращаем подтверждённые итоги и пометку о таймауте обработки.
				return &pb.BulkImportResponse{TimedOut: true, Summary: &pb.BulkImportSummary{Accepted: 1}}, nil
			}})
			h := NewHandler(c, 250*time.Millisecond)
			want := `{"error":"request timeout"}`
			if soft {
				want = `{"error":"request timeout","accepted":1,"rejected":0,"errors":[]}`
			}
			checkResponse(t, request(h, "POST", "/api/transactions/bulk", `[{},{}]`), 504, want)
		})
	}
}
