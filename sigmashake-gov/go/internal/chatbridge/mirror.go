package chatbridge

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/agentthreads"
)

const (
	OriginBridge = "bridge"
	OriginMirror = "mirror"
)

type MirrorSessionLister interface {
	Sessions() []SessionInfo
}

const (
	mirrorEvery       = 3 * time.Second
	mirrorGap         = 2 * time.Second
	mirrorMaxPerTick  = 5
	mirrorEndGrace    = 10 * time.Second
	mirrorRenameEvery = 10 * time.Minute
	mirrorRetryMin    = 30 * time.Second
	mirrorRetryMax    = 10 * time.Minute
	mirrorKeepEnded   = 30 * 24 * time.Hour
	mirrorRelayWait   = 2 * time.Second
	mirrorAdoptWait   = time.Minute
	mirrorAdoptMax    = 30 * time.Minute
)

type mirrorFail struct {
	n    int
	next time.Time
}

type mirrorRuntime struct {
	every, gap, endGrace, renameEvery, retryMin, retryMax time.Duration
	maxPerTick                                            int
	adoptWait                                             time.Duration
	callGap, shedAfter, recheck, retry                    time.Duration

	lim     mirrorLimiter
	dropped atomic.Int64

	mu         sync.Mutex
	lastCreate time.Time
	goneSince  map[string]time.Time
	lastRename map[string]time.Time
	archWarned map[string]bool
	fails      map[string]mirrorFail
	followsTr  map[string]bool
	adoptSince map[string]time.Time
	guards     map[string]chanGuard
	lastPrune  time.Time
}

func newMirrorRuntime() mirrorRuntime {
	return mirrorRuntime{
		every: mirrorEvery, gap: mirrorGap, endGrace: mirrorEndGrace, renameEvery: mirrorRenameEvery,
		retryMin: mirrorRetryMin, retryMax: mirrorRetryMax, maxPerTick: mirrorMaxPerTick, adoptWait: mirrorAdoptWait,
		goneSince: map[string]time.Time{}, lastRename: map[string]time.Time{}, archWarned: map[string]bool{},
		fails: map[string]mirrorFail{}, followsTr: map[string]bool{}, adoptSince: map[string]time.Time{}, guards: map[string]chanGuard{},
		callGap: mirrorCallGap, shedAfter: mirrorShedAfter, recheck: guardRecheck, retry: guardRetry,
	}
}

func (r *Router) ThreadForSession(sessionID string) (threadID string, ok bool) {
	return r.store.activeThread(sessionID)
}

func (r *Router) MirrorBindings() int { return r.store.countMirrorActive() }

func (r *Router) startMirror(ctx context.Context, wg *sync.WaitGroup) {
	if !r.cfg.Discord.Mirror {
		return
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			r.mirrorTick(ctx)
			if r.sleep(ctx, r.mir.every) != nil {
				return
			}
		}
	}()
}

func (r *Router) mirrorNote(format string, a ...any) {
	log.Printf("[chatbridge] mirror: "+format, a...)
}

func (r *Router) mirrorErr(id, what string, err error) {
	r.pub(Event{Kind: EvError, Provider: "discord", SessionID: id, Text: "mirror " + what + ": " + r.reason(err)})
	r.mirrorNote("%s of session %s failed: %s", what, id, r.reason(err))
}

func (r *Router) mirrorBackoff(id string, now time.Time) {
	m := &r.mir
	m.mu.Lock()
	defer m.mu.Unlock()
	f := m.fails[id]
	f.n++
	wait := m.retryMin << min(f.n-1, 10)
	if wait > m.retryMax || wait <= 0 {
		wait = m.retryMax
	}
	f.next = now.Add(wait)
	m.fails[id] = f
}

func (r *Router) mirrorBlocked(id string, now time.Time) bool {
	m := &r.mir
	m.mu.Lock()
	defer m.mu.Unlock()
	return now.Before(m.fails[id].next)
}

func (r *Router) mirrorClearFail(id string) {
	r.mir.mu.Lock()
	delete(r.mir.fails, id)
	r.mir.mu.Unlock()
}

