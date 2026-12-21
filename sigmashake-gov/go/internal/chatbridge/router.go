package chatbridge

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/chatmd"
)

const (
	maxLiveSessions = 8
	screenLines     = 40
	maxScreenRunes  = 1800
	maxReasonRunes  = 200
	maxLaneQueue    = 32
)

type Router struct {
	cfg         Config
	sp          Spawner
	bus         *EventBus
	terminalURL func(sessionID string) string
	store       *bindingStore
	host        string
	mir         mirrorRuntime

	mu         sync.Mutex
	baseCtx    context.Context
	transports map[string]Transport
	relays     map[string]context.CancelFunc
	buckets    map[string]*bucket
	inputAt    map[string]time.Time
	prompts    map[string]*promptState
	menuHeld   map[string]withheldMenu
	iw         *inputWatch
	dir        ThreadDirectory
	access     func(AccessRecord)
	watchers   map[string]context.CancelFunc
	warned     map[string]bool

	memoMu      sync.Mutex
	promptMemos map[string]promptMemo

	laneMu  sync.Mutex
	lanes   map[string][]Inbound
	spawnMu sync.Mutex

	now               func() time.Time
	sleep             func(ctx context.Context, d time.Duration) error
	pollEvery         time.Duration
	statusEvery       time.Duration
	transcriptWait    time.Duration
	transcriptMissing time.Duration
	submitDelay       time.Duration
	laneWait          time.Duration
	outputIdle        time.Duration
	promptIdle        time.Duration
	verifyDelay       time.Duration
	restartMin        time.Duration
	restartMax        time.Duration
	mirrorPoll        time.Duration
}

func NewRouter(cfg Config, sp Spawner, bus *EventBus, terminalURL func(sessionID string) string) *Router {
	if bus == nil {
		bus = NewEventBus()
	}
	bus.AddSecrets(cfg.Secrets()...)
	r := &Router{
		cfg: cfg, sp: sp, bus: bus, terminalURL: terminalURL,
		transports: map[string]Transport{}, relays: map[string]context.CancelFunc{}, buckets: map[string]*bucket{},
		inputAt: map[string]time.Time{}, lanes: map[string][]Inbound{},
		prompts: map[string]*promptState{}, menuHeld: map[string]withheldMenu{}, iw: newInputWatch(), watchers: map[string]context.CancelFunc{}, warned: map[string]bool{},
		now: time.Now, sleep: sleepCtx, mirrorPoll: 3 * time.Second,
		pollEvery: 500 * time.Millisecond, statusEvery: time.Second,
		transcriptWait: 5 * time.Second, transcriptMissing: 30 * time.Second,
		submitDelay: 150 * time.Millisecond, outputIdle: 3 * time.Second,
		promptIdle: 1500 * time.Millisecond, verifyDelay: 700 * time.Millisecond,
		restartMin: 2 * time.Second, restartMax: time.Minute,
	}
	r.host = cfg.hostLabel()
	r.mir = newMirrorRuntime()
	if _, ok := cfg.commandsMode(); !ok {
		r.pub(Event{Kind: EvError, Provider: "discord", Text: "config: unknown discord.commands value; top-level commands are off (use all, addressed, or off)"})
	}
	if err := installFingerprintKey(); err != nil {
		r.iw.fail(err.Error())
	}
	r.iw.load(NeedsInputStatePath())
	st, err := openStore(StatePath())
	r.store = st
	if err != nil {
		r.pub(Event{Kind: EvError, Text: "sessions.json: " + err.Error()})
	}
	endStaleBindings(st, sp, cfg)
	return r
}

func endStaleBindings(st *bindingStore, sp Spawner, cfg Config) {
	for _, b := range st.all() {
		off := b.Origin == OriginMirror && !cfg.Discord.Mirror
		if b.State == BindingActive && (off || !sp.Alive(b.SessionID)) {
			_ = st.endOne(b)
		}
	}
}

func (r *Router) ListBindings() []Binding { return r.store.all() }

func (r *Router) BindingsRev() int64 { return r.store.rev.Load() }

func (r *Router) Bus() *EventBus { return r.bus }

func (r *Router) pub(e Event) { r.bus.Publish(e) }

func (r *Router) register(t Transport) {
	r.mu.Lock()
	r.transports[t.Name()] = t
	r.mu.Unlock()
}

func (r *Router) transport(name string) Transport {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.transports[name]
}

