package chatbridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

type SessionMeta struct {
	ID              string
	Title           string
	Host            string
	Agent           string
	Cwd             func() string
	LastOutput      time.Time
	OutputAt        func() time.Time
	ShellForeground func() (inForeground, known bool)
	Ungoverned      bool
}

type SessionLister interface {
	LiveSessions() []SessionMeta
}

type inputPost struct {
	rows       [][]InputButton
	fp         string
	channelID  string
	messageID  string
	body       string
	cand       string
	epoch      string
	absent     int
	candN      int
	missing    int
	answered   bool
	unverified bool
	threadCard bool
}

func (p *inputPost) slot() string { return slotOf(p.fp, p.epoch) }

func slotOf(fp, epoch string) string { return fp + "e" + epoch }

func splitSlot(slot string) (fp, epoch string) {
	if len(slot) > fingerprintHexLen && slot[fingerprintHexLen] == 'e' {
		return slot[:fingerprintHexLen], slot[fingerprintHexLen+1:]
	}
	return slot, ""
}

type retireJob struct {
	channel string
	message string
	content string
	rows    [][]InputButton
	tries   int
	next    time.Time
}

const (
	inputQueueSize    = 64
	maxContentRunes   = 2000
	contentMargin     = 10
	maxRetireTries    = 5
	retireBackoff     = 5 * time.Second
	maxMentionedUsers = 5
	refuseWindow      = time.Minute
	maxRefusalUsers   = 256
	needsInputState   = "needsinput.json"
)

type inputWatch struct {
	every       time.Duration
	idle        time.Duration
	rateMax     int
	rateWindow  time.Duration
	retryDelay  time.Duration
	capBurstN   int
	capBurstWin time.Duration
	capHourN    int
	refuseMax   int
	goneTicks   int

	mu       sync.Mutex
	notifier InputNotifier
	running  bool
	queue    chan func()
	posts    map[string]*inputPost
	seen     map[string]time.Time
	rate     map[string][]time.Time
	retry    map[string]time.Time
	claims   map[string]bool
	failN    map[string]int
	busy     map[string]bool
	retire   []*retireJob
	gposts   []time.Time
	held     map[string]bool
	heldOut  map[string]time.Time
	heldGone map[string]int
	refusals map[string][]time.Time

	sumMsg   string
	sumShown int
	sumRetry time.Time
	sumFails int
	epochSeq int
	host     string
	statePth string

	watched        int
	posted         int
	answered       int
	local          int
	refused        int
	refusedDropped int
	rateLimited    int
	capHeld        int
	lastErr        string
	lastErrAt      time.Time
}

func newInputWatch() *inputWatch {
	host, _ := os.Hostname()
	return &inputWatch{
		every: time.Second, idle: 1500 * time.Millisecond,
		rateMax: 5, rateWindow: time.Minute, retryDelay: 10 * time.Second,
		capBurstN: 3, capBurstWin: 10 * time.Second, capHourN: 20,
		refuseMax: 3, goneTicks: 3,
		posts: map[string]*inputPost{}, seen: map[string]time.Time{}, rate: map[string][]time.Time{},
		retry: map[string]time.Time{}, claims: map[string]bool{}, busy: map[string]bool{}, failN: map[string]int{},
		held: map[string]bool{}, heldOut: map[string]time.Time{}, heldGone: map[string]int{}, refusals: map[string][]time.Time{}, host: host,
	}
}

func NeedsInputStatePath() string {
	return filepath.Join(config.Dir(), chatbridgeDirName, needsInputState)
}

type persistedCard struct {
	Epoch    string          `json:"epoch,omitempty"`
	Session  string          `json:"session"`
	FP       string          `json:"fp"`
	Channel  string          `json:"channel"`
	Message  string          `json:"message"`
	Body     string          `json:"body"`
	Rows     [][]InputButton `json:"rows,omitempty"`
	Answered bool            `json:"answered,omitempty"`
	Thread   bool            `json:"thread,omitempty"`
}

type persistedRetire struct {
	Channel string          `json:"channel"`
	Message string          `json:"message"`
	Content string          `json:"content,omitempty"`
	Rows    [][]InputButton `json:"rows,omitempty"`
	Tries   int             `json:"tries,omitempty"`
}

type persistedState struct {
	Cards  []persistedCard   `json:"cards"`
	Retire []persistedRetire `json:"retire,omitempty"`
}

func (w *inputWatch) load(path string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.statePth = path
	raw, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			w.setErrLocked("needsinput state: " + err.Error())
		}
		return
	}
	var st persistedState
	if err := json.Unmarshal(raw, &st); err != nil {
		w.setErrLocked("needsinput state: " + err.Error())
		return
	}
	for _, c := range st.Cards {
		if c.Session == "" || c.FP == "" || c.Message == "" {
			continue
		}
		w.posts[c.Session] = &inputPost{fp: c.FP, channelID: c.Channel, messageID: c.Message,
			body: c.Body, rows: c.Rows, answered: c.Answered, epoch: c.Epoch, unverified: true, threadCard: c.Thread}
	}
	for _, j := range st.Retire {
		w.retire = append(w.retire, &retireJob{channel: j.Channel, message: j.Message, content: j.Content, rows: j.Rows, tries: j.Tries})
	}
}