func (r *Router) mirrorTick(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	lister, ok := r.sp.(MirrorSessionLister)
	if !ok {
		return
	}
	ops, ok := r.threadOps()
	ch := r.cfg.mirrorChannel()
	if !ok || ch == "" || !r.channelSafe(ctx, ops, ch) {
		return
	}
	now := r.now()
	live, known, order := splitSessions(lister.Sessions())
	r.mirrorSyncAll(ctx, ops, live, now)
	r.mirrorPrune(now, known)
	r.mirrorOpenAll(ctx, ops, ch, order, now)
}

func splitSessions(all []SessionInfo) (live map[string]SessionInfo, known map[string]bool, order []SessionInfo) {
	live = map[string]SessionInfo{}
	known = map[string]bool{}
	for _, s := range all {
		known[s.ID] = true
		if s.Live {
			live[s.ID] = s
			order = append(order, s)
		}
	}
	sort.SliceStable(order, func(i, j int) bool { return sessionBefore(order[i], order[j]) })
	return live, known, order
}

func sessionBefore(a, b SessionInfo) bool {
	if !a.Created.Equal(b.Created) {
		return a.Created.Before(b.Created)
	}
	return a.ID < b.ID
}

func (r *Router) mirrorSyncAll(ctx context.Context, ops ThreadOps, live map[string]SessionInfo, now time.Time) {
	for _, b := range r.store.all() {
		if b.Provider != "discord" || ctx.Err() != nil {
			continue
		}
		s, isLive := live[b.SessionID]
		switch {
		case b.Origin == OriginMirror:
			r.mirrorStep(ctx, ops, b, s, isLive, now)
		case !b.Mirror && b.State == BindingActive && isLive:
			r.mirrorFollowTitle(ctx, ops, b, s, now)
		}
	}
}

func (r *Router) mirrorStep(ctx context.Context, ops ThreadOps, b Binding, s SessionInfo, isLive bool, now time.Time) {
	switch {
	case b.State == BindingActive && isLive:
		r.mirrorForget(b.SessionID)
		r.mirrorSync(ctx, ops, b, s, now)
	case b.State == BindingActive:
		r.mirrorGone(b.SessionID, now)
		r.adoptClear(b.SessionID)
		r.endBinding(b.SessionID, "exited", !r.logOwned(b))
	case isLive:
		r.mirrorForget(b.SessionID)
		r.adoptClear(b.SessionID)
	default:
		r.adoptClear(b.SessionID)
		r.mirrorArchive(ctx, ops, b, now)
	}
}

func (r *Router) mirrorOpenAll(ctx context.Context, ops ThreadOps, ch string, order []SessionInfo, now time.Time) {
	created := 0
	for _, s := range order {
		if ctx.Err() != nil || created >= r.mir.maxPerTick || r.store.hasActive(s.ID) || r.mirrorBlocked(s.ID, now) {
			continue
		}
		made, stop := r.mirrorOpenOne(ctx, ops, ch, s, now)
		if made {
			created++
		}
		if stop {
			break
		}
	}
}

func (r *Router) mirrorOpenOne(ctx context.Context, ops ThreadOps, ch string, s SessionInfo, now time.Time) (made, stop bool) {
	if old, ok := r.store.lastMirror(s.ID); ok && r.mirrorReactivate(ctx, ops, old, s, now) {
		return false, false
	}
	if r.directoryLists(s.ID) {
		return false, false
	}
	return r.mirrorCreate(ctx, ops, ch, s)
}

func (r *Router) directoryLists(sessionID string) bool {
	d := r.directory()
	if d == nil {
		return false
	}
	for _, t := range d.LiveThreads() {
		if t.SessionID == sessionID {
			return true
		}
	}
	return false
}

func (r *Router) mirrorGone(id string, now time.Time) time.Time {
	r.mir.mu.Lock()
	defer r.mir.mu.Unlock()
	t, ok := r.mir.goneSince[id]
	if !ok {
		t = now
		r.mir.goneSince[id] = t
	}
	return t
}

func (r *Router) mirrorForgetThread(threadID string) {
	r.mir.mu.Lock()
	delete(r.mir.lastRename, threadID)
	r.mir.clearWarnedLocked(threadID)
	r.mir.mu.Unlock()
}

