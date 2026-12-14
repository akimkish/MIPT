package grpcserver

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"io"
	"slices"
	"strconv"
	"unicode/utf8"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
	"ledger"
	pb "ledger/gen/ledger/v1"
	"ledger/internal/domain"
)

var columns = []string{"amount", "category", "description", "date"}

func (s *Server) ExportCSV(ctx context.Context, _ *emptypb.Empty) (*pb.CSVFile, error) {
	rows, err := s.service.ListTransactions(ctx)
	if err != nil {
		return nil, operationError(ctx, err)
	}
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	if err := w.Write(columns); err != nil {
		return nil, operationError(ctx, err)
	}
	for _, tx := range rows {
		if ctx.Err() != nil {
			return nil, operationError(ctx, ctx.Err())
		}
		if err := w.Write([]string{strconv.Itoa(tx.Amount), tx.Category, tx.Description, tx.Date}); err != nil {
			return nil, operationError(ctx, err)
		}
	}
	w.Flush()
	if w.Error() != nil {
		return nil, operationError(ctx, w.Error())
	}
	return &pb.CSVFile{Data: buf.Bytes()}, nil
}

func (s *Server) ImportCSV(ctx context.Context, file *pb.CSVFile) (*pb.BulkImportSummary, error) {
	data := file.GetData()
	if len(data) > 1<<20 || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return nil, status.Error(codes.InvalidArgument, "expected UTF-8 CSV up to 1 MiB")
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	header, err := r.Read()
	if err != nil || !slices.Equal(header, columns) {
		return nil, status.Error(codes.InvalidArgument, "expected amount,category,description,date")
	}
	// До первой записи проверяем кавычки во всём файле. Index — физическая строка начала записи.
	type record struct {
		line   int64
		fields []string
	}
	var rows []record
	for {
		fields, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, status.Error(codes.InvalidArgument, "malformed CSV")
		}
		line, _ := r.FieldPos(0)
		rows = append(rows, record{int64(line), fields})
	}
	result := &pb.BulkImportSummary{}
	for _, row := range rows {
		if ctx.Err() != nil {
			return nil, operationError(ctx, ctx.Err())
		}
		message := "invalid transaction"
		if f := row.fields; len(f) == 4 {
			amount, err := strconv.Atoi(f[0])
			tx := ledger.Transaction{Amount: amount, Category: f[1], Description: f[2], Date: f[3]}
			if err == nil {
				_, err = s.service.CreateTransaction(ctx, tx)
				var invalid domain.ValidationError
				switch {
				case err == nil:
					result.Accepted++
					continue
				case errors.As(err, &invalid):
					// Сохраняем построчное сообщение CSV.
				case errors.Is(err, ledger.ErrBudgetExceeded):
					message = "budget exceeded"
				default:
					return nil, operationError(ctx, err)
				}
			}
		}
		result.Rejected++
		result.Errors = append(result.Errors, &pb.BulkImportError{Index: row.line, Error: message})
	}
	return result, nil
}