func (w *inputWatch) saveLocked() {
	if w.statePth == "" {
		return
	}
	st := persistedState{Cards: []persistedCard{}}
	for sid, p := range w.posts {
		st.Cards = append(st.Cards, persistedCard{Session: sid, FP: p.fp, Channel: p.channelID,
			Message: p.messageID, Body: p.body, Rows: p.rows, Answered: p.answered, Epoch: p.epoch, Thread: p.threadCard})
	}
	for _, j := range w.retire {
		st.Retire = append(st.Retire, persistedRetire{Channel: j.channel, Message: j.message, Content: j.content, Rows: j.rows, Tries: j.tries})
	}
	sort.Slice(st.Cards, func(i, j int) bool { return st.Cards[i].Session < st.Cards[j].Session })
	raw, err := json.Marshal(st)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(w.statePth), 0o700)
	}
	if err == nil {
		tmp := w.statePth + ".tmp"
		if err = os.WriteFile(tmp, raw, 0o600); err == nil {
			err = os.Rename(tmp, w.statePth)
		}
	}
	if err != nil {
		w.setErrLocked("needsinput state: " + err.Error())
	}
}

func (w *inputWatch) setErrLocked(text string) {
	w.lastErr, w.lastErrAt = text, time.Now()
}

func (w *inputWatch) fail(text string) {
	w.mu.Lock()
	w.setErrLocked(text)
	w.mu.Unlock()
}

func (w *inputWatch) allow(sessionID string, now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	recent := w.rate[sessionID][:0:0]
	for _, t := range w.rate[sessionID] {
		if now.Sub(t) < w.rateWindow {
			recent = append(recent, t)
		}
	}
	if len(recent) >= w.rateMax {
		w.rate[sessionID] = recent
		w.rateLimited++
		return false
	}
	w.rate[sessionID] = append(recent, now)
	return true
}

func (w *inputWatch) refund(sessionID string, t time.Time, global bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	drop := func(list []time.Time) []time.Time {
		for i := len(list) - 1; i >= 0; i-- {
			if list[i].Equal(t) {
				return append(list[:i], list[i+1:]...)
			}
		}
		return list
	}
	w.rate[sessionID] = drop(w.rate[sessionID])
	if global {
		w.gposts = drop(w.gposts)
	}
}

func (w *inputWatch) allowGlobal(now time.Time) (ok bool, wait time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	keep := w.gposts[:0]
	var inBurst []time.Time
	for _, t := range w.gposts {
		if age := now.Sub(t); age < time.Hour {
			keep = append(keep, t)
			if age < w.capBurstWin {
				inBurst = append(inBurst, t)
			}
		}
	}
	w.gposts = keep
	switch {
	case len(inBurst) >= w.capBurstN:
		oldest := inBurst[len(inBurst)-w.capBurstN]
		return false, max(oldest.Add(w.capBurstWin).Sub(now), time.Second)
	case len(keep) >= w.capHourN:
		oldest := keep[len(keep)-w.capHourN]
		return false, min(max(oldest.Add(time.Hour).Sub(now), time.Second), 5*time.Minute)
	}
	w.gposts = append(w.gposts, now)
	return true, 0
}

func (w *inputWatch) tryClaim(id string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.claims[id] {
		return false
	}
	w.claims[id] = true
	return true
}

func (w *inputWatch) release(id string) {
	w.mu.Lock()
	delete(w.claims, id)
	w.mu.Unlock()
}

func (w *inputWatch) submit(key string, fn func()) bool {
	run := func() {
		fn()
		w.mu.Lock()
		delete(w.busy, key)
		w.mu.Unlock()
	}
	w.mu.Lock()
	if w.busy[key] {
		w.mu.Unlock()
		return false
	}
	w.busy[key] = true
	if q := w.queue; q != nil {
		select {
		case q <- run:
			w.mu.Unlock()
			return true
		default:
			delete(w.busy, key)
			w.mu.Unlock()
			return false
		}
	}
	w.mu.Unlock()
	run()
	return true
}

func (w *inputWatch) detachQueue() chan func() {
	w.mu.Lock()
	defer w.mu.Unlock()
	q := w.queue
	w.queue = nil
	return q
}

func (w *inputWatch) refuseOK(user string, now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.refusals) > maxRefusalUsers {
		w.refusals = map[string][]time.Time{}
	}
	recent := w.refusals[user][:0:0]
	for _, t := range w.refusals[user] {
		if now.Sub(t) < refuseWindow {
			recent = append(recent, t)
		}
	}
	if len(recent) >= w.refuseMax {
		w.refusals[user] = recent
		w.refusedDropped++
		return false
	}
	w.refusals[user] = append(recent, now)
	return true
}

