package server

import (
	"net/http"
	"time"
)

func (r *Router) registerBudget() {
	r.mux.HandleFunc("GET /api/json/budget", r.handleGetBudget)
	r.mux.HandleFunc("POST /api/json/budget", r.handlePostBudget)
}

func (r *Router) budgetComputeSnapshotForResponse(cfg budgetConfig, nowMs int64) (*budgetSnapshot, string) {
	if r.db == nil {
		return nil, "cost ledger database unavailable"
	}
	budgetEnsureLedger(r.db)
	sqlDB := r.db.SQLDB()
	if sqlDB == nil {
		return nil, "cost ledger database unavailable"
	}
	clients := budgetClientsSince(sqlDB, budgetStartOfMonthSec(nowMs))
	snap := budgetComputeSnapshot(sqlDB, cfg, nowMs, clients)
	return &snap, ""
}

func (r *Router) handleGetBudget(w http.ResponseWriter, _ *http.Request) {
	cfg := budgetReadConfig()
	now := time.Now().UnixMilli()

	snap, reason := r.budgetComputeSnapshotForResponse(cfg, now)
	if snap == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"config":   cfg,
			"snapshot": nil,
			"error":    reason,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"config":   cfg,
		"snapshot": snap,
	})
}

func (r *Router) handlePostBudget(w http.ResponseWriter, req *http.Request) {
	var raw any
	if err := readJSONBody(req, &raw); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		writeError(w, http.StatusBadRequest, "Body must be an object")
		return
	}

	current := budgetReadConfig()

	merged := map[string]any{}
	if v, present := obj["mode"]; present {
		merged["mode"] = v
	} else {
		merged["mode"] = current.Mode
	}
	if v, present := obj["warnAtPct"]; present {
		merged["warnAtPct"] = v
	} else {
		merged["warnAtPct"] = current.WarnAtPct
	}
	if v, present := obj["global"]; present {
		merged["global"] = v
	} else {
		merged["global"] = budgetCapsToMap(current.Global)
	}
	if v, present := obj["perClient"]; present {
		merged["perClient"] = v
	} else {
		merged["perClient"] = budgetPerClientToMap(current.PerClient)
	}
	merged["updatedAt"] = float64(time.Now().UnixMilli())

	config := budgetSanitizeConfig(merged)

	if err := budgetWriteConfig(config); err != nil {
		writeError(w, http.StatusInternalServerError,
			"Failed to persist budget policy: "+err.Error())
		return
	}

	r.hub.Broadcast("budget-changed", nil)

	now := time.Now().UnixMilli()
	snap, _ := r.budgetComputeSnapshotForResponse(config, now)

	writeJSON(w, http.StatusOK, map[string]any{
		"config":   config,
		"snapshot": snap,
	})
}

func budgetCapsToMap(c budgetCaps) map[string]any {
	m := map[string]any{}
	budgetPutUsdCaps(m, c)
	budgetPutCallCaps(m, c)
	return m
}

func budgetPutUsdCaps(m map[string]any, c budgetCaps) {
	if c.SessionUsd != nil {
		m["sessionUsd"] = *c.SessionUsd
	}
	if c.HourlyUsd != nil {
		m["hourlyUsd"] = *c.HourlyUsd
	}
	if c.DailyUsd != nil {
		m["dailyUsd"] = *c.DailyUsd
	}
	if c.WeeklyUsd != nil {
		m["weeklyUsd"] = *c.WeeklyUsd
	}
	if c.MonthlyUsd != nil {
		m["monthlyUsd"] = *c.MonthlyUsd
	}
}

func budgetPutCallCaps(m map[string]any, c budgetCaps) {
	if c.SessionCalls != nil {
		m["sessionCalls"] = float64(*c.SessionCalls)
	}
	if c.HourlyCalls != nil {
		m["hourlyCalls"] = float64(*c.HourlyCalls)
	}
	if c.DailyCalls != nil {
		m["dailyCalls"] = float64(*c.DailyCalls)
	}
	if c.WeeklyCalls != nil {
		m["weeklyCalls"] = float64(*c.WeeklyCalls)
	}
	if c.MonthlyCalls != nil {
		m["monthlyCalls"] = float64(*c.MonthlyCalls)
	}
}

func budgetPerClientToMap(per map[string]budgetCaps) map[string]any {
	m := map[string]any{}
	for k, v := range per {
		m[k] = budgetCapsToMap(v)
	}
	return m
}
