package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const continueOnAPIBodyMax = 4096

var continueOnAPIRun = func(ctx context.Context, s *terminal.Session, opts terminal.ContinueOpts) (terminal.ContinueOnAPIResult, error) {
	return s.ContinueOnAPI(ctx, opts)
}

func (r *Router) registerTerminalContinueOnAPI() {
	r.mux.HandleFunc("POST /api/terminal/sessions/{id}/continue-on-api", r.handleTerminalContinueOnAPI)
}

func continueOnAPIStatus(code string) int {
	switch code {
	case terminal.ContinueCodeNotClaude, terminal.ContinueCodeNoConversation:
		return http.StatusBadRequest
	case terminal.ContinueCodeFailed:
		return http.StatusInternalServerError
	}
	return http.StatusConflict
}

func continueOnAPICode(err error) (code, msg string) {
	var ce *terminal.ContinueOnAPIError
	if errors.As(err, &ce) {
		return ce.Code, ce.Msg
	}
	return terminal.ContinueCodeFailed, "Claude could not continue on the API."
}

func (r *Router) handleTerminalContinueOnAPI(w http.ResponseWriter, req *http.Request) {
	id := strings.TrimSpace(req.PathValue("id"))
	var sess *terminal.Session
	if r.termHub != nil && id != "" {
		sess = r.termHub.Get(id)
	}
	if sess == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "session not found"})
		return
	}
	var body struct {
		CredentialID string `json:"credential_id"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, req.Body, continueOnAPIBodyMax))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		var tooBig *http.MaxBytesError
		code := http.StatusBadRequest
		if errors.As(err, &tooBig) {
			code = http.StatusRequestEntityTooLarge
		}
		writeJSON(w, code, map[string]any{"error": "The body must be empty or a JSON object with credential_id."})
		return
	}
	res, err := continueOnAPIRun(context.WithoutCancel(req.Context()), sess, terminal.ContinueOpts{
		ApproveDeclinedKey: true,
		ExpectedCredential: strings.TrimSpace(body.CredentialID),
	})
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		code, msg := continueOnAPICode(err)
		writeJSON(w, continueOnAPIStatus(code), map[string]any{"error": msg, "code": code})
		return
	}
	writeJSON(w, http.StatusOK, res)
}