type NeedsInputStatus struct {
	Enabled        bool   `json:"enabled"`
	Running        bool   `json:"running"`
	Watched        int    `json:"watched_sessions"`
	Pending        int    `json:"pending_cards"`
	Posted         int    `json:"posted_count"`
	AnsweredRemote int    `json:"answered_from_discord"`
	AnsweredLocal  int    `json:"answered_locally"`
	Refused        int    `json:"refused_clicks"`
	RefusedDropped int    `json:"refused_clicks_dropped"`
	RateLimited    int    `json:"rate_limited"`
	CapHeld        int    `json:"held_by_burst_cap"`
	LastError      string `json:"last_error"`
	LastErrorAt    string `json:"last_error_at,omitempty"`
}

func (r *Router) NeedsInputStatus() NeedsInputStatus {
	w := r.iw
	w.mu.Lock()
	defer w.mu.Unlock()
	st := NeedsInputStatus{Enabled: r.cfg.notifyNeedsInput(), Running: w.running, Watched: w.watched,
		Pending: len(w.posts), Posted: w.posted, AnsweredRemote: w.answered, AnsweredLocal: w.local,
		Refused: w.refused, RefusedDropped: w.refusedDropped, RateLimited: w.rateLimited,
		CapHeld: w.capHeld, LastError: w.lastErr}
	if !w.lastErrAt.IsZero() {
		st.LastErrorAt = w.lastErrAt.UTC().Format(time.RFC3339)
	}
	return st
}

func (r *Router) runInputWatch(ctx context.Context) {
	if !r.cfg.notifyNeedsInput() {
		return
	}
	w := r.iw
	lister, ok := r.sp.(SessionLister)
	if !ok {
		w.fail("needs-input: the session spawner cannot list sessions")
		return
	}
	n, ok := r.transport("discord").(InputNotifier)
	if !ok {
		w.fail("needs-input: no Discord transport")
		return
	}
	if len(r.cfg.Discord.ChannelIDs) == 0 {
		w.fail("needs-input: no Discord channel configured")
		return
	}
	n.SetInteractionHandler(r.handleInputInteraction)
	q := make(chan func(), inputQueueSize)
	var workers sync.WaitGroup
	workers.Add(1)
	go func() {
		defer workers.Done()
		for fn := range q {
			fn()
		}
	}()
	w.mu.Lock()
	w.notifier, w.running, w.queue = n, true, q
	w.mu.Unlock()
	defer func() {
		n.SetInteractionHandler(nil)
		w.mu.Lock()
		w.running = false
		w.mu.Unlock()
		close(w.detachQueue())
		workers.Wait()
	}()
	for {
		r.inputTick(ctx, lister, n)
		if r.sleep(ctx, w.every) != nil {
			return
		}
	}
}

func (r *Router) inputTick(ctx context.Context, lister SessionLister, n InputNotifier) {
	live := map[string]bool{}
	for _, m := range lister.LiveSessions() {
		if ctx.Err() != nil {
			return
		}
		if !r.sp.Alive(m.ID) {
			continue
		}
		live[m.ID] = true
		r.inputSession(ctx, n, m)
	}
	gone := r.iw.pruneGone(live)
	for _, g := range gone {
		r.inputResolve(ctx, n, g.id, g.post, "The session ended.", "session-ended")
	}
	r.inputRetireTick(ctx, n)
	r.inputSummaryTick(ctx, n)
}

type inputGoneCard struct {
	id   string
	post *inputPost
}

func (w *inputWatch) pruneGone(live map[string]bool) []inputGoneCard {
	w.mu.Lock()
	w.watched = len(live)
	gone := w.missingCardsLocked(live)
	w.forgetStateLocked(live)
	w.mu.Unlock()
	return gone
}

func (w *inputWatch) missingCardsLocked(live map[string]bool) []inputGoneCard {
	var gone []inputGoneCard
	for id, p := range w.posts {
		if live[id] {
			p.missing = 0
			continue
		}
		if p.missing++; p.missing >= w.goneTicks {
			gone = append(gone, inputGoneCard{id, p})
		}
	}
	return gone
}

func (w *inputWatch) forgetStateLocked(live map[string]bool) {
	for _, m := range []map[string]time.Time{w.seen, w.retry} {
		for id := range m {
			if !live[id] {
				delete(m, id)
			}
		}
	}
	for id := range w.rate {
		if !live[id] {
			delete(w.rate, id)
		}
	}
	for id := range w.held {
		if !live[id] {
			w.unholdLocked(id)
		}
	}
	for id := range w.failN {
		if !live[id] {
			delete(w.failN, id)
		}
	}
}

func (w *inputWatch) unholdLocked(id string) {
	delete(w.held, id)
	delete(w.heldOut, id)
	delete(w.heldGone, id)
}

