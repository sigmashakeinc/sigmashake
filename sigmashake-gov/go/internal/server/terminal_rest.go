package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/chatbridge"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
	"github.com/sigmashakeinc/ssg-go/internal/tokenstore"
)

const (
	errCodeTermMaxLiveSessions = "SSG-TERM-0001"
	errCodeTermCreateFailed    = "SSG-TERM-0002"
	errCodeTermInvalidBody     = "SSG-TERM-0003"
	errCodeTermNotFound        = "SSG-TERM-0004"
	errCodeTermMissingID       = "SSG-TERM-0005"

	errCodeTermInvalidPrompt    = "SSG-TERM-0006"
	errCodeTermInvalidCwd       = "SSG-TERM-0007"
	errCodeTermPromptTooLarge   = "SSG-TERM-0008"
	errCodeTermUngovernedLaunch = "SSG-TERM-0009"
)

const termSpawnFailedPrefix = "session spawn failed: "

func isTermCapError(err error) bool {
	return errors.Is(err, terminal.ErrMaxLiveSessions) || errors.Is(err, terminal.ErrLowMemory)
}

func writeTermCapRefusal(w http.ResponseWriter, err error, msg string) {
	body := map[string]any{"error": msg, "code": errCodeTermMaxLiveSessions}
	if d, ok := terminal.CapRefusalOf(err); ok {
		body["limit"] = d.Limit
		body["live"] = d.Live
		body["max"] = d.Max
		switch d.Limit {
		case terminal.CapLimitMemory:
			body["freeGiB"] = math.Round(d.FreeGiB*10) / 10
		case terminal.CapLimitWorkspace:
			body["workspaceId"] = d.WorkspaceID
		}
	}
	writeJSON(w, http.StatusConflict, body)
}

func writeTerminalError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": msg, "code": code})
}

func (r *Router) registerTerminal() {
	r.mux.HandleFunc("GET /api/terminal/sessions", r.handleTerminalList)
	r.mux.HandleFunc("GET /api/terminal/watchdog", r.handleTerminalWatchdog)
	r.mux.HandleFunc("GET /api/terminal/gate-state", r.handleTerminalGateState)
	r.mux.HandleFunc("GET /api/terminal/home", r.handleTerminalHome)
	r.registerTerminalSwitches()
	r.mux.HandleFunc("POST /api/terminal/sessions", r.handleTerminalCreate)
	r.mux.HandleFunc("POST /api/terminal/sessions/cancel-create", r.handleTerminalCreateCancel)
	r.mux.HandleFunc("DELETE /api/terminal/sessions/{id}", r.handleTerminalKill)
	r.mux.HandleFunc("POST /api/terminal/purge", r.handleTerminalPurge)
	r.mux.HandleFunc("PATCH /api/terminal/sessions/{id}", r.handleTerminalSessionRename)
	r.mux.HandleFunc("GET /api/terminal/sessions/{id}/preview", r.handleTerminalPreview)
	r.mux.HandleFunc("POST /api/terminal/sessions/{id}/drop", r.handleTerminalDrop)
	r.mux.HandleFunc("POST /api/terminal/sessions/{id}/ask", r.handleTerminalAsk)
	r.mux.HandleFunc("GET /api/terminal/sessions/{id}", r.handleTerminalSessionState)

	r.mux.HandleFunc("POST /api/terminal/sessions/{id}/restore", r.handleTerminalRestoreSession)
	r.mux.HandleFunc("POST /api/terminal/sessions/restore", r.handleTerminalRestoreAll)
	r.mux.HandleFunc("POST /api/terminal/sessions/{id}/failover", r.handleTerminalFailover)
	r.mux.HandleFunc("GET /api/terminal/restore-policy", r.handleTerminalRestorePolicyGet)
	r.mux.HandleFunc("PUT /api/terminal/restore-policy", r.handleTerminalRestorePolicyPut)

	r.registerTerminalClaudeAccounts()
	r.registerTerminalInference()
	r.registerVertexTest()
	r.registerTerminalPermissionMode()

	r.registerTerminalClaudeState()

	r.registerTerminalBangCommands()

	r.registerDecisions()

	r.registerTerminalBrain()

	r.registerTerminalEmergency()

	r.registerTerminalHostStatus()
	r.registerTerminalLiveTestSlots()
	r.registerTerminalDevSpeed()
	r.registerTerminalScion()
	r.registerLivePreview()

	r.mux.HandleFunc("GET /api/terminal/agents", r.handleTerminalAgents)
	r.mux.HandleFunc("POST /api/terminal/agents/resolve", r.handleTerminalAgentResolve)

	r.mux.HandleFunc("GET /api/terminal/metrics", r.handleTerminalMetrics)
	r.mux.HandleFunc("GET /api/terminal/prefs", r.handleTerminalPrefsGet)
	r.mux.HandleFunc("PUT /api/terminal/prefs", r.handleTerminalPrefsPut)
	r.mux.HandleFunc("GET /api/terminal/completion-sound", r.handleTerminalCompletionSound)

	r.mux.HandleFunc("GET /api/terminal/workspaces/{id}/export", r.handleTerminalWorkspaceExport)
	r.mux.HandleFunc("POST /api/terminal/workspaces/import", r.handleTerminalWorkspaceImport)
	r.mux.HandleFunc("GET /api/terminal/workspaces/{id}", r.handleTerminalWorkspaceGet)
	r.mux.HandleFunc("PUT /api/terminal/workspaces/{id}", r.handleTerminalWorkspacePut)
	r.mux.HandleFunc("PUT /api/terminal/workspaces/{id}/activate", r.handleTerminalWorkspaceActivate)
	r.mux.HandleFunc("DELETE /api/terminal/workspaces/{id}", r.handleTerminalWorkspaceDelete)
	r.mux.HandleFunc("GET /api/terminal/workspaces", r.handleTerminalWorkspaceList)
	r.mux.HandleFunc("PATCH /api/terminal/workspaces/{id}", r.handleTerminalWorkspaceSetDir)
	r.mux.HandleFunc("GET /api/terminal/dirs", r.terminalDirsHandler())
	r.mux.HandleFunc("POST /api/terminal/workspaces", r.handleTerminalWorkspaceCreate)

	r.mux.HandleFunc("GET /api/terminal/layout/project", r.handleProjectLayoutGet)
	r.mux.HandleFunc("PUT /api/terminal/layout/project", r.handleProjectLayoutPut)
	r.mux.HandleFunc("POST /api/terminal/layout/project/apply", r.handleProjectLayoutApply)
	r.mux.HandleFunc("GET /api/terminal/host", r.handleTerminalHost)

	r.mux.HandleFunc("GET /api/terminal/hosts", r.handleTerminalHosts)
	r.mux.HandleFunc("GET /api/terminal/peers/{peer}/connect", r.handleTerminalPeerConnect)

	r.registerTerminalRemote()

	r.mux.HandleFunc("POST /api/terminal/exec", r.handleTerminalExec)

	r.registerTerminalClipboard()

	r.registerTerminalGit()
	r.registerTerminalChat()

	r.registerRemotePulse()
	r.registerTerminalAttention()
	r.registerRemoteSettings()
	r.registerRemotePush()

	r.mux.HandleFunc("GET /api/terminal/connect", r.handleTerminalWS)
}

type terminalSessionJSON struct { //goperf:ignore GP001 wire key order
	ID                 string                      `json:"id"`
	Title              string                      `json:"title"`
	Cols               uint16                      `json:"cols"`
	Rows               uint16                      `json:"rows"`
	Cwd                string                      `json:"cwd"`
	Agent              string                      `json:"agent"`
	Created            time.Time                   `json:"created"`
	Updated            time.Time                   `json:"updated"`
	Dormant            bool                        `json:"dormant"`
	Project            string                      `json:"project,omitempty"`
	ProjectSource      string                      `json:"projectSource,omitempty"`
	ProjectDir         string                      `json:"projectDir,omitempty"`
	PreviewOf          string                      `json:"previewOf,omitempty"`
	Prompt             string                      `json:"prompt,omitempty"`
	WorkspaceID        string                      `json:"workspaceId,omitempty"`
	OwnerWorkspaceID   string                      `json:"ownerWorkspaceId"`
	Shown              bool                        `json:"shown"`
	AgentSessionID     string                      `json:"agentSessionId,omitempty"`
	OS                 string                      `json:"os,omitempty"`
	Host               string                      `json:"host,omitempty"`
	Recovering         bool                        `json:"recovering,omitempty"`
	AgentResumed       *bool                       `json:"agentResumed,omitempty"`
	Restorable         bool                        `json:"restorable,omitempty"`
	RestorableReason   string                      `json:"restorableReason,omitempty"`
	ClaudeExited       *terminalClaudeExitedJSON   `json:"claudeExited,omitempty"`
	QuotaKind          string                      `json:"quotaKind,omitempty"`
	QuotaAttempted     []string                    `json:"quotaAttempted,omitempty"`
	QuotaPeers         []terminalQuotaPeerJSON     `json:"quotaPeers,omitempty"`
	LiveAgent          string                      `json:"liveAgent,omitempty"`
	Governed           bool                        `json:"governed"`
	ClaudeAccount      string                      `json:"claudeAccount,omitempty"`
	ClaudeAccountLabel string                      `json:"claudeAccountLabel,omitempty"`
	AutoFailover       bool                        `json:"autoFailover"`
	AgentOrigin        string                      `json:"agentOrigin,omitempty"`
	ClaudeFailover     *terminalClaudeFailoverJSON `json:"claudeFailover,omitempty"`
	Bridge             *terminalBridgeJSON         `json:"bridge,omitempty"`
	HookFresh          bool                        `json:"hookFresh,omitempty"`
	HookBusy           bool                        `json:"hookBusy,omitempty"`
	HookBgTasks        int                         `json:"hookBgTasks,omitempty"`
	HookCrons          *int                        `json:"hookCrons,omitempty"`
	HookCronsKnown     bool                        `json:"hookCronsKnown,omitempty"`
	HookLastEventAt    int64                       `json:"hookLastEventAt,omitempty"`
	ClaudeTurnDoneSeq  uint64                      `json:"claude_turn_done_seq"`
	PermissionMode     string                      `json:"permissionMode"`
	Ultracode          bool                        `json:"ultracode,omitempty"`
	APIUsage           bool                        `json:"apiUsage"`
	InferenceBackend   string                      `json:"inferenceBackend"`
	InferenceModel     string                      `json:"inferenceModel,omitempty"`
	InferenceCred      string                      `json:"inferenceCredential,omitempty"`
	InferenceBilling   string                      `json:"inferenceBilling,omitempty"`
	Branch             *string                     `json:"branch"`
	ContextPct         *float64                    `json:"contextPct"`
	Emergency          bool                        `json:"emergency"`
	EmergencySince     *string                     `json:"emergencySince"`
	Paused             bool                        `json:"paused"`
	DisplayTitle       string                      `json:"displayTitle,omitempty"`
	ScrollRev          string                      `json:"scrollRev,omitempty"`
}

