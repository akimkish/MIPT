package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// requestWithTimeout сохраняет родительский контекст, в том числе gRPC metadata.
func requestWithTimeout(r *http.Request, timeout time.Duration) (*http.Request, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	return r.WithContext(ctx), cancel
}

type stopReason uint8

const (
	keepGoing stopReason = iota
	canceled
	timedOut
)

func requestStopReason(ctx context.Context, err error) stopReason {
	cause := ctx.Err()
	switch {
	case errors.Is(cause, context.Canceled):
		return canceled
	case errors.Is(cause, context.DeadlineExceeded), deadlineExceeded(err):
		return timedOut
	case requestCanceled(err):
		return canceled
	default:
		return keepGoing
	}
}

// requestStopped обрабатывает отмену или дедлайн обычного запроса.
func requestStopped(w http.ResponseWriter, ctx context.Context, err error) bool {
	reason := requestStopReason(ctx, err)
	if reason == timedOut {
		writeError(w, http.StatusGatewayTimeout, "request timeout")
	}
	return reason != keepGoing
}

// rpcFailed завершает обычный RPC-ответ при отмене или ошибке Ledger.
func rpcFailed(w http.ResponseWriter, ctx context.Context, err error) bool {
	if requestStopped(w, ctx, err) {
		return true
	}
	if err == nil {
		return false
	}
	writeLedgerError(w, err)
	return true
}

func deadlineExceeded(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || status.Code(err) == codes.DeadlineExceeded
}

func requestCanceled(err error) bool {
	return errors.Is(err, context.Canceled) || status.Code(err) == codes.Canceled
}

func writeLedgerError(w http.ResponseWriter, err error) {
	switch status.Code(err) {
	case codes.Unauthenticated:
		unauthorized(w)
	case codes.InvalidArgument:
		writeError(w, http.StatusBadRequest, status.Convert(err).Message())
	case codes.FailedPrecondition:
		writeError(w, http.StatusConflict, "budget exceeded")
	default:
		internalError(w, err)
	}
}