func (r *Router) inputHeldCheck(m SessionMeta, lo time.Time, idle bool) {
	w := r.iw
	scr, err := r.sp.Screen(m.ID, screenLines)
	if err != nil {
		return
	}
	_, found := detectNeedsInput(m.ID, scr)
	if found && shellForeground(m) {
		found = false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.held[m.ID] {
		return
	}
	w.heldOut[m.ID] = lo
	if found {
		delete(w.heldGone, m.ID)
		return
	}
	if w.heldGone[m.ID]++; idle || w.heldGone[m.ID] >= 2 {
		w.unholdLocked(m.ID)
	}
}

func (r *Router) moveCardToTarget(ctx context.Context, n InputNotifier, m SessionMeta) {
	if _, viaThread, _ := r.cardTarget(ctx, m.ID); viaThread {
		r.inputMoveCard(ctx, n, m)
	}
}

func (r *Router) inputSession(ctx context.Context, n InputNotifier, m SessionMeta) {
	w := r.iw
	r.moveCardToTarget(ctx, n, m)
	now := r.now()
	lo := m.LastOutput
	if m.OutputAt != nil {
		lo = m.OutputAt()
	}
	idle := lo.IsZero() || now.Sub(lo) >= w.idle
	s := w.snapSession(m.ID)
	if s.heldCheckDue(lo, idle) {
		r.inputHeldCheck(m, lo, idle)
	}
	if s.blocked || now.Before(s.retryAt) {
		return
	}
	if s.skipQuiet(lo, idle) {
		return
	}
	r.inputSessionScreen(ctx, n, m, s, lo, idle, now)
}

func (r *Router) inputSessionScreen(ctx context.Context, n InputNotifier, m SessionMeta, s inputSnap, lo time.Time, idle bool, now time.Time) {
	w := r.iw
	scr, err := r.sp.Screen(m.ID, screenLines)
	if err != nil {
		w.fail("screen: " + r.reason(err))
		return
	}
	cur, found := detectNeedsInput(m.ID, scr)
	if found && shellForeground(m) {
		found = false
	}
	markSeen := func() {
		w.mu.Lock()
		w.seen[m.ID] = lo
		w.mu.Unlock()
	}
	if !found {
		w.unholdFailed(m.ID)
	}
	if s.post != nil && r.inputSessionCard(ctx, n, m, s, cur, found, scr, idle, markSeen) {
		return
	}
	if !found {
		markSeen()
		return
	}
	if !r.inputSessionAllow(m.ID, now) {
		return
	}
	r.inputPostCard(ctx, n, m, cur, scr, now, markSeen)
}

func (w *inputWatch) unholdFailed(id string) {
	w.mu.Lock()
	w.unholdLocked(id)
	delete(w.failN, id)
	w.mu.Unlock()
}

type inputSnap struct {
	seen          time.Time
	retryAt       time.Time
	heldOut       time.Time
	post          *inputPost
	absent, candN int
	heldGone      int
	seenOK        bool
	blocked       bool
	unverified    bool
	heldNow       bool
	heldOutOK     bool
}

func (w *inputWatch) snapSession(id string) inputSnap {
	w.mu.Lock()
	defer w.mu.Unlock()
	var s inputSnap
	s.post = w.posts[id]
	s.seen, s.seenOK = w.seen[id]
	s.blocked = w.claims[id] || w.busy[id]
	s.retryAt = w.retry[id]
	if s.post != nil {
		s.post.missing = 0
		s.absent, s.candN, s.unverified = s.post.absent, s.post.candN, s.post.unverified
	}
	s.heldNow = w.held[id]
	s.heldOut, s.heldOutOK = w.heldOut[id]
	s.heldGone = w.heldGone[id]
	return s
}

func (s inputSnap) heldCheckDue(lo time.Time, idle bool) bool {
	return s.heldNow && s.post == nil && !s.blocked && (!(s.heldOutOK && s.heldOut.Equal(lo)) || (idle && s.heldGone > 0))
}

func (s inputSnap) skipQuiet(lo time.Time, idle bool) bool {
	unchanged := s.seenOK && s.seen.Equal(lo)
	if s.post == nil {
		return !idle || unchanged
	}
	return unchanged && !s.openCardBusy(idle)
}

func (s inputSnap) openCardBusy(idle bool) bool {
	return idle && (s.absent > 0 || s.candN > 0 || s.unverified)
}

func (r *Router) inputSessionCard(ctx context.Context, n InputNotifier, m SessionMeta, s inputSnap, cur inputPrompt, found bool, scr string, idle bool, markSeen func()) bool {
	w := r.iw
	post := s.post
	same := found && cur.Fingerprint == post.fp
	switch {
	case same && !post.answered:
		w.mu.Lock()
		post.absent, post.cand, post.candN = 0, "", 0
		w.mu.Unlock()
		markSeen()
		if s.unverified {
			r.inputRefreshCard(ctx, n, m, post, cur, scr)
		}
		return true
	case same:
		r.inputForget(m.ID, post)
		return !idle
	case !found:
		r.inputSessionAbsent(ctx, n, m, post, idle, markSeen)
		return true
	}
	return r.inputSessionChanged(ctx, n, m, post, cur, idle, markSeen)
}

func (r *Router) inputSessionAbsent(ctx context.Context, n InputNotifier, m SessionMeta, post *inputPost, idle bool, markSeen func()) {
	w := r.iw
	w.mu.Lock()
	post.absent++
	absent := post.absent
	post.cand, post.candN = "", 0
	w.mu.Unlock()
	markSeen()
	if idle || absent >= 2 {
		r.inputResolve(ctx, n, m.ID, post, "Answered locally: the prompt cleared at the terminal.", "answered-locally")
	}
}

func (r *Router) inputSessionChanged(ctx context.Context, n InputNotifier, m SessionMeta, post *inputPost, cur inputPrompt, idle bool, markSeen func()) bool {
	w := r.iw
	w.mu.Lock()
	if post.cand == cur.Fingerprint {
		post.candN++
	} else {
		post.cand, post.candN = cur.Fingerprint, 1
	}
	post.absent = 0
	holds := post.candN
	w.mu.Unlock()
	if !idle && holds < 2 {
		markSeen()
		return true
	}
	r.inputResolve(ctx, n, m.ID, post, "The prompt changed.", "changed")
	return !idle
}

func (r *Router) inputSessionAllow(id string, now time.Time) bool {
	w := r.iw
	if !w.allow(id, now) {
		return false
	}
	if ok, wait := w.allowGlobal(now); !ok {
		w.refund(id, now, false)
		w.mu.Lock()
		w.held[id] = true
		w.capHeld++
		w.retry[id] = now.Add(wait)
		w.mu.Unlock()
		return false
	}
	return true
}

func shellForeground(m SessionMeta) bool {
	if m.ShellForeground == nil {
		return false
	}
	in, known := m.ShellForeground()
	return known && in
}

func (r *Router) inputForget(sessionID string, post *inputPost) {
	w := r.iw
	w.mu.Lock()
	if w.posts[sessionID] == post {
		delete(w.posts, sessionID)
		w.saveLocked()
	}
	w.mu.Unlock()
}

func (r *Router) cardTarget(ctx context.Context, sessionID string) (channel string, viaThread, limited bool) {
	channel, viaThread = r.cardDestination(sessionID)
	if !viaThread {
		return channel, false, false
	}
	parent, mirror := r.mirrorParent("discord", channel, channel, Binding{})
	if !mirror {
		return channel, true, false
	}
	if !r.cfg.Discord.Mirror {
		return r.inputChannel(), false, false
	}
	ops, ok := r.threadOps()
	if !ok || !r.channelSafe(ctx, ops, parent) {
		return r.inputChannel(), false, false
	}
	return channel, true, true
}

func (r *Router) inputChannel() string {
	if len(r.cfg.Discord.ChannelIDs) == 0 {
		return ""
	}
	return r.cfg.Discord.ChannelIDs[0]
}

var mentionIDRe = lazyRe(`^[0-9]{17,20}$`)

func (r *Router) inputMentions() []string {
	var out []string
	seen := map[string]bool{}
	for _, id := range r.cfg.AllowedUsers.Discord {
		if !mentionIDRe().MatchString(id) || seen[id] {
			continue
		}
		seen[id] = true
		if out = append(out, id); len(out) == maxMentionedUsers {
			break
		}
	}
	return out
}

func pingPrefix(users []string) string {
	if len(users) == 0 {
		return ""
	}
	return "<@" + strings.Join(users, "> <@") + "> "
}

const maxCardRunes = 1900

func composeContent(body, status string) string {
	status = clipExact(status, 160)
	if body == "" {
		return status
	}
	return clipExact(body, maxContentRunes-contentMargin-len([]rune(status))-2) + "\n\n" + status
}

func (r *Router) redactedOptions(opts []promptOption) []promptOption {
	out := make([]promptOption, len(opts))
	for i, o := range opts {
		out[i] = promptOption{Num: o.Num, Text: redactNeedsInput(r.bus, o.Text)}
	}
	return out
}

const msgUngovernedCard = "ungoverned session: reply box disabled"

func (r *Router) cardButtons(m SessionMeta, p inputPrompt) [][]InputButton {
	rows := inputButtons(m.ID, p, false)
	if !m.Ungoverned {
		return rows
	}
	var out [][]InputButton
	for _, row := range rows {
		var keep []InputButton
		for _, b := range row {
			if _, _, act, ok := parseInputCustomID(b.CustomID); ok && act == actReply {
				continue
			}
			keep = append(keep, b)
		}
		if len(keep) > 0 {
			out = append(out, keep)
		}
	}
	return out
}

func (r *Router) inputCardBody(m SessionMeta, p inputPrompt, screen string, limit int) string {
	name := mdEscape(r.inputClean(m.Title))
	if name == "" {
		name = mdEscape(m.ID)
	}
	if p.secret() {
		return clipExact("Password prompt in "+name+" — answer locally", limit)
	}
	head := clipExact(r.inputCardHead(m, p, name), limit)
	excerpt := screenExcerpt(r.bus, screen)
	room := limit - len([]rune(head)) - len("\n```\n\n```")
	if excerpt == "" || room < 20 {
		return head
	}
	if er := []rune(excerpt); len(er) > room {
		excerpt = "…" + string(er[len(er)-room+1:])
	}
	return head + "\n```\n" + excerpt + "\n```"
}

func (r *Router) inputClean(s string) string { return sanitizeTitle(redactNeedsInput(r.bus, s)) }

func (r *Router) inputCardHead(m SessionMeta, p inputPrompt, name string) string {
	parts := r.inputCardParts(m, name)
	head := "**Input needed** · " + strings.Join(parts, " · ") + "\n" + mdEscape(clipExact(redactNeedsInput(r.bus, p.Question), 200))
	if m.Ungoverned && p.Kind == inputKindYesNo {
		head += "\n_" + msgUngovernedCard + "_"
	}
	return head
}

func (r *Router) inputCardParts(m SessionMeta, name string) []string {
	host := m.Host
	if host == "" {
		host = r.iw.host
	}
	parts := []string{name}
	if h := r.inputClean(host); h != "" {
		parts = append(parts, mdEscape(h))
	}
	if a := r.inputClean(m.Agent); a != "" {
		parts = append(parts, mdEscape(a))
	}
	if m.Cwd != nil {
		if cwd := r.inputClean(m.Cwd()); cwd != "" {
			parts = append(parts, mdEscape(cwd))
		}
	}
	return parts
}

const maxPostBackoff = 5 * time.Minute

const maxSummaryEditFails = 5

func postBackoff(base time.Duration, n int) time.Duration {
	d := base
	for i := 1; i < n && d < maxPostBackoff; i++ {
		d *= 2
	}
	return min(d, maxPostBackoff)
}

func (w *inputWatch) nextEpoch(now time.Time) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.epochSeq++
	return fmt.Sprintf("%04x", uint16(now.UnixMilli())+uint16(w.epochSeq*7919))
}