type terminalBridgeJSON struct {
	State string `json:"state"`
}

type terminalSessionsEnvelope struct {
	Sessions        []terminalSessionJSON `json:"sessions"`
	SessionsRev     int64                 `json:"sessionsRev"`
	Epoch           string                `json:"epoch"`
	ProjectActivity projectActivity       `json:"projectActivity"`
}

var terminalSessionsEpoch = strconv.FormatInt(time.Now().UnixNano(), 10)

type terminalQuotaPeerJSON struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Available bool   `json:"available"`
}

func (r *Router) handleTerminalList(w http.ResponseWriter, req *http.Request) {
	if !r.factoryScopeGateAllows(w, req) {
		return
	}
	q := req.URL.Query()
	output, envelope := q.Get("output") == "1", q.Get("envelope") == "1"
	if q.Get("view") == "slim" {
		r.writeTerminalListSlim(w, req, output, envelope)
		return
	}
	rows, rev := r.listTerminalSessionsRev()
	if isFactoryScopeRequest(req, r.ownerAuthAt(r.now())) {
		dropRowPrompts(rows)
	}
	w.Header().Set("X-Sessions-Rev", strconv.FormatInt(rev, 10))
	if output {
		r.fillSessionScrollRev(rows)
	}
	if envelope {
		writeJSONTagged(w, req,
			terminalSessionsEnvelope{Sessions: rows, SessionsRev: rev, Epoch: terminalSessionsEpoch,
				ProjectActivity: r.projectActivityFor(req)},
			terminalListTagBody)
		return
	}
	writeJSONTagged(w, req, rows, terminalListTagBody)
}

const terminalContextPctBucket = 5

func (r *Router) fillSessionScrollRev(rows []terminalSessionJSON) {
	for i := range rows {
		if rows[i].Dormant {
			continue
		}
		if s := r.termHub.Get(rows[i].ID); s != nil {
			if rev, ok := s.ScrollRev(); ok {
				rows[i].ScrollRev = rev
			}
		}
	}
}

func (r *Router) listTerminalSessionsJSON() []terminalSessionJSON {
	rows, _ := r.listTerminalSessionsRev()
	return rows
}

func (r *Router) listTerminalSessionsRev() ([]terminalSessionJSON, int64) {
	bridge, bridgeRev := r.chatbridge.bridgeView()
	rev := r.termHub.Rev() + bridgeRev
	sessions := r.termHub.List()

	owner := r.termHub.OwnerResolver()
	cwdByID := make(map[string]string)
	for _, wm := range r.termHub.Workspaces() {
		if ws, ok := r.termHub.Workspace(wm.ID); ok {
			for _, sm := range ws.Sessions {
				cwdByID[sm.ID] = sm.Cwd
			}
		}
	}

	statuses := lazyAgentStatuses()
	labels := map[string]string{}
	shown := r.termHub.ShownSessionIDs()
	titles := r.termHub.DisplayTitles()
	projectOK := true
	out := make([]terminalSessionJSON, 0, len(sessions))
	for _, s := range sessions {
		dormant := s.IsDormant()
		row := terminalSessionJSON{
			ID:             s.ID,
			Title:          s.TitleSnapshot(),
			Cols:           s.Cols,
			Rows:           s.Rows,
			Cwd:            cwdByID[s.ID],
			Agent:          s.AgentSnapshot(),
			Created:        s.Created,
			Updated:        s.Activity(),
			Dormant:        dormant,
			Prompt:         s.PromptSnapshot(),
			WorkspaceID:    r.termHub.WorkspaceIDForSession(s.ID),
			Shown:          shown[s.ID],
			DisplayTitle:   rowDisplayTitle(titles, s.ID),
			AgentSessionID: s.AgentSessionIDSnapshot(),
			OS:             s.OS,
			Host:           s.Host,
			Recovering:     s.Recovering(),
			AgentResumed:   s.AgentResumed(),
			LiveAgent:      s.LiveAgent(),
			Governed:       s.Governed(),
			PermissionMode: s.ClaudePermissionMode(),
			Ultracode:      s.ClaudeUltracodeSnapshot(),
			APIUsage:       s.APIUsageSnapshot(),
		}
		row.OwnerWorkspaceID = owner(terminal.SessionMeta{ID: s.ID, Cwd: row.Cwd})
		fillSessionInferenceBackend(&row, s)
		row.InferenceBilling = s.InferenceBillingSnapshot()
		fillSessionQuotaJSON(&row, s, statuses)
		fillSessionRestorableJSON(&row, s)
		fillSessionClaudeJSON(&row, s, labels)
		row.Branch = terminalBranch(row.Cwd)
		liveCwd := sync.OnceValue(s.Cwd)
		if projectOK {
			fillSessionProject(&row, liveCwd)
		}
		fillSessionLivePreview(&row, s.PreviewOf(), projectOK, liveCwd)
		row.Bridge = sessionRowBridge(bridge[s.ID], dormant, s.Recovering())
		out = append(out, row)
	}
	fillSessionContextPctMemo(out)
	r.emergencyRT().fillRows(out)
	return out, rev
}

const terminalContextPctBudget = 300 * time.Millisecond

var terminalContextPct = func(ctx context.Context, ids []string) (map[string]float64, error) {
	return tokenstore.Default.SessionContextPct(ctx, ids)
}

func fillSessionContextPct(rows []terminalSessionJSON) {
	ids, byID := contextPctTargets(rows)
	if len(ids) == 0 {
		return
	}
	pcts, err := lookupContextPct(ids)
	if err != nil {
		return
	}
	setContextPct(rows, byID, pcts)
}

func contextPctTargets(rows []terminalSessionJSON) ([]string, map[string][]int) {
	byID := map[string][]int{}
	var ids []string
	for i, row := range rows {
		if row.Agent != "claude" || row.AgentSessionID == "" || len(ids) >= tokenstore.SessionUsageMaxIDs {
			continue
		}
		if _, seen := byID[row.AgentSessionID]; !seen {
			ids = append(ids, row.AgentSessionID)
		}
		byID[row.AgentSessionID] = append(byID[row.AgentSessionID], i)
	}
	return ids, byID
}

func lookupContextPct(ids []string) (map[string]float64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), terminalContextPctBudget)
	defer cancel()
	return terminalContextPct(ctx, ids)
}

func setContextPct(rows []terminalSessionJSON, byID map[string][]int, pcts map[string]float64) {
	for id, pct := range pcts {
		for _, i := range byID[id] {
			p := pct
			rows[i].ContextPct = &p
		}
	}
}

func sessionRowBridge(state string, dormant, recovering bool) *terminalBridgeJSON {
	switch state {
	case chatbridge.BindingActive:
		return &terminalBridgeJSON{State: state}
	case chatbridge.BindingEnded:
		if dormant || recovering {
			return nil
		}
		return &terminalBridgeJSON{State: state}
	}
	return nil
}

func (r *Router) cwdForSession(id string) string {
	wsID := r.termHub.WorkspaceIDForSession(id)
	if wsID == "" {
		return ""
	}
	ws, ok := r.termHub.Workspace(wsID)
	if !ok {
		return ""
	}
	for _, sm := range ws.Sessions {
		if sm.ID == id {
			return sm.Cwd
		}
	}
	return ""
}

func (r *Router) sessionJSONFor(s *terminal.Session) terminalSessionJSON {
	dormant := s.IsDormant()
	row := terminalSessionJSON{
		ID:             s.ID,
		Title:          s.TitleSnapshot(),
		Cols:           s.Cols,
		Rows:           s.Rows,
		Cwd:            r.cwdForSession(s.ID),
		Agent:          s.AgentSnapshot(),
		Created:        s.Created,
		Updated:        s.Activity(),
		Dormant:        dormant,
		Prompt:         s.PromptSnapshot(),
		WorkspaceID:    r.termHub.WorkspaceIDForSession(s.ID),
		Shown:          r.termHub.ShownSessionIDs()[s.ID],
		AgentSessionID: s.AgentSessionIDSnapshot(),
		OS:             s.OS,
		Host:           s.Host,
		Recovering:     s.Recovering(),
		AgentResumed:   s.AgentResumed(),
		LiveAgent:      s.LiveAgent(),
		Governed:       s.Governed(),
		PermissionMode: s.ClaudePermissionMode(),
		Ultracode:      s.ClaudeUltracodeSnapshot(),
		APIUsage:       s.APIUsageSnapshot(),
	}
	row.OwnerWorkspaceID = r.termHub.OwnerWorkspace(terminal.SessionMeta{ID: s.ID, Cwd: row.Cwd})
	fillSessionInferenceBackend(&row, s)
	row.InferenceBilling = s.InferenceBillingSnapshot()
	fillSessionQuotaJSON(&row, s, lazyAgentStatuses())
	fillSessionRestorableJSON(&row, s)
	fillSessionClaudeJSON(&row, s, map[string]string{})
	row.Branch = terminalBranch(row.Cwd)
	fillSessionLivePreview(&row, s.PreviewOf(), true, s.Cwd)
	one := []terminalSessionJSON{row}
	fillSessionContextPct(one)
	r.emergencyRT().fillRows(one)
	return one[0]
}

func fillSessionQuotaJSON(row *terminalSessionJSON, s *terminal.Session, statuses func() []terminal.AgentStatus) {
	kind, attempted, from, guard := s.QuotaRowSnapshot()
	if kind == terminal.QuotaNone {
		return
	}
	row.QuotaKind = string(kind)
	if len(attempted) > 0 {
		row.QuotaAttempted = attempted
	}
	if s.CrossCLIFailoverRefused() {
		return
	}
	peers := terminal.QuotaPeersRemaining(from, guard, statuses())
	if len(peers) == 0 {
		return
	}
	row.QuotaPeers = make([]terminalQuotaPeerJSON, 0, len(peers))
	for _, st := range peers {
		row.QuotaPeers = append(row.QuotaPeers, terminalQuotaPeerJSON{
			ID:        st.Agent.ID,
			Label:     st.Agent.Label,
			Available: st.Available,
		})
	}
}

