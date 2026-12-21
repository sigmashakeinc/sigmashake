package agentthreads

import (
	"context"
	"time"
)

func (m *Mirror) settleLink(key, owner, displaced string) {
	switch {
	case displaced != "":
		m.retire(displaced, owner)
	case owner != key:
		m.foldInto(key, owner)
	}
}

func (m *Mirror) foldInto(from, to string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	src, ok := m.ents[from]
	if !ok {
		return
	}
	delete(m.ents, from)
	dst := m.trackedFor(to)
	if dst.ent.ID == "" {
		dst.ent.Kind, dst.ent.ID = splitKey(to)
	}
	dst.ent.merge(src.ent)
	dst.pending = capTail(append(dst.pending, src.pending...), pendingMax)
	dst.posts = capTail(append(dst.posts, src.posts...), postsMax)
	dst.recent = capTail(append(dst.recent, src.recent...), recentMax)
	if dst.state == "" {
		dst.state = src.state
	}
	if dst.termID == "" {
		dst.termID, dst.bound, dst.hasBound, dst.bindDirty = src.termID, src.bound, src.hasBound, src.bindDirty
	}
	dst.archive = dst.archive || src.archive
	dst.dirty, dst.firstDirty, dst.linksDone = true, true, false
}

func capTail[T any](s []T, n int) []T {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

func (m *Mirror) retire(d, owner string) {
	ref, ok := m.opt.Store.Get(d)
	if !ok || ref.ThreadID == "" {
		m.foldInto(d, owner)
		return
	}
	line := "This session continues in another thread."
	if cur, has := m.opt.Store.Get(owner); has && cur.ThreadID != "" {
		line = "This session continues in " + bridgeThreadURL("", cur.ThreadID) + "."
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.trackedFor(d)
	t.state = StateExited
	t.posts = capTail(append(t.posts, queuedPost{text: line, end: true}), postsMax)
	t.archive, t.dirty = true, true
	t.lastSeen = m.now()
}

const lateAdoptWindow = 2 * time.Minute

func (m *Mirror) hasStored(key string) bool {
	_, ok := m.opt.Store.Get(key)
	return ok
}

func (m *Mirror) threadOfOther(key, threadID string) bool {
	ref, ok := m.refByThread(threadID)
	return ok && ref.Key != key
}

func (m *Mirror) lateAdoptable(t *tracked, ref ThreadRef, b ThreadBinding, chID string) bool {
	if chID == "" || b.ChannelID != chID || (ref.ChannelID != "" && ref.ChannelID != chID) {
		return false
	}
	if !m.youngMirrorThread(ref) {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return ref.Stats == (Stats{}) && t.stats == (Stats{}) && !endedState(t.state)
}

func (m *Mirror) youngMirrorThread(ref ThreadRef) bool {
	if ref.ThreadID == "" || ref.Reused || ref.Adopted || ref.Archived || ref.Ended || ref.PendingRetire != "" {
		return false
	}
	return m.now().Sub(ref.CreatedAt) < lateAdoptWindow
}

func (m *Mirror) adoptLate(t *tracked, ref *ThreadRef, b ThreadBinding) {
	ref.PendingRetire = ref.ThreadID
	ref.ThreadID, ref.ChannelID = b.ThreadID, b.ChannelID
	ref.FirstMsgID, ref.FirstHash, ref.StatusMsgID, ref.Pinned = "", "", "", false
	ref.Reused, ref.Adopted = true, ref.Entity.Kind == KindSession
	ref.CreatedAt = m.now()
	m.mu.Lock()
	ref.Entity = t.ent
	t.bindDirty, t.dirty, t.firstDirty, t.linksDone = false, true, true, false
	t.lastRename = time.Time{}
	for _, lk := range t.ent.LinkKeys() {
		if parent := m.opt.Store.Resolve(lk); m.hasStored(parent) {
			m.trackedFor(parent).dirty = true
		}
	}
	m.mu.Unlock()
	if err := m.opt.Store.Put(*ref); err != nil {
		m.recordErr(t, err, m.now())
	}
}

func (m *Mirror) settleRetire(ctx context.Context, key string, t *tracked, ref *ThreadRef, ops *int) {
	old := ref.PendingRetire
	if old == "" || ref.ThreadID == "" || m.backingOff() {
		return
	}
	m.mu.Lock()
	guild := m.ch.GuildID
	m.mu.Unlock()
	m.call(ctx, ops)
	_, err := m.opt.API.PostMessage(ctx, old, "This session continues in "+bridgeThreadURL(guild, ref.ThreadID)+".")
	if _, rl := IsRateLimit(err); rl {
		m.fail(key, t, ref, err)
		return
	}
	if err == nil {
		m.success(t)
		m.call(ctx, ops)
		err = m.opt.API.Archive(ctx, old)
	}
	if err != nil && !IsGone(err) && !IsArchivedThread(err) {
		m.warnOnce("retire:"+old, "cannot retire the thread "+old+" of "+key+": "+Redact(err.Error()))
	}
	ref.PendingRetire = ""
	if perr := m.opt.Store.Put(*ref); perr != nil {
		m.recordErr(t, perr, m.now())
	}
}

func (m *Mirror) noteLateBridge(key, channelID, threadID string) {
	b := ThreadBinding{ChannelID: channelID, ThreadID: threadID}
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.ents[key]; ok && t.skipThread != threadID && !(t.hasBound && t.bound == b) {
		t.bound, t.hasBound, t.bindDirty = b, true, true
	}
}

func (m *Mirror) dropRecord(key string) {
	m.mu.Lock()
	delete(m.ents, key)
	m.mu.Unlock()
}
