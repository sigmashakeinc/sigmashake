package chatbridge

import (
	"context"
	"time"
)

const cardGrace = 8 * time.Second

type withheldMenu struct {
	hash  string
	since time.Time
}

type threadCand struct {
	id     string
	parent string
	mirror bool
}

func (a threadCand) before(b threadCand) bool {
	switch {
	case a.mirror != b.mirror:
		return a.mirror
	case len(a.id) != len(b.id):
		return len(a.id) < len(b.id)
	}
	return a.id < b.id
}

func (r *Router) sessionThread(sessionID string) string {
	var refs []ThreadRef
	if d := r.directory(); d != nil {
		refs = d.LiveThreads()
	}
	var cands []threadCand
	for _, ref := range refs {
		if ref.SessionID == sessionID && r.mirrorPostable(Binding{SessionID: sessionID, ThreadID: ref.ThreadID, Mirror: true}) {
			cands = append(cands, threadCand{ref.ThreadID, ref.ChannelID, true})
		}
	}
	for _, b := range r.store.forSession(sessionID) {
		if liveBinding(b, refs) && r.mirrorPostable(b) {
			cands = append(cands, threadCand{b.ThreadID, b.ChannelID, false})
		}
	}
	return r.bestThread(cands)
}

func liveBinding(b Binding, refs []ThreadRef) bool {
	return b.State == BindingActive && b.Provider == "discord" &&
		(!b.Mirror || liveThread(refs, b.SessionID, b.ThreadID))
}

func (r *Router) bestThread(cands []threadCand) string {
	var best threadCand
	for _, c := range cands {
		if c.id == "" || c.id == c.parent || !r.cfg.channelAllowed("discord", c.parent) {
			continue
		}
		if best.id == "" || c.before(best) {
			best = c
		}
	}
	return best.id
}

func (r *Router) cardDestination(sessionID string) (channel string, viaThread bool) {
	if t := r.sessionThread(sessionID); t != "" {
		return t, true
	}
	return r.inputChannel(), false
}

func (w *inputWatch) cardChannelOK(channel, message string, listed bool) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if message != "" {
		for _, p := range w.posts {
			if p.messageID == message {
				return p.channelID == channel && (listed || p.threadCard)
			}
		}
	}
	return listed
}

func (r *Router) inputMoveCard(ctx context.Context, n InputNotifier, m SessionMeta) {
	dest, viaThread := r.cardDestination(m.ID)
	if !viaThread {
		return
	}
	w := r.iw
	w.mu.Lock()
	post := w.posts[m.ID]
	move := post != nil && !post.answered && !post.unverified && post.channelID != dest &&
		!w.claims[m.ID] && !w.busy[m.ID]
	w.mu.Unlock()
	if !move {
		return
	}
	r.inputResolve(ctx, n, m.ID, post, "Moved: the card for this prompt is now in the thread of the session.", "moved")
	w.mu.Lock()
	delete(w.seen, m.ID)
	w.mu.Unlock()
}

func (r *Router) needsInputAvailable() bool {
	if !r.cfg.notifyNeedsInput() || len(r.cfg.Discord.ChannelIDs) == 0 {
		return false
	}
	if _, ok := r.sp.(SessionLister); !ok {
		return false
	}
	_, ok := r.transport("discord").(InputNotifier)
	return ok
}

func (r *Router) needsInputOwnsPrompt(b Binding, since time.Time) bool {
	if !r.needsInputAvailable() {
		return false
	}
	dest, viaThread := r.cardDestination(b.SessionID)
	w := r.iw
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.held[b.SessionID] {
		return false
	}
	if post := w.posts[b.SessionID]; post != nil && post.channelID == b.ThreadID {
		return true
	}
	if !viaThread || dest != b.ThreadID || w.failN[b.SessionID] > 0 {
		return false
	}
	return since.IsZero() || r.now().Sub(since) < cardGrace
}

func (r *Router) withheldSince(sessionID string) (since time.Time, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	w, found := r.menuHeld[sessionID]
	st := r.prompts[sessionID]
	if !found || st == nil || st.prompt.Hash != w.hash {
		return time.Time{}, false
	}
	return w.since, true
}

func (r *Router) withholdMenu(sessionID string, p menuPrompt, since time.Time) {
	r.mu.Lock()
	r.menuHeld[sessionID] = withheldMenu{hash: p.Hash, since: since}
	r.mu.Unlock()
}

func (r *Router) dropPromptLocked(sessionID string) {
	delete(r.prompts, sessionID)
	delete(r.menuHeld, sessionID)
	r.forgetPromptMemo(sessionID)
}

func (r *Router) postMenu(ctx context.Context, b Binding, p menuPrompt) {
	if !r.mirrorPostable(b) {
		return
	}
	if t := r.transport(b.Provider); t != nil {
		r.post(ctx, t, b.ChannelID, b.ThreadID, formatPrompt(askerName(b), p), false, b)
	}
}

func (r *Router) announceClosed(ctx context.Context, b Binding, withheld bool) {
	r.promptEvent(b, "closed", "prompt closed")
	if t := r.transport(b.Provider); t != nil && !withheld {
		r.post(ctx, t, b.ChannelID, b.ThreadID, markInfo+"prompt closed", false, b)
	}
}

func (r *Router) releaseMenu(ctx context.Context, b Binding, p menuPrompt, since time.Time) {
	if r.needsInputOwnsPrompt(b, since) {
		return
	}
	r.mu.Lock()
	delete(r.menuHeld, b.SessionID)
	r.mu.Unlock()
	r.postMenu(ctx, b, p)
}
