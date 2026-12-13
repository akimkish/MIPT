package api

import (
	"net/http"
	"time"
)

// reportSummary проверяет включительные границы периода и возвращает суммы по категориям.
func (h *handler) reportSummary(w http.ResponseWriter, r *http.Request) {
	const layout = "2006-01-02"
	query := r.URL.Query()
	from, to := query.Get("from"), query.Get("to")
	start, err := time.Parse(layout, from)
	if err != nil {
		writeError(w, http.StatusBadRequest, "from is required and must be a date in YYYY-MM-DD format")
		return
	}
	end, err := time.Parse(layout, to)
	if err != nil {
		writeError(w, http.StatusBadRequest, "to is required and must be a date in YYYY-MM-DD format")
		return
	}
	if start.After(end) {
		writeError(w, http.StatusBadRequest, "from must be on or before to")
		return
	}
	report, err := h.store.GetReportTotals(r.Context(), from, to)
	if requestStopped(w, r.Context(), err) {
		return
	}
	if err != nil {
		writeLedgerError(w, err)
		return
	}
	if report == nil {
		report = map[string]int64{}
	}
	writeJSON(w, http.StatusOK, report)
}