func (r *Router) mirrorForget(id string) {
	r.mir.mu.Lock()
	delete(r.mir.goneSince, id)
	r.mir.mu.Unlock()
}

func (r *Router) mirrorArchive(ctx context.Context, ops ThreadOps, b Binding, now time.Time) {
	if b.Archived || r.logOwned(b) {
		return
	}
	if now.Sub(r.mirrorGone(b.SessionID, now)) < r.mir.endGrace {
		return
	}
	err := ops.SetThreadArchived(ctx, b.ThreadID, true)
	switch {
	case err == nil || IsUnknownChannel(err):
	default:
		r.mirrorErr(b.SessionID, "archive", err)
		return
	}
	_, _, _ = r.store.updateThread(b.ThreadID, func(x *Binding) { x.Archived = true })
}

func (r *Router) mirrorPrune(now time.Time, known map[string]bool) {
	r.mir.mu.Lock()
	due := now.Sub(r.mir.lastPrune) >= time.Hour
	if due {
		r.mir.lastPrune = now
	}
	r.mir.mu.Unlock()
	if !due {
		return
	}
	for _, b := range r.store.staleMirror(now, mirrorKeepEnded) {
		if !known[b.SessionID] {
			_ = r.store.dropThread(b.ThreadID)
			r.mirrorForgetThread(b.ThreadID)
		}
	}
}

func (r *Router) mirrorTitle(s SessionInfo) string { return redactNameLabel(r.bus, s.Title) }

func (r *Router) mirrorTitleKnown(s SessionInfo) bool { return r.mirrorTitle(s) != "" }

func (r *Router) mirrorThreadName(s SessionInfo) string {
	return agentthreads.TerminalThreadName(redactThreadName(r.bus, s.Title), s.Agent, s.ID)
}

func (r *Router) MirrorThreadName(s SessionInfo) string { return r.mirrorThreadName(s) }

func (r *Router) terminalLink(id string) string {
	if r.terminalURL == nil {
		return ""
	}
	return r.terminalURL(id)
}

func (r *Router) mirrorHello(s SessionInfo, again bool) string {
	agent := s.Agent
	if agent == "" {
		agent = "shell"
	}
	head := "mirrored terminal"
	if again {
		head = "terminal is live again"
	}
	text := fmt.Sprintf("%s · host %s · session %s · %s", head, r.host, s.ID, agent)
	if s.Cwd != "" {
		text += " · " + redactLabel(r.bus, s.Cwd)
	}
	if u := r.terminalLink(s.ID); u != "" {
		text += "\nterminal: " + u
	}
	return text + "\nType here to talk to it. !screen  !esc  !help"
}

func (r *Router) mirrorCreate(ctx context.Context, ops ThreadOps, ch string, s SessionInfo) (made, stop bool) {
	m := &r.mir
	m.mu.Lock()
	last := m.lastCreate
	m.mu.Unlock()
	if !last.IsZero() {
		if w := m.gap - r.now().Sub(last); w > 0 && r.sleep(ctx, w) != nil {
			return false, true
		}
	}
	r.spawnMu.Lock()
	bound := r.store.hasActive(s.ID)
	r.spawnMu.Unlock()
	if bound {
		return false, false
	}
	name := r.mirrorThreadName(s)
	threadID, err := ops.CreateThread(ctx, ch, name)
	m.mu.Lock()
	m.lastCreate = r.now()
	m.mu.Unlock()
	if err != nil {
		r.mirrorErr(s.ID, "create thread", err)
		r.mirrorBackoff(s.ID, r.now())
		return false, true
	}
	b := Binding{Provider: "discord", ChannelID: ch, ThreadID: threadID, SessionID: s.ID, Agent: s.Agent,
		Project: redactLabel(r.bus, projectOf(s)), Account: s.Account, Title: r.mirrorTitle(s), Name: name, State: BindingActive,
		Origin: OriginMirror, CreatedAt: r.now()}
	if err := r.store.add(b); err != nil {
		r.pub(Event{Kind: EvError, Provider: "discord", SessionID: s.ID, Text: "persist: " + err.Error()})
	}
	r.mirrorClearFail(s.ID)
	r.pub(Event{Kind: EvSessionSpawn, Provider: "discord", ChannelID: ch, ThreadID: threadID, SessionID: s.ID,
		Agent: s.Agent, Project: b.Project, Account: s.Account, State: OriginMirror, Text: name})
	r.startMirrorRelay(ctx, b)
	if t := r.transport("discord"); t != nil {
		r.post(ctx, t, ch, threadID, r.mirrorHello(s, false), false, b)
	}
	return true, false
}

