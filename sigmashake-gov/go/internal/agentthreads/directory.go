package agentthreads

import (
	"strings"
	"time"
)

type LiveThread struct{ SessionID, ThreadID, ChannelID, Agent, Title string }

func termKey(sessionID string) string {
	return string(KindSession) + ":" + terminalIDPrefix + sessionID
}

func (m *Mirror) refByThread(threadID string) (ThreadRef, bool) {
	if threadID == "" {
		return ThreadRef{}, false
	}
	for _, k := range m.opt.Store.Keys() {
		if r, ok := m.opt.Store.Get(k); ok && r.ThreadID == threadID {
			return r, true
		}
	}
	return ThreadRef{}, false
}

func (m *Mirror) visibleRefByThread(threadID string) (ThreadRef, bool) {
	ref, ok := m.refByThread(threadID)
	if !ok || ref.External {
		return ThreadRef{}, false
	}
	return ref, true
}

func (m *Mirror) entityOf(ref ThreadRef) Entity {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.ents[ref.Key]; ok && t.ent.ID != "" {
		return t.ent
	}
	return ref.Entity
}

func (m *Mirror) SessionForThread(threadID string) (string, bool) {
	ref, ok := m.visibleRefByThread(threadID)
	if !ok {
		return "", false
	}
	id := termSessionID(m.entityOf(ref))
	return id, id != ""
}

func (m *Mirror) RegisterThread(sessionID, agent, channelID, threadID string) {
	if !m.set.Enabled || sessionID == "" || threadID == "" {
		return
	}
	if mirrorCh := m.knownChannel(); mirrorCh == "" || channelID != mirrorCh {
		return
	}
	if key, ent, ok := m.cloudOfPane(sessionID); ok && !m.threadOfOther(key, threadID) {
		m.registerKey(key, ent, channelID, threadID, false)
		return
	}
	if !m.mirrors(agent) {
		return
	}
	key := m.opt.Store.Resolve(termKey(sessionID))
	kind, id := splitKey(key)
	m.registerKey(key, Entity{Kind: kind, ID: id, TermID: sessionID, Harness: agent}, channelID, threadID, true)
}

func (m *Mirror) registerKey(key string, ent Entity, channelID, threadID string, adopted bool) {
	ref := ThreadRef{Key: key, ThreadID: threadID, ChannelID: channelID, CreatedAt: m.now(), Reused: true, Adopted: adopted,
		Entity: ent}
	stored, err := m.opt.Store.PutThreadIfAbsent(ref)
	if err != nil {
		m.ReportError(err)
	}
	if !stored {
		m.noteLateBridge(key, channelID, threadID)
		return
	}
	m.mu.Lock()
	if t, ok := m.ents[key]; ok {
		t.dirty = true
	}
	m.mu.Unlock()
}

func (m *Mirror) cloudOfPane(paneID string) (string, Entity, bool) {
	m.mu.Lock()
	for k, t := range m.ents {
		if t.ent.Kind == KindCloud && t.ent.AttachedTerminal == paneID && !endedState(t.state) {
			ent := t.ent
			m.mu.Unlock()
			return k, ent, true
		}
	}
	m.mu.Unlock()
	for _, k := range m.cloudKeys() {
		if ref, ok := m.opt.Store.Get(k); ok && ref.Entity.AttachedTerminal == paneID && !m.ended(ref) {
			return k, ref.Entity, true
		}
	}
	return "", Entity{}, false
}

func (m *Mirror) cloudKeys() []string {
	var out []string
	for _, k := range m.opt.Store.Keys() {
		if strings.HasPrefix(k, string(KindCloud)+":") {
			out = append(out, k)
		}
	}
	return out
}

func (m *Mirror) cloudOwns(paneID, mirrorCh string) bool {
	for _, k := range m.cloudKeys() {
		ref, ok := m.opt.Store.Get(k)
		if !ok || ref.ThreadID == "" || (ref.ChannelID != "" && ref.ChannelID != mirrorCh) || m.ended(ref) {
			continue
		}
		if e := m.entityOf(ref); e.AttachedTerminal == paneID && e.BridgeThread == "" {
			return true
		}
	}
	return false
}

func (m *Mirror) mirrors(agent string) bool {
	for _, a := range m.set.SessionAgents {
		if agent != "" && strings.EqualFold(a, agent) {
			return true
		}
	}
	return false
}

func (m *Mirror) knownChannel() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.chState == ChanDryRun {
		return ""
	}
	return m.ch.ID
}

func (m *Mirror) readyChannel() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.chState != ChanReady {
		return ""
	}
	return m.ch.ID
}

func (m *Mirror) OwnsLog(sessionID string) bool {
	if !m.set.Enabled || sessionID == "" {
		return false
	}
	ch := m.readyChannel()
	if ch == "" {
		return false
	}
	return m.ownsTermThread(sessionID, ch) || m.cloudOwns(sessionID, ch)
}

