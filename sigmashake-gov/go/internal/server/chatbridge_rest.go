package server

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/chatbridge"
)

const chatbridgeStopWait = 3 * time.Second

var (
	chatbridgeRunDone    atomic.Pointer[func(*chatbridgeManager)]
	chatbridgeLoadConfig = chatbridge.LoadConfig
	chatbridgeTransports = func(cfg chatbridge.Config, bus *chatbridge.EventBus) []chatbridge.Transport {
		var ts []chatbridge.Transport
		if cfg.Discord.BotToken != "" {
			ts = append(ts, chatbridge.NewDiscord(cfg, chatbridge.DiscordOptions{Bus: bus}))
		}
		if cfg.Slack.AppToken != "" && cfg.Slack.BotToken != "" {
			ts = append(ts, chatbridge.NewSlack(cfg, chatbridge.SlackOptions{Bus: bus}))
		}
		return ts
	}
	chatbridgePluginEnabled = discordPluginEnabled
	chatbridgePingEvery     = 15 * time.Second
)

func chatbridgeTerminalURL(sessionID string) string {
	port := int(servePortActual.Load())
	if port <= 0 {
		port = defaultPort
	}
	return fmt.Sprintf("http://127.0.0.1:%d/terminal?session=%s", port, url.QueryEscape(sessionID))
}

type chatbridgeManager struct {
	r *Router

	reloadMu sync.Mutex
	closed   atomic.Bool
	loaded   bool
	cfg      chatbridge.Config
	cfgErr   error
	bus      *chatbridge.EventBus
	rt       *chatbridge.Router
	live     atomic.Pointer[chatbridge.Router]
	sp       *chatSpawner
	at       *agentThreadsManager

	mu         sync.Mutex
	transports map[string]chatbridge.Transport
	cancel     context.CancelFunc
	done       chan struct{}

	bootMu       sync.Mutex
	bootGate     chan struct{}
	bootGateOnce sync.Once
}

func (m *chatbridgeManager) gate() chan struct{} {
	m.bootMu.Lock()
	defer m.bootMu.Unlock()
	return m.bootGate
}

func (m *chatbridgeManager) expectBootStart() {
	if m == nil {
		return
	}
	m.bootMu.Lock()
	defer m.bootMu.Unlock()
	if m.bootGate == nil {
		m.bootGate = make(chan struct{})
	}
}

func (m *chatbridgeManager) bootStarted() {
	if m == nil {
		return
	}
	if g := m.gate(); g != nil {
		m.bootGateOnce.Do(func() { close(g) })
	}
}

func (m *chatbridgeManager) waitBootStart(ctx context.Context) {
	if m == nil {
		return
	}
	g := m.gate()
	if g == nil {
		return
	}
	select {
	case <-g:
		return
	default:
	}
	if hook := chatbridgeBootWaitHook; hook != nil {
		hook()
	}
	timer := time.NewTimer(chatbridgeBootWaitMax)
	defer timer.Stop()
	select {
	case <-g:
	case <-ctx.Done():
	case <-timer.C:
	}
}

func (m *chatbridgeManager) gated(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		m.waitBootStart(req.Context())
		h(w, req)
	}
}

func (r *Router) registerChatbridge() {
	m := &chatbridgeManager{r: r, at: &agentThreadsManager{r: r}}
	r.chatbridge = m
	r.mux.HandleFunc("GET /api/chatbridge/state", m.gated(m.handleState))
	r.mux.HandleFunc("GET /api/chatbridge/events", m.gated(m.handleEvents))
	r.mux.HandleFunc("GET /api/chatbridge/needs-input", m.gated(m.handleNeedsInput))
	r.mux.HandleFunc("GET /api/chatbridge/mirror", m.gated(m.handleMirrorState))
	r.mux.HandleFunc("POST /api/chatbridge/mirror", m.gated(m.handleMirrorSet))
	r.mux.HandleFunc("GET /api/agent-threads", m.gated(m.handleAgentThreadsState))
	r.mux.HandleFunc("POST /api/agent-threads/settings", m.gated(m.handleAgentThreadsSettings))
}

