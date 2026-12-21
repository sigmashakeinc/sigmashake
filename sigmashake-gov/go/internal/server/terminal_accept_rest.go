package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/accept"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const acceptAuditTool = "terminal.accept"

const maxAcceptBody = 4 << 10

const acceptStopWait = 5 * time.Second

func (r *Router) registerTerminalAccept() {
	r.mux.HandleFunc("GET /api/terminal/accept", r.handleTerminalAcceptGet)
	r.mux.HandleFunc("PUT /api/terminal/accept", r.handleTerminalAcceptPut)
	r.mux.HandleFunc("PUT /api/terminal/sessions/{id}/accept", r.handleTerminalSessionAcceptPut)
	r.registerTerminalAcceptAnswer()
}

func (r *Router) acceptStatus() accept.Status {
	if r.acceptEngine == nil {
		return accept.Status{
			Recent:      []accept.Event{},
			Sessions:    map[string]string{},
			JudgeSkips:  map[string]int{},
			JudgeStates: map[string]accept.JudgeState{},
		}
	}
	return r.acceptEngine.Status()
}

func (r *Router) handleTerminalAcceptGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, r.acceptStatus())
}

func acceptReadBody(w http.ResponseWriter, req *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, req.Body, maxAcceptBody))
	if err := dec.Decode(v); err != nil {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, "invalid JSON body")
		return false
	}
	return true
}

func (r *Router) handleTerminalAcceptPut(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if !acceptReadBody(w, req, &body) {
		return
	}
	if body.Enabled == nil {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, "enabled is required")
		return
	}
	if r.acceptEngine == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "auto-accept engine is not running"})
		return
	}
	if err := r.acceptSetEnabled(req, *body.Enabled); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "could not save the switch: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, r.acceptStatus())
}

type acceptSessionReply struct {
	accept.Status
	ID        string `json:"id"`
	Mode      string `json:"mode"`
	Effective bool   `json:"effective"`
}

func (r *Router) handleTerminalSessionAcceptPut(w http.ResponseWriter, req *http.Request) {
	id := strings.TrimSpace(req.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing session id"})
		return
	}
	var body struct {
		Mode string `json:"mode"`
	}
	if !acceptReadBody(w, req, &body) {
		return
	}
	if r.termHub == nil || r.termHub.Get(id) == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "session not found"})
		return
	}
	if r.acceptEngine == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "auto-accept engine is not running"})
		return
	}
	st := r.acceptEngine.Store()
	if err := r.acceptSetMode(req, id, body.Mode); err != nil {
		if errors.Is(err, accept.ErrBadMode) || errors.Is(err, accept.ErrBadSession) {
			writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, err.Error())
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "could not save the mode: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, acceptSessionReply{
		Status:    r.acceptStatus(),
		ID:        id,
		Mode:      st.Mode(id),
		Effective: st.Effective(id),
	})
}

func (r *Router) acceptAudit(ctx context.Context, e accept.Event) error {
	if r.db == nil {
		return nil
	}
	input, err := json.Marshal(e)
	if err != nil {
		return err
	}
	decision := "log"
	if e.Result == accept.ResultAccepted ||
		(e.Result == accept.ResultAnswered && (e.Kind == accept.KindBrainApprove || e.Kind == accept.KindBrainChoose)) {
		decision = "allow"
	}
	ts := e.At
	if ts.IsZero() {
		ts = time.Now()
	}
	zero := int64(0)
	source := "daemon"
	client := "ssg-accept"
	sid := e.SessionID
	entry := db.AuditEntry{
		ID:             randomUUID(),
		Tool:           acceptAuditTool,
		Input:          string(input),
		Decision:       decision,
		Timestamp:      ts.Unix(),
		DurationNS:     &zero,
		RulesEvaluated: &zero,
		Source:         &source,
		Client:         &client,
	}
	if sid != "" {
		entry.SessionID = &sid
	}
	return r.db.LogAudit(ctx, entry)
}

func (r *Router) acceptTargets() []accept.Target {
	if r.termHub == nil {
		return nil
	}
	sessions := r.termHub.List()
	out := make([]accept.Target, 0, len(sessions))
	for _, s := range sessions {
		out = append(out, s)
	}
	return out
}

func newAcceptJudge() *accept.ClaudeJudge {
	j := accept.NewClaudeJudge()
	j.Accounts, j.IsLimit = terminal.ClaudeJudgeConfigDirs, terminal.ClaudeLimitText
	return j
}

func (r *Router) acceptConfig(store *accept.Store) accept.Config {
	return accept.Config{
		Sessions:         r.acceptTargets,
		Judge:            newAcceptJudge(),
		Net:              accept.NetFromEnv(os.Getenv),
		KnownHookMessage: r.acceptKnownHookMessage,
		RecentEgressAsk:  r.acceptRecentEgressAsk,
		HookAskRead:      r.acceptHookAskRead,
		Audit:            r.acceptAudit,
		Store:            store,
		SeenFile:         accept.SeenPathFor(store),
		InstallRoot:      ppb7FindMonorepoRoot,
		AccountEmails:    terminal.ConfiguredClaudeEmails,
		OnJudgeDown:      acceptJudgeDown,
		OnJudgeUp:        acceptJudgeUp,
	}
}

func (r *Router) startAccept(store *accept.Store) (stop func()) {
	stopAlerts := startAcceptAlerts()
	stopFloodAlerts := startAuthFloodAlerts(r)
	r.acceptEngine = accept.New(r.acceptConfig(store))
	eng := r.acceptEngine
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		eng.Run(ctx)
	}()
	return func() {
		cancel()
		defer stopAlerts()
		defer stopFloodAlerts()
		select {
		case <-done:
		case <-time.After(acceptStopWait):
		}
	}
}
