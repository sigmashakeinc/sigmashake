package agentthreads

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	ChanPending = "pending"
	ChanReady   = "ready"
	ChanBlocked = "blocked"
	ChanDryRun  = "dry-run"
)

const (
	pendingMax     = 200
	postsMax       = 50
	editGap        = 5 * time.Second
	renameGap      = 10 * time.Minute
	blockedRetry   = 5 * time.Minute
	recheckEvery   = time.Minute
	pruneEvery     = time.Hour
	pruneAge       = 30 * 24 * time.Hour
	maxBackoff     = 5 * time.Minute
	idleEvict      = time.Hour
	callGapDefault = 300 * time.Millisecond
	opsPerTick     = 4
)

type Options struct {
	Settings         Settings
	API              API
	Store            *Store
	BridgeChannelID  string
	Secrets          []string
	ThreadForSession func(terminalSessionID string) (channelID, threadID string, ok bool, err error)
	Now              func() time.Time
	Sleep            func(ctx context.Context, d time.Duration)
	Logf             func(format string, args ...any)
	CallGap          time.Duration
	OwnsTerminals    func() bool
	NameRedactor     NameRedactor
}

type Status struct {
	Enabled      bool   `json:"enabled"`
	DryRun       bool   `json:"dry_run"`
	ChannelName  string `json:"channel_name"`
	ChannelState string `json:"channel_state"`
	Reason       string `json:"reason,omitempty"`
	Threads      int    `json:"threads"`
	Queued       int    `json:"queued"`
	Created      int64  `json:"created"`
	Posted       int64  `json:"posted"`
	Edited       int64  `json:"edited"`
	RateLimited  int64  `json:"rate_limited"`
	Errors       int64  `json:"errors"`
	LastError    string `json:"last_error,omitempty"`
	Deferred     int    `json:"deferred_to_bridge"`
}

type queuedPost struct {
	text   string
	cursor *Cursor
	end    bool
	seq    uint64
}

type tracked struct {
	ent        Entity
	stats      Stats
	bound      ThreadBinding
	pending    []Milestone
	posts      []queuedPost
	recent     []Milestone
	state      string
	termID     string
	skipThread string
	lastPost   time.Time
	lastEdit   time.Time
	lastRename time.Time
	lastSeen   time.Time
	firstSeen  time.Time
	nextTry    time.Time
	errCount   int
	external   bool
	deferred   bool
	archive    bool
	dirty      bool
	firstDirty bool
	linksDone  bool
	unresolved bool
	hasBound   bool
	bindDirty  bool
}

type Mirror struct {
	opt Options
	set Settings

	svcMu sync.Mutex

	mu           sync.Mutex
	ents         map[string]*tracked
	ch           Channel
	chState      string
	chReason     string
	chRetryAt    time.Time
	chCheckedAt  time.Time
	warned       map[string]bool
	backoffUntil time.Time
	backoffN     int
	lastCreate   time.Time
	lastPrune    time.Time
	stats        Status
	termOf       map[string]string
	postSeq      uint64
}

func NewMirror(opt Options) (*Mirror, error) {
	set := opt.Settings.Normalize()
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.Sleep == nil {
		opt.Sleep = func(ctx context.Context, d time.Duration) {
			t := time.NewTimer(d)
			defer t.Stop()
			select {
			case <-ctx.Done():
			case <-t.C:
			}
		}
	}
	if opt.Logf == nil {
		opt.Logf = func(f string, a ...any) { log.Printf("[agentthreads] "+f, a...) }
	}
	if opt.CallGap == 0 {
		opt.CallGap = callGapDefault
	}
	if set.DryRun {
		st, _ := OpenStore("")
		opt.Store = st
		opt.API = &dryAPI{logf: opt.Logf}
	}
	if opt.Store == nil {
		st, _ := OpenStore("")
		opt.Store = st
	}
	if opt.API == nil {
		return nil, errors.New("agentthreads: no Discord API client")
	}
	m := &Mirror{opt: opt, set: set, ents: map[string]*tracked{}, warned: map[string]bool{}, chState: ChanPending, termOf: map[string]string{}}
	return m, nil
}

func (m *Mirror) Store() *Store { return m.opt.Store }

func (m *Mirror) now() time.Time { return m.opt.Now() }

func (m *Mirror) warnOnce(reason, msg string) {
	m.mu.Lock()
	seen := m.warned[reason]
	m.warned[reason] = true
	m.mu.Unlock()
	if !seen {
		m.opt.Logf("%s", msg)
	}
}

func (m *Mirror) sanitize(e Entity) Entity {
	r := func(s string, n int) string { return oneLine(RedactExact(s, m.opt.Secrets...), n) }
	e.Project = r(e.Project, 80)
	e.Title, e.TitleClean = m.cleanTitle(e)
	e.Host = r(e.Host, 64)
	e.Account = r(e.Account, 64)
	e.Harness = r(e.Harness, 64)
	e.SessionID = r(e.SessionID, 128)
	e.TermID = r(e.TermID, 128)
	e.SwarmID = r(e.SwarmID, 128)
	e.RunID = r(e.RunID, 128)
	e.Cwd = r(e.Cwd, 300)
	e.AttachedTerminal = r(e.AttachedTerminal, 128)
	e.BridgeThread = ""
	e.ID = oneLine(e.ID, 200)
	if e.Prompt != "" {
		e.Prompt = Truncate(strings.TrimSpace(RedactExact(e.Prompt, m.opt.Secrets...)), m.set.PromptChars)
	}
	return e
}

