package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const sessionAPIUsageBodyMax = 1024

const backendBusyText = "This window is busy switching. Try again in a moment."

var sessionAPIUsageStatusWait = 3 * time.Second

const sessionAPIUsageBodyMessage = "the body must be a JSON object with enabled set to true or false, an optional backend of anthropic or vertex, and an optional credential_id"

var switchToGeminiRun = func(ctx context.Context, s *terminal.Session, opts terminal.GeminiSwitchOpts) (terminal.GeminiSwitchResult, error) {
	return s.SwitchToGemini(ctx, opts)
}

var backendSwitchBusy = func(s *terminal.Session) bool { return s.BackendSwitchBusy() }

func (r *Router) registerTerminalSessionAPIUsage() {
	r.mux.HandleFunc("PUT /api/terminal/sessions/{id}/api-usage", r.handleTerminalSessionAPIUsagePut)
	r.registerTerminalContinueOnAPI()
}

type sessionAPIUsageReply struct {
	ID               string `json:"id"`
	Enabled          bool   `json:"enabled"`
	Effective        bool   `json:"effective"`
	AppliesOnRestart bool   `json:"applies_on_restart"`
	Reason           string `json:"reason"`
	Backend          string `json:"backend,omitempty"`
	Billing          string `json:"billing,omitempty"`
	Agent            string `json:"agent,omitempty"`
	CredentialID     string `json:"credential_id,omitempty"`
	CredentialLabel  string `json:"credential_label,omitempty"`
	Model            string `json:"model,omitempty"`
}

func backendSwitchStatus(code string) int {
	switch code {
	case terminal.ContinueCodeNotClaude:
		return http.StatusBadRequest
	case terminal.ContinueCodeFailed:
		return http.StatusInternalServerError
	}
	return http.StatusConflict
}

func validAPIUsageBackend(b *string) bool {
	return b == nil || *b == terminal.BackendAnthropic || *b == terminal.BackendVertex
}

func (r *Router) switchSessionToVertex(w http.ResponseWriter, req *http.Request, sess *terminal.Session, id string, credentialID string) {
	w.Header().Set("Cache-Control", "no-store")
	if sess.AgentSnapshot() == terminal.GeminiAgentID {
		if backendSwitchBusy(sess) {
			writeJSON(w, http.StatusConflict, map[string]any{"error": backendBusyText, "code": terminal.ContinueCodeBusy})
			return
		}
		sess.SetAPIUsage(true)
		_, label := sess.InferenceCredentialSnapshot()
		writeJSON(w, http.StatusOK, sessionAPIUsageReply{
			ID: id, Enabled: true, Effective: true, AppliesOnRestart: false, Reason: "vertex_already",
			Backend: terminal.BackendVertex, Agent: terminal.GeminiAgentID, CredentialLabel: label,
		})
		return
	}
	res, err := switchToGeminiRun(context.WithoutCancel(req.Context()), sess, terminal.GeminiSwitchOpts{ExpectedCredential: credentialID})
	if err != nil {
		code, msg := continueOnAPICode(err)
		writeJSON(w, backendSwitchStatus(code), map[string]any{"error": msg, "code": code})
		return
	}
	writeJSON(w, http.StatusOK, sessionAPIUsageReply{
		ID: id, Enabled: true, Effective: true, AppliesOnRestart: false, Reason: "vertex_started",
		Backend: terminal.BackendVertex, Agent: terminal.GeminiAgentID,
		CredentialID: res.CredentialID, CredentialLabel: res.CredentialLabel, Model: res.Model,
	})
}

func (r *Router) handleTerminalSessionAPIUsagePut(w http.ResponseWriter, req *http.Request) {
	id := strings.TrimSpace(req.PathValue("id"))
	var body struct {
		Enabled      *bool   `json:"enabled"`
		Backend      *string `json:"backend"`
		CredentialID string  `json:"credential_id"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, req.Body, sessionAPIUsageBodyMax))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || body.Enabled == nil || !validAPIUsageBackend(body.Backend) || (body.Backend != nil && !*body.Enabled) {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, sessionAPIUsageBodyMessage)
		return
	}
	var sess *terminal.Session
	if r.termHub != nil && id != "" {
		sess = r.termHub.Get(id)
	}
	if sess == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "session not found"})
		return
	}
	credentialID := strings.TrimSpace(body.CredentialID)
	if body.Backend != nil && *body.Backend == terminal.BackendVertex {
		r.switchSessionToVertex(w, req, sess, id, credentialID)
		return
	}
	if *body.Enabled && backendSwitchBusy(sess) {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusConflict, map[string]any{"error": backendBusyText, "code": terminal.ContinueCodeBusy})
		return
	}
	sess.SetAPIUsage(*body.Enabled)
	if !*body.Enabled && sess.AgentSnapshot() == terminal.GeminiAgentID {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, sessionAPIUsageReply{
			ID: id, Enabled: false, Effective: false, AppliesOnRestart: true, Reason: "gemini_on_vertex",
			Backend: terminal.BackendVertex, Agent: terminal.GeminiAgentID,
		})
		return
	}
	if *body.Enabled && sess.SubscriptionLimited() {
		res, err := continueOnAPIRun(context.WithoutCancel(req.Context()), sess, terminal.ContinueOpts{ExpectedCredential: credentialID})
		w.Header().Set("Cache-Control", "no-store")
		if err == nil {
			writeJSON(w, http.StatusOK, sessionAPIUsageReply{
				ID: id, Enabled: true, Effective: true, AppliesOnRestart: false, Reason: res.Reason,
				Backend: res.Backend, Billing: res.Billing,
			})
			return
		}
		code, _ := continueOnAPICode(err)
		writeJSON(w, http.StatusOK, sessionAPIUsageReply{
			ID: id, Enabled: true, Effective: false, AppliesOnRestart: true, Reason: code,
		})
		return
	}
	sctx, cancel := context.WithTimeout(req.Context(), sessionAPIUsageStatusWait)
	st := terminal.HybridWindowStatus(sctx, *body.Enabled)
	cancel()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, sessionAPIUsageReply{
		ID: id, Enabled: *body.Enabled, Effective: st.Effective, AppliesOnRestart: true, Reason: st.Reason,
	})
}
