package chatbridge

import (
	"context"
	"log"
	"os"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/agentthreads"
)

type ThreadDirectory interface {
	SessionForThread(threadID string) (sessionID string, ok bool)
	RegisterThread(sessionID, agent, channelID, threadID string)
	OwnsLog(sessionID string) bool
	UserTitle(threadID, name string) (title string, ok bool)
	LiveThreads() []ThreadRef
}

type ThreadRef struct{ SessionID, ThreadID, ChannelID, Agent, Title string }

func agentOrDefault(a string) string {
	if a == "" {
		return agentthreads.DefaultSessionAgent
	}
	return a
}

func (r *Router) SetThreadDirectory(d ThreadDirectory) {
	r.mu.Lock()
	r.dir = d
	r.mu.Unlock()
}

func (r *Router) directory() ThreadDirectory {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.dir
}

func findLive(refs []ThreadRef, sessionID, threadID string) (ThreadRef, bool) {
	for _, ref := range refs {
		if ref.SessionID == sessionID && ref.ThreadID == threadID {
			return ref, true
		}
	}
	return ThreadRef{}, false
}

func mirrorRef(refs []ThreadRef, threadID, sessionID string) (ThreadRef, bool) {
	if ref, ok := findLive(refs, sessionID, threadID); ok {
		return ref, true
	}
	for _, ref := range refs {
		if ref.SessionID == sessionID && ref.ChannelID != "" {
			return ref, true
		}
	}
	return ThreadRef{}, false
}

func (r *Router) threadBinding(prov string, m Inbound) (b Binding, bound, adopt bool) {
	b, found := r.store.find(prov, m.ChannelID, m.ThreadID)
	if found && (b.State != BindingEnded || b.Origin == OriginMirror) {
		return b, true, false
	}
	if nb, ok := r.mirrorBinding(prov, m); ok {
		return nb, true, true
	}
	return b, found, false
}

func (r *Router) mirrorBinding(prov string, m Inbound) (Binding, bool) {
	d := r.directory()
	if d == nil || prov != "discord" || m.ThreadID == "" {
		return Binding{}, false
	}
	sid, ok := d.SessionForThread(m.ThreadID)
	if !ok || !r.sp.Alive(sid) {
		return Binding{}, false
	}
	ref, ok := mirrorRef(d.LiveThreads(), m.ThreadID, sid)
	if !ok {
		return Binding{}, false
	}
	return Binding{Provider: prov, ChannelID: ref.ChannelID, ThreadID: m.ThreadID, SessionID: sid, Agent: agentOrDefault(ref.Agent),
		UserID: m.UserID, Title: ref.Title, State: BindingActive, CreatedAt: r.now(), Mirror: true}, true
}

func (r *Router) adoptMirror(b Binding) {
	if err := r.store.adopt(b); err != nil {
		r.pub(Event{Kind: EvError, Provider: b.Provider, SessionID: b.SessionID, Text: "persist: " + err.Error()})
	}
}

func (r *Router) logOwned(b Binding) bool {
	if b.Mirror {
		return true
	}
	d := r.directory()
	return d != nil && b.Provider == "discord" && d.OwnsLog(b.SessionID)
}

type SessionClaimer interface {
	ClaimsSession(sessionID, agent, channelID string) bool
}

type AdoptWindower interface {
	AdoptWindow() time.Duration
}

func (r *Router) adoptPending(b Binding) bool {
	if b.Origin != OriginMirror || b.Mirror || b.Provider != "discord" {
		return false
	}
	if b.Agent == "" || !r.claims(b) {
		r.adoptClear(b.SessionID)
		return false
	}
	return r.adoptOpen(b.SessionID)
}

func (r *Router) claims(b Binding) bool {
	c, ok := r.directory().(SessionClaimer)
	return ok && c.ClaimsSession(b.SessionID, b.Agent, b.ChannelID)
}

func (r *Router) directoryAdoptWindow() time.Duration {
	w, ok := r.directory().(AdoptWindower)
	if !ok {
		return 0
	}
	return min(w.AdoptWindow(), mirrorAdoptMax)
}

func (r *Router) adoptOpen(sessionID string) bool {
	asked := r.directoryAdoptWindow()
	m := &r.mir
	m.mu.Lock()
	defer m.mu.Unlock()
	now := r.now()
	since, ok := m.adoptSince[sessionID]
	if !ok {
		since = now
		if m.adoptSince == nil {
			m.adoptSince = map[string]time.Time{}
		}
		m.adoptSince[sessionID] = since
	}
	return now.Sub(since) < max(m.adoptWait, asked)
}

func (r *Router) adoptClear(sessionID string) {
	r.mir.mu.Lock()
	delete(r.mir.adoptSince, sessionID)
	r.mir.mu.Unlock()
}

func (r *Router) mirrorPostable(b Binding) bool {
	d := r.directory()
	if d == nil {
		return !b.Mirror
	}
	if !b.Mirror && !liveThread(d.LiveThreads(), b.SessionID, b.ThreadID) {
		return true
	}
	return d.OwnsLog(b.SessionID)
}

func liveThread(refs []ThreadRef, sessionID, threadID string) bool {
	_, ok := findLive(refs, sessionID, threadID)
	return ok
}

func (r *Router) threadBlocked(threadID string) bool {
	d := r.directory()
	if d == nil || threadID == "" {
		return false
	}
	sid, ok := d.SessionForThread(threadID)
	return ok && !d.OwnsLog(sid)
}

func (r *Router) postBlocked(prov, channelID, threadID string) bool {
	if prov != "discord" || !r.threadBlocked(threadID) {
		return false
	}
	r.deny(Inbound{ChannelID: channelID, ThreadID: threadID}, prov, "mirror-channel")
	return true
}