func (m *Mirror) cleanTitle(e Entity) (string, uint8) {
	if termSessionID(e) == "" {
		return oneLine(RedactExact(e.Title, m.opt.Secrets...), 300), 0
	}
	s := replaceExact(stripControl(e.Title), m.opt.Secrets)
	if NormalizeTitle(s) == "" {
		return "", 0
	}
	return oneLine(Redact(m.nameRedactor()(s)), 300), titleCleanVersion
}

func (m *Mirror) canonical(e Entity) string {
	key := m.opt.Store.Resolve(e.Key())
	if e.Kind == KindSession && e.SessionID != "" {
		if owner, displaced, err := m.opt.Store.LinkSession(e.SessionID, key); err == nil {
			m.settleLink(key, owner, displaced)
			return owner
		}
	}
	return key
}

func (m *Mirror) trackedFor(key string) *tracked {
	if t, ok := m.ents[key]; ok {
		return t
	}
	now := m.now()
	t := &tracked{firstSeen: now, lastSeen: now}
	if ref, ok := m.opt.Store.Get(key); ok {
		t.ent, t.state, t.external = ref.Entity, ref.State, ref.External
	}
	m.ents[key] = t
	return t
}

func accountName(id string) string {
	if _, name, ok := strings.Cut(id, "/"); ok {
		return name
	}
	return id
}

func splitKey(key string) (Kind, string) {
	k, id, _ := strings.Cut(key, ":")
	return Kind(k), id
}

func (m *Mirror) Observe(u Update) {
	if !m.set.Enabled {
		return
	}
	e := m.sanitize(u.Entity)
	if e.Kind == "" || e.ID == "" {
		return
	}
	now := m.now()
	at := u.At
	if at.IsZero() {
		at = now
	}
	key := m.canonical(e)
	termID := bindingID(e)
	m.mu.Lock()
	t := m.trackedFor(key)
	t.lastSeen = now
	if termID != "" {
		t.termID = termID
	}
	m.mu.Unlock()
	if termID != "" {
		m.refreshBinding(t, termID)
	}
	bound, boundFound, owns := m.ownedBinding(key, e)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mergeEntity(t, key, e)
	m.applyState(t, u)
	m.adoptExternal(key, t, e, bound, boundFound, owns)
	m.queueMilestone(key, t, u, at)
	m.queuePost(t, u)
	if u.Archive {
		t.archive, t.dirty = true, true
	}
}

func (m *Mirror) mergeEntity(t *tracked, key string, e Entity) {
	if k, id := splitKey(key); t.ent.ID == "" {
		e.Kind, e.ID = k, id
	} else {
		e.Kind, e.ID = t.ent.Kind, t.ent.ID
	}
	before := t.ent
	t.ent.merge(e)
	a, b := before, t.ent
	a.Prompt, b.Prompt = "", ""
	a.TitleClean, b.TitleClean = 0, 0
	if a != b {
		t.dirty, t.linksDone = true, false
	}
	if before.Prompt != t.ent.Prompt {
		t.firstDirty = true
	}
	for _, lk := range t.ent.LinkKeys() {
		m.touchStub(m.opt.Store.Resolve(lk), t.ent)
	}
}

func (m *Mirror) applyState(t *tracked, u Update) {
	if u.State != "" && u.State != t.state {
		t.state = u.State
		t.dirty = true
	}
	if u.State != "" && !endedState(u.State) {
		t.archive = false
	}
	if u.Stats != nil && *u.Stats != t.stats {
		t.stats = *u.Stats
		t.dirty = true
	}
}

func (m *Mirror) dropsWork(t *tracked) bool {
	return t.external || (t.deferred && !m.mirrors(t.ent.Harness))
}

func (m *Mirror) queueMilestone(key string, t *tracked, u Update, at time.Time) {
	if u.MilestoneKind == "" || m.dropsWork(t) {
		return
	}
	if _, has := m.opt.Store.Get(key); has && u.MilestoneKind == MsStart {
		return
	}
	textMax := milestoneTextMax
	if u.TextMax > 0 && u.TextMax < textMax {
		textMax = u.TextMax
	}
	ms := Milestone{At: at, Kind: u.MilestoneKind, Text: oneLine(RedactExact(StripEscapes(u.Text), m.opt.Secrets...), textMax)}
	t.pending = append(t.pending, ms)
	if len(t.pending) > pendingMax {
		t.pending = t.pending[len(t.pending)-pendingMax:]
	}
	t.recent = append(t.recent, ms)
	if len(t.recent) > recentMax {
		t.recent = t.recent[len(t.recent)-recentMax:]
	}
	t.dirty = true
}

func (m *Mirror) queuePost(t *tracked, u Update) {
	if (u.Post == "" && u.Cursor == nil) || m.dropsWork(t) {
		return
	}
	t.posts = append(t.posts, queuedPost{
		text:   Truncate(RedactExact(u.Post, m.opt.Secrets...), maxMessage),
		cursor: u.Cursor,
		end:    u.Archive,
	})
	if len(t.posts) > postsMax {
		t.posts = t.posts[len(t.posts)-postsMax:]
	}
}

func (m *Mirror) RedactText(s string) string { return RedactExact(s, m.opt.Secrets...) }

func (m *Mirror) ReportError(err error) {
	m.recordErr(nil, err, m.now())
}

func (m *Mirror) touchStub(key string, from Entity) {
	kind, id := splitKey(key)
	if id == "" {
		return
	}
	switch kind {
	case KindAccount:
	case KindHost, KindSwarm, KindRun:
		if !m.set.SharedSources {
			return
		}
	default:
		return
	}
	if _, ok := m.ents[key]; ok {
		return
	}
	if _, ok := m.opt.Store.Get(key); ok {
		return
	}
	t := m.trackedFor(key)
	stub := Entity{Kind: kind, ID: id, Host: from.Host, StartedAt: m.now()}
	switch kind {
	case KindHost:
		stub.Project, stub.Title, stub.Host = "hosts", id, id
	case KindAccount:
		stub.Project, stub.Title, stub.Account = "accounts", "claude account "+accountName(id), accountName(id)
	default:
		stub.Project = from.Project
	}
	t.ent = stub
	t.dirty = true
}

