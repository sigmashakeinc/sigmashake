package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/accept"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

type acceptHookAskEnvelope struct {
	Tool      string         `json:"tool"`
	SessionID string         `json:"session_id"`
	Input     map[string]any `json:"input"`
}

const acceptHookAskRowCap = db.AskHistoryKeep + 100

func acceptHookAskFrom(ar acceptAskRow) (accept.EgressAsk, bool) {
	a := accept.EgressAsk{ID: ar.id, RuleID: ar.ruleID, Message: ar.msg, Tool: ar.tool, At: time.Unix(ar.createdAt, 0)}
	var env acceptHookAskEnvelope
	if json.Unmarshal([]byte(ar.input), &env) != nil || ar.tool != "Bash" {
		return a, false
	}
	if masked, _ := env.Input["command_masked"].(bool); masked {
		return a, false
	}
	a.Command, _ = env.Input["command"].(string)
	a.Description, _ = env.Input["description"].(string)
	if strings.TrimSpace(a.Command) == "" {
		a.Command, a.Description = "", ""
		return a, false
	}
	if sid, ok := terminal.NormalizeResumeSessionID(strings.TrimSpace(env.SessionID)); ok {
		a.SessionID = sid
	}
	return a, true
}

type acceptHookAskRowMeta struct {
	row     acceptAskRow
	needsIn bool
}

func (r *Router) acceptHookAskRead(since, windowFrom, until time.Time, related func(message string) bool) ([]accept.EgressAsk, time.Time, bool) {
	if r.db == nil || r.db.SQLDB() == nil {
		return nil, time.Time{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), acceptRuleLookupTimeout)
	defer cancel()
	tx, err := r.db.SQLDB().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, time.Time{}, false
	}
	defer func() { _ = tx.Rollback() }()
	from, ok := acceptHookAskCompleteFrom(ctx, tx)
	if !ok {
		return nil, time.Time{}, false
	}
	metas, ok := acceptHookAskMetas(ctx, tx, since, windowFrom, until, related)
	if !ok {
		return nil, time.Time{}, false
	}
	out := make([]accept.EgressAsk, 0, len(metas))
	for _, m := range metas {
		if m.needsIn {
			if tx.QueryRowContext(ctx, `SELECT input FROM pending_approvals WHERE id = ?`, m.row.id).Scan(&m.row.input) != nil {
				return nil, time.Time{}, false
			}
		}
		a, _ := acceptHookAskFrom(m.row)
		out = append(out, a)
	}
	return out, from, true
}

func acceptHookAskMetas(ctx context.Context, tx *sql.Tx, since, windowFrom, until time.Time, related func(string) bool) ([]acceptHookAskRowMeta, bool) {
	rows, err := tx.QueryContext(ctx,
		`SELECT id, tool, CASE WHEN created_at >= ? THEN input END, rule_id, rule_message, created_at FROM pending_approvals
		 WHERE decision = 'ask' AND substr(id, 1, 4) = 'ask_' AND tool = 'Bash' AND created_at BETWEEN ? AND ?
		 ORDER BY created_at DESC LIMIT ?`, windowFrom.Unix()-1, since.Unix()-1, until.Unix()+1, acceptHookAskRowCap+1)
	if err != nil {
		return nil, false
	}
	defer rows.Close()
	var out []acceptHookAskRowMeta
	scanned := 0
	for rows.Next() {
		var ar acceptAskRow
		var in sql.NullString
		if rows.Scan(&ar.id, &ar.tool, &in, &ar.ruleID, &ar.msg, &ar.createdAt) != nil {
			return nil, false
		}
		if scanned++; scanned > acceptHookAskRowCap {
			return nil, false
		}
		ar.input = in.String
		m := acceptHookAskRowMeta{row: ar}
		if !in.Valid {
			if related != nil && !related(ar.msg) {
				continue
			}
			m.needsIn = true
		}
		out = append(out, m)
	}
	if rows.Err() != nil {
		return nil, false
	}
	return out, true
}

func acceptHookAskCompleteFrom(ctx context.Context, tx *sql.Tx) (time.Time, bool) {
	var oldest sql.NullInt64
	if tx.QueryRowContext(ctx, `SELECT MIN(created_at) FROM pending_approvals WHERE decision = 'ask'`).Scan(&oldest) != nil || !oldest.Valid {
		return time.Time{}, false
	}
	return time.Unix(oldest.Int64+1, 0), true
}
