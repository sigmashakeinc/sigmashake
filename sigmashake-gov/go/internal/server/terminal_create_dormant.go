package server

import (
	"errors"
	"net/http"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const errCodeTermMaxDormantSessions = "SSG-TERM-0016"

func (r *Router) handleTerminalCreateDormant(w http.ResponseWriter, body terminalCreateRequest, creq *terminal.CreateRequest) {
	if !validateCreateDormant(w, body) {
		return
	}
	applyCreateDefaults(&body)
	sess, err := r.termHub.CreateDormantEnv(body.Title, body.Cols, body.Rows, body.Shell, body.Cwd, body.Govern, body.Env, body.WorkspaceID)
	if errors.Is(err, terminal.ErrMaxDormantSessions) {
		writeTerminalError(w, http.StatusConflict, errCodeTermMaxDormantSessions, err.Error())
		return
	}
	if err != nil {
		writeCreateSpawnError(w, err, body.WorkspaceID)
		return
	}
	r.termHub.StampSessionWorkspace(sess.ID, r.createStampWorkspace(body.WorkspaceID))
	if !r.settleCreateRequest(w, creq, sess) {
		return
	}
	writeJSON(w, http.StatusCreated, buildCreateResponse(sess, terminalCreateLaunchPlan{}, nil, ""))
}

func dormantRefusedFieldSet(body terminalCreateRequest) bool {
	if body.ResumeSessionID != nil {
		return true
	}
	if body.Ultracode {
		return true
	}
	for _, v := range []string{body.Agent, body.Model, body.Prompt, body.ClaudeAccount, body.AcceptTrustFor, body.PermissionMode} {
		if v != "" {
			return true
		}
	}
	return false
}

func validateCreateDormant(w http.ResponseWriter, body terminalCreateRequest) bool {
	if dormantRefusedFieldSet(body) {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody,
			`"dormant" cannot be combined with "agent", "model", "prompt", "claudeAccount", "resumeSessionId", "acceptTrustFor", "permissionMode" or "ultracode"`)
		return false
	}
	if body.Cwd == "" {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidCwd, `"dormant" requires a "cwd"`)
		return false
	}
	if err := validateTerminalCwd(body.Cwd); err != nil {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidCwd, err.Error())
		return false
	}
	if err := terminal.ValidateShellPref(body.Shell); err != nil {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, err.Error())
		return false
	}
	return true
}

func dormantCreateCwd(sess *terminal.Session) string {
	if !sess.IsDormant() {
		return ""
	}
	return sess.Cwd()
}