type terminalCreateRequest struct { //goperf:ignore GP001 wire key order
	Title           string            `json:"title"`
	Cols            uint16            `json:"cols"`
	Rows            uint16            `json:"rows"`
	Agent           string            `json:"agent"`
	Shell           string            `json:"shell"`
	Govern          *bool             `json:"govern,omitempty"`
	WorkspaceID     string            `json:"workspaceId,omitempty"`
	ClaudeAccount   string            `json:"claudeAccount,omitempty"`
	Prompt          string            `json:"prompt,omitempty"`
	Cwd             string            `json:"cwd,omitempty"`
	ResumeSessionID *string           `json:"resumeSessionId,omitempty"`
	Fork            bool              `json:"fork,omitempty"`
	AcceptTrustFor  string            `json:"acceptTrustFor,omitempty"`
	PermissionMode  string            `json:"permissionMode,omitempty"`
	Ultracode       bool              `json:"ultracode,omitempty"`
	Dormant         bool              `json:"dormant,omitempty"`
	RequestID       *string           `json:"requestId,omitempty"`
	Model           string            `json:"model,omitempty"`
	CloseOnDone     *bool             `json:"closeOnDone,omitempty"`
	Env             map[string]string `json:"env,omitempty"`
}

var terminalStartTrustWatch = terminal.StartClaudeTrustWatch

func (r *Router) factoryScopeGateAllows(w http.ResponseWriter, req *http.Request) bool {
	if !isFactoryScopeRequest(req, r.ownerAuthAt(r.now())) {
		return true
	}
	return true
}

func isFactoryScopeRequest(req *http.Request, owner ownerAuth) bool {
	return requestPluginPrincipal(req, owner).Scope == browserPluginScopeFactory
}

func dropRowPrompts(rows []terminalSessionJSON) {
	for i := range rows {
		rows[i].Prompt = ""
	}
}

func (r *Router) handleTerminalCreate(w http.ResponseWriter, req *http.Request) {
	if !r.factoryScopeGateAllows(w, req) {
		return
	}

	body, ok := r.readCreateBody(w, req)
	if !ok {
		return
	}
	if r.openrigCreateRefused(w, req, body) {
		return
	}

	creq, ok := r.beginCreateRequest(w, body.RequestID)
	if !ok {
		return
	}
	defer creq.End()

	if body.Dormant {
		r.handleTerminalCreateDormant(w, body, creq)
		return
	}

	_, ok = r.checkCreateFields(w, req, body)
	if !ok {
		return
	}

	applyCreateDefaults(&body)

	launchPlan, ok := validateCreatePlan(w, body)
	if !ok {
		return
	}

	claudeAcct, claudeAcctID, ok := r.resolveCreateAccountFor(w, req, body)
	if !ok {
		return
	}

	sess, err := r.spawnCreateSession(body, claudeAcctID, launchPlan.resumeID)
	if err != nil {
		writeCreateSpawnError(w, err, body.WorkspaceID)
		return
	}

	r.finishCreate(w, creq, sess, body, launchPlan, claudeAcct, claudeAcctID)
}

func (r *Router) finishCreate(w http.ResponseWriter, creq *terminal.CreateRequest, sess *terminal.Session, body terminalCreateRequest, launchPlan terminalCreateLaunchPlan, claudeAcct *terminal.ClaudeAccount, claudeAcctID string) {
	if !r.settleCreateRequest(w, creq, sess) {
		return
	}

	body, launchPlan = applyCreateNewSessionDefaults(sess, body, launchPlan)

	sess.NoteClaudePermissionMode(launchPlan.permissionMode)
	sess.NoteClaudeModel(launchPlan.model)
	launchPlan = applyCreateUltracode(sess, body, launchPlan)
	sess.NoteCloseOnDone(createCloseOnDone(body))

	sess.NotePrompt(launchPlan.prompt)

	if !r.typeCreateLaunch(w, sess, launchPlan, claudeAcct, func() { startCreateTrustWatch(sess, body) }) {
		return
	}
	r.livePreviewKick()
	writeJSON(w, http.StatusCreated, buildCreateResponse(sess, launchPlan, claudeAcct, claudeAcctID))
}

func createCloseOnDone(body terminalCreateRequest) bool {
	if body.Agent != "claude" || body.Prompt == "" {
		return false
	}
	return body.CloseOnDone == nil || *body.CloseOnDone
}

func startCreateTrustWatch(sess *terminal.Session, body terminalCreateRequest) {
	if body.AcceptTrustFor != "" {
		terminalStartTrustWatch(sess, body.AcceptTrustFor)
	}
}

func (r *Router) readCreateBody(w http.ResponseWriter, req *http.Request) (terminalCreateRequest, bool) {
	body, ok := decodeCreateBody(w, req)
	if ok && body.WorkspaceID != "" && r.termHub.WorkspaceDeleted(body.WorkspaceID) {
		writeWorkspaceDeleted(w, body.WorkspaceID)
		return body, false
	}
	return body, ok && checkCreateModel(w, body) && checkCreateEnv(w, body)
}

func checkCreateEnv(w http.ResponseWriter, body terminalCreateRequest) bool {
	if _, err := terminal.ValidateCreateEnv(body.Env); err != nil {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, err.Error())
		return false
	}
	return true
}

func decodeCreateBody(w http.ResponseWriter, req *http.Request) (terminalCreateRequest, bool) {
	var body terminalCreateRequest
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil && err.Error() != "EOF" {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, "invalid JSON body")
		return body, false
	}
	if !validRequestIDField(body.RequestID) {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidRequestID, "requestId must be 8 to 128 characters of A-Z a-z 0-9 _ -")
		return body, false
	}
	return body, true
}

func applyCreateDefaults(body *terminalCreateRequest) {
	if body.Cols == 0 {
		body.Cols = 80
	}
	if body.Rows == 0 {
		body.Rows = 24
	}
	if body.Title == "" {
		body.Title = "terminal"
	}
}

func validateCreateTrustScope(w http.ResponseWriter, body terminalCreateRequest) bool {
	if err := terminal.ValidateClaudeTrustAccept(body.Agent, body.Cwd, body.AcceptTrustFor); err != nil {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidPrompt, err.Error())
		return false
	}
	return true
}

func validateCreatePlan(w http.ResponseWriter, body terminalCreateRequest) (terminalCreateLaunchPlan, bool) {
	plan, ok := validateCreateLaunch(w, body)
	if !ok || !validateCreateTrustScope(w, body) {
		return plan, false
	}
	plan.resumeID, ok = validateResumeSessionID(w, body)
	plan.permissionMode = body.PermissionMode
	plan.fork = body.Fork
	plan.model = body.Model
	plan.agent = plan.agent.WithModel(body.Model)
	return plan, ok && validateCreateFork(w, body)
}

func validateCreateFork(w http.ResponseWriter, body terminalCreateRequest) bool {
	switch {
	case !body.Fork:
		return true
	case body.ResumeSessionID == nil:
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, `"fork" requires "resumeSessionId"`)
	default:
		return true
	}
	return false
}

func (r *Router) checkCreateFields(w http.ResponseWriter, _ *http.Request, body terminalCreateRequest) (string, bool) {
	mode, ok := checkCreatePermissionMode(w, body)
	if !ok || !checkCreateUltracode(w, body) {
		return "", false
	}
	return mode, true
}

const ultracodeErrNotClaude = "ultracode_not_claude"

func checkCreateUltracode(w http.ResponseWriter, body terminalCreateRequest) bool {
	if !body.Ultracode {
		return true
	}
	if body.Agent != "claude" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": ultracodeErrNotClaude})
		return false
	}
	return true
}

func applyCreateNewSessionDefaults(sess *terminal.Session, body terminalCreateRequest, plan terminalCreateLaunchPlan) (terminalCreateRequest, terminalCreateLaunchPlan) {
	if plan.resumeID != "" || sess.AgentSnapshot() != "claude" {
		return body, plan
	}
	d := terminal.NewSessionDefaultsFor("claude")
	plan.newDefaults = d
	plan.permissionMode = d.EffectiveMode(plan.permissionMode)
	sess.NoteClaudeSkipPermissionsEnv(d.SkipPermissionsEnv)
	if d.Ultracode {
		body.Ultracode = true
	}
	return body, plan
}

func applyCreateUltracode(sess *terminal.Session, body terminalCreateRequest, plan terminalCreateLaunchPlan) terminalCreateLaunchPlan {
	if !body.Ultracode {
		return plan
	}
	path, err := terminal.EnsureClaudeUltracodeSettings()
	if err != nil {
		log.Printf("[terminal/create] session %s: ultracode flag not typed: %v", sess.ID, err)
		return plan
	}
	sess.NoteClaudeUltracode(true)
	plan.settingsPath = path
	plan.agent = plan.agent.WithClaudeSettings(terminal.RunningShellFamily(sess.ShellPref, runtime.GOOS), path)
	return plan
}

const (
	modelErrNotClaude = "model_not_claude"
	modelErrInvalid   = "invalid model"
)

func checkCreateModel(w http.ResponseWriter, body terminalCreateRequest) bool {
	if body.Model == "" {
		return true
	}
	if body.Agent != "claude" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": modelErrNotClaude})
		return false
	}
	if !terminal.ValidClaudeModel(body.Model) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": modelErrInvalid})
		return false
	}
	return true
}

func checkCreatePermissionMode(w http.ResponseWriter, body terminalCreateRequest) (string, bool) {
	mode := body.PermissionMode
	if mode == "" {
		return "", true
	}
	if body.Agent != "claude" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": permModeErrNotClaude})
		return "", false
	}
	if !terminal.ValidClaudePermissionMode(mode) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": permModeErrInvalid})
		return "", false
	}
	return mode, true
}

var terminalCreateHubSeam = func(workspaceID string) {}

func (r *Router) createStampWorkspace(requested string) string {
	if requested != "" {
		return requested
	}
	return r.termHub.ActiveWorkspaceID()
}

