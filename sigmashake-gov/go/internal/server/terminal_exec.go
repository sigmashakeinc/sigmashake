package server

import (
	"encoding/json"
	"net/http"
	"runtime"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

type terminalExecRequest struct {
	Command string `json:"command"`
	Cwd     string `json:"cwd"`
	Title   string `json:"title"`
	Draft   bool   `json:"draft"`
}

type terminalExecResponse struct {
	SessionID  string `json:"sessionId"`
	FocusEvent string `json:"focusEvent"`
}

type terminalExecEventPayload struct {
	SessionID string `json:"sessionId"`
	Command   string `json:"command"`
	Title     string `json:"title,omitempty"`
}

func (r *Router) handleTerminalExec(w http.ResponseWriter, req *http.Request) {
	body, ok := decodeTerminalExecBody(w, req)
	if !ok {
		return
	}
	if !validateTerminalExecBody(w, body) {
		return
	}

	sess, err := r.termHub.EnsureSharedExecSession()
	if err != nil {
		if isTermCapError(err) {
			writeTermCapRefusal(w, err, "could not start shared exec session: "+err.Error())
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": "could not start shared exec session: " + err.Error(),
		})
		return
	}

	if !injectTerminalExec(w, sess, body) {
		return
	}

	r.hub.Broadcast("terminal-exec", terminalExecEventPayload{
		SessionID: terminal.SharedExecSessionID,
		Command:   body.Command,
		Title:     body.Title,
	})

	writeJSON(w, http.StatusOK, terminalExecResponse{
		SessionID:  terminal.SharedExecSessionID,
		FocusEvent: "terminal-exec",
	})
}

func decodeTerminalExecBody(w http.ResponseWriter, req *http.Request) (terminalExecRequest, bool) {
	var body terminalExecRequest
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil && err.Error() != "EOF" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
		return body, false
	}

	body.Command = strings.TrimSpace(body.Command)
	if body.Command == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "command is required"})
		return body, false
	}
	body.Cwd = strings.TrimSpace(body.Cwd)
	body.Title = strings.TrimSpace(body.Title)
	return body, true
}

func validateTerminalExecBody(w http.ResponseWriter, body terminalExecRequest) bool {
	if i := cwdControlByte(body.Cwd); i >= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "cwd must not contain control characters",
		})
		return false
	}

	if body.Draft && terminal.ValidateDraft(body.Command) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "command must not contain control characters",
		})
		return false
	}
	return true
}

func injectTerminalExec(w http.ResponseWriter, sess *terminal.Session, body terminalExecRequest) bool {
	if body.Cwd != "" {
		if err := terminal.InjectCommand(sess, execCdLine(runtime.GOOS, body.Cwd)); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error": "cd inject failed: " + err.Error(),
			})
			return false
		}
	}

	var injErr error
	if body.Draft {
		injErr = terminal.InjectOperatorDraft(sess, body.Command)
	} else {
		injErr = terminal.InjectCommand(sess, body.Command)
	}
	if injErr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": "command inject failed: " + injErr.Error(),
		})
		return false
	}
	return true
}

func cwdControlByte(s string) int {
	return terminal.ControlIndex(s)
}

func execCdLine(goos, cwd string) string {
	if goos == "windows" {
		return "Set-Location -LiteralPath " + powershellEscape(cwd)
	}
	return "cd " + shellescape(cwd)
}

func shellescape(s string) string {
	if s == "" {
		return "''"
	}
	if runtime.GOOS == "windows" {
		return powershellEscape(s)
	}
	var b strings.Builder
	open := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\'' || c == '\\' {
			if open {
				b.WriteByte('\'')
				open = false
			}
			b.WriteByte('\\')
			b.WriteByte(c)
			continue
		}
		if !open {
			b.WriteByte('\'')
			open = true
		}
		b.WriteByte(c)
	}
	if open {
		b.WriteByte('\'')
	}
	return b.String()
}

func powershellEscape(s string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for _, r := range s {
		b.WriteRune(r)
		switch r {
		case '\'', '\u2018', '\u2019', '\u201A', '\u201B':
			b.WriteRune(r)
		}
	}
	b.WriteByte('\'')
	return b.String()
}