func (m *Mirror) pendingCount() int {
	n := 0
	for k, t := range m.ents {
		if m.hasWork(k, t) {
			n++
		}
	}
	return n
}

func (m *Mirror) hasWork(key string, t *tracked) bool {
	if t.deferred && !t.external {
		return false
	}
	if t.external {
		return hasWorkLinksPending(t)
	}
	if t.busy() || hasWorkLinksPending(t) {
		return true
	}
	return m.hasWorkStored(key, t)
}

func hasWorkLinksPending(t *tracked) bool {
	return !t.linksDone && len(t.ent.LinkKeys()) > 0
}

func (m *Mirror) hasWorkStored(key string, t *tracked) bool {
	ref, ok := m.opt.Store.Get(key)
	if !ok || !complete(ref) || ref.PendingRetire != "" {
		return true
	}
	return t.ent.ID != "" && m.renameDue(t, ref)
}

func (m *Mirror) renameDue(t *tracked, ref ThreadRef) bool {
	if !m.renameWanted(t.ent, ref, cachedBridgeThread(t, ref)) {
		return false
	}
	return m.now().Sub(t.lastRename) >= renameGap
}

func (m *Mirror) renameWanted(e Entity, ref ThreadRef, bridgeOwns bool) bool {
	if termSessionID(e) == "" {
		return ref.Adopted || (!ref.Reused && ref.Name != m.threadName(e))
	}
	if bridgeOwns || ref.Adopted || ref.Reused || ref.External || e.titleUnknown() {
		return false
	}
	return ref.Name != m.threadName(e)
}

func cachedBridgeThread(t *tracked, ref ThreadRef) bool {
	return termSessionID(t.ent) != "" && ref.ThreadID != "" && t.hasBound && t.bound.ThreadID == ref.ThreadID
}

func (m *Mirror) bridgeReportsThread(t *tracked, e Entity, threadID string) bool {
	id := termSessionID(e)
	if id == "" || threadID == "" {
		return false
	}
	m.mu.Lock()
	cached := cachedBridgeThread(t, ThreadRef{ThreadID: threadID})
	m.mu.Unlock()
	if cached {
		return true
	}
	b, ok := m.lookupBinding(id)
	return ok && b.ThreadID == threadID
}

func (t *tracked) busy() bool {
	return len(t.pending) > 0 || len(t.posts) > 0 || t.archive || t.dirty || t.firstDirty || t.bindDirty
}

func complete(ref ThreadRef) bool {
	return ref.ThreadID != "" && ref.FirstMsgID != "" && ref.Pinned && ref.StatusMsgID != ""
}

func (m *Mirror) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.stats
	st.Enabled, st.DryRun = m.set.Enabled, m.set.DryRun
	st.ChannelName = m.set.ChannelName
	st.ChannelState, st.Reason = m.chState, m.chReason
	for _, t := range m.ents {
		if t.deferred && !t.external {
			st.Deferred++
		}
	}
	st.Threads = m.opt.Store.Len()
	st.Queued = m.pendingCount()
	return st
}

func (m *Mirror) ensureChannel(ctx context.Context, now time.Time) bool {
	m.mu.Lock()
	state, retryAt, checked := m.chState, m.chRetryAt, m.chCheckedAt
	m.mu.Unlock()
	switch {
	case state == ChanDryRun:
		return true
	case state == ChanReady && now.Sub(checked) < recheckEvery:
		return true
	case state == ChanBlocked && now.Before(retryAt):
		return false
	}
	if m.set.DryRun {
		m.mu.Lock()
		m.ch = Channel{ID: "dry-run", Name: m.set.ChannelName, Type: ChannelText}
		m.chState, m.chReason = ChanDryRun, ""
		m.mu.Unlock()
		m.opt.Logf("dry-run: would post to #%s as public threads; nothing is sent", m.set.ChannelName)
		return true
	}
	ch, err := m.resolveChannel(ctx)
	if err == nil {
		err = m.checkPrivate(ctx, ch)
	}
	if err != nil {
		if d, ok := IsRateLimit(err); ok {
			m.setBackoff(now, d)
			return false
		}
		m.block(now, err)
		return false
	}
	m.mu.Lock()
	m.ch, m.chState, m.chReason, m.chCheckedAt = ch, ChanReady, "", now
	m.mu.Unlock()
	_ = m.opt.Store.SetChannel(ch.ID, m.set.ChannelName)
	return true
}

func (m *Mirror) block(now time.Time, err error) {
	reason := Redact(err.Error())
	m.mu.Lock()
	m.chState, m.chReason, m.chRetryAt = ChanBlocked, reason, now.Add(blockedRetry)
	m.mu.Unlock()
	m.warnOnce("block:"+reason, "posting nothing to #"+m.set.ChannelName+": "+reason)
}

var (
	errNoChannel   = errors.New("channel not found")
	errChanType    = errors.New("the channel is not a text channel or a forum channel")
	errNoGuildHint = errors.New("no guild: set agent_threads.guild_id or configure a chatbridge Discord channel")
)