func (r *Router) Run(ctx context.Context, transports ...Transport) error {
	r.mu.Lock()
	r.baseCtx = ctx
	r.mu.Unlock()
	in := make(chan Inbound, 64)
	var wg sync.WaitGroup
	for _, t := range transports {
		r.register(t)
		wg.Add(2)
		go func() { defer wg.Done(); r.runTransport(ctx, t, in) }()
		go func() { defer wg.Done(); r.statusLoop(ctx, t) }()
	}
	r.restoreRelays(ctx)
	wg.Add(2)
	go func() { defer wg.Done(); r.runInputWatch(ctx) }()
	go func() { defer wg.Done(); r.mirrorLoop(ctx) }()
	for _, t := range transports {
		if n, ok := t.(RateLimitNotifier); ok {
			n.OnRateLimit(r.mirrorPause)
		}
	}
	r.startMirror(ctx, &wg)
	for {
		select {
		case <-ctx.Done():
			wg.Wait()
			return nil
		case m := <-in:
			r.runInbound(ctx, &wg, m)
		}
	}
}

func (r *Router) restoreRelays(ctx context.Context) {
	for _, b := range r.store.all() {
		switch {
		case b.State != BindingActive:
		case b.Origin == OriginMirror && r.cfg.Discord.Mirror:
			r.startMirrorRelay(ctx, b)
		case b.Origin != OriginMirror:
			r.startRelay(ctx, b)
		}
	}
}

func (r *Router) runInbound(ctx context.Context, wg *sync.WaitGroup, m Inbound) {
	t := r.transport(m.Provider)
	if t == nil {
		return
	}
	if m.Kind == KindThreadRename {
		r.handleRename(m)
		return
	}
	r.dispatch(ctx, wg, t, m)
}

func laneKey(m Inbound) string {
	id := m.ThreadID
	if id == "" || id == m.ChannelID {
		id = "c:" + m.ChannelID
	}
	return m.Provider + "|" + id
}

func (r *Router) dispatch(ctx context.Context, wg *sync.WaitGroup, t Transport, m Inbound) {
	key := laneKey(m)
	r.laneMu.Lock()
	q, running := r.lanes[key]
	if len(q) >= maxLaneQueue {
		r.laneMu.Unlock()
		r.pub(Event{Kind: EvError, Provider: m.Provider, ChannelID: m.ChannelID, ThreadID: m.ThreadID, Text: "lane full: message dropped"})
		return
	}
	r.lanes[key] = append(q, m)
	r.laneMu.Unlock()
	if running {
		return
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			r.laneMu.Lock()
			q := r.lanes[key]
			if len(q) == 0 {
				delete(r.lanes, key)
				r.laneMu.Unlock()
				return
			}
			next := q[0]
			r.lanes[key] = q[1:]
			r.laneMu.Unlock()
			r.Handle(ctx, t, next)
		}
	}()
}

func (r *Router) runTransport(ctx context.Context, t Transport, in chan<- Inbound) {
	backoff := r.restartMin
	for ctx.Err() == nil {
		started := r.now()
		err := t.Run(ctx, in)
		if ctx.Err() != nil {
			return
		}
		text := "transport stopped"
		if err != nil {
			text = err.Error()
		}
		r.pub(Event{Kind: EvError, Provider: t.Name(), Text: text})
		if r.now().Sub(started) > r.restartMax {
			backoff = r.restartMin
		}
		_ = r.sleep(ctx, backoff)
		if backoff *= 2; backoff > r.restartMax {
			backoff = r.restartMax
		}
	}
}

func (r *Router) statusLoop(ctx context.Context, t Transport) {
	var last ConnStatus
	first := true
	for {
		st := t.Status()
		if first || st.State != last.State || st.Detail != last.Detail {
			r.pub(Event{Kind: EvConnectorStatus, Provider: t.Name(), State: st.State, Text: st.Detail})
			last, first = st, false
		}
		if r.sleep(ctx, r.statusEvery) != nil {
			return
		}
	}
}

func (r *Router) deny(m Inbound, prov, reason string) {
	r.pub(Event{Kind: EvAuthzDenied, Provider: prov, ChannelID: m.ChannelID, ThreadID: m.ThreadID,
		User: m.UserID, State: reason, Text: reason})
}

