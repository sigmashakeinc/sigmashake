package server

import (
	"context"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/agentthreads"
	"github.com/sigmashakeinc/ssg-go/internal/chatbridge"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	agentThreadsStopWait = 3 * time.Second
	agentThreadsBoardEnv = "SSG_BOARD_URL"
	agentThreadsAuditMax = 200
)

var (
	agentThreadsLoadSettings = agentthreads.LoadSettings
	agentThreadsHostName     = func() string { h, _ := os.Hostname(); return h }
	agentThreadsAPI          = func(token string) agentthreads.API { return agentthreads.NewRESTClient(token, "", nil) }
)

type agentThreadsManager struct {
	r *Router

	live atomic.Pointer[agentthreads.Mirror]

	mu       sync.Mutex
	mirror   *agentthreads.Mirror
	settings agentthreads.Settings
	note     string
	cancel   context.CancelFunc
	done     chan struct{}
}

type agentThreadsStateJSON struct {
	Enabled          bool     `json:"enabled"`
	DryRun           bool     `json:"dry_run"`
	Running          bool     `json:"running"`
	SharedSources    bool     `json:"shared_sources"`
	SessionAgents    []string `json:"session_agents"`
	ChannelName      string   `json:"channel_name"`
	ChannelState     string   `json:"channel_state,omitempty"`
	Reason           string   `json:"reason,omitempty"`
	Threads          int      `json:"threads"`
	Queued           int      `json:"queued"`
	Created          int64    `json:"created"`
	Posted           int64    `json:"posted"`
	RateLimited      int64    `json:"rate_limited"`
	Errors           int64    `json:"errors"`
	LastError        string   `json:"last_error,omitempty"`
	DeferredToBridge int      `json:"deferred_to_bridge"`
	Note             string   `json:"note,omitempty"`
	EnvOverride      string   `json:"env_override,omitempty"`
}

