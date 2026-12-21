package accept

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/chatbridge"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	apiKeyGoneLooks      = 2
	apiKeyOffLooks       = 2
	apiKeyCursorLooks    = 3
	apiKeyEnterLedgerTTL = memoTTL + time.Minute
	apiKeyPause          = retryNoDialog
)

const (
	detailApproved      = "approval recorded; the engine types the keys on its next ticks"
	detailAlready       = "approval already recorded"
	detailTyped         = "typed by the engine tick after the brain approval"
	detailEndPerson     = "a person typed; the engine types no more keys for this dialog"
	detailEndStopped    = "the cursor did not reach Yes within the arrow budget; the engine types no more keys"
	detailEndNotEngaged = "the API fallback ended or the shown key changed; the engine types no more keys"
	detailEndNoCursor   = "the cursor row could not be read; the engine types no more keys"
	detailEndGone       = "the dialog left the screen"
	detailEndSession    = "the session ended"
)

type apiKeyIntent struct {
	sig            string
	tailHash       string
	approvedAt     time.Time
	firstCaptureAt time.Time
	arrows         int
	keys           string
	personOwned    bool
	stopped        bool
	reported       bool
	absent         int
	offViews       int
	noCursor       int
	lookAfter      time.Time
}

type apiKeyLedger struct {
	sig            string
	firstCaptureAt time.Time
	arrows         int
	keys           string
	personOwned    bool
	stopped        bool
	absent         int
	until          time.Time
	stateKey       string
}

func (r apiKeyIntent) same(o apiKeyIntent) bool {
	return r.sig == o.sig && r.firstCaptureAt.Equal(o.firstCaptureAt)
}

func (r apiKeyIntent) blocks() bool { return r.personOwned || r.stopped }

func (l apiKeyLedger) blocks() bool { return l.personOwned || l.stopped }

func (r apiKeyIntent) ledger() apiKeyLedger {
	return apiKeyLedger{
		sig: r.sig, firstCaptureAt: r.firstCaptureAt, arrows: r.arrows, keys: r.keys,
		personOwned: r.personOwned, stopped: r.stopped,
	}
}

func (e *Engine) intentCoversLocked(id, sig string) bool {
	rec, ok := e.intents[id]
	return ok && rec.sig == sig
}

func (e *Engine) intentHidesLocked(id, sig string) bool {
	rec, ok := e.intents[id]
	return ok && rec.sig == sig && !rec.blocks()
}