func projectOf(s SessionInfo) string {
	if s.Project != "" {
		return s.Project
	}
	if s.Cwd != "" {
		return filepath.Base(s.Cwd)
	}
	return ""
}

func (r *Router) mirrorReactivate(ctx context.Context, ops ThreadOps, old Binding, s SessionInfo, now time.Time) bool {
	if old.Archived {
		if err := ops.SetThreadArchived(ctx, old.ThreadID, false); err != nil {
			if IsUnknownChannel(err) {
				_ = r.store.dropThread(old.ThreadID)
				return false
			}
			r.mirrorErr(s.ID, "unarchive", err)
			r.mirrorBackoff(s.ID, now)
			return true
		}
	}
	nb, ok, err := r.store.updateThread(old.ThreadID, func(x *Binding) {
		x.State, x.Archived, x.Agent, x.Account = BindingActive, false, s.Agent, s.Account
	})
	if err != nil {
		r.pub(Event{Kind: EvError, Provider: "discord", SessionID: s.ID, Text: "persist: " + err.Error()})
	}
	if !ok {
		return false
	}
	r.mirrorForget(s.ID)
	r.mirrorBackoff(s.ID, now)
	r.pub(Event{Kind: EvSessionSpawn, Provider: "discord", ChannelID: nb.ChannelID, ThreadID: nb.ThreadID, SessionID: s.ID,
		Agent: s.Agent, Project: nb.Project, Account: s.Account, State: "mirror-reuse", Text: "thread reused"})
	r.startMirrorRelay(ctx, nb)
	if t := r.transport("discord"); t != nil && old.Archived {
		r.post(ctx, t, nb.ChannelID, nb.ThreadID, r.mirrorHello(s, true), false, nb)
	}
	return true
}

func (r *Router) hasRelay(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.relays[id]
	return ok
}

func (r *Router) startMirrorRelay(ctx context.Context, b Binding) {
	_, ok := r.sp.TranscriptPath(b.SessionID)
	r.mir.mu.Lock()
	r.mir.followsTr[b.SessionID] = ok
	r.mir.mu.Unlock()
	r.startRelay(ctx, b)
}

func (r *Router) restartMirrorRelay(ctx context.Context, b Binding, agent string) {
	r.cancelRelay(b.SessionID)
	deadline := r.now().Add(mirrorRelayWait)
	for r.hasRelay(b.SessionID) && r.now().Before(deadline) {
		if r.sleep(ctx, 10*time.Millisecond) != nil {
			return
		}
	}
	off := b.Offset
	if p, ok := r.sp.TranscriptPath(b.SessionID); ok && agent == "claude" {
		if st, err := os.Stat(p); err == nil && st.Size() > 0 {
			off = st.Size()
		}
	}
	nb, _, _ := r.store.updateThread(b.ThreadID, func(x *Binding) { x.Agent, x.Offset = agent, off })
	if nb.ThreadID == "" {
		nb = b
		nb.Agent, nb.Offset = agent, off
	}
	r.mirrorNote("session %s: relay restarted for agent %q", b.SessionID, agent)
	r.startMirrorRelay(ctx, nb)
}

func (r *Router) mirrorSync(ctx context.Context, ops ThreadOps, b Binding, s SessionInfo, now time.Time) {
	switch {
	case s.Agent != b.Agent:
		r.restartMirrorRelay(ctx, b, s.Agent)
		b.Agent = s.Agent
	case !r.hasRelay(b.SessionID):
		r.startMirrorRelay(ctx, b)
	case s.Agent == "claude":
		r.mir.mu.Lock()
		follows := r.mir.followsTr[b.SessionID]
		r.mir.mu.Unlock()
		if !follows {
			if _, ok := r.sp.TranscriptPath(b.SessionID); ok {
				r.restartMirrorRelay(ctx, b, s.Agent)
			}
		}
	}
	r.mirrorFollowTitle(ctx, ops, b, s, now)
}