func (a *agentThreadsManager) snapshot() agentThreadsStateJSON {
	if a == nil {
		return agentThreadsStateJSON{}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	set, note := a.settings, a.note
	if a.mirror == nil {
		if s, err := agentThreadsLoadSettings(chatbridge.ConfigPath()); err == nil {
			set = s
		}
	}
	out := agentThreadsStateJSON{
		Enabled: set.Enabled, DryRun: set.DryRun, SharedSources: set.SharedSources, SessionAgents: set.SessionAgents,
		ChannelName: set.ChannelName, Running: a.cancel != nil, Note: note,
		EnvOverride: agentthreads.EnvOverride(),
	}
	if a.mirror != nil {
		st := a.mirror.Status()
		out.ChannelState, out.Reason = st.ChannelState, st.Reason
		out.Threads, out.Queued, out.Created, out.Posted = st.Threads, st.Queued, st.Created, st.Posted
		out.RateLimited, out.Errors, out.LastError = st.RateLimited, st.Errors, st.LastError
		out.DeferredToBridge = st.Deferred
	}
	return out
}

func (a *agentThreadsManager) sessionList() []agentthreads.SessionSnapshot {
	if a.r == nil || a.r.termHub == nil {
		return nil
	}
	rows := a.r.listTerminalSessionsJSON()
	titles := a.r.termHub.DisplayTitles()
	out := make([]agentthreads.SessionSnapshot, 0, len(rows))
	for _, row := range rows {
		s := snapshotFromRow(row)
		s.Title = terminalFeedTitle(titles, row.ID, row.Title)
		out = append(out, s)
	}
	return out
}

func snapshotFromRow(row terminalSessionJSON) agentthreads.SessionSnapshot {
	s := agentthreads.SessionSnapshot{
		ID: row.ID, Title: row.Title, Agent: row.Agent, Cwd: row.Cwd, Account: row.ClaudeAccount,
		AgentSessionID: row.AgentSessionID, QuotaKind: row.QuotaKind, Created: row.Created,
		Updated: row.Updated, Dormant: row.Dormant,
	}
	if s.Agent == "" {
		s.Agent = row.LiveAgent
	}
	if f := row.ClaudeFailover; f != nil {
		s.FailoverFrom, s.FailoverTo, s.AllExhausted = f.FromAccount, f.ToAccount, f.AllExhausted
	}
	return s
}

func (a *agentThreadsManager) auditRows() []agentthreads.AuditRecord {
	if a.r == nil || a.r.db == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rows, err := a.r.db.QueryAuditRecent(ctx, agentThreadsAuditMax)
	if err != nil {
		return nil
	}
	return auditRecords(rows)
}

func (a *agentThreadsManager) auditPage(ts int64, afterID string, limit int) []agentthreads.AuditRecord {
	if a.r == nil || a.r.db == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rows, err := a.r.db.QueryAuditAfter(ctx, ts, afterID, limit)
	if err != nil {
		return nil
	}
	return auditRecords(rows)
}

func auditRecords(rows []db.AuditRow) []agentthreads.AuditRecord {
	out := make([]agentthreads.AuditRecord, 0, len(rows))
	for _, r := range rows {
		rec := agentthreads.AuditRecord{
			ID: r.ID, Tool: r.Tool, Input: r.Input, Decision: r.Decision, At: time.Unix(r.Timestamp, 0),
		}
		if r.RuleID != nil {
			rec.RuleID = *r.RuleID
		}
		if r.Client != nil {
			rec.Client = *r.Client
		}
		if r.SessionID != nil {
			rec.SessionID = *r.SessionID
		}
		out = append(out, rec)
	}
	return out
}

func claudeDirs(accountsFile string) []agentthreads.ClaudeDir {
	var dirs []agentthreads.ClaudeDir
	if home := config.Home(); home != "" {
		dirs = append(dirs, agentthreads.ClaudeDir{Path: filepath.Join(home, ".claude"), Account: agentthreads.DefaultAccount})
	}
	for _, id := range agentthreads.AccountIDs(accountsFile) {
		if id != agentthreads.DefaultAccount {
			dirs = append(dirs, agentthreads.ClaudeDir{Path: config.Path("claude-accounts", id), Account: id})
		}
	}
	return dirs
}

func (a *agentThreadsManager) pollers(set agentthreads.Settings, m *agentthreads.Mirror) []agentthreads.Poller {
	host := set.Host
	if host == "" {
		host = agentThreadsHostName()
	}
	accountsFile := config.Path("terminal", "claude-accounts.json")
	fs := agentthreads.ClaudeFS{Dirs: claudeDirs(accountsFile)}
	ps := []agentthreads.Poller{
		&agentthreads.SessionPoller{
			List:    a.sessionList,
			Prompt:  func(id string) string { return fs.Info(id).Prompt },
			CwdFor:  func(id string) string { return fs.Info(id).Cwd },
			Host:    host,
			Agents:  set.SessionAgents,
			Orphans: m.OrphanSessions,
			Turns:   &agentthreads.TurnLog{FS: fs, Store: m.Store()},
		},
		&agentthreads.AuditPoller{
			Fetch: a.auditRows, FetchPage: a.auditPage, PageSize: agentThreadsAuditMax,
			Logf:   func(f string, args ...any) { log.Printf("[agentthreads] "+f, args...) },
			Enrich: fs.Info, Host: host, Store: m.Store(), Lookback: set.Lookback(),
		},
		&agentthreads.ClaudePoller{FS: fs, Host: host},
		&agentthreads.AccountPoller{Path: accountsFile, Host: host},
		a.cloudPoller(set, m),
	}
	if set.SharedSources {
		base := os.Getenv(agentThreadsBoardEnv)
		ps = append(ps,
			&agentthreads.BoardPoller{
				Src:   &agentthreads.BoardClient{Base: base, HTTP: &http.Client{Timeout: 5 * time.Second}},
				Store: m.Store(), Lookback: set.Lookback(),
			},
			&agentthreads.MailboxPoller{Dir: config.Path("mailbox", "swarm"), Host: host, Lookback: set.Lookback()},
		)
	}
	return ps
}

func bridgeThreadLookup(rt *chatbridge.Router) func(string) (string, string, bool, error) {
	if rt == nil {
		return nil
	}
	return func(sessionID string) (string, string, bool, error) {
		for _, b := range rt.ListBindings() {
			if b.SessionID == sessionID && b.Provider == "discord" && b.State == chatbridge.BindingActive && !b.Mirror && b.ThreadID != "" {
				return b.ChannelID, b.ThreadID, true, nil
			}
		}
		return "", "", false, nil
	}
}

func (m *chatbridgeManager) bridgeThreadForSession(sessionID string) (string, string, bool, error) {
	return bridgeThreadLookup(m.view().rt)(sessionID)
}

func mirrorCloudRegistryPath() string {
	if config.Home() == "" && os.Getenv("SIGMASHAKE_HOME") == "" {
		return ""
	}
	return cloudRegistryPath()
}

func (a *agentThreadsManager) cloudPoller(set agentthreads.Settings, m *agentthreads.Mirror) agentthreads.Poller {
	return &agentthreads.CloudPoller{
		Path: mirrorCloudRegistryPath(), Store: m.Store(), Lookback: set.Lookback(), Report: m.ReportError,
		Redact: m.RedactText,
	}
}

func (a *agentThreadsManager) current() *agentthreads.Mirror {
	if a == nil {
		return nil
	}
	return a.live.Load()
}

type threadDirectory struct{ a *agentThreadsManager }

func (a *agentThreadsManager) directory() chatbridge.ThreadDirectory { return threadDirectory{a} }

func (d threadDirectory) SessionForThread(threadID string) (string, bool) {
	if m := d.a.current(); m != nil {
		return m.SessionForThread(threadID)
	}
	return "", false
}

func (d threadDirectory) RegisterThread(sessionID, agent, channelID, threadID string) {
	if m := d.a.current(); m != nil {
		m.RegisterThread(sessionID, agent, channelID, threadID)
	}
}

func (d threadDirectory) OwnsLog(sessionID string) bool {
	m := d.a.current()
	return m != nil && m.OwnsLog(sessionID)
}

func (d threadDirectory) ClaimsSession(sessionID, agent, channelID string) bool {
	m := d.a.current()
	return m != nil && m.ClaimsSession(sessionID, agent, channelID)
}

var _ chatbridge.SessionClaimer = threadDirectory{}

func (d threadDirectory) AdoptWindow() time.Duration {
	if m := d.a.current(); m != nil {
		return m.AdoptWindow()
	}
	return 0
}

var _ chatbridge.AdoptWindower = threadDirectory{}

func (d threadDirectory) UserTitle(threadID, name string) (string, bool) {
	if m := d.a.current(); m != nil {
		return m.UserTitle(threadID, name)
	}
	return "", false
}

func (d threadDirectory) LiveThreads() []chatbridge.ThreadRef {
	m := d.a.current()
	if m == nil {
		return nil
	}
	live := m.LiveThreads()
	if len(live) == 0 {
		return nil
	}
	out := make([]chatbridge.ThreadRef, len(live))
	for i, t := range live {
		out[i] = chatbridge.ThreadRef(t)
	}
	return out
}

func (a *agentThreadsManager) startBlocked(set agentthreads.Settings, token string) bool {
	switch {
	case !set.Enabled:
		return true
	case !chatbridgePluginEnabled():
		a.note = "discord plugin disabled"
		return true
	case token == "" && !set.DryRun:
		a.note = "no Discord bot token in the chatbridge config"
		log.Printf("[agentthreads] %s", a.note)
		return true
	}
	return false
}

func (a *agentThreadsManager) start(cm *chatbridgeManager) {
	if a == nil {
		return
	}
	cfg := cm.view().cfg
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil || cm.closed.Load() {
		return
	}
	set, err := agentThreadsLoadSettings(chatbridge.ConfigPath())
	a.settings = set
	if err != nil {
		a.note = "settings: " + err.Error()
		log.Printf("[agentthreads] %s", a.note)
		return
	}
	a.note = ""
	token := cfg.Discord.BotToken
	if a.startBlocked(set, token) {
		return
	}
	store, err := agentthreads.OpenStore(agentthreads.StorePath(config.Dir()))
	if err != nil {
		a.note = "state file: " + err.Error()
		log.Printf("[agentthreads] %s", a.note)
		return
	}
	opt := agentthreads.Options{
		Settings: set, Store: store, Secrets: cfg.Secrets(),
		ThreadForSession: cm.bridgeThreadForSession,
		OwnsTerminals:    cm.mirrorOwnsTerminals,
		NameRedactor:     chatbridge.NewThreadNameRedactor(cfg.Secrets()...),
	}
	if !set.DryRun {
		opt.API = agentThreadsAPI(token)
	}
	if ids := cfg.Discord.ChannelIDs; len(ids) > 0 {
		opt.BridgeChannelID = ids[0]
	}
	mirror, err := agentthreads.NewMirror(opt)
	if err != nil {
		a.note = err.Error()
		return
	}
	svc := a.newService(set, mirror)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	a.mirror, a.cancel, a.done = mirror, cancel, done
	a.live.Store(mirror)
	go func() {
		defer close(done)
		svc.Run(ctx)
	}()
}

func (a *agentThreadsManager) newService(set agentthreads.Settings, mirror *agentthreads.Mirror) *agentthreads.Service {
	return &agentthreads.Service{
		M: mirror, Pollers: a.pollers(set, mirror), PollEvery: set.Poll(),
		Logf: func(f string, args ...any) { log.Printf("[agentthreads] "+f, args...) },
	}
}

func (a *agentThreadsManager) stop() {
	if a == nil {
		return
	}
	a.mu.Lock()
	cancel, done := a.cancel, a.done
	a.cancel, a.done = nil, nil
	a.mirror = nil
	a.live.Store(nil)
	a.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	select {
	case <-done:
	case <-time.After(agentThreadsStopWait):
	}
}

func (m *chatbridgeManager) handleAgentThreadsState(w http.ResponseWriter, _ *http.Request) {
	if !m.gateOK(w) {
		return
	}
	writeJSON(w, http.StatusOK, m.at.snapshot())
}

func (m *chatbridgeManager) handleAgentThreadsSettings(w http.ResponseWriter, req *http.Request) {
	if !m.gateOK(w) {
		return
	}
	var patch agentthreads.SettingsPatch
	if err := readJSONBody(req, &patch); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if patch.Empty() {
		writeError(w, http.StatusBadRequest, "set at least one of enabled, dry_run, shared_sources, session_agents")
		return
	}
	if err := patch.Validate(terminal.KnownAgentIDs()); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := agentthreads.SaveSettings(chatbridge.ConfigPath(), patch); err != nil {
		log.Printf("[agentthreads] save settings: %v", err)
		writeError(w, http.StatusInternalServerError, "could not store the settings")
		return
	}
	m.at.stop()
	m.at.start(m)
	writeJSON(w, http.StatusOK, m.at.snapshot())
}