func (m *Mirror) resolveChannel(ctx context.Context) (Channel, error) {
	api := m.opt.API
	if id := m.set.ChannelID; id != "" {
		return api.GetChannel(ctx, id)
	}
	if id, name := m.opt.Store.Channel(); id != "" && name == m.set.ChannelName {
		ch, err := api.GetChannel(ctx, id)
		if err == nil {
			return ch, nil
		}
		if !IsGone(err) {
			return Channel{}, err
		}
	}
	return m.resolveChannelByName(ctx)
}

func (m *Mirror) resolveChannelByName(ctx context.Context) (Channel, error) {
	guild, err := m.resolveGuild(ctx)
	if err != nil {
		return Channel{}, err
	}
	chs, err := m.opt.API.GuildChannels(ctx, guild)
	if err != nil {
		return Channel{}, err
	}
	for _, c := range chs {
		if strings.EqualFold(c.Name, m.set.ChannelName) && (c.Type == ChannelText || c.Type == ChannelForum) {
			if c.GuildID == "" {
				c.GuildID = guild
			}
			return c, nil
		}
	}
	return Channel{}, fmt.Errorf("%w: #%s", errNoChannel, m.set.ChannelName)
}

func (m *Mirror) resolveGuild(ctx context.Context) (string, error) {
	guild := m.set.GuildID
	if guild == "" && m.opt.BridgeChannelID != "" {
		bc, err := m.opt.API.GetChannel(ctx, m.opt.BridgeChannelID)
		if err != nil {
			return "", err
		}
		guild = bc.GuildID
	}
	if guild == "" {
		return "", errNoGuildHint
	}
	return guild, nil
}

func (m *Mirror) checkPrivate(ctx context.Context, ch Channel) error {
	if ch.Type != ChannelText && ch.Type != ChannelForum {
		return errChanType
	}
	return CheckPrivate(ctx, m.opt.API, ch)
}

func (m *Mirror) setBackoff(now time.Time, d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.backoffN++
	m.stats.RateLimited++
	if d < time.Second {
		d = time.Second
	}
	shift := m.backoffN - 1
	if shift > 4 {
		shift = 4
	}
	d <<= shift
	if d > maxBackoff {
		d = maxBackoff
	}
	m.backoffUntil = now.Add(d)
}

func (m *Mirror) recordErr(t *tracked, err error, now time.Time) {
	reason := Redact(err.Error())
	m.mu.Lock()
	m.stats.Errors++
	m.stats.LastError = Truncate(reason, 200)
	if t != nil {
		t.errCount++
		shift := t.errCount
		if shift > 7 {
			shift = 7
		}
		d := 5 * time.Second << shift
		if d > 10*time.Minute {
			d = 10 * time.Minute
		}
		t.nextTry = now.Add(d)
	}
	m.mu.Unlock()
	m.warnOnce("err:"+reason, "Discord call failed: "+reason)
}

func (m *Mirror) success(t *tracked) {
	m.mu.Lock()
	m.backoffN = 0
	if t != nil {
		t.errCount, t.nextTry = 0, time.Time{}
	}
	m.mu.Unlock()
}

func (m *Mirror) Tick(ctx context.Context) int {
	if !m.set.Enabled || ctx.Err() != nil {
		return 0
	}
	now := m.now()
	m.pruneStore(now)
	m.mu.Lock()
	backoff := m.backoffUntil
	m.mu.Unlock()
	if now.Before(backoff) || !m.ensureChannel(ctx, now) {
		return 0
	}
	m.gc(now)
	ops := 0
	for _, key := range m.workKeys(now) {
		if ops >= opsPerTick || ctx.Err() != nil || m.backingOff() {
			break
		}
		m.service(ctx, key, &ops)
	}
	return ops
}

func (m *Mirror) backingOff() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.now().Before(m.backoffUntil)
}

func (m *Mirror) gc(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, t := range m.ents {
		if !m.hasWork(k, t) && now.Sub(t.lastSeen) > idleEvict {
			delete(m.ents, k)
		}
	}
}

func (m *Mirror) workKeys(now time.Time) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	type item struct {
		key  string
		rank int
		seen time.Time
	}
	var items []item
	for k, t := range m.ents {
		if !m.hasWork(k, t) || now.Before(t.nextTry) || t.ent.ID == "" {
			continue
		}
		kind, _ := splitKey(k)
		items = append(items, item{k, kindRank(kind), t.firstSeen})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].rank != items[j].rank {
			return items[i].rank < items[j].rank
		}
		if !items[i].seen.Equal(items[j].seen) {
			return items[i].seen.Before(items[j].seen)
		}
		return items[i].key < items[j].key
	})
	keys := make([]string, len(items))
	for i, it := range items {
		keys[i] = it.key
	}
	return keys
}

func (m *Mirror) call(ctx context.Context, ops *int) {
	if *ops > 0 {
		m.opt.Sleep(ctx, m.opt.CallGap)
	}
	*ops++
}

func (m *Mirror) service(ctx context.Context, key string, ops *int) {
	m.svcMu.Lock()
	defer m.svcMu.Unlock()
	now := m.now()
	t, ref, ok := m.loadForService(key, now)
	if !ok || m.awaitsBinding(t, ref, now) {
		return
	}
	m.mu.Lock()
	ent, deferred := t.ent, t.deferred
	m.mu.Unlock()
	if ref.External {
		m.registerLinks(key, t, ent)
		return
	}
	if deferred && ref.ThreadID == "" {
		return
	}
	m.applyBinding(key, t, &ref)
	if !complete(ref) {
		if ref.ThreadID == "" && now.Sub(m.lastCreateAt()) < m.set.CreateGap() {
			return
		}
		if !m.advanceCreate(ctx, key, t, &ref, ops) {
			return
		}
	}
	m.advanceUpdate(ctx, key, t, &ref, ops)
	m.settleRetire(ctx, key, t, &ref, ops)
}