func (e *Engine) approvalKnown(id string, h heldEntry) bool {
	if !h.APIKeyPrompt {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.intentCoversLocked(id, h.sig) {
		return true
	}
	lg, ok := e.ledger[id]
	return ok && lg.sig == h.sig && lg.blocks()
}

func (e *Engine) pendingApproval(b *brainRow, h heldEntry) (AnswerResult, bool, error) {
	e.mu.Lock()
	rec, hasRec := e.intents[b.req.SessionID]
	lg, hasLedger := e.ledger[b.req.SessionID]
	e.mu.Unlock()
	if hasRec && rec.sig == h.sig {
		if rec.blocks() {
			return AnswerResult{}, true, refuse(CodeDialogChanged)
		}
		b.detail = detailAlready
		return AnswerResult{Kind: kindOf(b.req.Action)}, true, nil
	}
	if hasLedger && lg.sig == h.sig && lg.blocks() {
		return AnswerResult{}, true, refuse(CodeDialogChanged)
	}
	return AnswerResult{}, false, nil
}

func (e *Engine) approveAPIKey(b *brainRow, h heldEntry, since time.Time, screen string) (AnswerResult, error) {
	if _, ok := apiKeyNextKey(screen); !ok {
		return AnswerResult{}, refuse(CodeCaptureFailed)
	}
	id := b.req.SessionID
	e.mu.Lock()
	defer e.mu.Unlock()
	if rec, ok := e.intents[id]; ok && rec.sig == h.sig {
		b.detail = detailApproved
		return AnswerResult{Kind: kindOf(b.req.Action)}, nil
	}
	next := apiKeyIntent{sig: h.sig, tailHash: h.tailHash, approvedAt: e.cfg.Now(), firstCaptureAt: since}
	if lg, ok := e.ledger[id]; ok && lg.sig == h.sig {
		if lg.blocks() {
			return AnswerResult{}, refuse(CodeDialogChanged)
		}
		if lg.until.IsZero() || e.cfg.Now().Before(lg.until) {
			next.firstCaptureAt, next.arrows, next.keys = lg.firstCaptureAt, lg.arrows, lg.keys
		}
		delete(e.ledger, id)
	}
	e.intents[id] = next
	b.detail = detailApproved
	return AnswerResult{Kind: kindOf(b.req.Action)}, nil
}

func (e *Engine) updateIntent(id string, rec apiKeyIntent, fn func(r *apiKeyIntent)) (apiKeyIntent, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	cur, ok := e.intents[id]
	if !ok || !cur.same(rec) {
		return apiKeyIntent{}, false
	}
	fn(&cur)
	e.intents[id] = cur
	return cur, true
}

type intentLook int

const (
	lookEngaged intentLook = iota
	lookKeep
	lookEnded
)

func (e *Engine) lookIntentLocked(v terminal.AcceptView, rec *apiKeyIntent) intentLook {
	switch {
	case fallbackEngaged(v, rec.tailHash):
		if rec.offViews != 0 {
			rec.offViews = 0
			e.intents[v.ID] = *rec
		}
		return lookEngaged
	case e.inflight[v.ID]:
		return lookKeep
	case rec.offViews+1 < apiKeyOffLooks:
		rec.offViews++
		e.intents[v.ID] = *rec
		return lookKeep
	}
	delete(e.intents, v.ID)
	delete(e.memo, v.ID)
	e.ledger[v.ID] = rec.ledger()
	e.rounds[v.ID]++
	if h, ok := e.held[v.ID]; ok && h.sig == rec.sig {
		h.round = e.rounds[v.ID]
		e.held[v.ID] = h
	}
	return lookEnded
}

func (e *Engine) intentIdleLocked(v terminal.AcceptView, rec apiKeyIntent) bool {
	if e.store.Effective(v.ID) && (actionable(v) || v.APIKeyStart()) {
		return false
	}
	if rec.blocks() && !rec.lookAfter.IsZero() {
		rec.lookAfter = time.Time{}
		e.intents[v.ID] = rec
	}
	e.forgetLocked(v.ID)
	return true
}

func (e *Engine) runFinish(ctx context.Context, t Target, v terminal.AcceptView, rec apiKeyIntent) {
	go func() {
		defer e.wg.Done()
		defer func() {
			e.mu.Lock()
			delete(e.inflight, v.ID)
			e.mu.Unlock()
		}()
		e.finishAPIKey(ctx, t, v, rec)
	}()
}

func (e *Engine) dropMovedLedgerLocked(v terminal.AcceptView) {
	if lg, ok := e.ledger[v.ID]; ok && lg.stateKey != "" && v.StateKey != "" && v.StateKey != lg.stateKey {
		delete(e.ledger, v.ID)
	}
}

func (e *Engine) routeIntent(ctx context.Context, t Target, v terminal.AcceptView) bool {
	e.mu.Lock()
	e.dropMovedLedgerLocked(v)
	rec, ok := e.intents[v.ID]
	if !ok {
		e.mu.Unlock()
		return false
	}
	if v.IsClaude && !v.Dormant {
		switch e.lookIntentLocked(v, &rec) {
		case lookKeep:
			e.mu.Unlock()
			return true
		case lookEnded:
			e.mu.Unlock()
			if !rec.reported {
				e.emitIntentEnd(ctx, v.ID, v.Title, v.StateKey, rec, CodeAPIKeyNotEngaged, detailEndNotEngaged)
			}
			return false
		}
	}
	if e.intentIdleLocked(v, rec) || e.inflight[v.ID] || e.cfg.Now().Before(rec.lookAfter) {
		e.mu.Unlock()
		return true
	}
	e.inflight[v.ID] = true
	e.wg.Add(1)
	e.mu.Unlock()
	e.runFinish(ctx, t, v, rec)
	return true
}

func (e *Engine) finishAPIKey(ctx context.Context, t Target, v terminal.AcceptView, rec apiKeyIntent) {
	w := &acceptWork{e: e, ctx: ctx, t: t, v: v, lane: &laneHold{t: t}, since: rec.firstCaptureAt, tomb: true, tombSig: rec.sig}
	defer w.lane.free()
	if !w.lane.take() || t.AcceptBlocked(e.cfg.Settle) != "" {
		return
	}
	raw, cols, rows, err := t.CaptureRepaint(ctx, e.cfg.Capture)
	if err != nil {
		return
	}
	screen := chatbridge.RenderScreen(string(raw), cols, rows, rows)
	snap, ok := snapshotDialog(screen)
	if ok && snap.apiKeyPrompt && snap.sig == rec.sig {
		e.intentPresent(ctx, w, rec, snap, screen)
		return
	}
	e.intentAbsent(ctx, v, rec, screen, ok && snap.apiKeyPrompt)
}

func (e *Engine) intentPresent(ctx context.Context, w *acceptWork, rec apiKeyIntent, snap heldSnap, screen string) {
	cur, ok := e.updateIntent(w.v.ID, rec, func(r *apiKeyIntent) { r.absent = 0 })
	if !ok {
		return
	}
	if cur.blocks() {
		e.updateIntent(w.v.ID, cur, func(r *apiKeyIntent) { r.lookAfter = e.cfg.Now().Add(apiKeyPause) })
		e.relistHeld(w, screen)
		return
	}
	if !fallbackEngaged(w.t.AcceptView(), cur.tailHash) {
		return
	}
	key, ok := apiKeyNextKey(screen)
	if !ok {
		e.noteUnreadableCursor(ctx, w, cur, screen)
		return
	}
	if cur.noCursor != 0 {
		if cur, ok = e.updateIntent(w.v.ID, cur, func(r *apiKeyIntent) { r.noCursor = 0 }); !ok {
			return
		}
	}
	if key != keyEnter && cur.arrows >= apiKeyMaxArrows {
		e.haltIntent(ctx, w.v, cur, detailEndStopped, func(r *apiKeyIntent) { r.stopped = true })
		e.relistHeld(w, screen)
		return
	}
	w.keep = key != keyEnter
	out, werr := w.guardedWrite(key)
	switch {
	case out == keyTyped:
		noteAcceptedKey(w.t, key)
		e.intentTyped(ctx, w.v, cur, key, snap)
	case out == keyWriteFailed && errors.Is(werr, terminal.ErrAcceptPerson):
		e.haltIntent(ctx, w.v, cur, detailEndPerson, func(r *apiKeyIntent) { r.personOwned = true })
		e.relistHeld(w, screen)
	}
}

func (e *Engine) noteUnreadableCursor(ctx context.Context, w *acceptWork, rec apiKeyIntent, screen string) {
	cur, ok := e.updateIntent(w.v.ID, rec, func(r *apiKeyIntent) { r.noCursor++ })
	if !ok || cur.noCursor < apiKeyCursorLooks {
		return
	}
	e.haltIntent(ctx, w.v, cur, detailEndNoCursor, func(r *apiKeyIntent) { r.stopped = true })
	e.relistHeld(w, screen)
}

func noteAcceptedKey(t Target, key string) {
	if n, ok := t.(keyAcceptNoter); ok && key == keyEnter {
		n.NoteAPIKeyAccepted()
	}
}

func (e *Engine) relistHeld(w *acceptWork, screen string) {
	v := w.t.AcceptView()
	if v.ID != w.v.ID || !(actionable(v) || v.APIKeyStart()) {
		return
	}
	s := skipInfo{reason: SkipAPIKeyPrompt}
	e.noteSnap(v, true, screen)
	e.markNeedsHuman(v, s)
	e.recordHeld(v, s)
	e.mu.Lock()
	e.followFallbackLocked(v)
	e.mu.Unlock()
}

func (e *Engine) haltIntent(ctx context.Context, v terminal.AcceptView, rec apiKeyIntent, detail string, mark func(r *apiKeyIntent)) {
	first := false
	cur, ok := e.updateIntent(v.ID, rec, func(r *apiKeyIntent) {
		mark(r)
		r.lookAfter = e.cfg.Now().Add(apiKeyPause)
		first, r.reported = !r.reported, true
	})
	if ok && first {
		e.emitIntentEnd(ctx, v.ID, v.Title, v.StateKey, cur, CodeDialogChanged, detail)
	}
}

func (e *Engine) intentTyped(ctx context.Context, v terminal.AcceptView, rec apiKeyIntent, key string, snap heldSnap) {
	if key != keyEnter {
		e.updateIntent(v.ID, rec, func(r *apiKeyIntent) {
			r.arrows++
			r.keys = strings.TrimSpace(r.keys + " " + keyName(key))
		})
		return
	}
	e.mu.Lock()
	if cur, ok := e.intents[v.ID]; ok && cur.same(rec) {
		delete(e.intents, v.ID)
		lg := cur.ledger()
		lg.until, lg.stateKey = e.cfg.Now().Add(apiKeyEnterLedgerTTL), v.StateKey
		e.ledger[v.ID] = lg
	}
	e.mu.Unlock()
	e.act.answeredKey(v.ID, e.cfg.Now())
	e.emit(ctx, Event{
		At: e.cfg.Now(), SessionID: v.ID, Title: v.Title, Kind: KindBrainApprove,
		Keys: strings.TrimSpace(rec.keys + " " + keyName(keyEnter)), Label: apiKeyYesLabel,
		Excerpt: truncate(snap.excerpt, maxExcerpt), Result: ResultAnswered, StateKey: truncate(cleanRow(v.StateKey), maxLabel),
		HeldReason: SkipAPIKeyPrompt, Detail: detailTyped + "; approved " + rec.approvedAt.UTC().Format(time.RFC3339),
	})
}

func (e *Engine) intentAbsent(ctx context.Context, v terminal.AcceptView, rec apiKeyIntent, screen string, otherDialog bool) {
	if !otherDialog && !cleanAbsence(screen) {
		e.updateIntent(v.ID, rec, func(r *apiKeyIntent) { r.absent = 0 })
		return
	}
	e.mu.Lock()
	cur, ok := e.intents[v.ID]
	if !ok || !cur.same(rec) {
		e.mu.Unlock()
		return
	}
	cur.absent++
	cur.lookAfter = time.Time{}
	if cur.absent < apiKeyGoneLooks {
		e.intents[v.ID] = cur
		e.mu.Unlock()
		return
	}
	delete(e.intents, v.ID)
	delete(e.memo, v.ID)
	if h, held := e.held[v.ID]; held && h.sig == cur.sig {
		delete(e.held, v.ID)
	}
	e.mu.Unlock()
	if !cur.reported {
		e.emitIntentEnd(ctx, v.ID, v.Title, v.StateKey, cur, CodeNoHeld, detailEndGone)
	}
}

type apiKeyShown int

const (
	apiKeyOnScreen apiKeyShown = iota
	apiKeyGone
	apiKeyPartial
)

func apiKeyLookOf(screen, sig string) apiKeyShown {
	snap, ok := snapshotDialog(screen)
	switch {
	case ok && snap.apiKeyPrompt && snap.sig == sig:
		return apiKeyOnScreen
	case ok && snap.apiKeyPrompt, cleanAbsence(screen):
		return apiKeyGone
	}
	return apiKeyPartial
}

func (e *Engine) ledgerLook(id, screen string) {
	e.mu.Lock()
	lg, ok := e.ledger[id]
	e.mu.Unlock()
	if !ok {
		return
	}
	shown := apiKeyLookOf(screen, lg.sig)
	e.mu.Lock()
	defer e.mu.Unlock()
	cur, ok := e.ledger[id]
	if !ok || cur.sig != lg.sig {
		return
	}
	if shown == apiKeyGone {
		cur.absent++
	} else {
		cur.absent = 0
	}
	if cur.absent >= apiKeyGoneLooks {
		delete(e.ledger, id)
		return
	}
	e.ledger[id] = cur
}

func cleanAbsence(screen string) bool {
	rows := keptRows(screen)
	if len(rows) == 0 {
		return false
	}
	for _, row := range rows[max(0, len(rows)-tailRows):] {
		if apiKeyTitleRe.MatchString(row) || apiKeyAskRe.MatchString(row) {
			return false
		}
	}
	return true
}

func (e *Engine) emitIntentEnd(ctx context.Context, id, title, stateKey string, rec apiKeyIntent, code, detail string) {
	e.emit(ctx, Event{
		At: e.cfg.Now(), SessionID: id, Title: title, Kind: KindBrainApprove, Keys: rec.keys, Label: apiKeyYesLabel,
		Result: ResultRefused, StateKey: truncate(cleanRow(stateKey), maxLabel), HeldReason: SkipAPIKeyPrompt, Code: code, Detail: detail,
	})
}