func (r *Router) inputPostCard(ctx context.Context, n InputNotifier, m SessionMeta, p inputPrompt, screen string, reserved time.Time, onPosted func()) {
	w := r.iw
	channel, viaThread, limited := r.cardTarget(ctx, m.ID)
	mentions := r.inputMentions()
	prefix := pingPrefix(mentions)
	limit := min(maxCardRunes, maxContentRunes-contentMargin-len([]rune(prefix)))
	body := r.inputCardBody(m, p, screen, limit)
	epoch := w.nextEpoch(reserved)
	cardPrompt := p
	cardPrompt.Options = r.redactedOptions(p.Options)
	cardPrompt.Fingerprint = slotOf(p.Fingerprint, epoch)
	rows := r.cardButtons(m, cardPrompt)
	j := &inputCardJob{m: m, p: p, channel: channel, viaThread: viaThread, limited: limited,
		mentions: mentions, prefix: prefix, body: body, epoch: epoch, rows: rows, reserved: reserved, onPosted: onPosted}
	if !w.submit(m.ID, func() { r.inputCardRun(ctx, n, j) }) {
		w.refund(m.ID, reserved, true)
	}
}

type inputCardJob struct {
	m         SessionMeta
	p         inputPrompt
	channel   string
	viaThread bool
	limited   bool
	mentions  []string
	prefix    string
	body      string
	epoch     string
	rows      [][]InputButton
	reserved  time.Time
	onPosted  func()
}

