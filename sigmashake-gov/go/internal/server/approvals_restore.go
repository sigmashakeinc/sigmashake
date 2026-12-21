package server

import (
	"database/sql"
	"encoding/json"
	"time"
)

const approvalsRestoreSkewSec = 60

func approvalsRestoreIDOK(id string) bool {
	if len(id) != 36 {
		return false
	}
	for _, c := range id {
		if c != '-' && (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func (r *Router) approvalsRestorePending() int {
	rows := r.approvalsRestorePendingQuery()
	if rows == nil {
		return 0
	}
	defer rows.Close()

	restored := 0
	for rows.Next() {
		if r.approvalsRestorePendingRow(rows) {
			restored++
		}
	}
	if restored > 0 && r.hub != nil {
		r.broadcastPendingChanged()
	}
	return restored
}

func (r *Router) approvalsRestorePendingQuery() *sql.Rows {
	if r.db == nil {
		return nil
	}
	sqlDB := r.db.SQLDB()
	if sqlDB == nil {
		return nil
	}
	now := time.Now().Unix()
	cutoff := now - approvalsPendingMaxAgeMs/1000
	latest := now + approvalsRestoreSkewSec
	rows, err := sqlDB.Query(
		`SELECT id, input, rule_id, rule_message, prompt, created_at
		   FROM pending_approvals
		  WHERE decision IS NULL AND resolved_at IS NULL AND created_at >= ? AND created_at <= ?
		  ORDER BY created_at DESC LIMIT ?`,
		cutoff, latest, approvalsPendingMaxSize)
	if err != nil {
		return nil
	}
	return rows
}

func (r *Router) approvalsRestorePendingRow(rows *sql.Rows) bool {
	var id, input, ruleID, ruleMsg string
	var prompt *string
	var createdAt int64
	if rows.Scan(&id, &input, &ruleID, &ruleMsg, &prompt, &createdAt) != nil {
		return false
	}
	if !approvalsRestoreIDOK(id) {
		return false
	}
	var tc approvalsToolCall
	if json.Unmarshal([]byte(input), &tc) != nil || tc.Tool == "" || tc.Input == nil {
		return false
	}
	if _, exists := r.store.GetPending(id); exists {
		return false
	}
	r.store.AddPending(&PendingApproval{
		ID:        id,
		Tool:      tc.Tool,
		Input:     tc.Input,
		RuleID:    ruleID,
		Message:   ruleMsg,
		Prompt:    prompt,
		CreatedAt: createdAt * 1000,
	})
	r.store.CreateDecisionChannel(id)
	return true
}