func (r *Router) withheld(m Inbound, prov string, b Binding) bool {
	if r.mirrorPostable(b) {
		return false
	}
	r.deny(m, prov, "mirror-channel")
	return true
}

func (r *Router) ControlWarnings() []string {
	d := r.directory()
	if d == nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, ref := range d.LiveThreads() {
		if ref.ChannelID == "" || seen[ref.ChannelID] || r.cfg.channelAllowed("discord", ref.ChannelID) {
			continue
		}
		seen[ref.ChannelID] = true
		out = append(out, "control off: mirror channel "+ref.ChannelID+" is not in discord.channel_ids of the chat bridge config")
	}
	return out
}

const maxWarnedKeys = 4096

func (r *Router) warnOnce(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.warned[key] {
		return false
	}
	if len(r.warned) >= maxWarnedKeys {
		r.warned = make(map[string]bool)
	}
	r.warned[key] = true
	return true
}

func (r *Router) logControlWarnings() {
	for _, w := range r.ControlWarnings() {
		if r.warnOnce("control:" + w) {
			log.Printf("[chatbridge] %s", w)
			r.pub(Event{Kind: EvError, Provider: "discord", Text: w})
		}
	}
}

func (r *Router) warnChannelOff(ctx context.Context, t Transport, m Inbound, b Binding, bound bool) {
	if !bound || !b.Mirror || !r.cfg.userAllowed(t.Name(), m.UserID) || !r.mirrorPostable(b) {
		return
	}
	if r.warnOnce("thread:" + m.ThreadID) {
		r.say(ctx, t, m, markWarn+"control is off in this thread: its channel is not in discord.channel_ids of the chat bridge config")
	}
}

func (r *Router) mirrorLoop(ctx context.Context) {
	for {
		r.syncWatchers(ctx)
		r.syncRelays(ctx)
		if sleepCtx(ctx, r.mirrorPoll) != nil {
			return
		}
	}
}

func watcherKey(ref ThreadRef) string { return ref.SessionID + "|" + ref.ThreadID }

func (r *Router) syncWatchers(ctx context.Context) {
	var refs []ThreadRef
	if d := r.directory(); d != nil {
		refs = d.LiveThreads()
		r.logControlWarnings()
	}
	live, sessions := make(map[string]bool, len(refs)), make(map[string]bool, len(refs))
	for _, ref := range refs {
		live[watcherKey(ref)], sessions[ref.SessionID] = true, true
		r.ensureWatcher(ctx, ref)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for key, cancel := range r.watchers {
		if live[key] {
			continue
		}
		cancel()
		delete(r.watchers, key)
		if sid, _, _ := strings.Cut(key, "|"); sessions[sid] {
			r.dropPromptLocked(sid)
		}
	}
}

func (r *Router) ensureWatcher(ctx context.Context, ref ThreadRef) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := watcherKey(ref)
	if _, ok := r.watchers[key]; ok {
		return
	}
	cctx, cancel := context.WithCancel(ctx)
	r.watchers[key] = cancel
	go r.watchMirror(cctx, ref)
}

func (r *Router) watchMirror(ctx context.Context, ref ThreadRef) {
	died := false
	for {
		switch alive := r.sp.Alive(ref.SessionID); {
		case !alive && !died:
			died = true
			r.sessionDied(ref.SessionID)
		case alive:
			died = false
			if b := r.watchedBinding(ref); r.mirrorPostable(b) {
				r.watchPrompt(ctx, b, r.promptIdle)
			}
		}
		if sleepCtx(ctx, r.mirrorPoll) != nil {
			return
		}
	}
}

func (r *Router) sessionDied(sessionID string) {
	notify := false
	for _, b := range r.store.forSession(sessionID) {
		if b.State == BindingActive && !b.Mirror && !r.logOwned(b) {
			notify = true
		}
	}
	r.endBinding(sessionID, "exited", notify)
	r.mu.Lock()
	r.dropPromptLocked(sessionID)
	r.mu.Unlock()
}

func (r *Router) watchedBinding(ref ThreadRef) Binding {
	b := Binding{Provider: "discord", SessionID: ref.SessionID, State: BindingActive}
	for _, x := range r.store.forSession(ref.SessionID) {
		if x.State == BindingActive {
			b = x
			break
		}
	}
	b.Provider, b.ChannelID, b.ThreadID = "discord", ref.ChannelID, ref.ThreadID
	b.Mirror = true
	b.Agent = agentOrDefault(ref.Agent)
	return b
}

func (r *Router) syncRelays(ctx context.Context) {
	for _, b := range r.store.all() {
		if b.State != BindingActive || b.Mirror || !r.sp.Alive(b.SessionID) {
			continue
		}
		if b.Origin == OriginMirror && !r.cfg.Discord.Mirror {
			continue
		}
		r.syncRelay(ctx, b)
	}
}

func (r *Router) syncRelay(ctx context.Context, b Binding) {
	switch {
	case r.logOwned(b):
		r.adoptClear(b.SessionID)
		r.cancelRelay(b.SessionID)
		r.skipLogged(b)
	case r.adoptPending(b):
		r.cancelRelay(b.SessionID)
	case b.Origin == OriginMirror:
		r.startMirrorRelay(ctx, b)
	default:
		r.startRelay(ctx, b)
	}
}

func (r *Router) skipLogged(b Binding) {
	path, ok := r.sp.TranscriptPath(b.SessionID)
	if !ok {
		return
	}
	if st, err := os.Stat(path); err == nil && st.Size() > b.Offset {
		size := st.Size()
		_ = r.store.update(b.SessionID, func(x *Binding) { x.Offset = size })
	}
}