func (r *Router) inputCardRun(ctx context.Context, n InputNotifier, j *inputCardJob) {
	w, m := r.iw, j.m
	if !r.inputCardReady(ctx, j) {
		return
	}
	id, err := n.PostInputCard(ctx, j.channel, InputCard{Content: j.prefix + j.body, MentionUsers: j.mentions, Rows: j.rows})
	if err != nil {
		w.refund(m.ID, j.reserved, true)
		w.mu.Lock()
		w.setErrLocked("post: " + r.reason(err))
		w.failN[m.ID]++
		w.retry[m.ID] = r.now().Add(postBackoff(w.retryDelay, w.failN[m.ID]))
		w.mu.Unlock()
		return
	}
	w.mu.Lock()
	w.posts[m.ID] = &inputPost{fp: j.p.Fingerprint, channelID: j.channel, messageID: id, body: j.body, rows: j.rows, epoch: j.epoch, threadCard: j.viaThread}
	w.unholdLocked(m.ID)
	delete(w.failN, m.ID)
	w.posted++
	w.saveLocked()
	w.mu.Unlock()
	j.onPosted()
	r.pub(Event{Kind: EvSessionPrompt, Provider: "discord", ChannelID: j.channel, SessionID: m.ID, Agent: m.Agent,
		State: "needs-input", Text: j.p.Kind + " prompt posted"})
}