func (m *Mirror) loadForService(key string, now time.Time) (t *tracked, ref ThreadRef, ok bool) {
	m.mu.Lock()
	t = m.ents[key]
	var ent Entity
	if t != nil {
		ent = t.ent
	}
	m.mu.Unlock()
	if t == nil {
		return nil, ThreadRef{}, false
	}
	ref, has := m.opt.Store.Get(key)
	if !has {
		ref = ThreadRef{Key: key, Entity: ent, CreatedAt: now}
	}
	if ref.ThreadID == "" && m.opt.Store.Resolve(key) != key {
		m.dropRecord(key)
		return nil, ref, false
	}
	return t, ref, true
}

func (m *Mirror) awaitsBinding(t *tracked, ref ThreadRef, now time.Time) bool {
	m.mu.Lock()
	termID := t.termID
	m.mu.Unlock()
	if ref.ThreadID != "" || termID == "" {
		return false
	}
	m.refreshBinding(t, termID)
	return m.awaitingBinding(t, now)
}

func (m *Mirror) lastCreateAt() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastCreate
}

func (m *Mirror) fail(key string, t *tracked, ref *ThreadRef, err error) {
	now := m.now()
	if d, ok := IsRateLimit(err); ok {
		m.setBackoff(now, d)
		return
	}
	if IsGone(err) && ref.ThreadID != "" {
		m.dropBound(t, ref.ThreadID)
		_ = m.opt.Store.Delete(key)
		m.warnOnce("gone:"+key, "thread of "+key+" is gone; creating it again")
		return
	}
	if IsArchivedThread(err) && ref.ThreadID != "" && !ref.Archived {
		ref.Archived = true
		if perr := m.opt.Store.Put(*ref); perr != nil {
			m.recordErr(t, perr, now)
		}
		return
	}
	m.recordErr(t, err, now)
}

func (m *Mirror) advanceCreate(ctx context.Context, key string, t *tracked, ref *ThreadRef, ops *int) bool {
	m.mu.Lock()
	ent := t.ent
	m.mu.Unlock()
	ref.Entity = ent
	ref.Name = m.threadName(ent)
	c := &cre{key: key, t: t, ref: ref, ops: ops, ent: ent, first: FirstMessage(ent, m.set.PromptChars)}
	for _, stage := range []func(context.Context, *cre) bool{
		m.createThread, m.wakeCreate, m.postFirst, m.pinFirst, m.postStatus,
	} {
		if !stage(ctx, c) {
			return false
		}
	}
	return true
}

type cre struct {
	key   string
	t     *tracked
	ref   *ThreadRef
	ops   *int
	ent   Entity
	first string
}

func (m *Mirror) createThread(ctx context.Context, c *cre) bool {
	ref := c.ref
	if ref.ThreadID != "" || m.takeRegistered(c) {
		return true
	}
	m.mu.Lock()
	ch := m.ch
	m.mu.Unlock()
	m.call(ctx, c.ops)
	var err error
	if ch.Type == ChannelForum {
		ref.ThreadID, ref.FirstMsgID, err = m.opt.API.CreateForumPost(ctx, ch.ID, ref.Name, c.first, m.pickTags(ch, c.ent))
	} else {
		ref.ThreadID, err = m.opt.API.CreateTextThread(ctx, ch.ID, ref.Name)
	}
	if err != nil {
		ref.ThreadID, ref.FirstMsgID = "", ""
		if IsGone(err) {
			m.mu.Lock()
			m.chState = ChanPending
			m.mu.Unlock()
		}
		m.fail(c.key, c.t, ref, err)
		return false
	}
	m.success(c.t)
	ref.FirstHash, ref.ChannelID = hashOf(c.first), ch.ID
	now := m.now()
	m.mu.Lock()
	m.lastCreate = now
	m.stats.Created++
	m.mu.Unlock()
	stored, err := m.opt.Store.PutThreadIfAbsent(*ref)
	if err != nil {
		m.recordErr(c.t, err, now)
	} else if !stored {
		m.yieldToRegistered(ctx, c)
	}
	return true
}

func (m *Mirror) yieldToRegistered(ctx context.Context, c *cre) {
	extra := c.ref.ThreadID
	if !m.takeRegistered(c) {
		return
	}
	if err := m.opt.API.Archive(ctx, extra); err != nil {
		m.warnOnce("yield:"+c.key, "cannot archive the extra thread of "+c.key+": "+Redact(err.Error()))
	}
}

func (m *Mirror) takeRegistered(c *cre) bool {
	cur, ok := m.opt.Store.Get(c.key)
	if !ok || cur.ThreadID == "" {
		return false
	}
	cur.Entity, cur.Name = c.ref.Entity, c.ref.Name
	*c.ref = cur
	return true
}

func (m *Mirror) postFirst(ctx context.Context, c *cre) bool {
	ref := c.ref
	if ref.FirstMsgID != "" {
		return true
	}
	m.call(ctx, c.ops)
	id, err := m.opt.API.PostMessage(ctx, ref.ThreadID, c.first)
	if err != nil {
		m.fail(c.key, c.t, ref, err)
		return false
	}
	m.success(c.t)
	ref.FirstMsgID, ref.FirstHash = id, hashOf(c.first)
	_ = m.opt.Store.Put(*ref)
	return true
}

func (m *Mirror) pinFirst(ctx context.Context, c *cre) bool {
	ref := c.ref
	if ref.Pinned {
		return true
	}
	m.call(ctx, c.ops)
	err := m.opt.API.PinMessage(ctx, ref.ThreadID, ref.FirstMsgID)
	if _, rl := IsRateLimit(err); rl {
		m.fail(c.key, c.t, ref, err)
		return false
	}
	if err != nil {
		m.warnOnce("pin", "cannot pin the first message (the bot needs Manage Messages): "+Redact(err.Error()))
	} else {
		m.success(c.t)
	}
	ref.Pinned = true
	_ = m.opt.Store.Put(*ref)
	return true
}

