package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const claudeStateMaxBody = 64 << 10

var claudeStateBeforeApply func(pane string)

const claudeErrHookKey = "claude_hook_key_invalid"

func (r *Router) registerTerminalClaudeState() {
	r.mux.HandleFunc("POST /api/terminal/claude-state", r.handleClaudeStatePost)
	r.mux.HandleFunc("GET /api/terminal/claude-state", r.handleClaudeStateList)
}

func (r *Router) handleClaudeStatePost(w http.ResponseWriter, req *http.Request) {
	ev, ok := claudeStateDecode(w, req)
	if !ok {
		return
	}
	pane := strings.TrimSpace(ev.Pane)
	if pane == "" {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermMissingID, "missing pane id")
		return
	}
	if !terminal.ClaudeHookKeyValid(pane, req.Header.Get(terminal.ClaudeHookKeyHeader)) {
		writeTerminalError(w, http.StatusForbidden, claudeErrHookKey, "invalid pane key")
		return
	}
	sess := r.termHub.Get(pane)
	if sess == nil {
		writeTerminalError(w, http.StatusNotFound, errCodeTermNotFound, "session not found")
		return
	}
	if sess.AgentSnapshot() != "claude" {
		writeTerminalError(w, http.StatusBadRequest, claudeErrNotClaude, "session does not run Claude Code")
		return
	}
	ev.Pane = pane
	if claudeStateBeforeApply != nil {
		claudeStateBeforeApply(pane)
	}
	applied, cronDropped, err := terminal.ApplyClaudeHookEventProved(ev)
	if r.termHub.Get(pane) == nil {
		terminal.ForgetClaudeHookState(pane)
		writeTerminalError(w, http.StatusNotFound, errCodeTermNotFound, "session not found")
		return
	}
	r.claudeStateNoteApplied(sess, ev, applied, cronDropped, err)
	switch {
	case errors.Is(err, terminal.ErrClaudeHookSessionMismatch):
		writeTerminalError(w, http.StatusConflict, claudeErrInvalidBody, "event is for another conversation")
	case err != nil:
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, "invalid claude hook event")
	default:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "applied": applied})
	}
}

func claudeStateDecode(w http.ResponseWriter, req *http.Request) (terminal.ClaudeHookEvent, bool) {
	req.Body = http.MaxBytesReader(w, req.Body, claudeStateMaxBody)
	var ev terminal.ClaudeHookEvent
	dec := json.NewDecoder(req.Body)
	if err := dec.Decode(&ev); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeTerminalError(w, http.StatusRequestEntityTooLarge, claudeErrBodyTooLarge, "request body too large")
			return ev, false
		}
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, "invalid JSON body")
		return ev, false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, "invalid JSON body: unexpected trailing data")
		return ev, false
	}
	return ev, true
}

func (r *Router) claudeStateNoteApplied(sess *terminal.Session, ev terminal.ClaudeHookEvent, applied, cronDropped bool, err error) {
	if err != nil {
		return
	}
	if cronDropped {
		r.termHub.PersistClaudeHookNow()
	}
	sess.NoteClaudeHookEvent(ev, applied)
}

func (r *Router) handleClaudeStateList(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled": terminal.ClaudeStateModEnabled(),
		"panes":   terminal.ClaudeHookStates(),
	})
}