func (m *chatbridgeManager) init() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loaded {
		return
	}
	m.build()
}

func (m *chatbridgeManager) build() {
	cfg, err := chatbridgeLoadConfig("")
	m.loaded = true
	m.cfg, m.cfgErr = cfg, err
	m.bus = chatbridge.NewEventBus()
	m.bus.AddSecrets(cfg.Secrets()...)
	m.sp = newChatSpawner(m.r)
	m.rt = chatbridge.NewRouter(cfg, m.sp, m.bus, chatbridgeTerminalURL)
	m.rt.SetThreadDirectory(m.at.directory())
	m.rt.SetAccessAudit(m.r.chatbridgeAccessAudit)
	if err != nil {
		m.bus.Publish(chatbridge.Event{Kind: chatbridge.EvError, Text: "config: " + err.Error()})
	}
	m.live.Store(m.rt)
}

type cbView struct {
	cfg    chatbridge.Config
	cfgErr error
	bus    *chatbridge.EventBus
	rt     *chatbridge.Router
	sp     *chatSpawner
}

func (m *chatbridgeManager) view() cbView {
	m.init()
	m.mu.Lock()
	defer m.mu.Unlock()
	return cbView{cfg: m.cfg, cfgErr: m.cfgErr, bus: m.bus, rt: m.rt, sp: m.sp}
}

func (m *chatbridgeManager) mirrorOwnsTerminals() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cancel != nil && m.cfg.Discord.Mirror
}

func (m *chatbridgeManager) bridgeView() (map[string]string, int64) {
	if m == nil {
		return nil, 0
	}
	rt := m.live.Load()
	if rt == nil {
		return nil, 0
	}
	rev := rt.BindingsRev()
	states := map[string]string{}
	for _, b := range rt.ListBindings() {
		if b.Mirror {
			continue
		}
		if states[b.SessionID] != chatbridge.BindingActive {
			states[b.SessionID] = b.State
		}
	}
	return states, rev
}

func (s *Server) StartChatBridge() {
	m := s.router.chatbridge
	run := func() {
		defer func() {
			if f := chatbridgeRunDone.Load(); f != nil {
				(*f)(m)
			}
		}()
		m.start()
		m.at.start(m)
	}
	seed := s.router.pluginSeed
	if seed == nil {
		run()
		return
	}
	select {
	case <-seed:
		run()
	default:
		go func() {
			<-seed
			run()
		}()
	}
}

func (m *chatbridgeManager) startUsageBoards(ctx context.Context, wg *sync.WaitGroup, ts []chatbridge.Transport) {
	for _, t := range ts {
		if dc, ok := t.(*chatbridge.Discord); ok && m.cfg.UsageBoardOn() {
			opt := m.usageBoardOptions()
			wg.Add(1)
			go func() {
				defer wg.Done()
				chatbridgeUsageBoard(ctx, dc, opt)
			}()
		}
	}
}

func (m *chatbridgeManager) start() {
	m.init()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed.Load() || m.cancel != nil || !m.cfg.Enabled {
		return
	}
	ts := chatbridgeTransports(m.cfg, m.bus)
	if !chatbridgePluginEnabled() {
		ts = withoutDiscord(ts)
	}
	if len(ts) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	m.cancel, m.done = cancel, done
	m.transports = make(map[string]chatbridge.Transport, len(ts))
	for _, t := range ts {
		m.transports[t.Name()] = t
	}
	rt := m.rt
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = rt.Run(ctx, ts...)
	}()
	m.startUsageBoards(ctx, &wg, ts)
	go func() {
		wg.Wait()
		close(done)
	}()
}

func (m *chatbridgeManager) shutdown() {
	if m == nil {
		return
	}
	m.closed.Store(true)
	m.stop()
}

func (m *chatbridgeManager) stop() {
	if m == nil {
		return
	}
	m.at.stop()
	m.stopBridge()
}

func (m *chatbridgeManager) stopBridge() {
	m.mu.Lock()
	cancel, done := m.cancel, m.done
	m.cancel, m.done, m.transports = nil, nil, nil
	m.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	select {
	case <-done:
	case <-time.After(chatbridgeStopWait):
	}
}

