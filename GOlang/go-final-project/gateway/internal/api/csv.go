package api

import (
	"io"
	"net/http"
)

func (h *handler) csv(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	switch r.Method {
	case http.MethodGet:
		data, err := h.store.ExportCSV(ctx)
		if rpcFailed(w, ctx, err) {
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="transactions.csv"`)
		w.Write(data)
	case http.MethodPost:
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
		if err != nil {
			writeError(w, 400, "cannot read CSV (maximum 1 MiB)")
			return
		}
		summary, err := h.store.ImportCSV(ctx, data)
		if rpcFailed(w, ctx, err) {
			return
		}
		writeJSON(w, 200, importResponse(*summary))
	default:
		methodNotAllowed(w, "GET, POST")
	}
}
