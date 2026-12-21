package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/sigmashakeinc/ssg-go/internal/accept"
	"github.com/sigmashakeinc/ssg-go/internal/db"
)

const attentionDecideAuditTool = "terminal.attention_decide"

const (
	remoteIOSOrigin        = "remote-ios"
	remoteDeviceHeader     = "X-SigmaShake-Device"
	remoteDeviceLabelRunes = 32
)

var attentionDecideMu sync.Mutex

func remoteDeviceLabel(raw string) string {
	var b strings.Builder
	n := 0
	for _, ch := range raw {
		if n >= remoteDeviceLabelRunes {
			break
		}
		if unicode.IsLetter(ch) || unicode.IsDigit(ch) || ch == ' ' || ch == '.' || ch == '_' || ch == '-' {
			b.WriteRune(ch)
			n++
		}
	}
	return strings.TrimSpace(b.String())
}

func remoteDeviceOrigin(req *http.Request) string {
	if label := remoteDeviceLabel(req.Header.Get(remoteDeviceHeader)); label != "" {
		return remoteIOSOrigin + ":" + label
	}
	return remoteIOSOrigin
}

func attentionRefuse(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]any{"error": code, "code": code})
}

func (r *Router) attentionKnownID(id string) bool {
	if id == "" || r.termHub == nil {
		return false
	}
	return id == attentionHostID || r.termHub.Get(id) != nil
}

func attentionMissingRow(w http.ResponseWriter, id string) {
	if id == attentionHostID {
		attentionRefuse(w, http.StatusConflict, "stale_attention")
		return
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"error": "session not found"})
}

func attentionFindRow(rows []attentionRow, id string) *attentionRow {
	for i := range rows {
		if rows[i].id == id {
			return &rows[i]
		}
	}
	return nil
}

func attentionDecideRefusal(row *attentionRow, key string) (int, string) {
	if key == "" || key != row.verdict.key {
		return http.StatusConflict, "stale_attention"
	}
	if row.verdict.reason != reasonSSGAsk || row.ask == nil || !row.ask.Actionable {
		return http.StatusUnprocessableEntity, "not_actionable"
	}
	return 0, ""
}

func attentionDecidedBy(req *http.Request) string {
	if isRemoteListenerRequest(req) {
		return approvalsSanitizeDecidedBy(remoteDeviceOrigin(req))
	}
	if id, ok := namedPrincipalID(req); ok {
		return id
	}
	return "dashboard"
}

func (r *Router) handleTerminalAttentionDecide(w http.ResponseWriter, req *http.Request) {
	id := strings.TrimSpace(req.PathValue("id"))
	if !r.attentionKnownID(id) {
		attentionMissingRow(w, "")
		return
	}
	var body struct {
		AttentionKey string `json:"attentionKey"`
		Decision     string `json:"decision"`
	}
	if !acceptReadBody(w, req, &body) {
		return
	}
	if body.Decision != "allow" && body.Decision != "block" {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, "decision must be allow or block")
		return
	}

	attentionDecideMu.Lock()
	defer attentionDecideMu.Unlock()
	rows, _ := r.attentionRows(attentionNow())
	row := attentionFindRow(rows, id)
	if row == nil {
		attentionMissingRow(w, id)
		return
	}
	if status, code := attentionDecideRefusal(row, body.AttentionKey); status != 0 {
		attentionRefuse(w, status, code)
		return
	}
	p, ok := r.store.ClaimPending(row.ask.ID)
	if !ok {
		attentionRefuse(w, http.StatusConflict, "stale_attention")
		return
	}
	decidedBy := attentionDecidedBy(req)
	r.approvalsResolve(req.Context(), p.ID, p, body.Decision, decidedBy)
	r.attentionDecideAudit(req, id, p, body.AttentionKey, body.Decision, decidedBy)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "decision": body.Decision, "decidedBy": decidedBy})
}

type attentionDecideRow struct {
	SessionID    string `json:"session_id,omitempty"`
	AskID        string `json:"ask_id"`
	AttentionKey string `json:"attention_key"`
	Tool         string `json:"tool"`
	RuleID       string `json:"rule_id,omitempty"`
	Decision     string `json:"decision"`
	DecidedBy    string `json:"decided_by"`
	RemoteAddr   string `json:"remote_addr"`
}

func (r *Router) attentionDecideAudit(req *http.Request, sessionID string, p *PendingApproval, key, decision, decidedBy string) {
	if r.db == nil {
		return
	}
	row := attentionDecideRow{
		AskID: p.ID, AttentionKey: key, Tool: attentionClean(p.Tool, attentionLabelMax), RuleID: attentionClean(p.RuleID, attentionLabelMax*2),
		Decision: decision, DecidedBy: decidedBy, RemoteAddr: req.RemoteAddr,
	}
	if sessionID != attentionHostID {
		row.SessionID = sessionID
	}
	input, _ := json.Marshal(row)
	zero := int64(0)
	source, client := "daemon", "ssg-attention-decide"
	entry := db.AuditEntry{
		ID: randomUUID(), Tool: attentionDecideAuditTool, Input: string(input), Decision: decision,
		Timestamp: time.Now().Unix(), DurationNS: &zero, RulesEvaluated: &zero, Source: &source, Client: &client,
	}
	if row.SessionID != "" {
		entry.SessionID = &row.SessionID
	}
	if host := acceptPeerHost(req.RemoteAddr); host != "" {
		entry.ClientIP = &host
	}
	if err := r.db.LogAudit(context.Background(), entry); err != nil {
		acceptLogf("[terminal/attention] decide audit: ask=%s decided_by=%s: write failed: %v", p.ID, decidedBy, err)
	}
}

func noteRemoteAnswerOrigin(req *http.Request, sessionID string) func() {
	if !isRemoteListenerRequest(req) {
		return func() {}
	}
	return accept.NoteAnswerOrigin(sessionID, approvalsSanitizeDecidedBy(remoteDeviceOrigin(req)))
}
