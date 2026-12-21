package agentthreads

import (
	"strings"
	"time"
)

const bindGrace = 5 * time.Second

type ThreadBinding struct {
	ChannelID string
	ThreadID  string
}

func termSessionID(e Entity) string {
	if e.Kind != KindSession {
		return ""
	}
	if e.TermID != "" {
		return e.TermID
	}
	if id, ok := strings.CutPrefix(e.ID, terminalIDPrefix); ok {
		return id
	}
	return ""
}

func bindingID(e Entity) string {
	if e.Kind == KindCloud {
		return e.AttachedTerminal
	}
	return termSessionID(e)
}

func bridgeThreadURL(guildID, threadID string) string {
	if guildID == "" {
		return "<#" + threadID + ">"
	}
	return "https://discord.com/channels/" + guildID + "/" + threadID
}

func (m *Mirror) lookupBinding(termID string) (ThreadBinding, bool) {
	if m.opt.ThreadForSession == nil || termID == "" {
		return ThreadBinding{}, false
	}
	ch, th, ok, err := m.opt.ThreadForSession(termID)
	if err != nil {
		m.warnOnce("bridge-lookup", "chat bridge binding lookup failed; sessions count as unbound: "+Redact(err.Error()))
		return ThreadBinding{}, false
	}
	if !ok || th == "" {
		return ThreadBinding{}, false
	}
	return ThreadBinding{ChannelID: ch, ThreadID: th}, true
}

func (m *Mirror) refreshBinding(t *tracked, termID string) {
	b, ok := m.lookupBinding(termID)
	if !ok {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if t.skipThread == b.ThreadID || (t.hasBound && t.bound == b) {
		return
	}
	t.bound, t.hasBound, t.bindDirty = b, true, true
}

func (m *Mirror) awaitingBinding(t *tracked, now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.opt.ThreadForSession != nil && t.termID != "" && !t.hasBound && now.Sub(t.firstSeen) < bindGrace
}

func (m *Mirror) applyBinding(key string, t *tracked, ref *ThreadRef) {
	m.mu.Lock()
	b, has, dirty, ch := t.bound, t.hasBound, t.bindDirty, m.ch
	m.mu.Unlock()
	if !has || !dirty {
		return
	}
	switch {
	case ref.ThreadID != "" && ref.ThreadID == b.ThreadID:
		m.mu.Lock()
		t.bindDirty = false
		m.mu.Unlock()
	case !m.threadOfOther(key, b.ThreadID) && m.takeBound(t, ref, b, ch.ID):
	default:
		m.linkBound(t, ref, bridgeThreadURL(ch.GuildID, b.ThreadID))
	}
}

func (m *Mirror) takeBound(t *tracked, ref *ThreadRef, b ThreadBinding, chID string) bool {
	switch {
	case ref.ThreadID == "" && chID != "" && b.ChannelID == chID:
		m.reuseBound(t, ref, b)
	case m.lateAdoptable(t, *ref, b, chID):
		m.adoptLate(t, ref, b)
	default:
		return false
	}
	return true
}

func (m *Mirror) reuseBound(t *tracked, ref *ThreadRef, b ThreadBinding) {
	ref.ThreadID, ref.ChannelID, ref.Reused = b.ThreadID, b.ChannelID, true
	m.mu.Lock()
	ref.Entity = t.ent
	t.bindDirty = false
	m.mu.Unlock()
	if err := m.opt.Store.Put(*ref); err != nil {
		m.recordErr(t, err, m.now())
	}
}

func (m *Mirror) linkBound(t *tracked, ref *ThreadRef, url string) {
	m.mu.Lock()
	if !ref.Reused && t.ent.BridgeThread != url {
		t.ent.BridgeThread = url
		t.firstDirty = true
	}
	t.bindDirty = false
	m.mu.Unlock()
}

func (m *Mirror) dropBound(t *tracked, threadID string) {
	m.mu.Lock()
	if t.hasBound && t.bound.ThreadID == threadID {
		t.hasBound, t.bindDirty = false, false
	}
	t.skipThread = threadID
	m.mu.Unlock()
}
