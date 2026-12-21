package server

import (
	"net/http"
	"time"
)

func (r *Router) registerCountersJSON() {
	r.mux.HandleFunc("GET /api/json/counters", r.handleCountersJSON)
}

func countersJSONMidnightSec() int64 {
	now := time.Now()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	return midnight.Unix()
}

func (r *Router) handleCountersJSON(w http.ResponseWriter, req *http.Request) {
	zero := map[string]any{
		"evals_today":   int64(0),
		"blocked_today": int64(0),
		"asked_today":   int64(0),
		"total_evals":   int64(0),
	}
	if r.db == nil || r.db.SQLDB() == nil {
		writeJSON(w, http.StatusOK, zero)
		return
	}

	midnightSec := countersJSONMidnightSec()
	sqlDB := r.db.SQLDB()
	ctx := req.Context()

	var evalsToday, blockedToday, askedToday int64
	_ = sqlDB.QueryRowContext(ctx,
		`SELECT
			COUNT(*),
			SUM(CASE WHEN decision = 'block' THEN 1 ELSE 0 END),
			SUM(CASE WHEN decision = 'ask'   THEN 1 ELSE 0 END)
		 FROM audit_log WHERE timestamp >= ?`,
		midnightSec,
	).Scan(&evalsToday, &blockedToday, &askedToday)

	var totalEvals int64
	_ = sqlDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_log").Scan(&totalEvals)

	writeJSON(w, http.StatusOK, map[string]any{
		"evals_today":   evalsToday,
		"blocked_today": blockedToday,
		"asked_today":   askedToday,
		"total_evals":   totalEvals,
	})
}