func parseCommand(text string, mentions bool) (verb string, args []string, ok, explicit bool) {
	t := strings.TrimSpace(text)
	switch {
	case t == "!ssg" || strings.HasPrefix(t, "!ssg "):
		t, ok, explicit = strings.TrimSpace(strings.TrimPrefix(t, "!ssg")), true, true
	case mentions:
		t, ok = stripMentions(t), true
	default:
		return "", nil, false, false
	}
	f := strings.Fields(t)
	if len(f) == 0 {
		return "help", nil, ok, explicit
	}
	return strings.ToLower(f[0]), f[1:], ok, explicit
}

var threadVerbs = map[string]bool{"screen": true, "stop": true, "help": true, "prompt": true, "esc": true}

func (r *Router) Handle(ctx context.Context, t Transport, m Inbound) {
	prov := t.Name()
	r.register(t)
	b, bound, adopt := r.threadBinding(prov, m)
	text, ok := r.inboundText(prov, m, b, bound)
	if !ok {
		return
	}
	verb, args, isCmd, explicit := parseCommand(text, m.MentionsBot)
	if !bound && !isCmd {
		return
	}
	if !r.authorize(ctx, t, m, b, bound) {
		return
	}
	if adopt {
		r.adoptMirror(b)
	}
	r.pub(Event{Kind: EvChatInbound, Provider: prov, ChannelID: m.ChannelID, ThreadID: m.ThreadID, User: m.UserID, Text: m.Text})

	if !bound {
		r.command(ctx, t, m, nil, verb, args)
		return
	}
	r.handleBound(ctx, t, m, b, verb, args, isCmd && (explicit || knownVerb(verb)))
}

func (r *Router) inboundText(prov string, m Inbound, b Binding, bound bool) (string, bool) {
	if bound && b.Origin == OriginMirror && !r.cfg.Discord.Mirror {
		return "", false
	}
	if bound || prov != "discord" {
		return m.Text, true
	}
	return r.hostFilter(m.Text)
}

func (r *Router) authorize(ctx context.Context, t Transport, m Inbound, b Binding, bound bool) bool {
	prov := t.Name()
	refuse := func(reason string) {
		r.deny(m, prov, reason)
		if bound {
			r.auditThreadRefused(prov, m.UserID, b.SessionID, reason)
		}
	}
	channel := m.ChannelID
	if bound {
		channel = b.ChannelID
	}
	if !r.cfg.channelAllowed(prov, channel) {
		refuse("channel")
		r.warnChannelOff(ctx, t, m, b, bound)
		return false
	}
	if !r.cfg.userAllowed(prov, m.UserID) {
		if bound && b.Mirror && !r.warnOnce("deny:"+m.UserID+"|"+m.ThreadID) {
			return false
		}
		refuse("user")
		r.say(ctx, t, m, markWarn+"not authorized")
		return false
	}
	return true
}

func (r *Router) handleBound(ctx context.Context, t Transport, m Inbound, b Binding, verb string, args []string, command bool) {
	if command {
		r.command(ctx, t, m, &b, verb, args)
		return
	}
	if v, ok := bangVerb(m.Text); ok {
		r.command(ctx, t, m, &b, v, strings.Fields(m.Text)[1:])
		return
	}
	text := m.Text
	if m.MentionsBot {
		text = stripMentions(text)
	}
	if r.answerPrompt(ctx, t, m, b, text) {
		return
	}
	r.forward(ctx, t, m, b, text)
}

func bangVerb(text string) (verb string, ok bool) {
	v := strings.TrimPrefix(strings.ToLower(firstWord(text)), "!")
	if strings.HasPrefix(strings.TrimSpace(text), "!") && threadVerbs[v] {
		return v, true
	}
	return "", false
}

func knownVerb(v string) bool {
	switch v {
	case "spawn", "list", "stop", "screen", "prompt", "esc", "help":
		return true
	}
	return false
}

