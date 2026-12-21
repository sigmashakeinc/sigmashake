package server

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/accept"
)

const acceptAskRowCap = 500

type acceptAskEnvelope struct {
	Tool  string         `json:"tool"`
	Input map[string]any `json:"input"`
}

func acceptEgressAskFrom(id, tool, input, ruleID, message string, createdAt int64) (accept.EgressAsk, bool) {
	var env acceptAskEnvelope
	if json.Unmarshal([]byte(input), &env) != nil {
		return accept.EgressAsk{}, false
	}
	a := accept.EgressAsk{ID: id, RuleID: ruleID, Message: message, Tool: tool, At: time.Unix(createdAt, 0)}
	switch tool {
	case "Bash":
		a.Command, _ = env.Input["command"].(string)
	case "WebFetch":
		a.URL, _ = env.Input["url"].(string)
	}
	if strings.TrimSpace(a.Command+a.URL) == "" {
		return accept.EgressAsk{}, false
	}
	return a, true
}

func (r *Router) acceptRecentEgressAsk(now time.Time) []accept.EgressAsk {
	if r.db == nil || r.db.SQLDB() == nil {
		return nil
	}
	raw, ok := r.acceptAskRows(now)
	if !ok {
		return nil
	}
	var out []accept.EgressAsk
	var ruleMsgs map[string]string
	for _, ar := range raw {
		if strings.TrimSpace(ar.msg) == "" {
			if ruleMsgs == nil {
				ruleMsgs = r.acceptEgressRuleMessages()
			}
			ar.msg = ruleMsgs[ar.ruleID]
		}
		if a, ok := acceptEgressAskFrom(ar.id, ar.tool, ar.input, ar.ruleID, ar.msg, ar.createdAt); ok {
			out = append(out, a)
		}
	}
	return out
}

type acceptAskRow struct {
	id, tool, input, ruleID, msg string
	createdAt                    int64
}

func (r *Router) acceptAskRows(now time.Time) (raw []acceptAskRow, ok bool) {
	since := now.Add(-accept.EgressAskWindow).Unix()
	ids := make([]string, 0, len(acceptEgressRuleIDs))
	for id := range acceptEgressRuleIDs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	args := []any{since}
	for _, id := range ids {
		args = append(args, id)
	}
	args = append(args, acceptAskRowCap+1)
	ctx, cancel := context.WithTimeout(context.Background(), acceptRuleLookupTimeout)
	defer cancel()
	rows, err := r.db.SQLDB().QueryContext(ctx,
		`SELECT id, tool, input, rule_id, rule_message, created_at FROM pending_approvals
		 WHERE decision = 'ask' AND substr(id, 1, 4) = 'ask_' AND created_at >= ?
		   AND rule_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)
		 ORDER BY created_at DESC LIMIT ?`, args...)
	if err != nil {
		return nil, false
	}
	defer rows.Close()
	for rows.Next() {
		var ar acceptAskRow
		if rows.Scan(&ar.id, &ar.tool, &ar.input, &ar.ruleID, &ar.msg, &ar.createdAt) != nil {
			return nil, false
		}
		if raw = append(raw, ar); len(raw) > acceptAskRowCap {
			return nil, false
		}
	}
	return raw, rows.Err() == nil
}

func (r *Router) acceptEgressRuleMessages() map[string]string {
	out := map[string]string{}
	ctx, cancel := context.WithTimeout(context.Background(), acceptRuleLookupTimeout)
	defer cancel()
	rules, err := r.db.ListRules(ctx)
	if err != nil {
		return out
	}
	for _, ru := range rules {
		if ru.Enabled != 0 && acceptEgressRuleIDs[ru.ID] && strings.EqualFold(strings.TrimSpace(ru.Decision), "ask") {
			out[ru.ID] = ru.Message
		}
	}
	return out
}