func (m *Mirror) postStatus(ctx context.Context, c *cre) bool {
	ref := c.ref
	if ref.StatusMsgID != "" {
		return true
	}
	links := m.linkIDs(ref)
	m.mu.Lock()
	recent := append([]Milestone(nil), c.t.recent...)
	state := c.t.state
	m.mu.Unlock()
	m.call(ctx, c.ops)
	id, err := m.opt.API.PostMessage(ctx, ref.ThreadID, StatusMessage(*ref, state, links, recent, m.now()))
	if err != nil {
		m.fail(c.key, c.t, ref, err)
		return false
	}
	m.success(c.t)
	ref.StatusMsgID, ref.State = id, state
	_ = m.opt.Store.Put(*ref)
	m.afterCreate(c.key, c.t, ref)
	return true
}

func (m *Mirror) afterCreate(key string, t *tracked, ref *ThreadRef) {
	now := m.now()
	m.mu.Lock()
	kept := t.pending[:0]
	for _, ms := range t.pending {
		if ms.Kind != MsStart && ms.Kind != MsPrompt {
			kept = append(kept, ms)
		}
	}
	t.pending = kept
	t.lastPost, t.lastEdit = now, now
	t.dirty = t.stats != (Stats{})
	t.errCount, t.nextTry = 0, time.Time{}
	m.mu.Unlock()
	m.registerLinks(key, t, ref.Entity)
}

func (m *Mirror) ownsKind(k Kind) bool {
	switch k {
	case KindHost, KindSwarm, KindRun:
		return m.set.SharedSources
	}
	return true
}

func (m *Mirror) registerLinks(key string, t *tracked, ent Entity) {
	done := true
	for _, lk := range ent.LinkKeys() {
		parent := m.opt.Store.Resolve(lk)
		if _, ok := m.opt.Store.Get(parent); !ok {
			if kind, _ := splitKey(parent); m.ownsKind(kind) {
				done = false
			}
			continue
		}
		if added, _ := m.opt.Store.AddChild(parent, key); added {
			m.mu.Lock()
			m.trackedFor(parent).dirty = true
			m.mu.Unlock()
		}
	}
	m.mu.Lock()
	t.linksDone = done
	if !done {
		t.unresolved = true
	} else if t.unresolved {
		t.unresolved, t.dirty = false, true
	}
	m.mu.Unlock()
}

func (m *Mirror) linkIDs(ref *ThreadRef) map[string]string {
	out := map[string]string{}
	keys := append(ref.Entity.LinkKeys(), ref.Children...)
	for _, k := range keys {
		if r, ok := m.opt.Store.Get(m.opt.Store.Resolve(k)); ok && r.ThreadID != "" {
			out[k] = r.ThreadID
		}
	}
	return out
}

type upd struct {
	key   string
	t     *tracked
	ref   *ThreadRef
	ops   *int
	now   time.Time
	v     updView
	dirty bool
}

type updView struct {
	pending, recent    []Milestone
	posts              []queuedPost
	ent                Entity
	state              string
	stats              Stats
	dirty, firstDirty  bool
	linksDone, archive bool
	lastPost, lastEdit time.Time
	lastRename         time.Time
}

func (m *Mirror) view(t *tracked) updView {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stampPosts(t)
	return updView{
		pending: append([]Milestone(nil), t.pending...), recent: append([]Milestone(nil), t.recent...),
		posts: append([]queuedPost(nil), t.posts...), ent: t.ent, state: t.state, stats: t.stats,
		dirty: t.dirty, firstDirty: t.firstDirty, linksDone: t.linksDone, archive: t.archive,
		lastPost: t.lastPost, lastEdit: t.lastEdit, lastRename: t.lastRename,
	}
}

func (m *Mirror) stampPosts(t *tracked) {
	for i := range t.posts {
		if t.posts[i].seq == 0 {
			m.postSeq++
			t.posts[i].seq = m.postSeq
		}
	}
}

func dropPosts(live, sent []queuedPost) []queuedPost {
	gone := make(map[uint64]bool, len(sent))
	for _, p := range sent {
		gone[p.seq] = true
	}
	out := make([]queuedPost, 0, len(live))
	for _, p := range live {
		if p.seq == 0 || !gone[p.seq] {
			out = append(out, p)
		}
	}
	return out
}

func (m *Mirror) advanceUpdate(ctx context.Context, key string, t *tracked, ref *ThreadRef, ops *int) {
	u := &upd{key: key, t: t, ref: ref, ops: ops, now: m.now(), v: m.view(t)}
	u.dirty = u.v.dirty
	ref.Entity, ref.Stats = u.v.ent, u.v.stats
	if !u.v.linksDone {
		m.registerLinks(key, t, u.v.ent)
	}
	for _, step := range []func(context.Context, *upd) bool{
		m.stepWake, m.stepCursors, m.stepPost, m.stepFirst, m.stepStatus, m.stepRename, m.stepArchive,
	} {
		if !step(ctx, u) {
			return
		}
	}
}

func (m *Mirror) stepWake(ctx context.Context, u *upd) bool {
	if !u.ref.Archived {
		return true
	}
	ended, ok := m.wake(ctx, u.key, u.t, u.ref, u.ops)
	if ended {
		u.v.archive = true
	}
	return ok
}