func firstWord(s string) string {
	f := strings.Fields(s)
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

func (r *Router) forward(ctx context.Context, t Transport, m Inbound, b Binding, text string) {
	alive := r.sp.Alive(b.SessionID)
	if !alive {
		r.endBinding(b.SessionID, "exited", false)
	}
	if b.State != BindingActive || !alive {
		r.say(ctx, t, m, markWarn+"session ended")
		return
	}
	line := sanitizeInput(text)
	if line == "" {
		r.say(ctx, t, m, markWarn+"nothing to send: the message has no text")
		return
	}
	if strings.HasPrefix(line, "!") {
		r.deny(m, t.Name(), "shell-mode")
		r.say(ctx, t, m, markWarn+"Shell mode (!) is disabled from chat.")
		return
	}
	if !r.iw.tryClaim(b.SessionID) {
		r.say(ctx, t, m, "another input for this session is in flight; try again")
		return
	}
	defer r.iw.release(b.SessionID)
	if r.secretPromptShown(b.SessionID) {
		r.say(ctx, t, m, "password prompt: answer locally")
		return
	}
	releaseLane := holdInputLane(ctx, r.sp, b.SessionID, r.laneWait)
	err := r.submitLine(ctx, b.SessionID, line)
	releaseLane()
	if err != nil {
		r.auditPartial(t.Name(), m.UserID, AccessActionThreadInput, b.SessionID, err)
		r.pub(Event{Kind: EvError, Provider: t.Name(), SessionID: b.SessionID, Text: "write: " + err.Error()})
		r.say(ctx, t, m, markWarn+"could not send input to the session: "+r.reason(err))
		return
	}
	r.markInput(b.SessionID)
	r.auditThread(t.Name(), m.UserID, AccessActionThreadInput, b.SessionID)
	r.pub(Event{Kind: EvSessionInput, Provider: t.Name(), ChannelID: b.ChannelID, ThreadID: b.ThreadID, User: m.UserID,
		SessionID: b.SessionID, Agent: b.Agent, Project: b.Project, Account: b.Account, Text: line})
	r.say(ctx, t, m, markOK+"sent to "+b.Agent)
}

func typeThenEnter(ctx context.Context, write func(string) error, sleep func(context.Context, time.Duration) error, delay time.Duration, line string) error {
	if err := write(line); err != nil {
		return err
	}
	if err := sleep(ctx, delay); err != nil {
		return err
	}
	return write("\r")
}

func (r *Router) secretPromptShown(sessionID string) bool {
	scr, err := r.sp.Screen(sessionID, screenLines)
	if err != nil {
		return false
	}
	p, ok := detectNeedsInput(sessionID, scr)
	return ok && p.secret()
}

func (r *Router) reason(err error) string {
	s := r.bus.Redact(StripANSI(err.Error()))
	if rs := []rune(s); len(rs) > maxReasonRunes {
		s = string(rs[:maxReasonRunes]) + "…"
	}
	return s
}

const helpText = "ssg chat bridge\n" +
	"!ssg spawn <agent> [project] [account]  - start a governed agent session in a new thread\n" +
	"!ssg list                              - active sessions\n" +
	"!ssg stop [session]   (in a thread: !stop)\n" +
	"!ssg screen [session] (in a thread: !screen) - current terminal screen\n" +
	"!ssg prompt [session] (in a thread: !prompt) - post the waiting menu again\n" +
	"!ssg esc [session]    (in a thread: !esc) - send Escape: cancel a menu or interrupt a running turn\n" +
	"In a session thread every other message is typed into the agent.\n" +
	"When the agent shows a menu, the thread posts it. Reply with the option number, or `esc` / `cancel` to close the menu."

func (r *Router) command(ctx context.Context, t Transport, m Inbound, b *Binding, verb string, args []string) {
	switch verb {
	case "help":
		r.say(ctx, t, m, markInfo+helpText+"\n"+r.catalog())
	case "list":
		r.cmdList(ctx, t, m)
	case "spawn":
		if b != nil {
			r.say(ctx, t, m, markWarn+"spawn from the channel, not from inside a session thread")
			return
		}
		r.cmdSpawn(ctx, t, m, args)
	case "stop", "screen", "prompt", "esc":
		target, ok := r.target(t.Name(), b, args)
		if !ok {
			r.say(ctx, t, m, markWarn+"unknown session; use `!ssg list`")
			return
		}
		switch verb {
		case "stop":
			r.cmdStop(ctx, t, m, target)
		case "prompt":
			r.cmdPrompt(ctx, t, m, target)
		case "esc":
			r.cmdEsc(ctx, t, m, target)
		default:
			r.cmdScreen(ctx, t, m, target)
		}
	default:
		r.say(ctx, t, m, markWarn+"unknown command; try `!ssg help`")
	}
}

func (r *Router) catalog() string {
	var ids []string
	for _, a := range r.sp.Agents() {
		ids = append(ids, a.ID)
	}
	projects := make([]string, 0, len(r.cfg.Projects))
	for p := range r.cfg.Projects {
		projects = append(projects, p)
	}
	sort.Strings(projects)
	return fmt.Sprintf("agents: %s | projects: %s | accounts: %s",
		orNone(ids), orNone(projects), orNone(r.sp.Accounts()))
}

func orNone(l []string) string {
	if len(l) == 0 {
		return "(none)"
	}
	return strings.Join(l, ", ")
}

func (r *Router) target(prov string, b *Binding, args []string) (Binding, bool) {
	if b != nil && len(args) == 0 {
		return *b, true
	}
	if len(args) == 0 {
		return Binding{}, false
	}
	var found Binding
	ok := false
	for _, tb := range r.store.forSession(args[0]) {
		if tb.Provider != prov {
			continue
		}
		if !ok || tb.State == BindingActive && found.State != BindingActive {
			found, ok = tb, true
		}
	}
	return found, ok
}

func (r *Router) cmdList(ctx context.Context, t Transport, m Inbound) {
	var lines []string
	listed := map[string]bool{}
	for _, b := range r.store.all() {
		if b.Provider != t.Name() || b.State != BindingActive || listed[b.SessionID] {
			continue
		}
		listed[b.SessionID] = true
		if !r.sp.Alive(b.SessionID) {
			r.endBinding(b.SessionID, "exited", true)
			continue
		}
		acct := b.Account
		if acct == "" {
			acct = "default"
		}
		lines = append(lines, fmt.Sprintf("[%s] %s  %s/%s  account=%s", r.host, b.SessionID, b.Agent, b.Project, acct))
	}
	if len(lines) == 0 {
		r.say(ctx, t, m, markInfo+"["+r.host+"] no active sessions")
		return
	}
	r.say(ctx, t, m, markInfo+strings.Join(lines, "\n"))
}

func (r *Router) cmdSpawn(ctx context.Context, t Transport, m Inbound, args []string) {
	tgt, ok := r.parseSpawn(ctx, t, m, args)
	if !ok {
		return
	}
	title := sanitizeTitle(r.bus.Redact(tgt.agent + " · " + tgt.project))
	b, ok := r.spawnBound(ctx, t, m, tgt, title)
	if !ok {
		return
	}
	r.pub(Event{Kind: EvSessionSpawn, Provider: t.Name(), ChannelID: m.ChannelID, ThreadID: b.ThreadID, User: m.UserID,
		SessionID: b.SessionID, Agent: b.Agent, Project: b.Project, Account: b.Account, Text: title})
	r.startRelay(ctx, b)
	hello := fmt.Sprintf(markOK+"session %s started: %s/%s. Type here to talk to it. !screen  !stop  !help", b.SessionID, b.Agent, b.Project)
	if r.terminalURL != nil {
		if u := r.terminalURL(b.SessionID); u != "" {
			hello += "\nterminal: " + u
		}
	}
	r.post(ctx, t, b.ChannelID, b.ThreadID, hello, false, b)
}

type spawnTarget struct {
	agent, dir, project, account string
}

const spawnUsage = "usage: !ssg spawn <agent> [project] [account]"

func (r *Router) parseSpawn(ctx context.Context, t Transport, m Inbound, args []string) (spawnTarget, bool) {
	agent, args, ok := r.spawnAgent(ctx, t, m, args)
	if !ok {
		return spawnTarget{}, false
	}
	project, account, extra := r.splitSpawnArgs(args)
	if extra {
		r.say(ctx, t, m, markWarn+spawnUsage)
		return spawnTarget{}, false
	}
	dir, project, msg := r.resolveProject(project)
	if msg != "" {
		r.say(ctx, t, m, markWarn+msg)
		return spawnTarget{}, false
	}
	if account != "" && !contains(r.sp.Accounts(), account) {
		r.say(ctx, t, m, markWarn+"unknown project or account "+r.quote(account)+"\n"+r.catalog())
		return spawnTarget{}, false
	}
	return spawnTarget{agent: agent, dir: dir, project: project, account: account}, true
}

func (r *Router) spawnAgent(ctx context.Context, t Transport, m Inbound, args []string) (string, []string, bool) {
	agent := r.cfg.DefaultAgent
	if len(args) > 0 {
		agent, args = args[0], args[1:]
	}
	if agent == "" {
		r.say(ctx, t, m, markWarn+spawnUsage+"\n"+r.catalog())
		return "", args, false
	}
	if !r.knownAgent(agent) {
		r.say(ctx, t, m, markWarn+"unknown agent "+r.quote(agent)+"\n"+r.catalog())
		return "", args, false
	}
	return agent, args, true
}

func (r *Router) knownAgent(agent string) bool {
	for _, a := range r.sp.Agents() {
		if a.ID == agent {
			return true
		}
	}
	return false
}

func (r *Router) splitSpawnArgs(args []string) (project, account string, extra bool) {
	if len(args) > 0 {
		if _, ok := r.cfg.Projects[args[0]]; ok {
			project, args = args[0], args[1:]
		}
	}
	if len(args) > 0 {
		account, args = args[0], args[1:]
	}
	return project, account, len(args) > 0
}

func (r *Router) spawnBound(ctx context.Context, t Transport, m Inbound, tgt spawnTarget, title string) (Binding, bool) {
	r.spawnMu.Lock()
	defer r.spawnMu.Unlock()
	if r.liveCount(t.Name()) >= maxLiveSessions {
		r.say(ctx, t, m, markWarn+fmt.Sprintf("session limit reached (%d); stop one first", maxLiveSessions))
		return Binding{}, false
	}
	info, err := r.sp.Spawn(SpawnRequest{Agent: tgt.agent, Project: tgt.project, ProjectDir: tgt.dir, Account: tgt.account, Title: title})
	if err != nil {
		r.pub(Event{Kind: EvError, Provider: t.Name(), User: m.UserID, Text: "spawn: " + err.Error()})
		r.say(ctx, t, m, markWarn+"spawn failed: "+r.reason(err))
		return Binding{}, false
	}
	thread, ok := r.spawnThread(ctx, t, m, info, title)
	if !ok {
		return Binding{}, false
	}
	b := Binding{Provider: t.Name(), ChannelID: m.ChannelID, ThreadID: thread, SessionID: info.ID,
		Agent: info.Agent, Project: info.Project, Account: info.Account, UserID: m.UserID,
		Title: title, State: BindingActive, CreatedAt: r.now()}
	if err := r.store.add(b); err != nil {
		r.pub(Event{Kind: EvError, Provider: t.Name(), SessionID: info.ID, Text: "persist: " + err.Error()})
	}
	if d := r.directory(); d != nil && t.Name() == "discord" {
		d.RegisterThread(info.ID, info.Agent, m.ChannelID, thread)
	}
	return b, true
}

func (r *Router) spawnThread(ctx context.Context, t Transport, m Inbound, info SessionInfo, title string) (string, bool) {
	if m.ThreadID != "" && m.ThreadID != m.ChannelID {
		return m.ThreadID, true
	}
	thread, err := t.StartThread(ctx, m.ChannelID, m.MessageID, title)
	if err != nil {
		_ = r.sp.Stop(info.ID)
		r.pub(Event{Kind: EvError, Provider: t.Name(), SessionID: info.ID, Text: "start thread: " + err.Error()})
		r.say(ctx, t, m, markWarn+"could not open a thread; session stopped: "+r.reason(err))
		return "", false
	}
	return thread, true
}

func (r *Router) resolveProject(name string) (dir, resolved, msg string) {
	if name == "" {
		name = r.cfg.DefaultProject
	}
	if name == "" && len(r.cfg.Projects) == 1 {
		for k := range r.cfg.Projects {
			name = k
		}
	}
	if name == "" {
		return "", "", "specify a project\n" + r.catalog()
	}
	p, ok := r.cfg.Projects[name]
	if !ok {
		return "", "", "unknown project " + r.quote(name) + "\n" + r.catalog()
	}
	if !filepath.IsAbs(p) {
		return "", "", "project " + r.quote(name) + " is misconfigured (path must be absolute)"
	}
	p = filepath.Clean(p)
	if st, err := os.Stat(p); err != nil || !st.IsDir() {
		return "", "", "project " + r.quote(name) + " directory does not exist"
	}
	return p, name, ""
}

func (r *Router) quote(s string) string {
	s = r.bus.Redact(StripANSI(s))
	if len(s) > 40 {
		s = s[:40]
	}
	return "`" + strings.ReplaceAll(s, "`", "'") + "`"
}

func (r *Router) liveCount(prov string) int {
	n := 0
	for _, b := range r.store.all() {
		if b.Provider == prov && b.Origin != OriginMirror && !b.Mirror && b.State == BindingActive && r.sp.Alive(b.SessionID) {
			n++
		}
	}
	return n
}

func (r *Router) cmdStop(ctx context.Context, t Transport, m Inbound, b Binding) {
	if b.Origin == OriginMirror {
		r.say(ctx, t, m, "mirrored terminals are closed in SS Terminal, not from chat")
		return
	}
	r.cancelRelay(b.SessionID)
	r.endBinding(b.SessionID, "stopped", false)
	_ = r.sp.Stop(b.SessionID)
	r.auditThread(t.Name(), m.UserID, AccessActionThreadStop, b.SessionID)
	r.say(ctx, t, m, markOK+"session "+b.SessionID+" stopped")
}

func (r *Router) cmdScreen(ctx context.Context, t Transport, m Inbound, b Binding) {
	if !r.sp.Alive(b.SessionID) {
		r.say(ctx, t, m, markWarn+"session ended")
		return
	}
	if r.withheld(m, t.Name(), b) {
		return
	}
	scr, err := r.sp.Screen(b.SessionID, redactWindowLines)
	if err != nil {
		r.say(ctx, t, m, markWarn+"screen unavailable: "+r.reason(err))
		return
	}
	scr = tailRunes(lastLines(redactScreen(r.bus, StripANSI(scr)), screenLines), maxScreenRunes)
	if scr == "" {
		r.say(ctx, t, m, markInfo+"(screen is empty: the session has shown no text yet)")
		return
	}
	r.post(ctx, t, m.ChannelID, m.ThreadID, redactRelayed(r.bus, scr), true, b)
}

func (r *Router) handleRename(m Inbound) {
	if !r.renameActorAllowed(m) {
		return
	}
	name, ok := r.renameName(m)
	if !ok {
		return
	}
	b, ok := r.renameTarget(m)
	if !ok {
		return
	}
	title := sanitizeTitle(r.bus.Redact(name))
	if title == "" || title == b.Title {
		return
	}
	changed, err := r.sp.SetTitle(b.SessionID, b.Title, title)
	switch {
	case err != nil:
		r.pub(Event{Kind: EvError, Provider: m.Provider, ThreadID: b.ThreadID, SessionID: b.SessionID, Text: "retitle: " + err.Error()})
	case !changed:
		r.pub(Event{Kind: EvSessionTitle, Provider: m.Provider, ThreadID: b.ThreadID, SessionID: b.SessionID, State: "kept", Text: "a person set the session title; the thread name does not replace it"})
	default:
		if err := r.store.update(b.SessionID, func(x *Binding) { x.Title = title }); err != nil {
			r.pub(Event{Kind: EvError, SessionID: b.SessionID, Text: "persist: " + err.Error()})
		}
		r.pub(Event{Kind: EvSessionTitle, Provider: m.Provider, ThreadID: b.ThreadID, SessionID: b.SessionID, State: "applied", Text: title})
	}
}

func (r *Router) renameActorAllowed(m Inbound) bool {
	if r.cfg.userAllowed(m.Provider, m.UserID) {
		return true
	}
	if r.warnOnce("rename:" + m.UserID + "|" + m.ThreadID) {
		r.deny(m, m.Provider, "rename-actor")
	}
	return false
}

func (r *Router) renameName(m Inbound) (string, bool) {
	d := r.directory()
	if d == nil || m.Provider != "discord" {
		return m.Text, true
	}
	return d.UserTitle(m.ThreadID, m.Text)
}

func (r *Router) renameTarget(m Inbound) (Binding, bool) {
	b, ok := r.store.find(m.Provider, m.ChannelID, m.ThreadID)
	if !ok || b.Origin == OriginMirror {
		return Binding{}, false
	}
	if b.Mirror {
		b.Title = r.dirTitle(b)
	}
	if b.State != BindingActive || b.Title == "" || !r.cfg.channelAllowed(m.Provider, b.ChannelID) {
		return Binding{}, false
	}
	return b, true
}

func (r *Router) dirTitle(b Binding) string {
	if d := r.directory(); d != nil {
		if ref, ok := findLive(d.LiveThreads(), b.SessionID, b.ThreadID); ok && ref.Title != "" {
			return ref.Title
		}
	}
	return b.Title
}

func (r *Router) say(ctx context.Context, t Transport, m Inbound, text string) {
	r.post(ctx, t, m.ChannelID, m.ThreadID, text, false, Binding{})
}

func (r *Router) bucketFor(prov, key string) *bucket {
	r.mu.Lock()
	defer r.mu.Unlock()
	k := prov + "|" + key
	b := r.buckets[k]
	if b == nil {
		if prov == "discord" {
			b = newBucket(5, 5*time.Second, r.now)
		} else {
			b = newBucket(1, time.Second, r.now)
		}
		r.buckets[k] = b
	}
	return b
}

func chunkLimit(prov string) int {
	if prov == "slack" {
		return 3900
	}
	return 1900
}

func (r *Router) mirrorPostOK(ctx context.Context, t Transport, prov, channelID, threadID string, b Binding) (mirror, ok bool) {
	parent, mirror := r.mirrorParent(prov, channelID, threadID, b)
	if !mirror {
		return false, true
	}
	ops, isOps := t.(ThreadOps)
	if !isOps || !r.channelSafe(ctx, limitedOps{r: r, in: ops}, parent) {
		return true, false
	}
	return true, true
}

func (r *Router) threadGone(prov, channelID, threadID string) {
	b, changed, err := r.store.markThreadEnded(prov, channelID, threadID)
	if err != nil {
		r.pub(Event{Kind: EvError, SessionID: b.SessionID, Text: "persist: " + err.Error()})
	}
	if b.Origin == OriginMirror {
		_ = r.store.dropThread(threadID)
	}
	r.mirrorForgetThread(threadID)
	if !changed {
		return
	}
	log.Printf("[chatbridge] %s thread %s is gone (Unknown Channel); binding of session %s ended", prov, threadID, b.SessionID)
	r.pub(r.goneEvent(b))
	if !b.Mirror {
		r.cancelRelay(b.SessionID)
	}
}

func (r *Router) goneEvent(b Binding) Event {
	ev := Event{Kind: EvSessionExit, Provider: b.Provider, ChannelID: b.ChannelID, ThreadID: b.ThreadID,
		SessionID: b.SessionID, Agent: b.Agent, Project: b.Project, Account: b.Account, State: "thread deleted", Text: "session thread deleted"}
	if r.hasActiveBinding(b.SessionID) {
		ev.Kind, ev.Text = EvError, "session thread deleted; the session has another thread"
		return ev
	}
	r.mu.Lock()
	r.dropPromptLocked(b.SessionID)
	r.mu.Unlock()
	return ev
}

func (r *Router) hasActiveBinding(sessionID string) bool {
	for _, b := range r.store.forSession(sessionID) {
		if b.State == BindingActive {
			return true
		}
	}
	return false
}

func (r *Router) postParts(prov, text string, code bool) []string {
	if code {
		return codeBlock(text, chunkLimit(prov))
	}
	parts := chatmd.Format(text, prov, chunkLimit(prov))
	for i := range parts {
		parts[i] = r.bus.Redact(parts[i])
	}
	return parts
}

func (r *Router) post(ctx context.Context, t Transport, channelID, threadID, text string, code bool, b Binding) {
	prov := t.Name()
	if r.postBlocked(prov, channelID, threadID) {
		return
	}
	text = r.bus.Redact(text)
	key := threadID
	if key == "" {
		key = channelID
	}
	bk := r.bucketFor(prov, key)
	mirror, ok := r.mirrorPostOK(ctx, t, prov, channelID, threadID, b)
	if !ok {
		return
	}
	parts := r.postParts(prov, text, code)
	for _, p := range parts {
		if !r.postPart(ctx, t, bk, mirror, channelID, threadID, p, b) {
			return
		}
	}
}

func (r *Router) postPart(ctx context.Context, t Transport, bk *bucket, mirror bool, channelID, threadID, p string, b Binding) bool {
	prov := t.Name()
	if mirror && r.mirrorWait(ctx, true) != nil {
		return false
	}
	if w := bk.reserve(); w > 0 {
		r.pub(Event{Kind: EvRatelimit, Provider: prov, ChannelID: channelID, ThreadID: threadID, Text: "delaying " + w.Round(time.Millisecond).String()})
		if r.sleep(ctx, w) != nil {
			return false
		}
	}
	if err := t.Reply(ctx, channelID, threadID, p); err != nil {
		r.postFailed(ctx, t, channelID, threadID, err)
		return false
	}
	r.pub(Event{Kind: EvChatReply, Provider: prov, ChannelID: channelID, ThreadID: threadID,
		SessionID: b.SessionID, Agent: b.Agent, Project: b.Project, Account: b.Account, Text: p})
	return true
}

func (r *Router) postFailed(ctx context.Context, t Transport, channelID, threadID string, err error) {
	prov := t.Name()
	if IsUnknownChannel(err) {
		r.threadGone(prov, channelID, threadID)
		return
	}
	log.Printf("[chatbridge] %s reply to %s failed: %s", prov, threadID, r.reason(err))
	r.pub(Event{Kind: EvError, Provider: prov, ChannelID: channelID, ThreadID: threadID, Text: "reply: " + err.Error()})
	_ = t.Reply(ctx, channelID, threadID, markWarn+"a reply could not be delivered: "+r.reason(err))
}
