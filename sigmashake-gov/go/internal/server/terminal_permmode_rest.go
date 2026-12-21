package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	permModeErrNotClaude  = "permission_mode_not_claude"
	permModeErrInvalid    = "invalid_permission_mode"
	permModeErrBody       = "invalid_body"
	permModeErrNoSession  = "session_not_found"
	permModeErrNotClaudeS = "not_claude_session"
	permModeErrNoConv     = "no_claude_conversation"
	permModeErrBusy       = "claude_busy"
	permModeErrFailed     = "permission_mode_failed"
)

const maxPermModeBody = 4 << 10

var terminalSetPermissionMode = func(s *terminal.Session, mode string) (bool, error) {
	return s.SetClaudePermissionMode(mode)
}

func (r *Router) registerTerminalPermissionMode() {
	r.mux.HandleFunc("PUT /api/terminal/sessions/{id}/permission-mode", r.handleTerminalPermissionModePut)
}

func permModeError(w http.ResponseWriter, status int, token string) {
	writeJSON(w, status, map[string]string{"error": token})
}

func writePermModeSetError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, terminal.ErrClaudePermissionModeInvalid):
		permModeError(w, http.StatusBadRequest, permModeErrInvalid)
	case errors.Is(err, terminal.ErrClaudeSwitchNotClaude):
		permModeError(w, http.StatusConflict, permModeErrNotClaudeS)
	case errors.Is(err, terminal.ErrClaudeSwitchNoSession):
		permModeError(w, http.StatusConflict, permModeErrNoConv)
	case errors.Is(err, terminal.ErrClaudeSwitchBusy),
		errors.Is(err, terminal.ErrClaudeNotExited),
		errors.Is(err, terminal.ErrClaudeBusy):
		permModeError(w, http.StatusConflict, permModeErrBusy)
	case claudeErrorKnown(err):
		writeClaudeAccountError(w, err)
	default:
		permModeError(w, http.StatusInternalServerError, permModeErrFailed)
	}
}

func (r *Router) handleTerminalPermissionModePut(w http.ResponseWriter, req *http.Request) {
	id := strings.TrimSpace(req.PathValue("id"))
	if id == "" {
		permModeError(w, http.StatusBadRequest, permModeErrBody)
		return
	}
	var body struct {
		Mode string `json:"mode"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, maxPermModeBody)).Decode(&body); err != nil {
		permModeError(w, http.StatusBadRequest, permModeErrBody)
		return
	}
	if !terminal.ValidClaudePermissionMode(body.Mode) {
		permModeError(w, http.StatusBadRequest, permModeErrInvalid)
		return
	}
	var sess *terminal.Session
	if r.termHub != nil {
		sess = r.termHub.Get(id)
	}
	if sess == nil {
		permModeError(w, http.StatusNotFound, permModeErrNoSession)
		return
	}
	restarted, err := terminalSetPermissionMode(sess, body.Mode)
	if err != nil {
		writePermModeSetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "mode": body.Mode, "restarted": restarted})
}
