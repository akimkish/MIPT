package api

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"gateway/internal/ledgerclient"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Фиксируем приоритет HTTP-контекста и различие неизвестной и пустой сводки.
func TestStopPriority(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer stop()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		err  error
		want int
		body string
	}{
		{"canceled beats deadline", canceled, status.Error(codes.DeadlineExceeded, "expired"), 200, ""},
		{"deadline beats storage", expired, status.Error(codes.Internal, "private"), 504, `{"error":"request timeout"}`},
		{"unauthenticated", context.Background(), status.Error(codes.Unauthenticated, "denied"), 401, `{"error":"unauthorized"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			if !rpcFailed(w, tc.ctx, tc.err) {
				t.Fatal("expected failed RPC")
			}
			if w.Code != tc.want || w.Body.String() != tc.body {
				t.Fatalf("got %d %s", w.Code, w.Body)
			}
			if tc.want == 401 && w.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Fatal("missing Bearer challenge")
			}
		})
	}
	for _, known := range []bool{false, true} {
		var summary *ledgerclient.BulkImportSummary
		want := `{"error":"request timeout"}`
		if known {
			summary = &ledgerclient.BulkImportSummary{}
			want = `{"error":"request timeout","accepted":0,"rejected":0,"errors":[]}`
		}
		w := httptest.NewRecorder()
		bulkStopped(w, expired, nil, summary)
		checkResponse(t, w, 504, want)
	}
}