func (r *Router) mirrorFollowTitle(ctx context.Context, ops ThreadOps, b Binding, s SessionInfo, now time.Time) {
	if !r.mirrorTitleKnown(s) && (b.Name != "" || b.Origin != OriginMirror) {
		return
	}
	if name := r.mirrorThreadName(s); name != b.Name {
		r.mirrorRename(ctx, ops, b, s, name, now)
	}
}

func (r *Router) mirrorRenameDue(threadID string, now time.Time) bool {
	m := &r.mir
	m.mu.Lock()
	defer m.mu.Unlock()
	last := m.lastRename[threadID]
	return last.IsZero() || now.Sub(last) >= m.renameEvery
}

func (r *Router) mirrorRename(ctx context.Context, ops ThreadOps, b Binding, s SessionInfo, name string, now time.Time) {
	if !r.mirrorRenameDue(b.ThreadID, now) {
		return
	}
	err := ops.RenameThread(ctx, b.ThreadID, name)
	r.mir.mu.Lock()
	r.mir.lastRename[b.ThreadID] = r.now()
	r.mir.mu.Unlock()
	if err != nil {
		r.mirrorRenameFailed(b, err)
		return
	}
	r.mirrorRenamed(b, s, name)
}

func (r *Router) mirrorRenamed(b Binding, s SessionInfo, name string) {
	title := r.mirrorTitle(s)
	mirrorOrigin := b.Origin == OriginMirror
	_, _, _ = r.store.updateThread(b.ThreadID, func(x *Binding) {
		x.Name = name
		if mirrorOrigin {
			x.Title = title
		}
	})
	r.mir.mu.Lock()
	r.mir.clearWarnedLocked(b.ThreadID)
	r.mir.mu.Unlock()
	r.pub(Event{Kind: EvSessionTitle, Provider: "discord", ThreadID: b.ThreadID, SessionID: b.SessionID, State: "mirror-rename", Text: name})
}

func (r *Router) mirrorRenameFailed(b Binding, err error) {
	switch {
	case IsUnknownChannel(err):
		r.threadGone("discord", b.ChannelID, b.ThreadID)
	case isArchivedThread(err):
		r.mirrorWarnOnce(b, warnArchived, "thread %s is archived, so the rename waits (the mirror does not unarchive it)")
	case isForbidden(err):
		r.mirrorWarnOnce(b, warnForbidden, "the bot may not rename thread %s (missing Manage Threads), so the rename waits")
	default:
		r.mirrorErr(b.SessionID, "rename", err)
	}
}

const (
	warnArchived  = "archived"
	warnForbidden = "forbidden"
)

func warnKey(threadID, kind string) string { return threadID + "|" + kind }

func (m *mirrorRuntime) clearWarnedLocked(threadID string) {
	delete(m.archWarned, warnKey(threadID, warnArchived))
	delete(m.archWarned, warnKey(threadID, warnForbidden))
}

func (r *Router) mirrorWarnOnce(b Binding, kind, format string) {
	m := &r.mir
	key := warnKey(b.ThreadID, kind)
	m.mu.Lock()
	seen := m.archWarned[key]
	m.archWarned[key] = true
	m.mu.Unlock()
	if !seen {
		r.mirrorNote("session %s: "+format, b.SessionID, b.ThreadID)
	}
}

func isForbidden(err error) bool {
	var de *DiscordAPIError
	return errors.As(err, &de) && de.Status == http.StatusForbidden
}

const discordCodeThreadArchived = 50083

func isArchivedThread(err error) bool {
	var de *DiscordAPIError
	if errors.As(err, &de) {
		return de.Status == http.StatusBadRequest && de.Code == discordCodeThreadArchived
	}
	return agentthreads.IsArchivedThread(err)
}
