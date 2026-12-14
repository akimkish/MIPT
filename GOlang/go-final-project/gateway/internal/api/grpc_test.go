package api

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	pb "gateway/gen/ledger/v1"
	"gateway/internal/ledgerclient"
	"github.com/golang-jwt/jwt/v5"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

type rpcStub struct {
	pb.UnimplementedLedgerServiceServer
	add    func(context.Context, *pb.CreateTransactionRequest) (*pb.Transaction, error)
	bulk   func(context.Context, *pb.BulkImportTransactionsRequest) (*pb.BulkImportResponse, error)
	report func(context.Context, *pb.GetReportSummaryRequest) (*pb.GetReportSummaryResponse, error)
}

func (s rpcStub) AddTransaction(ctx context.Context, req *pb.CreateTransactionRequest) (*pb.Transaction, error) {
	return s.add(ctx, req)
}

func (s rpcStub) BulkImportTransactions(ctx context.Context, req *pb.BulkImportTransactionsRequest) (*pb.BulkImportResponse, error) {
	return s.bulk(ctx, req)
}

func (s rpcStub) GetReportSummary(ctx context.Context, req *pb.GetReportSummaryRequest) (*pb.GetReportSummaryResponse, error) {
	return s.report(ctx, req)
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
			h := newRoutes(c, time.Second)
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
			h := newRoutes(c, 250*time.Millisecond)
			want := `{"error":"request timeout"}`
			if soft {
				want = `{"error":"request timeout","accepted":1,"rejected":0,"errors":[]}`
			}
			checkResponse(t, request(h, "POST", "/api/transactions/bulk", `[{},{}]`), 504, want)
		})
	}
}

func TestReportFormatsAcrossRPC(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	claims := jwt.RegisteredClaims{Issuer: "cashapp-auth", Subject: "test", Audience: jwt.ClaimStrings{"cashapp"}, ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))}
	raw, err := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims).SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, query, want string
		reply             *pb.GetReportSummaryResponse
	}{
		{"plain", "", `{"food":150}`, &pb.GetReportSummaryResponse{Totals: map[string]int64{"food": 150}, Total: 150, Percentages: map[string]float64{"food": 75}}},
		{"detailed", "&details=true", `{"totals":{"food":150},"total":150,"percentages":{"food":75}}`, &pb.GetReportSummaryResponse{Totals: map[string]int64{"food": 150}, Total: 150, Percentages: map[string]float64{"food": 75}}},
		{"empty plain", "", `{}`, &pb.GetReportSummaryResponse{}},
		{"empty detailed", "&details=true", `{"totals":{},"total":0,"percentages":{}}`, &pb.GetReportSummaryResponse{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			client := rpcClient(t, rpcStub{report: func(ctx context.Context, req *pb.GetReportSummaryRequest) (*pb.GetReportSummaryResponse, error) {
				calls.Add(1)
				auth := metadata.ValueFromIncomingContext(ctx, "authorization")
				if len(auth) != 1 || auth[0] != raw {
					return nil, status.Error(codes.Unauthenticated, "unexpected authorization metadata")
				}
				// Родительский дедлайн 2s раньше настройки Gateway 10s.
				if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 3*time.Second || req.GetFrom() != "2025-09-10" || req.GetTo() != "2025-09-11" {
					return nil, status.Error(codes.Internal, "unexpected request")
				}
				return tc.reply, nil
			}})
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			r := httptest.NewRequest("GET", reportPath+tc.query, nil).WithContext(ctx)
			r.Header.Set("Authorization", "Bearer "+raw)
			w := httptest.NewRecorder()
			NewHandler(client, 10*time.Second, pub).ServeHTTP(w, r)
			checkResponse(t, w, 200, tc.want)
			if calls.Load() != 1 {
				t.Fatalf("got %d report calls", calls.Load())
			}
		})
	}
}