func (r *Router) workspaceDefaultCwd(wsID string) string {
	dir := r.termHub.WorkspaceDir(wsID)
	if dir == "" {
		return ""
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return ""
	}
	return dir
}

func (r *Router) spawnCreateSession(body terminalCreateRequest, claudeAcctID, resumeID string) (*terminal.Session, error) {
	terminalCreateHubSeam(body.WorkspaceID)
	stampWS := r.createStampWorkspace(body.WorkspaceID)
	cwd := body.Cwd
	if cwd == "" && resumeID == "" {
		cwd = r.workspaceDefaultCwd(stampWS)
	}
	var sess *terminal.Session
	var err error
	if resumeID != "" && !body.Fork {
		sess, err = r.termHub.CreateResumingClaudeEnvIn(body.WorkspaceID, body.Title, body.Cols, body.Rows, body.Shell, body.Govern, claudeAcctID, resumeID, body.Env, cwd)
	} else {
		sess, err = r.termHub.CreateWithClaudeAccountEnvIn(body.WorkspaceID, body.Title, body.Cols, body.Rows, body.Agent, body.Shell, body.Govern, claudeAcctID, body.Env, cwd)
	}
	if err == nil && sess != nil {
		r.termHub.StampSessionWorkspace(sess.ID, stampWS)
	}
	return sess, err
}

func (r *Router) resolveCreateAccountFor(w http.ResponseWriter, req *http.Request, body terminalCreateRequest) (*terminal.ClaudeAccount, string, bool) {
	if body.ClaudeAccount != "" {
		a, ok := r.resolveCreateClaudeAccount(w, req, body.Agent, body.ClaudeAccount)
		if !ok {
			return nil, "", false
		}
		return &a, a.ID, true
	}
	if a := r.resolveDefaultClaudeAccount(body.Agent); a != nil {
		return a, a.ID, true
	}
	return nil, "", true
}

func writeCreateSpawnError(w http.ResponseWriter, err error, workspaceID string) {
	if errors.Is(err, terminal.ErrWorkspaceDeleted) {
		writeWorkspaceDeleted(w, workspaceID)
		return
	}
	if errors.Is(err, terminal.ErrCreateDir) {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidCwd, err.Error())
		return
	}
	var refusal terminal.InferenceRefusal
	switch {
	case errors.Is(err, terminal.ErrInferenceHostedUnavailable):
		writeTerminalError(w, http.StatusServiceUnavailable, "hosted_credits_unavailable", err.Error())
		return
	case errors.Is(err, terminal.ErrInferenceClaudeHosted):
		writeTerminalError(w, http.StatusConflict, "inference_claude_hosted", err.Error())
		return
	case errors.As(err, &refusal):
		writeTerminalError(w, http.StatusConflict, "inference_refused", err.Error())
		return
	}
	if isTermCapError(err) {
		writeTermCapRefusal(w, err, err.Error())
		return
	}
	writeTerminalError(w, http.StatusInternalServerError, errCodeTermCreateFailed, err.Error())
}

func buildCreateResponse(sess *terminal.Session, launchPlan terminalCreateLaunchPlan, claudeAcct *terminal.ClaudeAccount, claudeAcctID string) terminalCreateResponseJSON {
	resp := terminalCreateResponseJSON{
		terminalSessionJSON: terminalSessionJSON{
			ID:             sess.ID,
			Title:          sess.TitleSnapshot(),
			Cols:           sess.Cols,
			Rows:           sess.Rows,
			Agent:          sess.AgentSnapshot(),
			Created:        sess.Created,
			Updated:        sess.Activity(),
			AgentSessionID: sess.AgentSessionIDSnapshot(),
			OS:             sess.OS,
			Host:           sess.Host,
			LiveAgent:      sess.LiveAgent(),
			Governed:       sess.Governed(),
			ClaudeAccount:  claudeAcctID,
			PermissionMode: sess.ClaudePermissionMode(),
			Dormant:        sess.IsDormant(),
			Cwd:            dormantCreateCwd(sess),
		},
	}
	if sess.AgentSnapshot() != "" {
		if ag, ok := terminal.AgentByID(sess.AgentSnapshot()); ok {
			model := launchPlan.model
			if ag.ID == terminal.GeminiAgentID {
				_, model = sess.InferenceBackendSnapshot()
			}
			ag = ag.WithModel(model)
			f := terminal.RunningShellFamily(sess.ShellPref, runtime.GOOS)
			ag = ag.WithClaudeSettings(f, launchPlan.settingsPath)
			if launchPlan.fork {
				resp.Launch = terminalWrapLaunchFamily(f, sess, claudeAcct, ag.BuildForkRestoreMode(f, launchPlan.resumeID, sess.AgentSessionIDSnapshot(), launchPlan.permissionMode))
			} else if launchPlan.resumeID != "" {
				resp.Launch = terminalWrapLaunchFamily(f, sess, claudeAcct, ag.BuildRestoreMode(f, launchPlan.resumeID, launchPlan.permissionMode))
			} else {
				resp.Launch = terminalWrapLaunchFamily(f, sess, claudeAcct, ag.BuildLaunchModeWith(f, sess.AgentSessionIDSnapshot(), launchPlan.permissionMode, launchPlan.newDefaults))
			}
		}
	}
	if sess.AgentSnapshot() == "claude" {
		resp.Model = launchPlan.model
		resp.Ultracode = launchPlan.settingsPath != ""
	}
	if launchPlan.prompt != "" {
		resp.Launch = ""
		resp.Launched = true
	}
	return resp
}

type terminalCreateResponseJSON struct {
	terminalSessionJSON
	Launch   string `json:"launch,omitempty"`
	Launched bool   `json:"launched,omitempty"`
	Model    string `json:"model,omitempty"`
}

func (r *Router) handleTerminalKill(w http.ResponseWriter, req *http.Request) {
	id := req.PathValue("id")
	if id == "" {
		id = strings.TrimPrefix(req.URL.Path, "/api/terminal/sessions/")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermMissingID, "missing session id")
		return
	}

	keepShown := req.URL.Query().Get("keepShown") == "1"
	ws := req.URL.Query().Get("ws")
	if keepShown && ws == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "ws is required with keepShown"})
		return
	}
	if keepShown && r.termHub.Get(id) != nil && r.termHub.SessionShownElsewhere(id, ws) {
		writeJSON(w, http.StatusOK, map[string]any{"closed": false, "kept": true})
		return
	}
	if ok := r.termHub.Kill(id); !ok {
		writeTerminalError(w, http.StatusNotFound, errCodeTermNotFound, "session not found")
		return
	}
	r.livePreviewKick()
	resp := map[string]any{"ok": true}
	if keepShown {
		resp["closed"] = true
	}
	writeJSON(w, http.StatusOK, resp)
}

type terminalPurgeRequest struct {
	NotLive bool `json:"notLive"`
	DryRun  bool `json:"dryRun"`
}

func (r *Router) handleTerminalPurge(w http.ResponseWriter, req *http.Request) {
	var body terminalPurgeRequest
	if err := decodeJSONBody(w, req, &body); err != nil {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, "invalid JSON body")
		return
	}
	if !body.NotLive {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, `body must be {"notLive":true}`)
		return
	}
	writeJSON(w, http.StatusOK, r.termHub.PurgeNotLive(body.DryRun))
}

func (r *Router) handleTerminalRestoreSession(w http.ResponseWriter, req *http.Request) {
	id := strings.TrimSpace(req.PathValue("id"))
	if id == "" {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermMissingID, "missing session id")
		return
	}
	sess := r.termHub.Get(id)
	if sess == nil {
		writeTerminalError(w, http.StatusNotFound, errCodeTermNotFound, "session not found")
		return
	}
	if err := sess.EnsureLiveFrom("POST /api/terminal/sessions/{id}/restore"); err != nil {
		if isTermCapError(err) {
			writeTermCapRefusal(w, err, err.Error())
			return
		}
		writeTerminalError(w, http.StatusInternalServerError, errCodeTermCreateFailed, err.Error())
		return
	}
	r.livePreviewKick()
	writeJSON(w, http.StatusOK, r.sessionJSONFor(sess))
}

type terminalFailoverRequest struct {
	ToAgent string `json:"toAgent"`
}

type terminalFailoverResponseJSON struct {
	OK        bool                    `json:"ok"`
	SessionID string                  `json:"sessionId"`
	FromAgent string                  `json:"fromAgent"`
	ToAgent   string                  `json:"toAgent"`
	Reason    string                  `json:"reason"`
	Attempted []string                `json:"attempted"`
	Peers     []terminalQuotaPeerJSON `json:"peers"`
}

func (r *Router) handleTerminalFailover(w http.ResponseWriter, req *http.Request) {
	id := strings.TrimSpace(req.PathValue("id"))
	if id == "" {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermMissingID, "missing session id")
		return
	}
	sess := r.termHub.Get(id)
	if sess == nil {
		writeTerminalError(w, http.StatusNotFound, errCodeTermNotFound, "session not found")
		return
	}

	var body terminalFailoverRequest
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil && err.Error() != "EOF" {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, "invalid JSON body")
		return
	}

	result, err := sess.ApplyQuotaFailover(body.ToAgent)
	if err != nil {
		writeTerminalFailoverError(w, err, result)
		return
	}

	peers := terminalQuotaPeers(result)
	attempted := result.Attempted
	if attempted == nil {
		attempted = []string{}
	}
	writeJSON(w, http.StatusOK, terminalFailoverResponseJSON{
		OK:        true,
		SessionID: sess.ID,
		FromAgent: result.FromAgent,
		ToAgent:   result.ToAgent,
		Reason:    string(result.Reason),
		Attempted: attempted,
		Peers:     peers,
	})
}

func terminalQuotaPeers(result terminal.QuotaFailoverResult) []terminalQuotaPeerJSON {
	peers := make([]terminalQuotaPeerJSON, 0, len(result.Peers))
	for _, st := range result.Peers {
		peers = append(peers, terminalQuotaPeerJSON{
			ID: st.Agent.ID, Label: st.Agent.Label, Available: st.Available,
		})
	}
	return peers
}