func (m *Mirror) ClaimsSession(sessionID, agent, channelID string) bool {
	if !m.set.Enabled || sessionID == "" || channelID == "" || !m.mirrors(agent) {
		return false
	}
	if m.opt.OwnsTerminals == nil || !m.opt.OwnsTerminals() || m.readyChannel() != channelID {
		return false
	}
	ref, ok := m.opt.Store.Get(m.opt.Store.Resolve(termKey(sessionID)))
	return !ok || ref.ThreadID == "" || ref.External
}

const AdoptPolls = 3

func (m *Mirror) AdoptWindow() time.Duration { return AdoptPolls * m.set.Poll() }

func (m *Mirror) ownsTermThread(sessionID, ch string) bool {
	ref, ok := m.opt.Store.Get(m.opt.Store.Resolve(termKey(sessionID)))
	if !ok || ref.ThreadID == "" || ref.External || (ref.ChannelID != "" && ref.ChannelID != ch) {
		return false
	}
	e := m.entityOf(ref)
	return e.BridgeThread == "" && m.mirrors(e.Harness)
}

func (m *Mirror) UserTitle(threadID, name string) (string, bool) {
	ref, ok := m.visibleRefByThread(threadID)
	if !ok {
		return "", false
	}
	e := m.entityOf(ref)
	if termSessionID(e) != "" {
		return "", false
	}
	if name == ref.Name || name == m.threadName(e) {
		return "", false
	}
	title := bareTitle(name, e)
	return title, title != ""
}

func bareTitle(name string, e Entity) string {
	project := oneLine(e.Project, 1<<10)
	if project == "" {
		project = "unknown"
	}
	name = strings.TrimPrefix(name, project+nameSep)
	if suffix := nameSuffix(e.Host, e.Account); suffix != "" {
		name = strings.TrimSuffix(name, nameSep+suffix)
	}
	return strings.TrimSpace(name)
}

func (m *Mirror) LiveThreads() []LiveThread {
	if m.set.DryRun {
		return nil
	}
	mirrorCh := m.knownChannel()
	var out []LiveThread
	for _, k := range m.opt.Store.Keys() {
		if lt, ok := m.liveOf(k, mirrorCh); ok {
			out = append(out, lt)
		}
	}
	return out
}

func (m *Mirror) liveOf(key, mirrorCh string) (LiveThread, bool) {
	ref, ok := m.opt.Store.Get(key)
	if !ok || ref.ThreadID == "" || ref.Archived || ref.External {
		return LiveThread{}, false
	}
	e := m.entityOf(ref)
	ch := ref.ChannelID
	if ch == "" {
		ch = mirrorCh
	}
	id := termSessionID(e)
	if id == "" || ch == "" || m.ended(ref) {
		return LiveThread{}, false
	}
	return LiveThread{SessionID: id, ThreadID: ref.ThreadID, ChannelID: ch, Agent: e.Harness, Title: e.Title}, true
}

func (m *Mirror) ended(ref ThreadRef) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.ents[ref.Key]; ok {
		return endedState(t.state)
	}
	return ref.Ended || endedState(ref.State)
}

func (m *Mirror) OrphanSessions(live func(termID string) bool) []Orphan {
	var out []Orphan
	for _, k := range m.opt.Store.Keys() {
		if o, ok := m.orphanOf(k, live); ok {
			out = append(out, o)
		}
	}
	return out
}

func (m *Mirror) orphanOf(key string, live func(termID string) bool) (Orphan, bool) {
	ref, ok := m.opt.Store.Get(key)
	if !ok || !orphanCandidate(ref) {
		return Orphan{}, false
	}
	e := m.entityOf(ref)
	if termSessionID(e) == "" || live(termSessionID(e)) || m.working(ref.Key) {
		return Orphan{}, false
	}
	return m.buildOrphan(ref, e), true
}

func orphanCandidate(ref ThreadRef) bool {
	return ref.ThreadID != "" && !ref.Archived && !ref.External && ref.Entity.Kind == KindSession
}

func (m *Mirror) buildOrphan(ref ThreadRef, e Entity) Orphan {
	since := e.StartedAt
	if since.IsZero() {
		since = ref.CreatedAt
	}
	sent := ref.Ended || endedState(ref.State)
	if sent && e.SessionID != "" {
		_ = m.opt.Store.SaveCursor(Cursor{Name: turnCursorPrefix + e.SessionID, Value: -1})
	}
	return Orphan{Entity: e, Turns: ref.Stats.Turn, Last: lastState(ref.State), Since: since, EndLineSent: sent}
}

func (m *Mirror) working(key string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.ents[key]
	return ok && (t.archive || len(t.posts) > 0 || endedState(t.state))
}

func lastState(state string) string {
	switch state {
	case StateActive:
		return "working"
	case StateWaiting:
		return "waiting for input"
	}
	return "unknown"
}