func (m *Mirror) wake(ctx context.Context, key string, t *tracked, ref *ThreadRef, ops *int) (ended, ok bool) {
	m.call(ctx, ops)
	if err := m.opt.API.Unarchive(ctx, ref.ThreadID); err != nil {
		m.fail(key, t, ref, err)
		return false, false
	}
	m.success(t)
	ref.Archived = false
	_ = m.opt.Store.Put(*ref)
	m.mu.Lock()
	defer m.mu.Unlock()
	if ended = endedState(t.state); ended {
		t.archive = true
	}
	return ended, true
}

func (m *Mirror) wakeCreate(ctx context.Context, c *cre) bool {
	if c.ref.ThreadID == "" || !c.ref.Archived {
		return true
	}
	_, ok := m.wake(ctx, c.key, c.t, c.ref, c.ops)
	return ok
}

func (m *Mirror) stepCursors(_ context.Context, u *upd) bool {
	n := 0
	for n < len(u.v.posts) && u.v.posts[n].text == "" {
		m.afterPost(u, u.v.posts[n])
		n++
	}
	if n == 0 {
		return true
	}
	sent := u.v.posts[:n]
	u.v.posts = u.v.posts[n:]
	m.mu.Lock()
	u.t.posts = dropPosts(u.t.posts, sent)
	m.mu.Unlock()
	return true
}

func (m *Mirror) stepPost(ctx context.Context, u *upd) bool {
	v := u.v
	if (len(v.posts) == 0 && len(v.pending) == 0) || u.now.Sub(v.lastPost) < m.set.PostInterval() {
		return true
	}
	text, n, finished := "", 1, len(v.posts) > 0
	if finished {
		text = v.posts[0].text
	} else {
		text, n = BatchMessage(v.pending)
	}
	m.call(ctx, u.ops)
	if _, err := m.opt.API.PostMessage(ctx, u.ref.ThreadID, text); err != nil {
		m.fail(u.key, u.t, u.ref, err)
		return false
	}
	m.success(u.t)
	m.mu.Lock()
	if finished {
		u.t.posts = dropPosts(u.t.posts, v.posts[:1])
	} else {
		u.t.pending = append([]Milestone(nil), u.t.pending[n:]...)
	}
	u.t.lastPost, u.t.dirty = u.now, true
	m.stats.Posted++
	m.mu.Unlock()
	u.dirty = true
	if finished {
		m.afterPost(u, v.posts[0])
	}
	return true
}

func (m *Mirror) afterPost(u *upd, p queuedPost) {
	if p.cursor != nil {
		if err := m.opt.Store.SaveCursor(*p.cursor); err != nil {
			m.ReportError(err)
		}
	}
	if p.end {
		u.ref.Ended, u.ref.EndedAt = true, m.now()
		_ = m.opt.Store.Put(*u.ref)
	}
}

func (m *Mirror) stepFirst(ctx context.Context, u *upd) bool {
	if !(u.dirty || u.v.firstDirty) || u.now.Sub(u.v.lastEdit) < editGap {
		return true
	}
	first := FirstMessage(u.v.ent, m.set.PromptChars)
	if h := hashOf(first); h != u.ref.FirstHash {
		m.call(ctx, u.ops)
		if err := m.opt.API.EditMessage(ctx, u.ref.ThreadID, u.ref.FirstMsgID, first); err != nil {
			if IsUnknownMessage(err) {
				u.ref.FirstMsgID, u.ref.FirstHash, u.ref.Pinned = "", "", false
				_ = m.opt.Store.Put(*u.ref)
				return false
			}
			m.fail(u.key, u.t, u.ref, err)
			return false
		}
		m.success(u.t)
		u.ref.FirstHash = h
		_ = m.opt.Store.Put(*u.ref)
		m.mu.Lock()
		m.stats.Edited++
		m.mu.Unlock()
	}
	m.mu.Lock()
	u.t.firstDirty = false
	m.mu.Unlock()
	return true
}

func (m *Mirror) stepStatus(ctx context.Context, u *upd) bool {
	if !u.dirty || u.now.Sub(u.v.lastEdit) < editGap {
		return true
	}
	msg := StatusMessage(*u.ref, u.v.state, m.linkIDs(u.ref), u.v.recent, u.now)
	m.call(ctx, u.ops)
	if err := m.opt.API.EditMessage(ctx, u.ref.ThreadID, u.ref.StatusMsgID, msg); err != nil {
		if IsUnknownMessage(err) {
			u.ref.StatusMsgID = ""
			_ = m.opt.Store.Put(*u.ref)
			return false
		}
		m.fail(u.key, u.t, u.ref, err)
		return false
	}
	m.success(u.t)
	u.ref.State = u.v.state
	u.ref.Ended = u.ref.Ended && endedState(u.v.state)
	if !u.ref.Ended {
		u.ref.EndedAt = time.Time{}
	}
	_ = m.opt.Store.Put(*u.ref)
	m.mu.Lock()
	u.t.lastEdit, u.t.dirty = u.now, false
	m.stats.Edited++
	m.mu.Unlock()
	u.dirty = false
	return true
}

func (m *Mirror) stepRename(ctx context.Context, u *upd) bool {
	e := u.v.ent
	if u.ref.Reused && !u.ref.Adopted {
		return true
	}
	if !m.renameWanted(e, *u.ref, false) || u.now.Sub(u.v.lastRename) < renameGap {
		return true
	}
	if m.bridgeReportsThread(u.t, e, u.ref.ThreadID) {
		return true
	}
	want := m.threadName(e)
	m.call(ctx, u.ops)
	if err := m.opt.API.RenameThread(ctx, u.ref.ThreadID, want); err != nil {
		m.fail(u.key, u.t, u.ref, err)
		return false
	}
	m.success(u.t)
	u.ref.Name, u.ref.Adopted, u.ref.Reused = want, false, false
	_ = m.opt.Store.Put(*u.ref)
	m.mu.Lock()
	u.t.lastRename = u.now
	m.mu.Unlock()
	return true
}