func (m *chatbridgeManager) reload() {
	m.reloadMu.Lock()
	defer m.reloadMu.Unlock()
	m.stop()
	m.mu.Lock()
	m.build()
	m.mu.Unlock()
	m.start()
	m.at.start(m)
}

func (m *chatbridgeManager) gateOK(w http.ResponseWriter) bool {
	if !chatbridgePluginEnabled() {
		writeJSON(w, http.StatusConflict, map[string]any{
			"ok":      false,
			"code":    "plugin_disabled",
			"error":   "discord plugin disabled",
			"message": "The Discord plugin is not installed or is disabled. Enable it in Hub, Plugins.",
		})
		return false
	}
	return true
}

type chatbridgeConnectorJSON struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Detail string `json:"detail"`
	Since  string `json:"since"`
}

const chatbridgeStateEvents = 100

const chatbridgeStateEndedBindings = 50

func capStateBindings(all []chatbridge.Binding, maxEnded int) ([]chatbridge.Binding, int, int) {
	endedTotal := 0
	for _, b := range all {
		if b.State == chatbridge.BindingEnded {
			endedTotal++
		}
	}
	skip := endedTotal - maxEnded
	out := make([]chatbridge.Binding, 0, len(all)-max(skip, 0))
	for _, b := range all {
		if b.State == chatbridge.BindingEnded && skip > 0 {
			skip--
			continue
		}
		out = append(out, b)
	}
	return out, len(all), endedTotal
}

func recentChatbridgeEvents(bus *chatbridge.EventBus, n int) []chatbridge.Event {
	ev := bus.Recent(0)
	if len(ev) > n {
		ev = ev[len(ev)-n:]
	}
	if ev == nil {
		ev = []chatbridge.Event{}
	}
	return ev
}

type chatbridgeStateJSON struct {
	Enabled    bool                      `json:"enabled"`
	Running    bool                      `json:"running"`
	Connectors []chatbridgeConnectorJSON `json:"connectors"`
	Config     chatbridge.Config         `json:"config"`
	Bindings   []chatbridge.Binding      `json:"bindings"`

	BindingsTotal      int `json:"bindings_total"`
	BindingsEndedTotal int `json:"bindings_ended_total"`

	Events              []chatbridge.Event          `json:"events"`
	NeedsInput          chatbridge.NeedsInputStatus `json:"needs_input"`
	Agents              []chatbridge.AgentInfo      `json:"agents"`
	Projects            []string                    `json:"projects"`
	Error               string                      `json:"error,omitempty"`
	AgentThreads        agentThreadsStateJSON       `json:"agent_threads"`
	MirrorBindings      int                         `json:"mirror_bindings"`
	MirrorBlockedReason string                      `json:"mirror_blocked_reason,omitempty"`
	MirrorDropped       int64                       `json:"mirror_dropped"`
	ControlWarnings     []string                    `json:"control_warnings"`
}

func (m *chatbridgeManager) connectorRows() []chatbridgeConnectorJSON {
	m.mu.Lock()
	defer m.mu.Unlock()
	configured := map[string]bool{
		"discord": m.cfg.Discord.BotToken != "",
		"slack":   m.cfg.Slack.AppToken != "" && m.cfg.Slack.BotToken != "",
	}
	rows := make([]chatbridgeConnectorJSON, 0, 2)
	for _, name := range []string{"discord", "slack"} {
		if t, ok := m.transports[name]; ok {
			st := t.Status()
			row := chatbridgeConnectorJSON{Name: name, State: st.State, Detail: st.Detail}
			if !st.Since.IsZero() {
				row.Since = st.Since.UTC().Format(time.RFC3339)
			}
			rows = append(rows, row)
			continue
		}
		detail := "not configured"
		switch {
		case !configured[name]:
		case !m.cfg.Enabled:
			detail = "disabled"
		default:
			detail = "not running"
		}
		rows = append(rows, chatbridgeConnectorJSON{Name: name, State: chatbridge.StateDisconnected, Detail: detail})
	}
	return rows
}