func writeTerminalFailoverError(w http.ResponseWriter, err error, result terminal.QuotaFailoverResult) {
	peers := terminalQuotaPeers(result)
	switch {
	case errors.Is(err, terminal.ErrQuotaNoPeer),
		errors.Is(err, terminal.ErrQuotaNoIncident),
		errors.Is(err, terminal.ErrInferenceRestart):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": err.Error(), "attempted": result.Attempted, "peers": peers,
		})
	case errors.Is(err, terminal.ErrQuotaUnknownTarget),
		errors.Is(err, terminal.ErrQuotaUnavailableTarget),
		errors.Is(err, terminal.ErrQuotaCurrentTarget),
		errors.Is(err, terminal.ErrQuotaAlreadyAttempted),
		errors.Is(err, terminal.ErrQuotaClaudeNoCrossCLI):
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": err.Error(), "attempted": result.Attempted, "peers": peers,
		})
	case isTermCapError(err):
		writeTermCapRefusal(w, err, err.Error())
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
	}
}

type terminalRestoreAllResponseJSON struct {
	Restored []string                    `json:"restored"`
	Failed   []terminalRestoreFailedJSON `json:"failed"`
}

type terminalRestoreFailedJSON struct {
	ID    string `json:"id"`
	Error string `json:"error"`
}

func (r *Router) handleTerminalRestoreAll(w http.ResponseWriter, _ *http.Request) {
	results := r.termHub.RestoreAllFrom("POST /api/terminal/sessions/restore", defaultRestoreAllSpacing)
	resp := terminalRestoreAllResponseJSON{
		Restored: make([]string, 0, len(results)),
		Failed:   make([]terminalRestoreFailedJSON, 0),
	}
	for _, res := range results {
		if res.Err != nil {
			resp.Failed = append(resp.Failed, terminalRestoreFailedJSON{ID: res.ID, Error: res.Err.Error()})
			continue
		}
		resp.Restored = append(resp.Restored, res.ID)
	}
	writeJSON(w, http.StatusOK, resp)
}

const defaultRestoreAllSpacing = 500 * time.Millisecond

func (r *Router) handleTerminalRestorePolicyGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"autoRestore": r.termHub.AutoRestore(),
		"sweeping":    r.termHub.SweepActive(),
	})
}

type terminalRestorePolicyRequest struct {
	AutoRestore bool `json:"autoRestore"`
}

func (r *Router) handleTerminalRestorePolicyPut(w http.ResponseWriter, req *http.Request) {
	var body terminalRestorePolicyRequest
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, "invalid JSON body")
		return
	}
	r.termHub.SetAutoRestore(body.AutoRestore)
	writeJSON(w, http.StatusOK, map[string]any{"autoRestore": body.AutoRestore})
}

const maxTermRenameBody = 4 << 10

