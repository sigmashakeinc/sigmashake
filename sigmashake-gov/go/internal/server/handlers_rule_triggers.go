package server

import (
	"database/sql"
	"math"
	"net/http"
	"strconv"
	"time"
)

const (
	ruleTriggersDefaultLimit = 30
	ruleTriggersMinLimit     = 1
	ruleTriggersMaxLimit     = 100

	ruleTriggersInputMaxLen = 200
)

type ruleTriggerRow struct {
	ID             string   `json:"id"`
	Timestamp      int64    `json:"timestamp"`
	Tool           string   `json:"tool"`
	Input          string   `json:"input"`
	RuleID         *string  `json:"ruleId"`
	Decision       string   `json:"decision"`
	DurationMs     *float64 `json:"durationMs"`
	RulesEvaluated *int64   `json:"rulesEvaluated"`
}

type ruleTriggersResponse struct {
	Rows          []ruleTriggerRow `json:"rows"`
	EvalsLast60s  int64            `json:"evalsLast60s"`
	EvalsLastHour int64            `json:"evalsLastHour"`
	GeneratedAt   int64            `json:"generatedAt"`
}

func (r *Router) registerRuleTriggers() {
	r.mux.HandleFunc("GET /api/json/rule-triggers/recent", r.handleRuleTriggersRecent)
}

func (r *Router) handleRuleTriggersRecent(w http.ResponseWriter, req *http.Request) {
	now := time.Now().Unix()

	empty := ruleTriggersResponse{
		Rows:          []ruleTriggerRow{},
		EvalsLast60s:  0,
		EvalsLastHour: 0,
		GeneratedAt:   now,
	}

	sqlDB, ok := r.rulesReadDB(req.Context())
	if !ok {
		writeJSON(w, http.StatusOK, empty)
		return
	}

	limit := ruleTriggersClampLimit(req.URL.Query().Get("limit"))

	ctx := req.Context()

	rowSQL := `SELECT id, timestamp, tool, input, rule_id, decision,
	                  COALESCE(duration_ns, duration_ms * 1000000) AS dur_ns,
	                  rules_evaluated
	           FROM audit_log
	           ORDER BY timestamp DESC
	           LIMIT ?`

	rows, err := sqlDB.QueryContext(ctx, rowSQL, limit)
	if err != nil {
		writeJSON(w, http.StatusOK, empty)
		return
	}

	scanned := ruleTriggersScanRows(rows, limit)

	since60s := now - 60
	sinceHour := now - 3600
	countSQL := `SELECT COUNT(*) FROM audit_log WHERE timestamp >= ?`

	var evalsLast60s, evalsLastHour int64
	_ = sqlDB.QueryRowContext(ctx, countSQL, since60s).Scan(&evalsLast60s)
	_ = sqlDB.QueryRowContext(ctx, countSQL, sinceHour).Scan(&evalsLastHour)

	out := make([]ruleTriggerRow, 0, len(scanned))
	for _, ra := range scanned {
		out = append(out, ruleTriggersBuildRow(ra))
	}

	writeJSON(w, http.StatusOK, ruleTriggersResponse{
		Rows:          out,
		EvalsLast60s:  evalsLast60s,
		EvalsLastHour: evalsLastHour,
		GeneratedAt:   now,
	})
}

type ruleTriggersRawRow struct {
	id             string
	timestamp      int64
	tool           string
	input          sql.NullString
	ruleID         sql.NullString
	decision       string
	durNS          sql.NullInt64
	rulesEvaluated sql.NullInt64
}

func ruleTriggersScanRows(rows *sql.Rows, limit int) []ruleTriggersRawRow {
	scanned := make([]ruleTriggersRawRow, 0, limit)
	for rows.Next() {
		var ra ruleTriggersRawRow
		if err := rows.Scan(
			&ra.id, &ra.timestamp, &ra.tool, &ra.input,
			&ra.ruleID, &ra.decision, &ra.durNS, &ra.rulesEvaluated,
		); err != nil {
			continue
		}
		scanned = append(scanned, ra)
	}
	_ = rows.Close()
	return scanned
}

func ruleTriggersBuildRow(ra ruleTriggersRawRow) ruleTriggerRow {
	inputStr := ""
	if ra.input.Valid {
		inputStr = ra.input.String
		if len(inputStr) > ruleTriggersInputMaxLen {
			inputStr = inputStr[:ruleTriggersInputMaxLen]
		}
	}

	var ruleID *string
	if ra.ruleID.Valid {
		v := ra.ruleID.String
		ruleID = &v
	}

	var durationMs *float64
	if ra.durNS.Valid {
		ms := math.Round((float64(ra.durNS.Int64)/1e6)*100) / 100
		durationMs = &ms
	}

	var rulesEvaluated *int64
	if ra.rulesEvaluated.Valid {
		v := ra.rulesEvaluated.Int64
		rulesEvaluated = &v
	}

	return ruleTriggerRow{
		ID:             ra.id,
		Timestamp:      ra.timestamp,
		Tool:           ra.tool,
		Input:          inputStr,
		RuleID:         ruleID,
		Decision:       ra.decision,
		DurationMs:     durationMs,
		RulesEvaluated: rulesEvaluated,
	}
}

func ruleTriggersClampLimit(raw string) int {
	if raw == "" {
		return ruleTriggersDefaultLimit
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return ruleTriggersDefaultLimit
	}
	if n < ruleTriggersMinLimit {
		return ruleTriggersMinLimit
	}
	if n > ruleTriggersMaxLimit {
		return ruleTriggersMaxLimit
	}
	return n
}
