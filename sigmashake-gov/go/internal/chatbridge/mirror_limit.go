package chatbridge

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/agentthreads"
)

const (
	mirrorCallGap   = 250 * time.Millisecond
	mirrorShedAfter = 20 * time.Second
	guardRecheck    = 30 * time.Minute
	guardRetry      = 2 * time.Minute
)

var errMirrorBusy = errors.New("mirror post dropped: too many posts waiting")

type mirrorLimiter struct {
	mu          sync.Mutex
	next, pause time.Time
}

type chanGuard struct {
	ok        bool
	transient bool
	at        time.Time
	reason    string
}

func (r *Router) mirrorWait(ctx context.Context, shed bool) error {
	m := &r.mir
	m.lim.mu.Lock()
	now := r.now()
	at := now
	if m.lim.next.After(at) {
		at = m.lim.next
	}
	if m.lim.pause.After(at) {
		at = m.lim.pause
	}
	if shed && at.Sub(now) > m.shedAfter {
		m.lim.mu.Unlock()
		m.dropped.Add(1)
		return errMirrorBusy
	}
	m.lim.next = at.Add(m.callGap)
	m.lim.mu.Unlock()
	if d := at.Sub(now); d > 0 {
		return r.sleep(ctx, d)
	}
	return ctx.Err()
}

func (r *Router) mirrorPause(d time.Duration) {
	m := &r.mir
	m.lim.mu.Lock()
	defer m.lim.mu.Unlock()
	if until := r.now().Add(d); until.After(m.lim.pause) {
		m.lim.pause = until
	}
}

func (r *Router) MirrorDropped() int64 { return r.mir.dropped.Load() }

type limitedOps struct {
	r  *Router
	in ThreadOps
}

func (l limitedOps) CreateThread(ctx context.Context, ch, name string) (string, error) {
	if err := l.r.mirrorWait(ctx, false); err != nil {
		return "", err
	}
	return l.in.CreateThread(ctx, ch, name)
}

func (l limitedOps) RenameThread(ctx context.Context, id, name string) error {
	if err := l.r.mirrorWait(ctx, false); err != nil {
		return err
	}
	return l.in.RenameThread(ctx, id, name)
}

func (l limitedOps) SetThreadArchived(ctx context.Context, id string, archived bool) error {
	if err := l.r.mirrorWait(ctx, false); err != nil {
		return err
	}
	return l.in.SetThreadArchived(ctx, id, archived)
}

func (l limitedOps) CheckChannelPrivate(ctx context.Context, ch string) error {
	if err := l.r.mirrorWait(ctx, false); err != nil {
		return err
	}
	return l.in.CheckChannelPrivate(ctx, ch)
}

func (r *Router) threadOps() (ThreadOps, bool) {
	ops, ok := r.transport("discord").(ThreadOps)
	if !ok {
		return nil, false
	}
	return limitedOps{r: r, in: ops}, true
}

func (r *Router) channelSafe(ctx context.Context, ops ThreadOps, ch string) bool {
	m := &r.mir
	now := r.now()
	m.mu.Lock()
	g, seen := m.guards[ch]
	m.mu.Unlock()
	if seen && m.guardFresh(g, now) {
		return g.ok
	}
	err := ops.CheckChannelPrivate(ctx, ch)
	if ctx.Err() != nil {
		return false
	}
	n := r.guardOf(ch, err, now)
	m.mu.Lock()
	m.guards[ch] = n
	m.mu.Unlock()
	switch {
	case n.reason != "" && n.reason != g.reason:
		log.Printf("[chatbridge] mirror: %s", n.reason)
		r.pub(Event{Kind: EvError, Provider: "discord", ChannelID: ch, Text: "mirror blocked: " + n.reason})
	case n.ok && seen && !g.ok:
		log.Printf("[chatbridge] mirror: channel %s is private again: the mirror posts again", ch)
	}
	return n.ok
}

func (m *mirrorRuntime) guardFresh(g chanGuard, now time.Time) bool {
	ttl := m.recheck
	if g.transient {
		ttl = m.retry
	}
	return now.Sub(g.at) < ttl
}

func (r *Router) guardOf(ch string, err error, now time.Time) chanGuard {
	n := chanGuard{ok: err == nil, at: now}
	switch {
	case err == nil:
	case errors.Is(err, agentthreads.ErrPublic):
		n.reason = "channel " + ch + " is readable by @everyone: the mirror posts nothing until the channel is private"
	default:
		n.transient = true
		n.reason = "channel " + ch + ": cannot check that it is private: " + r.reason(err)
	}
	return n
}

func (r *Router) MirrorBlockedReason() string {
	if !r.cfg.Discord.Mirror {
		return ""
	}
	ch := r.cfg.mirrorChannel()
	m := &r.mir
	m.mu.Lock()
	defer m.mu.Unlock()
	if g, ok := m.guards[ch]; ok && !g.ok {
		return g.reason
	}
	return ""
}

func (r *Router) mirrorParent(prov, channelID, threadID string, b Binding) (string, bool) {
	if prov != "discord" {
		return "", false
	}
	if b.SessionID != "" {
		return b.ChannelID, b.Origin == OriginMirror
	}
	tb, ok := r.store.find(prov, channelID, threadID)
	if !ok || tb.Origin != OriginMirror {
		return "", false
	}
	return tb.ChannelID, true
}