func (r *Router) inputCardReady(ctx context.Context, j *inputCardJob) bool {
	w, m := r.iw, j.m
	if wait := r.bucketFor("discord", j.channel).reserve(); wait > 0 {
		if r.sleep(ctx, wait) != nil {
			w.refund(m.ID, j.reserved, true)
			return false
		}
	}
	if j.limited && r.mirrorWait(ctx, true) != nil {
		w.refund(m.ID, j.reserved, true)
		return false
	}
	if scr2, err := r.sp.Screen(m.ID, screenLines); err == nil {
		if c2, ok := detectNeedsInput(m.ID, scr2); !ok || c2.Fingerprint != j.p.Fingerprint {
			w.refund(m.ID, j.reserved, true)
			return false
		}
	}
	return true
}

func (r *Router) inputRefreshCard(ctx context.Context, n InputNotifier, m SessionMeta, post *inputPost, p inputPrompt, screen string) {
	w := r.iw
	body := r.inputCardBody(m, p, screen, min(maxCardRunes, maxContentRunes-contentMargin))
	epoch := w.nextEpoch(r.now())
	for epoch == post.epoch {
		epoch = w.nextEpoch(r.now())
	}
	cardPrompt := p
	cardPrompt.Options = r.redactedOptions(p.Options)
	cardPrompt.Fingerprint = slotOf(p.Fingerprint, epoch)
	rows := r.cardButtons(m, cardPrompt)
	w.submit("refresh:"+m.ID, func() {
		err := n.EditInputCard(ctx, post.channelID, post.messageID, InputCard{Content: body, Rows: rows, ClearButtons: len(rows) == 0})
		reason := ""
		if err != nil {
			reason = r.reason(err)
		}
		var api *DiscordAPIError
		gone := errors.As(err, &api) && api.Status == http.StatusNotFound
		w.mu.Lock()
		defer w.mu.Unlock()
		switch {
		case gone:
			if w.posts[m.ID] == post {
				delete(w.posts, m.ID)
				delete(w.seen, m.ID)
				w.supersedeLocked(post.channelID, post.messageID)
				w.saveLocked()
			}
		case err != nil:
			w.setErrLocked("edit: " + reason)
			w.failN[m.ID]++
			w.retry[m.ID] = r.now().Add(postBackoff(w.retryDelay, w.failN[m.ID]))
		case w.posts[m.ID] == post:
			delete(w.failN, m.ID)
			post.body, post.rows, post.epoch, post.unverified = body, rows, epoch, false
			w.supersedeLocked(post.channelID, post.messageID)
			w.saveLocked()
		}
	})
}

func (r *Router) inputResolve(ctx context.Context, n InputNotifier, sessionID string, post *inputPost, status, state string) {
	w := r.iw
	w.mu.Lock()
	if w.posts[sessionID] != post {
		w.mu.Unlock()
		return
	}
	delete(w.posts, sessionID)
	done := post.answered
	if state == "answered-locally" && !done {
		w.local++
	}
	if !done {
		job := &retireJob{channel: post.channelID, message: post.messageID,
			content: composeContent(post.body, status), next: r.now()}
		if len(post.rows) > 0 {
			job.rows = disabledRows(post.rows)
		}
		w.supersedeLocked(job.channel, job.message)
		w.retire = append(w.retire, job)
	}
	w.saveLocked()
	w.mu.Unlock()
	r.pub(Event{Kind: EvSessionPrompt, Provider: "discord", ChannelID: post.channelID, SessionID: sessionID, State: state, Text: status})
}

func (r *Router) inputQueueEdit(ctx context.Context, n InputNotifier, channel, message, content string, rows [][]InputButton) {
	w := r.iw
	w.mu.Lock()
	w.supersedeLocked(channel, message)
	w.retire = append(w.retire, &retireJob{channel: channel, message: message, content: content, rows: rows, next: r.now()})
	w.saveLocked()
	w.mu.Unlock()
	r.inputRetireTick(ctx, n)
}

func (r *Router) inputRetireTick(ctx context.Context, n InputNotifier) {
	w := r.iw
	for _, j := range r.retireDue() {
		j := j
		w.submit("retire:"+j.message, func() { r.retireRun(ctx, n, j) })
	}
}

func (r *Router) retireDue() []*retireJob {
	w := r.iw
	now := r.now()
	w.mu.Lock()
	defer w.mu.Unlock()
	var due []*retireJob
	unverified := map[string]bool{}
	for _, p := range w.posts {
		if p.unverified {
			unverified[p.messageID] = true
		}
	}
	for _, j := range w.retire {
		if !now.Before(j.next) && !w.busy["retire:"+j.message] && !unverified[j.message] {
			due = append(due, j)
		}
	}
	return due
}

