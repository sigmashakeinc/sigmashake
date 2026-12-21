package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"sync"

	"github.com/sigmashakeinc/ssg-go/internal/emergency"
	"github.com/sigmashakeinc/ssg-go/internal/secretmask"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	bangCacheMax  = 64
	bangAuditRows = 200
)

var (
	terminalBangTranscript = func(s *terminal.Session) string { return s.ClaudeTranscriptPath() }
	terminalBangPrompt     = terminal.ClaudeBangPromptState
	terminalBangParse      = parseBangTurn
)

type bangResponse struct {
	SessionID string                    `json:"sessionId"`
	Agent     string                    `json:"agent"`
	Supported bool                      `json:"supported"`
	TurnID    string                    `json:"turnId"`
	Items     []bangItem                `json:"items"`
	Rejected  int                       `json:"rejected"`
	Omitted   int                       `json:"omitted"`
	TurnEnded bool                      `json:"turnEnded"`
	BashReply bool                      `json:"bashReply"`
	Prompt    terminal.ClaudeBangPrompt `json:"prompt"`
}

func (r *Router) registerTerminalBangCommands() {
	r.mux.HandleFunc("GET /api/terminal/sessions/{id}/bang-commands", r.handleTerminalBangCommands)
}

func (r *Router) handleTerminalBangCommands(w http.ResponseWriter, req *http.Request) {
	id := req.PathValue("id")
	sess := r.termHub.Get(id)
	if sess == nil {
		writeTerminalError(w, http.StatusNotFound, errCodeTermNotFound, "session not found")
		return
	}
	resp := bangResponse{SessionID: id, Agent: sess.AgentSnapshot(), Items: []bangItem{}}
	if resp.Agent == "claude" {
		r.fillBangResponse(req.Context(), sess, &resp)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, resp)
}

func (r *Router) fillBangResponse(ctx context.Context, sess *terminal.Session, resp *bangResponse) {
	path := terminalBangTranscript(sess)
	if path == "" {
		return
	}
	turn, ok := bangTurnOf(path)
	if !ok {
		return
	}
	resp.Supported = true
	resp.TurnID = turn.ID
	resp.Rejected = turn.Rejected
	resp.Omitted = turn.Omitted
	resp.Prompt = terminalBangPrompt(sess)
	resp.TurnEnded, resp.BashReply = turn.Ended, turn.BashReply
	if !turn.Ended {
		resp.Prompt.Ready = false
		resp.Prompt.FaintGuardMs = 0
	}
	resp.Items = append(resp.Items, turn.Items...)
	if turn.ID == "" || turn.StartedAt.IsZero() {
		return
	}
	rows := bangBlockedRows(ctx, r.auditReadDB(ctx), sess.AgentSessionIDSnapshot(), turn.StartedAt.Unix())
	for i := range resp.Items {
		resp.Items[i].RuleID = bangRuleFor(rows, resp.Items[i].Command)
	}
}

type bangCacheKey struct {
	path string
	size int64
	mod  int64
}

var bangCache = struct {
	mu sync.Mutex
	m  map[bangCacheKey]bangTurn
}{m: map[bangCacheKey]bangTurn{}}

func bangTurnOf(path string) (bangTurn, bool) {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return bangTurn{}, false
	}
	key := bangCacheKey{path: path, size: fi.Size(), mod: fi.ModTime().UnixNano()}
	bangCache.mu.Lock()
	turn, hit := bangCache.m[key]
	bangCache.mu.Unlock()
	if hit {
		return turn, true
	}
	data, _, ok := new(emergency.Tail).Read(path)
	if !ok {
		return bangTurn{}, false
	}
	turn = terminalBangParse(data)
	gate := bangGateOf(data)
	turn.Ended, turn.BashReply = gate.turnEnded(), gate.replyToBash()
	bangCache.mu.Lock()
	if len(bangCache.m) >= bangCacheMax {
		clear(bangCache.m)
	}
	bangCache.m[key] = turn
	bangCache.mu.Unlock()
	return turn, true
}

type bangRow struct {
	ruleID string
	norm   string
}

func bangBlockedRows(ctx context.Context, sqlDB *sql.DB, sid string, since int64) []bangRow {
	if sqlDB == nil || sid == "" {
		return nil
	}
	rows, err := sqlDB.QueryContext(ctx,
		`SELECT input, rule_id FROM audit_log
		 WHERE session_id = ? AND tool = 'Bash' AND decision IN ('block', 'force') AND timestamp >= ?
		 ORDER BY timestamp DESC, rowid DESC LIMIT ?`, sid, since, bangAuditRows)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	var out []bangRow
	for rows.Next() {
		var input, ruleID sql.NullString
		if rows.Scan(&input, &ruleID) != nil {
			continue
		}
		if row, ok := bangRowOf(input.String, ruleID.String); ok {
			out = append(out, row)
		}
	}
	return out
}

func bangRowOf(input, ruleID string) (bangRow, bool) {
	var in struct {
		Command string `json:"command"`
	}
	if json.Unmarshal([]byte(input), &in) != nil || in.Command == "" {
		return bangRow{}, false
	}
	return bangRow{ruleID: ruleID, norm: bangNormalize(secretmask.Mask(in.Command))}, true
}

func bangRuleFor(rows []bangRow, command string) string {
	want := bangNormalize(secretmask.Mask(command))
	for _, row := range rows {
		if row.norm != "" && row.norm == want {
			return row.ruleID
		}
	}
	return ""
}