func (m *Mirror) stepArchive(ctx context.Context, u *upd) bool {
	m.mu.Lock()
	idle := len(u.t.posts) == 0 && len(u.t.pending) == 0 && !u.t.dirty && endedState(u.t.state)
	m.mu.Unlock()
	if !u.v.archive || !idle {
		return true
	}
	m.call(ctx, u.ops)
	if err := m.opt.API.Archive(ctx, u.ref.ThreadID); err != nil {
		m.fail(u.key, u.t, u.ref, err)
		return false
	}
	m.success(u.t)
	u.ref.Archived = true
	_ = m.opt.Store.Put(*u.ref)
	m.mu.Lock()
	u.t.archive = false
	m.mu.Unlock()
	return true
}

func (m *Mirror) pickTags(ch Channel, e Entity) []string {
	var ids []string
	find := func(name string) {
		for _, tg := range ch.Tags {
			if strings.EqualFold(tg.Name, name) {
				ids = append(ids, tg.ID)
				return
			}
		}
	}
	find(e.Project)
	find(ProductLine(e.Project))
	return ids
}

const terminalIDPrefix = "t-"

func (m *Mirror) ownedBinding(key string, e Entity) (b ThreadBinding, found, owns bool) {
	if e.Kind != KindSession || m.opt.OwnsTerminals == nil || !m.opt.OwnsTerminals() {
		return ThreadBinding{}, false, false
	}
	for _, c := range m.terminalCandidates(key, e) {
		if b, found = m.lookupBinding(c); found {
			return b, true, true
		}
	}
	return ThreadBinding{}, false, true
}

func (m *Mirror) terminalCandidates(key string, e Entity) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if term, isTerm := strings.CutPrefix(e.ID, terminalIDPrefix); isTerm && e.SessionID != "" {
		m.termOf[e.SessionID] = term
	}
	_, keyID := splitKey(key)
	var out []string
	for _, c := range []string{
		strings.TrimPrefix(keyID, terminalIDPrefix), strings.TrimPrefix(e.ID, terminalIDPrefix),
		e.SessionID, m.termOf[e.SessionID], m.termOf[keyID],
	} {
		if c != "" {
			out = append(out, c)
		}
	}
	return out
}

func (m *Mirror) adoptExternal(key string, t *tracked, e Entity, b ThreadBinding, found, owns bool) {
	t.deferred = false
	if !owns {
		m.releaseExternal(key, t, e)
		return
	}
	ref, has := m.opt.Store.Get(key)
	if has && !ref.External {
		return
	}
	switch {
	case !found:
		m.deferForBridge(key, t, e)
	case m.logsInBridgeThread(t, b):
		m.useBridgeThread(t, ref, has, b)
	case m.awaitsChannel(t):
		t.deferred = true
	default:
		m.markExternal(key, t, ref, has, b)
	}
}

func (m *Mirror) releaseExternal(key string, t *tracked, e Entity) {
	if e.Kind != KindSession || m.opt.OwnsTerminals == nil || endedState(t.state) {
		return
	}
	t.external = false
	ref, has := m.opt.Store.Get(key)
	if !has || !ref.External {
		return
	}
	ref.External, ref.Reused, ref.ThreadID, ref.ChannelID = false, false, "", ""
	ref.Entity = t.ent
	_ = m.opt.Store.Put(ref)
	t.dirty, t.linksDone = true, false
}

func (m *Mirror) deferForBridge(key string, t *tracked, e Entity) {
	_, keyID := splitKey(key)
	t.deferred = !t.external && m.isTerminal(keyID, e)
}

func (m *Mirror) logsInBridgeThread(t *tracked, b ThreadBinding) bool {
	return m.mirrors(t.ent.Harness) && !endedState(t.state) &&
		m.chState == ChanReady && m.ch.ID != "" && b.ChannelID == m.ch.ID
}

func (m *Mirror) awaitsChannel(t *tracked) bool {
	return m.mirrors(t.ent.Harness) && !endedState(t.state) &&
		m.chState != ChanReady && m.chState != ChanDryRun
}

func (m *Mirror) useBridgeThread(t *tracked, ref ThreadRef, has bool, b ThreadBinding) {
	t.external, t.deferred = false, false
	if has {
		ref.External, ref.Reused, ref.Adopted = false, true, false
		ref.ChannelID, ref.ThreadID = b.ChannelID, b.ThreadID
		ref.Entity = t.ent
		_ = m.opt.Store.Put(ref)
		return
	}
	if t.skipThread == b.ThreadID || (t.hasBound && t.bound == b) {
		return
	}
	t.bound, t.hasBound, t.bindDirty = b, true, true
}

func (m *Mirror) markExternal(key string, t *tracked, ref ThreadRef, has bool, b ThreadBinding) {
	t.external = true
	if has && ref.ThreadID == b.ThreadID {
		return
	}
	if !has {
		ref = ThreadRef{Key: key, Entity: t.ent, CreatedAt: m.now(), External: true}
	}
	ref.ThreadID, ref.ChannelID, ref.External, ref.Reused = b.ThreadID, b.ChannelID, true, false
	_ = m.opt.Store.Put(ref)
}

func (m *Mirror) isTerminal(keyID string, e Entity) bool {
	_, viaAgent := m.termOf[e.ID]
	return strings.HasPrefix(keyID, terminalIDPrefix) || strings.HasPrefix(e.ID, terminalIDPrefix) || viaAgent
}