func (r *Router) retireRun(ctx context.Context, n InputNotifier, j *retireJob) {
	w := r.iw
	w.mu.Lock()
	pending := false
	for _, x := range w.retire {
		pending = pending || x == j
	}
	w.mu.Unlock()
	if !pending {
		return
	}
	card := InputCard{Content: j.content, Rows: j.rows, ClearButtons: len(j.rows) == 0}
	err := n.EditInputCard(ctx, j.channel, j.message, card)
	r.retireOutcome(j, err)
}

func (r *Router) editResult(err error) (reason string, api *DiscordAPIError, gone bool) {
	if err != nil {
		reason = r.reason(err)
	}
	gone = errors.As(err, &api) && api.Status == http.StatusNotFound
	return reason, api, gone
}

func (r *Router) retireOutcome(j *retireJob, err error) {
	w := r.iw
	reason, _, gone := r.editResult(err)
	w.mu.Lock()
	defer w.mu.Unlock()
	defer w.saveLocked()
	if err == nil || gone {
		w.dropRetireLocked(j)
		return
	}
	w.setErrLocked("edit: " + reason)
	if j.tries++; j.tries >= maxRetireTries {
		w.dropRetireLocked(j)
		return
	}
	j.next = r.now().Add(retireBackoff << j.tries)
}

func (w *inputWatch) supersedeLocked(channel, message string) {
	keep := w.retire[:0]
	for _, j := range w.retire {
		if j.channel != channel || j.message != message {
			keep = append(keep, j)
		}
	}
	w.retire = keep
}

func (w *inputWatch) dropRetireLocked(j *retireJob) {
	for i, x := range w.retire {
		if x == j {
			w.retire = append(w.retire[:i], w.retire[i+1:]...)
			return
		}
	}
}

func (r *Router) inputSummaryTick(ctx context.Context, n InputNotifier) {
	w := r.iw
	now := r.now()
	w.mu.Lock()
	count := len(w.held)
	msg, shown := w.sumMsg, w.sumShown
	if (msg == "" && count == 0) || now.Before(w.sumRetry) {
		w.mu.Unlock()
		return
	}
	w.mu.Unlock()
	channel := r.inputChannel()
	switch {
	case count > 0 && (msg == "" || shown == 0):
		r.inputSummaryPost(ctx, n, channel, count)
	case msg != "" && count != shown:
		w.submit("\x00summary", func() { r.summaryEditJob(ctx, n, channel, msg, count) })
	}
}

func inputSummaryText(c int) string {
	switch c {
	case 0:
		return "No session is waiting for a card any more — all caught up"
	case 1:
		return "1 more session needs input — open the dashboard"
	}
	return fmt.Sprintf("%d more sessions need input — open the dashboard", c)
}

func (r *Router) inputSummaryPost(ctx context.Context, n InputNotifier, channel string, count int) {
	w := r.iw
	mentions := r.inputMentions()
	if w.submit("\x00summary", func() { r.summaryPostJob(ctx, n, channel, mentions, count) }) {
		r.pub(Event{Kind: EvSessionPrompt, Provider: "discord", ChannelID: channel, State: "burst-cap", Text: inputSummaryText(count)})
	}
}

func (r *Router) summaryPostJob(ctx context.Context, n InputNotifier, channel string, mentions []string, count int) {
	w := r.iw
	id, err := n.PostInputCard(ctx, channel, InputCard{Content: pingPrefix(mentions) + inputSummaryText(count), MentionUsers: mentions})
	w.mu.Lock()
	defer w.mu.Unlock()
	if err != nil {
		w.setErrLocked("post: " + r.reason(err))
		w.sumFails++
		w.sumRetry = r.now().Add(postBackoff(w.retryDelay, w.sumFails))
		return
	}
	w.sumFails = 0
	w.sumMsg, w.sumShown = id, count
}

func (r *Router) summaryEditJob(ctx context.Context, n InputNotifier, channel, msg string, count int) {
	w := r.iw
	err := n.EditInputCard(ctx, channel, msg, InputCard{Content: inputSummaryText(count)})
	reason, api, gone := r.editResult(err)
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case gone:
		if w.sumMsg == msg {
			w.sumMsg, w.sumShown, w.sumFails = "", 0, 0
		}
	case err != nil:
		r.summaryEditFailLocked(reason, api, msg)
	default:
		w.sumFails = 0
		w.sumShown = count
	}
}

func (r *Router) summaryEditFailLocked(reason string, api *DiscordAPIError, msg string) {
	w := r.iw
	w.setErrLocked("edit: " + reason)
	w.sumFails++
	permanent := api != nil && (api.Status == http.StatusBadRequest || api.Status == http.StatusForbidden)
	if (permanent || w.sumFails >= maxSummaryEditFails) && w.sumMsg == msg {
		w.sumMsg, w.sumShown, w.sumFails, w.sumRetry = "", 0, 0, time.Time{}
		return
	}
	w.sumRetry = r.now().Add(postBackoff(w.retryDelay, w.sumFails))
}