func (m *chatbridgeManager) handleState(w http.ResponseWriter, req *http.Request) {
	if !m.gateOK(w) {
		return
	}
	v := m.view()
	m.mu.Lock()
	running := m.cancel != nil
	m.mu.Unlock()
	projects := make([]string, 0, len(v.cfg.Projects))
	for name := range v.cfg.Projects {
		projects = append(projects, name)
	}
	sort.Strings(projects)
	st := chatbridgeStateJSON{
		Enabled:    v.cfg.Enabled,
		Running:    running,
		Connectors: m.connectorRows(),
		Config:     v.cfg.Redacted(),
		Events:     recentChatbridgeEvents(v.bus, chatbridgeStateEvents),
		NeedsInput: v.rt.NeedsInputStatus(),
		Agents:     v.sp.Agents(),
		Projects:   projects,

		MirrorBindings:      v.rt.MirrorBindings(),
		MirrorDropped:       v.rt.MirrorDropped(),
		MirrorBlockedReason: v.rt.MirrorBlockedReason(),
	}
	maxEnded := chatbridgeStateEndedBindings
	if req.URL.Query().Get("bindings") == "all" {
		maxEnded = math.MaxInt
	}
	st.Bindings, st.BindingsTotal, st.BindingsEndedTotal = capStateBindings(v.rt.ListBindings(), maxEnded)
	st.AgentThreads = m.at.snapshot()
	if st.ControlWarnings = v.rt.ControlWarnings(); st.ControlWarnings == nil {
		st.ControlWarnings = []string{}
	}
	if st.Bindings == nil {
		st.Bindings = []chatbridge.Binding{}
	}
	if v.cfgErr != nil {
		st.Error = v.cfgErr.Error()
	}
	writeJSON(w, http.StatusOK, st)
}

func (m *chatbridgeManager) handleNeedsInput(w http.ResponseWriter, _ *http.Request) {
	if !m.gateOK(w) {
		return
	}
	writeJSON(w, http.StatusOK, m.view().rt.NeedsInputStatus())
}

func chatbridgeSince(req *http.Request) int64 {
	raw := req.Header.Get("Last-Event-ID")
	if raw == "" {
		raw = req.URL.Query().Get("since")
	}
	n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func writeChatbridgeEvent(w http.ResponseWriter, e chatbridge.Event) error {
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "id: %d\ndata: %s\n\n", e.Seq, b)
	return err
}

func (m *chatbridgeManager) handleEvents(w http.ResponseWriter, req *http.Request) {
	if !m.gateOK(w) {
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}
	bus := m.view().bus
	live, cancel := bus.Subscribe()
	defer cancel()

	chatbridgeEventsStart(w)

	last := chatbridgeSince(req)
	for _, e := range bus.Recent(last) {
		if writeChatbridgeEvent(w, e) != nil {
			return
		}
		last = e.Seq
	}
	fl.Flush()

	chatbridgeEventsPump(req.Context(), w, fl, live, last)
}

func chatbridgeEventsPump(ctx context.Context, w http.ResponseWriter, fl http.Flusher, live <-chan chatbridge.Event, last int64) {
	ping := time.NewTicker(chatbridgePingEvery)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ping.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
		case e, open := <-live:
			flush, ok := chatbridgeEmitLive(w, e, open, &last)
			if !ok {
				return
			}
			if !flush {
				continue
			}
		}
		fl.Flush()
	}
}

func chatbridgeEventsStart(w http.ResponseWriter) {
	hdr := w.Header()
	hdr.Set("Content-Type", "text/event-stream")
	hdr.Set("Cache-Control", "no-cache")
	hdr.Set("Connection", "keep-alive")
	hdr.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, ": connected\n\n")
}

func chatbridgeEmitLive(w http.ResponseWriter, e chatbridge.Event, open bool, last *int64) (flush, ok bool) {
	if !open {
		return false, false
	}
	if e.Seq <= *last {
		return false, true
	}
	if writeChatbridgeEvent(w, e) != nil {
		return false, false
	}
	*last = e.Seq
	return true, true
}
