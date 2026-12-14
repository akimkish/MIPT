// Package ledgerclient связывает типы HTTP API Gateway с вызовами gRPC.
package ledgerclient

import (
	"context"
	"crypto/ed25519"
	"errors"
	"time"

	pb "gateway/gen/ledger/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/emptypb"
)

const DefaultImportWorkers = 4
const MaxImportWorkers = 10

var ErrInvalidImportWorkers = errors.New("workers must be an integer from 1 to 10")

type Transaction struct {
	ID          int64
	Amount      int64
	Category    string
	Description string
	Date        string
}

type Budget struct {
	Category string
	Limit    int64
}

type BulkImportError struct {
	Index   int64
	Message string
}

type BulkImportSummary struct {
	Accepted int64
	Rejected int64
	Errors   []BulkImportError
}

// Service задаёт операции Ledger, необходимые HTTP-обработчикам.
type Service interface {
	ImportCSV(context.Context, []byte) (*BulkImportSummary, error)
	ExportCSV(context.Context) ([]byte, error)
	DetailedReport(context.Context, string, string) (Report, error)
	SetBudget(context.Context, Budget) error
	ListBudgets(context.Context) ([]Budget, error)
	CreateTransaction(context.Context, Transaction) (Transaction, error)
	ImportTransactions(context.Context, []Transaction, int) (*BulkImportSummary, error)
	ListTransactions(context.Context) ([]Transaction, error)
}

type Client struct {
	Auth pb.AuthClient
	rpc  pb.LedgerServiceClient
}

var _ Service = (*Client)(nil)

// Dial проверяет готовность Ledger через gRPC Health перед возвратом клиента.
func Dial(ctx context.Context, address string) (*Client, func() error, error) {
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(32<<20)))
	if err != nil {
		return nil, nil, err
	}
	health, err := healthpb.NewHealthClient(conn).Check(ctx,
		&healthpb.HealthCheckRequest{Service: pb.LedgerService_ServiceDesc.ServiceName}, grpc.WaitForReady(true))
	if err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	if health.GetStatus() != healthpb.HealthCheckResponse_SERVING {
		_ = conn.Close()
		return nil, nil, status.Error(codes.Unavailable, "Ledger is not serving")
	}
	return New(conn), conn.Close, nil
}

func New(conn grpc.ClientConnInterface) *Client {
	return &Client{Auth: pb.NewAuthClient(conn), rpc: pb.NewLedgerServiceClient(conn)}
}

func (c *Client) CreateTransaction(ctx context.Context, tx Transaction) (Transaction, error) {
	saved, err := c.rpc.AddTransaction(ctx, transactionMessage(tx))
	if err != nil {
		return Transaction{}, err
	}
	return fromTransaction(saved), nil
}

func (c *Client) ListTransactions(ctx context.Context) ([]Transaction, error) {
	reply, err := c.rpc.ListTransactions(ctx, &emptypb.Empty{})
	if err != nil {
		return nil, err
	}
	rows := make([]Transaction, 0, len(reply.GetTransactions()))
	for _, row := range reply.GetTransactions() {
		rows = append(rows, fromTransaction(row))
	}
	return rows, nil
}

func (c *Client) SetBudget(ctx context.Context, b Budget) error {
	_, err := c.rpc.SetBudget(ctx, &pb.CreateBudgetRequest{Category: b.Category, Limit: b.Limit})
	return err
}

func (c *Client) ListBudgets(ctx context.Context) ([]Budget, error) {
	reply, err := c.rpc.ListBudgets(ctx, &emptypb.Empty{})
	if err != nil {
		return nil, err
	}
	budgets := make([]Budget, 0, len(reply.GetBudgets()))
	for _, b := range reply.GetBudgets() {
		budgets = append(budgets, Budget{Category: b.GetCategory(), Limit: b.GetLimit()})
	}
	return budgets, nil
}

func (c *Client) ImportTransactions(ctx context.Context, txs []Transaction, workers int) (*BulkImportSummary, error) {
	items := make([]*pb.CreateTransactionRequest, 0, len(txs))
	for _, tx := range txs {
		if err := ctx.Err(); err != nil {
			return &BulkImportSummary{}, err // Запрос ещё не отправлен в Ledger.
		}
		items = append(items, transactionMessage(tx))
	}
	request := &pb.BulkImportTransactionsRequest{Transactions: items, Workers: int32(workers)}
	if deadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return &BulkImportSummary{}, context.DeadlineExceeded
		}
		// Оставляем Ledger до 100 мс на сбор и отправку подтверждённых итогов.
		if reserve := min(remaining/4, 100*time.Millisecond); reserve > 0 {
			request.ResponseReserve = durationpb.New(reserve)
		}
	}
	reply, err := c.rpc.BulkImportTransactions(ctx, request)
	if err != nil {
		return nil, err // При таймауте RPC итоговые счётчики могут быть неизвестны.
	}
	summaryMsg := reply.GetSummary()
	if summaryMsg == nil {
		return nil, status.Error(codes.Internal, "missing import summary")
	}
	summary := importSummary(summaryMsg)
	if reply.GetTimedOut() {
		return summary, context.DeadlineExceeded
	}
	return summary, nil
}

func transactionMessage(tx Transaction) *pb.CreateTransactionRequest {
	return &pb.CreateTransactionRequest{Amount: tx.Amount, Category: tx.Category, Description: tx.Description, Date: tx.Date}
}

func fromTransaction(tx *pb.Transaction) Transaction {
	return Transaction{ID: tx.GetId(), Amount: tx.GetAmount(), Category: tx.GetCategory(), Description: tx.GetDescription(), Date: tx.GetDate()}
}

type Report struct {
	Totals      map[string]int64   `json:"totals"`
	Total       int64              `json:"total"`
	Percentages map[string]float64 `json:"percentages"`
}

func (c *Client) DetailedReport(ctx context.Context, from, to string) (Report, error) {
	reply, err := c.rpc.GetReportSummary(ctx, &pb.GetReportSummaryRequest{From: from, To: to})
	if err != nil {
		return Report{}, err
	}
	return Report{reply.GetTotals(), reply.GetTotal(), reply.GetPercentages()}, nil
}
func (c *Client) ExportCSV(ctx context.Context) ([]byte, error) {
	reply, err := c.rpc.ExportCSV(ctx, &emptypb.Empty{})
	return reply.GetData(), err
}
func (c *Client) ImportCSV(ctx context.Context, data []byte) (*BulkImportSummary, error) {
	reply, err := c.rpc.ImportCSV(ctx, &pb.CSVFile{Data: data})
	if err != nil {
		return nil, err
	}
	return importSummary(reply), nil
}

func importSummary(summaryMsg *pb.BulkImportSummary) *BulkImportSummary {
	summary := &BulkImportSummary{Accepted: summaryMsg.GetAccepted(), Rejected: summaryMsg.GetRejected()}
	for _, issue := range summaryMsg.GetErrors() {
		summary.Errors = append(summary.Errors, BulkImportError{Index: issue.GetIndex(), Message: issue.GetError()})
	}
	return summary
}

// VerificationKey проверяет ответ Auth до запуска HTTP-сервера.
func (c *Client) VerificationKey(ctx context.Context) (ed25519.PublicKey, error) {
	reply, err := c.Auth.VerificationKey(ctx, &emptypb.Empty{})
	if err != nil || len(reply.GetPublicKey()) != ed25519.PublicKeySize {
		return nil, errors.New("invalid Auth verification key")
	}
	return ed25519.PublicKey(reply.GetPublicKey()), nil
}
