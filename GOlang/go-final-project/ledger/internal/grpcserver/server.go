// Package grpcserver преобразует protobuf-запросы Ledger в вызовы доменного сервиса.
package grpcserver

import (
	"context"
	"errors"
	"log"
	"time"

	"ledger"
	pb "ledger/gen/ledger/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

// Server предоставляет по gRPC тот же сервис Ledger, который использует локальная команда.
type Server struct {
	pb.UnimplementedLedgerServiceServer
	service ledger.ReportService
}

// New создаёт адаптер над готовым сервисом и не открывает новое соединение с БД.
func New(service ledger.ReportService) *Server { return &Server{service: service} }

var _ pb.LedgerServiceServer = (*Server)(nil)

func (s *Server) AddTransaction(ctx context.Context, req *pb.CreateTransactionRequest) (*pb.Transaction, error) {
	tx, err := transaction(req)
	if err != nil {
		return nil, err
	}
	if err := tx.Validate(); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	saved, err := s.service.CreateTransaction(ctx, tx)
	if err != nil {
		return nil, operationError(ctx, err)
	}
	return transactionMessage(saved), nil
}

func (s *Server) ListTransactions(ctx context.Context, _ *emptypb.Empty) (*pb.ListTransactionsResponse, error) {
	rows, err := s.service.ListTransactions(ctx)
	if err != nil {
		return nil, operationError(ctx, err)
	}
	response := &pb.ListTransactionsResponse{Transactions: make([]*pb.Transaction, 0, len(rows))}
	for _, row := range rows {
		response.Transactions = append(response.Transactions, transactionMessage(row))
	}
	return response, nil
}

func (s *Server) SetBudget(ctx context.Context, req *pb.CreateBudgetRequest) (*pb.Budget, error) {
	limit := int(req.GetLimit())
	if int64(limit) != req.GetLimit() {
		return nil, status.Error(codes.InvalidArgument, "limit is outside the supported integer range")
	}
	b := ledger.Budget{Category: req.GetCategory(), Limit: limit}
	if err := b.Validate(); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	if err := s.service.SetBudget(ctx, b); err != nil {
		return nil, operationError(ctx, err)
	}
	return &pb.Budget{Category: b.Category, Limit: int64(b.Limit)}, nil
}

func (s *Server) ListBudgets(ctx context.Context, _ *emptypb.Empty) (*pb.ListBudgetsResponse, error) {
	rows, err := s.service.ListBudgets(ctx)
	if err != nil {
		return nil, operationError(ctx, err)
	}
	response := &pb.ListBudgetsResponse{Budgets: make([]*pb.Budget, 0, len(rows))}
	for _, row := range rows {
		response.Budgets = append(response.Budgets, &pb.Budget{Category: row.Category, Limit: int64(row.Limit)})
	}
	return response, nil
}

func (s *Server) GetReportSummary(ctx context.Context, req *pb.GetReportSummaryRequest) (*pb.GetReportSummaryResponse, error) {
	from, to := req.GetFrom(), req.GetTo()
	start, err := time.Parse(time.DateOnly, from)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "from is required and must be a date in YYYY-MM-DD format")
	}
	end, err := time.Parse(time.DateOnly, to)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "to is required and must be a date in YYYY-MM-DD format")
	}
	if start.After(end) {
		return nil, status.Error(codes.InvalidArgument, "from must be on or before to")
	}

	totals, err := s.service.GetReportTotals(ctx, from, to)
	if err != nil {
		return nil, operationError(ctx, err)
	}
	result := make(map[string]int64, len(totals))
	for category, total := range totals {
		result[category] = int64(total)
	}
	return &pb.GetReportSummaryResponse{Totals: result}, nil
}

func (s *Server) BulkImportTransactions(ctx context.Context, req *pb.BulkImportTransactionsRequest) (*pb.BulkImportResponse, error) {
	workers := int(req.GetWorkers())
	if workers < 1 || workers > ledger.MaxImportWorkers {
		return nil, status.Error(codes.InvalidArgument, ledger.ErrInvalidImportWorkers.Error())
	}
	txs := make([]ledger.Transaction, 0, len(req.GetTransactions()))
	for _, item := range req.GetTransactions() {
		if ctx.Err() != nil {
			return nil, operationError(ctx, ctx.Err())
		}
		tx, err := transaction(item)
		if err != nil {
			return nil, err
		}
		txs = append(txs, tx)
	}

	workCtx := ctx
	if reserve := req.GetResponseReserve(); reserve != nil {
		if err := reserve.CheckValid(); err != nil || reserve.AsDuration() <= 0 || reserve.AsDuration() > 250*time.Millisecond {
			return nil, status.Error(codes.InvalidArgument, "response reserve must be positive and at most 250ms")
		}
		if deadline, ok := ctx.Deadline(); ok {
			var cancel context.CancelFunc
			workCtx, cancel = context.WithDeadline(ctx, deadline.Add(-reserve.AsDuration()))
			defer cancel()
		}
	}
	summary, err := s.service.ImportTransactions(workCtx, txs, workers)
	if ctx.Err() != nil {
		return nil, operationError(ctx, ctx.Err())
	}
	timedOut := err != nil && errors.Is(err, context.DeadlineExceeded)
	if err != nil && !timedOut {
		return nil, operationError(ctx, err)
	}
	// Признак досрочного завершения передаётся в теле ответа вместе со сводкой.
	return &pb.BulkImportResponse{Summary: summaryMessage(summary), TimedOut: timedOut}, nil
}

func transaction(req *pb.CreateTransactionRequest) (ledger.Transaction, error) {
	amount := int(req.GetAmount())
	if int64(amount) != req.GetAmount() {
		return ledger.Transaction{}, status.Error(codes.InvalidArgument, "amount is outside the supported integer range")
	}
	return ledger.Transaction{
		Amount: amount, Category: req.GetCategory(), Description: req.GetDescription(), Date: req.GetDate(),
	}, nil
}

func transactionMessage(tx ledger.Transaction) *pb.Transaction {
	return &pb.Transaction{
		Id: int64(tx.ID), Amount: int64(tx.Amount), Category: tx.Category, Description: tx.Description, Date: tx.Date,
	}
}

func summaryMessage(summary ledger.BulkImportSummary) *pb.BulkImportSummary {
	msg := &pb.BulkImportSummary{Accepted: summary.Accepted, Rejected: summary.Rejected}
	for _, issue := range summary.Errors {
		msg.Errors = append(msg.Errors, &pb.BulkImportError{Index: int64(issue.Index), Error: issue.Message})
	}
	return msg
}

// operationError оставляет подробности ошибок SQL в журнале Ledger.
func operationError(ctx context.Context, err error) error {
	switch {
	case ctx.Err() != nil:
		return status.FromContextError(ctx.Err()).Err()
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return status.FromContextError(err).Err()
	case errors.Is(err, ledger.ErrBudgetExceeded):
		return status.Error(codes.FailedPrecondition, "budget exceeded")
	case errors.Is(err, ledger.ErrInvalidImportWorkers):
		return status.Error(codes.InvalidArgument, err.Error())
	default:
		log.Printf("Ledger operation failed: %v", err)
		return status.Error(codes.Internal, "internal server error")
	}
}