func (r *Router) handleTerminalSessionRename(w http.ResponseWriter, req *http.Request) {
	id := req.PathValue("id")
	if id == "" {
		id = strings.TrimPrefix(req.URL.Path, "/api/terminal/sessions/")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing session id"})
		return
	}
	sess := r.termHub.Get(id)
	if sess == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "session not found"})
		return
	}
	var body struct {
		Title string `json:"title"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, maxTermRenameBody)).Decode(&body); err != nil {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, "invalid JSON body")
		return
	}
	title := chatbridge.SanitizeTitle(body.Title)
	if title == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "title is empty"})
		return
	}
	sess.SetTitle(title)
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "title": title})
}

const (
	previewByteBudget   = 64 * 1024
	previewFullBudget   = 256 * 1024
	defaultPreviewLines = 40
	maxPreviewLines     = 1000
)

type terminalPreviewJSON struct {
	ID        string `json:"id"`
	Preview   string `json:"preview"`
	Truncated bool   `json:"truncated"`
	Cols      uint16 `json:"cols"`
	Rows      uint16 `json:"rows"`
}

func (r *Router) handleTerminalPreview(w http.ResponseWriter, req *http.Request) {
	id := pathPreviewSessionID(req)
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing session id"})
		return
	}

	sess := r.termHub.Get(id)
	if sess == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "session not found"})
		return
	}

	if req.URL.Query().Get("full") != "" {
		fullTail, fullTruncated := sess.Peek(previewFullBudget)
		writeJSON(w, http.StatusOK, terminalPreviewJSON{
			ID:        id,
			Preview:   string(fullTail),
			Truncated: fullTruncated,
			Cols:      sess.Cols,
			Rows:      sess.Rows,
		})
		return
	}

	n := clampPreviewLines(req.URL.Query().Get("lines"))
	tail, byteTruncated := sess.Peek(previewByteBudget)
	preview, lineTruncated := lastNLines(string(tail), n)

	writeJSON(w, http.StatusOK, terminalPreviewJSON{
		ID:        id,
		Preview:   preview,
		Truncated: byteTruncated || lineTruncated,
		Cols:      sess.Cols,
		Rows:      sess.Rows,
	})
}

func pathPreviewSessionID(req *http.Request) string {
	id := req.PathValue("id")
	if id == "" {
		p := strings.TrimPrefix(req.URL.Path, "/api/terminal/sessions/")
		id = strings.TrimSuffix(p, "/preview")
	}
	return strings.TrimSpace(id)
}

func clampPreviewLines(raw string) int {
	if raw == "" {
		return defaultPreviewLines
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return defaultPreviewLines
	}
	if n > maxPreviewLines {
		return maxPreviewLines
	}
	return n
}

func lastNLines(text string, n int) (result string, truncated bool) {
	if n <= 0 {
		return "", text != ""
	}
	lines := strings.Split(text, "\n")
	if len(lines) <= n {
		return text, false
	}
	return strings.Join(lines[len(lines)-n:], "\n"), true
}

type terminalAgentJSON struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Bin       string `json:"bin"`
	Launch    string `json:"launch"`
	Available bool   `json:"available"`
}

type terminalAgentsResponse struct {
	Agents   []terminalAgentJSON `json:"agents"`
	Registry string              `json:"registry"`
}

func (r *Router) handleTerminalAgents(w http.ResponseWriter, _ *http.Request) {
	statuses := terminal.DetectAgents()
	out := make([]terminalAgentJSON, len(statuses))
	for i, s := range statuses {
		out[i] = terminalAgentJSON{
			ID:        s.ID,
			Label:     s.Label,
			Bin:       s.Bin,
			Launch:    s.Launch,
			Available: s.Available,
		}
	}
	writeJSON(w, http.StatusOK, terminalAgentsResponse{
		Agents:   out,
		Registry: "ssg-gov/internal/terminal/agentreg",
	})
}

type terminalAgentResolveRequest struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}

type terminalAgentResolveResponse struct {
	ID           string `json:"id"`
	Available    bool   `json:"available"`
	Launch       string `json:"launch"`
	ResolvedPath string `json:"resolvedPath"`
}

func (r *Router) handleTerminalAgentResolve(w http.ResponseWriter, req *http.Request) {
	var body terminalAgentResolveRequest
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
		return
	}
	body.ID = strings.TrimSpace(body.ID)
	body.Path = strings.TrimSpace(body.Path)

	if body.ID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "id is required"})
		return
	}

	agent, known := terminal.AgentByID(body.ID)
	if !known {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("unknown agent id %q", body.ID)})
		return
	}

	if body.Path == "" {
		writeJSON(w, http.StatusOK, terminalAgentResolveResponse{
			ID:        body.ID,
			Available: false,
		})
		return
	}

	resolved, available := resolveAgentBin(body.Path)
	launch := ""
	if available {
		launch = buildAgentLaunch(resolved, agent)
	}

	writeJSON(w, http.StatusOK, terminalAgentResolveResponse{
		ID:           body.ID,
		Available:    available,
		Launch:       launch,
		ResolvedPath: resolved,
	})
}

func resolveAgentBin(path string) (string, bool) {
	if strings.ContainsRune(path, os.PathSeparator) || strings.ContainsRune(path, '/') {
		return statExecutable(path)
	}
	resolved, err := exec.LookPath(path)
	if err != nil {
		return "", false
	}
	return statExecutable(resolved)
}

func statExecutable(path string) (string, bool) {
	return statExecutableFor(runtime.GOOS, path)
}

func statExecutableFor(goos, path string) (string, bool) {
	fi, err := os.Stat(path)
	if err != nil {
		return "", false
	}
	if !fi.Mode().IsRegular() {
		return "", false
	}
	if goos == "windows" {
		return path, true
	}
	if fi.Mode().Perm()&0o111 == 0 {
		return "", false
	}
	return path, true
}

func buildAgentLaunch(resolvedPath string, agent terminal.Agent) string {
	bin := resolvedPath
	if strings.ContainsRune(bin, ' ') {
		bin = `"` + bin + `"`
	}
	launchParts := strings.Fields(agent.Launch)
	if len(launchParts) <= 1 {
		return bin
	}
	return bin + " " + strings.Join(launchParts[1:], " ")
}

type terminalWorkspaceListItem struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	SessionCount int       `json:"sessionCount"`
	WindowCount  int       `json:"windowCount"`
	Updated      time.Time `json:"updated"`
	Dir          string    `json:"dir,omitempty"`
}

type terminalWorkspaceListResponse struct {
	ActiveWorkspaceID string                      `json:"activeWorkspaceId,omitempty"`
	Workspaces        []terminalWorkspaceListItem `json:"workspaces"`
}

func (r *Router) handleTerminalWorkspaceList(w http.ResponseWriter, _ *http.Request) {
	_ = r.termHub.PruneStaleDefaultWorkspaces(24 * time.Hour)
	metas := r.termHub.Workspaces()
	out := make([]terminalWorkspaceListItem, 0, len(metas))
	for _, m := range metas {
		out = append(out, terminalWorkspaceListItem{
			ID:           m.ID,
			Name:         m.Name,
			SessionCount: m.SessionCount,
			WindowCount:  m.WindowCount,
			Updated:      m.Updated,
			Dir:          m.Dir,
		})
	}
	writeJSON(w, http.StatusOK, terminalWorkspaceListResponse{
		ActiveWorkspaceID: r.termHub.ActiveWorkspaceID(),
		Workspaces:        out,
	})
}

type terminalWorkspaceDetailJSON struct {
	ID       string                      `json:"id"`
	Name     string                      `json:"name"`
	Rev      uint64                      `json:"rev"`
	Layout   json.RawMessage             `json:"layout"`
	Sessions []terminalSessionDetailJSON `json:"sessions"`
}

//goperf:ignore GP001 wire key order
type terminalSessionDetailJSON struct {
	ID             string    `json:"id"`
	Title          string    `json:"title"`
	Cols           uint16    `json:"cols"`
	Rows           uint16    `json:"rows"`
	Cwd            string    `json:"cwd"`
	Created        time.Time `json:"created"`
	RestoreCommand string    `json:"restoreCommand,omitempty"`
	Dormant        bool      `json:"dormant"`
}

func (r *Router) handleTerminalWorkspaceGet(w http.ResponseWriter, req *http.Request) {
	id := pathWorkspaceID(req)
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing workspace id"})
		return
	}

	ws, ok := r.termHub.WorkspaceForClient(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "workspace not found"})
		return
	}
	writeJSON(w, http.StatusOK, workspaceDetailBody(ws))
}

func workspaceDetailBody(ws terminal.Workspace) terminalWorkspaceDetailJSON {
	sessions := make([]terminalSessionDetailJSON, 0, len(ws.Sessions))
	for _, sm := range ws.Sessions {
		sessions = append(sessions, terminalSessionDetailJSON{
			ID:             sm.ID,
			Title:          sm.Title,
			Cols:           sm.Cols,
			Rows:           sm.Rows,
			Cwd:            sm.Cwd,
			Created:        sm.Created,
			RestoreCommand: sm.RestoreCommand,
			Dormant:        sm.Dormant,
		})
	}

	return terminalWorkspaceDetailJSON{
		ID:       ws.ID,
		Name:     ws.Name,
		Rev:      ws.Rev,
		Layout:   ws.Layout,
		Sessions: sessions,
	}
}

var terminalCloseSession = func(h *terminal.Hub, id string) bool {
	return h.Kill(id) || h.Get(id) == nil
}

func (r *Router) closeWorkspaceSessions(id string, kill []string) (closed, kept int, ok bool) {
	for _, sid := range kill {
		if r.termHub.KeepOnWorkspaceClose(sid, id) {
			kept++
			continue
		}
		if !terminalCloseSession(r.termHub, sid) {
			return closed, kept, false
		}
		closed++
	}
	return closed, kept, true
}

func (r *Router) handleTerminalWorkspaceDelete(w http.ResponseWriter, req *http.Request) {
	id := pathWorkspaceID(req)
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing workspace id"})
		return
	}
	plan, ok := r.termHub.WorkspaceClosePlan(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "workspace not found"})
		return
	}
	present, stale := plan.Present, plan.Stale
	closeAll := req.URL.Query().Get("close") == "1"
	if (len(present) > 0 || plan.WindowCount > 0) && !closeAll {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":       "workspace still has sessions",
			"live":        len(present),
			"windowCount": plan.WindowCount,
			"sessionIds":  present,
		})
		return
	}
	closed, kept := 0, 0
	if closeAll {
		var closedAll bool
		var keptNow int
		closed, keptNow, closedAll = r.closeWorkspaceSessions(id, plan.Kill)
		kept = plan.Kept + keptNow
		if !closedAll {
			log.Printf("[terminal/workspace] delete ws=%s close failed after closed=%d kept=%d", id, closed, kept)
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error":  "could not close a session of the workspace",
				"closed": closed,
			})
			return
		}
	}
	r.termHub.DeleteWorkspaceTombstoned(id)
	log.Printf("[terminal/workspace] delete ws=%s closed=%d kept=%d pruned=%d", id, closed, kept, len(stale))
	resp := map[string]any{"deleted": id, "pruned": len(stale)}
	if closeAll {
		resp["closed"] = closed
		resp["kept"] = kept
	}
	writeJSON(w, http.StatusOK, resp)
}

type terminalWorkspacePutRequest struct {
	Name       string          `json:"name"`
	Layout     json.RawMessage `json:"layout"`
	SessionIDs []string        `json:"sessionIds"`
	BaseRev    *uint64         `json:"baseRev,omitempty"`
}

func workspaceWriteMeta(req *http.Request, activate bool) terminal.WorkspaceWrite {
	ua := []byte(req.UserAgent())
	for i, c := range ua {
		if c < 0x20 || c == 0x7f {
			ua[i] = '_'
		}
	}
	client := strings.ToValidUTF8(string(ua), "")
	if len(client) > 80 {
		client = strings.ToValidUTF8(client[:80], "")
	}
	return terminal.WorkspaceWrite{Activate: activate, Client: client, Remote: req.RemoteAddr}
}

func decodeWorkspacePutBody(w http.ResponseWriter, req *http.Request) (terminalWorkspacePutRequest, bool) {
	var body terminalWorkspacePutRequest
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil && err.Error() != "EOF" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
		return body, false
	}
	return body, true
}

func writeWorkspaceDeleted(w http.ResponseWriter, id string) {
	writeJSON(w, http.StatusGone, map[string]any{"error": "workspace deleted", "id": id})
}

func (r *Router) putWorkspaceWithoutLayout(w http.ResponseWriter, id string, body terminalWorkspacePutRequest) {
	if name := strings.TrimSpace(body.Name); name != "" && r.termHub.RenameWorkspace(id, name) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	if r.termHub.WorkspaceDeleted(id) {
		writeWorkspaceDeleted(w, id)
		return
	}
	writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing layout"})
}

func (r *Router) workspacePutName(id, name string) string {
	if name != "" {
		return name
	}
	if ws, ok := r.termHub.Workspace(id); ok {
		name = ws.Name
	}
	if name == "" {
		name = id
	}
	return name
}

func (r *Router) handleTerminalWorkspacePut(w http.ResponseWriter, req *http.Request) {
	id := pathWorkspaceID(req)
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing workspace id"})
		return
	}

	body, ok := decodeWorkspacePutBody(w, req)
	if !ok {
		return
	}

	if len(body.Layout) == 0 || string(body.Layout) == "null" {
		r.putWorkspaceWithoutLayout(w, id, body)
		return
	}
	meta := workspaceWriteMeta(req, false)
	meta.RejectDeleted = true
	meta.BaseRev = body.BaseRev
	name := r.workspacePutName(id, body.Name)

	rev, err := r.termHub.SaveWorkspaceRev(id, name, body.Layout, body.SessionIDs, meta)
	if err != nil {
		r.writeWorkspacePutError(w, id, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "rev": rev})
}

func (r *Router) writeWorkspacePutError(w http.ResponseWriter, id string, err error) {
	if errors.Is(err, terminal.ErrWorkspaceDeleted) {
		writeWorkspaceDeleted(w, id)
		return
	}
	if errors.Is(err, terminal.ErrWorkspaceRevConflict) {
		if cur, ok := r.termHub.WorkspaceForClient(id); ok {
			writeJSON(w, http.StatusConflict, workspaceDetailBody(cur))
			return
		}
		writeWorkspaceDeleted(w, id)
		return
	}
	writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
}

func (r *Router) handleTerminalWorkspaceActivate(w http.ResponseWriter, req *http.Request) {
	id := pathWorkspaceID(req)
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing workspace id"})
		return
	}
	if !r.termHub.ActivateWorkspace(id, workspaceWriteMeta(req, true)) {
		if r.termHub.WorkspaceDeleted(id) {
			writeWorkspaceDeleted(w, id)
			return
		}
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "workspace not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type terminalWorkspaceCreateRequest struct {
	Name     string `json:"name"`
	Activate bool   `json:"activate"`
	Dir      string `json:"dir,omitempty"`
}

func writeWorkspaceDirError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, terminal.ErrOutsideRoot), errors.Is(err, fs.ErrPermission):
		writeTerminalError(w, http.StatusForbidden, "outside_root", "dir is outside the allowed folders")
	default:
		writeTerminalError(w, http.StatusBadRequest, "bad_dir", "dir is not an existing folder path")
	}
}

func (r *Router) handleTerminalWorkspaceSetDir(w http.ResponseWriter, req *http.Request) {
	id := pathWorkspaceID(req)
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing workspace id"})
		return
	}
	var body struct {
		Dir *string `json:"dir"`
	}
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.Dir == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
		return
	}
	if _, ok := r.findWorkspaceMeta(id); !ok {
		if r.termHub.WorkspaceDeleted(id) {
			writeWorkspaceDeleted(w, id)
			return
		}
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "workspace not found"})
		return
	}
	dir := ""
	if *body.Dir != "" {
		resolved, err := terminal.ResolveUnderRoots(terminalDirRoots(), *body.Dir)
		if err != nil {
			writeWorkspaceDirError(w, err)
			return
		}
		dir = resolved
	}
	if err := r.termHub.SetWorkspaceDir(id, dir); err != nil {
		if errors.Is(err, terminal.ErrWorkspaceNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "workspace not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "dir": dir})
}

func (r *Router) handleTerminalWorkspaceCreate(w http.ResponseWriter, req *http.Request) {
	var body terminalWorkspaceCreateRequest
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil && err.Error() != "EOF" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = "workspace"
	}
	dir := ""
	if body.Dir != "" {
		resolved, err := terminal.ResolveUnderRoots(terminalDirRoots(), body.Dir)
		if err != nil {
			writeWorkspaceDirError(w, err)
			return
		}
		dir = resolved
	}
	id := r.termHub.NewWorkspaceFrom(name, dir, workspaceWriteMeta(req, body.Activate))
	resp := map[string]any{"id": id}
	if dir != "" {
		resp["dir"] = dir
	}
	writeJSON(w, http.StatusCreated, resp)
}

func pathWorkspaceID(req *http.Request) string {
	id := req.PathValue("id")
	if id == "" {
		id = strings.TrimPrefix(req.URL.Path, "/api/terminal/workspaces/")
	}
	return strings.TrimSpace(id)
}

const maxPortableImportBytes = 1 << 20

const projectLayoutRelPath = ".sigmashake/terminal-layout.json"

func projectLayoutAbsPath() string {
	return filepath.Join(config.ProjectRoot(), ".sigmashake", "terminal-layout.json")
}

func pathWorkspaceExportID(req *http.Request) string {
	id := req.PathValue("id")
	if id == "" {
		p := strings.TrimPrefix(req.URL.Path, "/api/terminal/workspaces/")
		id = strings.TrimSuffix(p, "/export")
	}
	return strings.TrimSpace(id)
}

func (r *Router) handleTerminalWorkspaceExport(w http.ResponseWriter, req *http.Request) {
	id := pathWorkspaceExportID(req)
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing workspace id"})
		return
	}

	ws, ok := r.termHub.Workspace(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "workspace not found"})
		return
	}

	pl, err := terminal.ExportPortable(ws)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	body, err := json.Marshal(pl)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="terminal-layout.json"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func (r *Router) handleTerminalWorkspaceImport(w http.ResponseWriter, req *http.Request) {
	req.Body = http.MaxBytesReader(w, req.Body, maxPortableImportBytes)

	var pl terminal.PortableLayout
	if err := json.NewDecoder(req.Body).Decode(&pl); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
		return
	}

	res, err := terminal.ImportPortable(r.termHub, pl)
	if err != nil {
		writeImportPortableError(w, err)
		return
	}

	meta, ok := r.findWorkspaceMeta(res.WorkspaceID)
	if !ok {
		meta = terminal.WorkspaceMeta{ID: res.WorkspaceID, Name: pl.Name, SessionCount: res.SessionsCreated}
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"workspace": terminalWorkspaceListItem{
			ID:           meta.ID,
			Name:         meta.Name,
			SessionCount: meta.SessionCount,
			WindowCount:  meta.WindowCount,
			Updated:      meta.Updated,
		},
		"sessions_created": res.SessionsCreated,
	})
}

func portableLaunchesAgent(pl terminal.PortableLayout) bool {
	for _, s := range pl.Sessions {
		if strings.TrimSpace(s.Agent) != "" {
			return true
		}
	}
	return false
}

func writeImportPortableError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, terminal.ErrPortableInvalidSchema), errors.Is(err, terminal.ErrPortableTooManySessions):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": err.Error()})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
	}
}

func (r *Router) findWorkspaceMeta(id string) (terminal.WorkspaceMeta, bool) {
	for _, m := range r.termHub.Workspaces() {
		if m.ID == id {
			return m, true
		}
	}
	return terminal.WorkspaceMeta{}, false
}

type projectLayoutStatusJSON struct { //goperf:ignore GP001 wire key order
	Present     bool   `json:"present"`
	Path        string `json:"path"`
	Hash        string `json:"hash"`
	AppliedHash string `json:"applied_hash"`
	WorkspaceID string `json:"workspace_id"`
	Valid       bool   `json:"valid"`
	Error       string `json:"error"`
	OriginOS    string `json:"origin_os,omitempty"`
}

func (r *Router) computeProjectLayoutStatus() projectLayoutStatusJSON {
	root := config.ProjectRoot()
	path := projectLayoutAbsPath()

	data, readErr := os.ReadFile(path)
	present := readErr == nil

	var hash, errMsg, originOS string
	valid := false
	if present {
		sum := sha256.Sum256(data)
		hash = hex.EncodeToString(sum[:])

		var pl terminal.PortableLayout
		if jerr := json.Unmarshal(data, &pl); jerr != nil {
			errMsg = jerr.Error()
		} else if verr := terminal.ValidatePortableLayout(pl); verr != nil {
			errMsg = verr.Error()
		} else {
			valid = true
			originOS = pl.OriginOS
		}
	} else if !os.IsNotExist(readErr) {
		errMsg = readErr.Error()
	}

	appliedHash, workspaceID, _ := r.termHub.ProjectLayoutRecord(root)
	return projectLayoutStatusJSON{
		Present:     present,
		Path:        projectLayoutRelPath,
		Hash:        hash,
		AppliedHash: appliedHash,
		WorkspaceID: workspaceID,
		Valid:       valid,
		Error:       errMsg,
		OriginOS:    originOS,
	}
}

func (r *Router) handleProjectLayoutGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, r.computeProjectLayoutStatus())
}

type projectLayoutPutRequest struct {
	WorkspaceID string `json:"workspace_id"`
}

func (r *Router) handleProjectLayoutPut(w http.ResponseWriter, req *http.Request) {
	req.Body = http.MaxBytesReader(w, req.Body, maxPortableImportBytes)

	var body projectLayoutPutRequest
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil && err.Error() != "EOF" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
		return
	}
	body.WorkspaceID = strings.TrimSpace(body.WorkspaceID)
	if body.WorkspaceID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "workspace_id is required"})
		return
	}

	ws, ok := r.termHub.Workspace(body.WorkspaceID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "workspace not found"})
		return
	}
	pl, err := terminal.ExportPortable(ws)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	data, err := json.MarshalIndent(pl, "", "  ")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	path := projectLayoutAbsPath()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	r.termHub.SetProjectLayoutRecord(config.ProjectRoot(), hash, body.WorkspaceID)

	writeJSON(w, http.StatusOK, r.computeProjectLayoutStatus())
}

type projectLayoutApplyRequest struct {
	Force bool `json:"force"`
}

type applyProjectLayoutResponseJSON struct {
	Applied     bool   `json:"applied"`
	WorkspaceID string `json:"workspace_id"`
	Hash        string `json:"hash"`
	OriginOS    string `json:"origin_os,omitempty"`
}

func (r *Router) handleProjectLayoutApply(w http.ResponseWriter, req *http.Request) {
	var body projectLayoutApplyRequest
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil && err.Error() != "EOF" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
		return
	}

	root := config.ProjectRoot()
	path := projectLayoutAbsPath()

	data, pl, status, msg := readProjectLayoutFile(path)
	if status != 0 {
		writeJSON(w, status, map[string]any{"error": msg})
		return
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])

	appliedHash, recordedWSID, _ := r.termHub.ProjectLayoutRecord(root)
	if hash == appliedHash && !body.Force {
		writeJSON(w, http.StatusOK, applyProjectLayoutResponseJSON{
			Applied: false, WorkspaceID: recordedWSID, Hash: hash, OriginOS: pl.OriginOS,
		})
		return
	}

	wsID, err := r.applyPortableLayout(recordedWSID, pl)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	r.termHub.SetProjectLayoutRecord(root, hash, wsID)
	writeJSON(w, http.StatusOK, applyProjectLayoutResponseJSON{
		Applied: true, WorkspaceID: wsID, Hash: hash, OriginOS: pl.OriginOS,
	})
}

func readProjectLayoutFile(path string) ([]byte, terminal.PortableLayout, int, string) {
	var pl terminal.PortableLayout
	data, readErr := os.ReadFile(path)
	if readErr != nil {
		return nil, pl, http.StatusNotFound, "project layout file not found"
	}
	if len(data) > maxPortableImportBytes {
		return nil, pl, http.StatusUnprocessableEntity, "project layout file too large"
	}
	if jerr := json.Unmarshal(data, &pl); jerr != nil {
		return nil, pl, http.StatusUnprocessableEntity, jerr.Error()
	}
	if verr := terminal.ValidatePortableLayout(pl); verr != nil {
		return nil, pl, http.StatusUnprocessableEntity, verr.Error()
	}
	return data, pl, 0, ""
}

func (r *Router) applyPortableLayout(recordedWSID string, pl terminal.PortableLayout) (string, error) {
	if recordedWSID != "" {
		res, err := terminal.ReplaceWorkspacePortable(r.termHub, recordedWSID, pl)
		switch {
		case err == nil:
			return res.WorkspaceID, nil
		case errors.Is(err, terminal.ErrWorkspaceNotFound), errors.Is(err, terminal.ErrWorkspaceHasLiveSessions):
		default:
			return "", err
		}
	}
	res, err := terminal.ImportPortable(r.termHub, pl)
	if err != nil {
		return "", err
	}
	return res.WorkspaceID, nil
}

type terminalHostJSON struct {
	Hostname   string `json:"hostname"`
	OS         string `json:"os"`
	Arch       string `json:"arch"`
	Version    string `json:"version"`
	PtyInherit string `json:"ptyInherit,omitempty"`
}

func (r *Router) handleTerminalHost(w http.ResponseWriter, _ *http.Request) {
	name, _ := os.Hostname()
	writeJSON(w, http.StatusOK, terminalHostJSON{
		Hostname:   name,
		OS:         runtime.GOOS,
		Arch:       runtime.GOARCH,
		Version:    r.version,
		PtyInherit: terminal.PtyInheritMode(),
	})
}

var (
	termHostsCacheTTL    = 5 * time.Second
	termHostsMeshTimeout = 7 * time.Second
)

const (
	termHostsMaxHosts    = 64
	termHostsMaxSessions = 200

	termHostsMaxBodyBytes = 4 << 20

	termHostsMaxNameLen  = 128
	termHostsMaxTitleLen = 512
	termHostsMaxCwdLen   = 1024
	termHostsMaxAgentLen = 64
	termHostsMaxOSLen    = 32
	termHostsMaxMsgLen   = 200
)

var termHostsHTTPClient = &http.Client{}

type terminalHostsResponseJSON struct {
	Local    terminalHostJSON        `json:"local"`
	Mesh     terminalHostsMeshJSON   `json:"mesh"`
	ProbedAt int64                   `json:"probed_at"`
	Cached   bool                    `json:"cached"`
	Hosts    []terminalHostsHostJSON `json:"hosts"`
	Board    terminalHostsBoardJSON  `json:"board"`
	Work     []terminalHostsWorkJSON `json:"work"`
	Peers    []terminalPeerHostJSON  `json:"peers"`
}

type terminalHostsMeshJSON struct {
	Reachable bool   `json:"reachable"`
	URL       string `json:"url"`
	Error     string `json:"error,omitempty"`
}

type terminalHostsSessionJSON struct { //goperf:ignore GP001 wire key order
	ID            string `json:"id"`
	Title         string `json:"title"`
	Cwd           string `json:"cwd"`
	Agent         string `json:"agent"`
	Dormant       bool   `json:"dormant"`
	OS            string `json:"os"`
	Host          string `json:"host"`
	ClaudeAccount string `json:"claudeAccount"`
	Governed      bool   `json:"governed"`
	Created       string `json:"created"`
	Updated       string `json:"updated"`
}

type terminalHostsProbeJSON struct {
	OK        bool                       `json:"ok"`
	Sessions  []terminalHostsSessionJSON `json:"sessions"`
	Error     string                     `json:"error,omitempty"`
	Warning   string                     `json:"warning,omitempty"`
	LatencyMs int64                      `json:"latency_ms"`
	ProbedAt  int64                      `json:"probed_at"`
}

type terminalHostsHostJSON struct {
	Name      string                 `json:"name"`
	Platform  string                 `json:"platform"`
	Status    string                 `json:"status"`
	Transport string                 `json:"transport"`
	Self      bool                   `json:"self"`
	LastSeen  int64                  `json:"last_seen"`
	RepoRoot  string                 `json:"repoRoot"`
	Probe     terminalHostsProbeJSON `json:"probe"`
}

type termHostsMeshRaw struct {
	ProbedAt int64              `json:"probed_at"`
	Cached   bool               `json:"cached"`
	AgeMs    int64              `json:"age_ms"`
	Hosts    []termHostsHostRaw `json:"hosts"`
}

type termHostsHostRaw struct {
	Name      string            `json:"name"`
	Platform  string            `json:"platform"`
	Status    string            `json:"status"`
	Transport string            `json:"transport"`
	Self      bool              `json:"self"`
	LastSeen  int64             `json:"last_seen"`
	RepoRoot  string            `json:"repoRoot"`
	Probe     termHostsProbeRaw `json:"probe"`
}

type termHostsProbeRaw struct {
	OK        bool               `json:"ok"`
	Sessions  []termHostsSessRaw `json:"sessions"`
	Error     string             `json:"error"`
	Warning   string             `json:"warning"`
	LatencyMs int64              `json:"latency_ms"`
	ProbedAt  int64              `json:"probed_at"`
}

type termHostsSessRaw struct { //goperf:ignore GP001 wire key order
	ID            string `json:"id"`
	Title         string `json:"title"`
	Cwd           string `json:"cwd"`
	Agent         string `json:"agent"`
	Dormant       bool   `json:"dormant"`
	Cols          uint16 `json:"cols"`
	Rows          uint16 `json:"rows"`
	Created       string `json:"created"`
	OS            string `json:"os"`
	Host          string `json:"host"`
	ClaudeAccount string `json:"claudeAccount"`
	Governed      bool   `json:"governed"`
	Updated       string `json:"updated"`
}

type termHostsCacheState struct {
	mu    sync.Mutex
	valid bool
	at    time.Time
	resp  terminalHostsResponseJSON
}

var (
	termHostsCacheMu sync.Mutex
	termHostsCache   = map[*Router]*termHostsCacheState{}
)

func (r *Router) termHostsCacheFor() *termHostsCacheState {
	termHostsCacheMu.Lock()
	defer termHostsCacheMu.Unlock()
	st, ok := termHostsCache[r]
	if !ok {
		st = &termHostsCacheState{}
		termHostsCache[r] = st
	}
	return st
}

func (r *Router) handleTerminalHosts(w http.ResponseWriter, _ *http.Request) {
	st := r.termHostsCacheFor()
	st.mu.Lock()
	defer st.mu.Unlock()

	if st.valid && time.Since(st.at) < termHostsCacheTTL {
		resp := st.resp
		resp.Cached = true
		writeJSON(w, http.StatusOK, resp)
		return
	}

	resp := r.buildTerminalHostsResponse(context.Background())
	st.resp = resp
	st.at = time.Now()
	st.valid = true

	writeJSON(w, http.StatusOK, resp)
}

func (r *Router) buildTerminalHostsResponse(ctx context.Context) terminalHostsResponseJSON {
	hostname, _ := os.Hostname()
	local := terminalHostJSON{
		Hostname:   hostname,
		OS:         runtime.GOOS,
		Arch:       runtime.GOARCH,
		Version:    r.version,
		PtyInherit: terminal.PtyInheritMode(),
	}
	now := time.Now().UnixMilli()
	meshURL := termMeshBaseURL()

	boardCh := fetchTermBoardAsync(ctx, termBoardBaseURL())
	peersCh := fetchTermPeersAsync(ctx)
	raw, err := fetchTermMeshHosts(ctx, meshURL)
	boardRes := <-boardCh
	peers := <-peersCh
	if err != nil {
		return terminalHostsResponseJSON{
			Local:    local,
			Mesh:     terminalHostsMeshJSON{Reachable: false, URL: meshURL, Error: capTermHostsString(err.Error(), termHostsMaxMsgLen)},
			ProbedAt: now,
			Cached:   false,
			Hosts:    []terminalHostsHostJSON{r.localFallbackHostJSON(hostname, now)},
			Board:    boardRes.board,
			Work:     boardRes.work,
			Peers:    peers,
		}
	}

	hostCount := len(raw.Hosts)
	if hostCount > termHostsMaxHosts {
		hostCount = termHostsMaxHosts
	}
	hosts := make([]terminalHostsHostJSON, 0, hostCount)
	for i, h := range raw.Hosts {
		if i >= termHostsMaxHosts {
			break
		}
		hosts = append(hosts, sanitizeTermHostsHost(h, hostname))
	}

	return terminalHostsResponseJSON{
		Local:    local,
		Mesh:     terminalHostsMeshJSON{Reachable: true, URL: meshURL},
		ProbedAt: now,
		Cached:   false,
		Hosts:    hosts,
		Board:    boardRes.board,
		Work:     boardRes.work,
		Peers:    peers,
	}
}

func termMeshBaseURL() string {
	if v := strings.TrimSpace(os.Getenv("SSG_MESH_URL")); v != "" {
		return strings.TrimRight(v, "/")
	}
	return "http://127.0.0.1:7929"
}

func fetchTermMeshHosts(ctx context.Context, baseURL string) (*termHostsMeshRaw, error) {
	ctx, cancel := context.WithTimeout(ctx, termHostsMeshTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/terminal/hosts", nil)
	if err != nil {
		return nil, fmt.Errorf("build mesh request: %w", err)
	}
	resp, err := termHostsHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("mesh unreachable: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("mesh returned status %d", resp.StatusCode)
	}

	var raw termHostsMeshRaw
	dec := json.NewDecoder(io.LimitReader(resp.Body, termHostsMaxBodyBytes+1))
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("decode mesh response: %w", err)
	}
	return &raw, nil
}

func sanitizeTermHostsHost(h termHostsHostRaw, localHostname string) terminalHostsHostJSON {
	name := capTermHostsString(h.Name, termHostsMaxNameLen)
	self := h.Self || (name != "" && name == localHostname)

	sessCount := len(h.Probe.Sessions)
	if sessCount > termHostsMaxSessions {
		sessCount = termHostsMaxSessions
	}
	sessions := make([]terminalHostsSessionJSON, 0, sessCount)
	for i, s := range h.Probe.Sessions {
		if i >= termHostsMaxSessions {
			break
		}
		sessions = append(sessions, terminalHostsSessionJSON{
			ID:            capTermHostsString(s.ID, termHostsMaxNameLen),
			Title:         capTermHostsString(s.Title, termHostsMaxTitleLen),
			Cwd:           capTermHostsString(s.Cwd, termHostsMaxCwdLen),
			Agent:         capTermHostsString(s.Agent, termHostsMaxAgentLen),
			Dormant:       s.Dormant,
			OS:            capTermHostsString(s.OS, termHostsMaxOSLen),
			Host:          capTermHostsString(s.Host, termHostsMaxNameLen),
			ClaudeAccount: capTermHostsString(s.ClaudeAccount, termHostsMaxNameLen),
			Governed:      s.Governed,
			Created:       capTermHostsString(s.Created, termHostsMaxNameLen),
			Updated:       capTermHostsString(s.Updated, termHostsMaxNameLen),
		})
	}

	return terminalHostsHostJSON{
		Name:      name,
		Platform:  normalizeTermHostsPlatform(h.Platform),
		Status:    capTermHostsString(h.Status, termHostsMaxNameLen),
		Transport: capTermHostsString(h.Transport, termHostsMaxAgentLen),
		Self:      self,
		LastSeen:  h.LastSeen,
		RepoRoot:  capTermHostsString(h.RepoRoot, termHostsMaxCwdLen),
		Probe: terminalHostsProbeJSON{
			OK:        h.Probe.OK,
			Sessions:  sessions,
			Error:     capTermHostsString(h.Probe.Error, termHostsMaxMsgLen),
			Warning:   capTermHostsString(h.Probe.Warning, termHostsMaxMsgLen),
			LatencyMs: h.Probe.LatencyMs,
			ProbedAt:  h.Probe.ProbedAt,
		},
	}
}

func (r *Router) localFallbackHostJSON(hostname string, now int64) terminalHostsHostJSON {
	out := sanitizeLocalTermHostsSessions(r.listTerminalSessionsJSON())

	return terminalHostsHostJSON{
		Name:      capTermHostsString(hostname, termHostsMaxNameLen),
		Platform:  normalizeTermHostsPlatform(runtime.GOOS),
		Status:    "ready",
		Transport: "local",
		Self:      true,
		LastSeen:  now,
		Probe: terminalHostsProbeJSON{
			OK:        true,
			Sessions:  out,
			LatencyMs: 0,
			ProbedAt:  now,
		},
	}
}

func sanitizeLocalTermHostsSessions(sessions []terminalSessionJSON) []terminalHostsSessionJSON {
	sessCount := len(sessions)
	if sessCount > termHostsMaxSessions {
		sessCount = termHostsMaxSessions
	}
	out := make([]terminalHostsSessionJSON, 0, sessCount)
	for i, s := range sessions {
		if i >= termHostsMaxSessions {
			break
		}
		out = append(out, terminalHostsSessionJSON{
			ID:            capTermHostsString(s.ID, termHostsMaxNameLen),
			Title:         capTermHostsString(s.Title, termHostsMaxTitleLen),
			Cwd:           capTermHostsString(s.Cwd, termHostsMaxCwdLen),
			Agent:         capTermHostsString(s.Agent, termHostsMaxAgentLen),
			Dormant:       s.Dormant,
			OS:            capTermHostsString(s.OS, termHostsMaxOSLen),
			Host:          capTermHostsString(s.Host, termHostsMaxNameLen),
			ClaudeAccount: capTermHostsString(s.ClaudeAccount, termHostsMaxNameLen),
			Governed:      s.Governed,
			Created:       termHostsTime(s.Created),
			Updated:       termHostsTime(s.Updated),
		})
	}
	return out
}

func termHostsTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339Nano)
}

func normalizeTermHostsPlatform(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "linux":
		return "linux"
	case "darwin":
		return "darwin"
	case "windows":
		return "windows"
	default:
		return ""
	}
}

func capTermHostsString(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max]
}
