package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// withRequestTimeout передаёт обработчику контекст с дедлайном и освобождает таймер при выходе.
func withRequestTimeout(timeout time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), timeout)
			defer cancel()
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// requestStopped сообщает, должен ли обработчик завершиться без другой записи.
func requestStopped(w http.ResponseWriter, ctx context.Context, err error) bool {
	cause := ctx.Err()
	switch {
	case errors.Is(cause, context.Canceled):
		return true
	case errors.Is(cause, context.DeadlineExceeded), deadlineExceeded(err):
		writeError(w, http.StatusGatewayTimeout, "request timeout")
		return true
	case requestCanceled(err):
		return true
	default:
		return false
	}
}

func deadlineExceeded(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || status.Code(err) == codes.DeadlineExceeded
}

func requestCanceled(err error) bool {
	return errors.Is(err, context.Canceled) || status.Code(err) == codes.Canceled
}

func writeLedgerError(w http.ResponseWriter, err error) {
	switch status.Code(err) {
	case codes.InvalidArgument:
		writeError(w, http.StatusBadRequest, status.Convert(err).Message())
	case codes.FailedPrecondition:
		writeError(w, http.StatusConflict, "budget exceeded")
	default:
		internalError(w, err)
	}
}
