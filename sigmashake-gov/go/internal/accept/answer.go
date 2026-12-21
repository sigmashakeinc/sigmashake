package accept

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/sigmashakeinc/ssg-go/internal/chatbridge"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	ActionApprove = "approve"
	ActionChoose  = "choose"
	ActionDecline = "decline"
)

const (
	KindBrainApprove  = "brain-approve"
	KindBrainChoose   = "brain-choose"
	KindBrainDecline  = "brain-decline"
	KindBrainFollowUp = "brain-decline-followup"
	kindBrainRefused  = "brain-answer"
)

const (
	CodeBadRequest      = "bad-request"
	CodeNoHeld          = "no-held-dialog"
	CodeStateMismatch   = "state-mismatch"
	CodeDialogChanged   = "dialog-changed"
	CodeInputBusy       = "input-busy"
	CodeBlocked         = "blocked"
	CodeCaptureFailed   = "capture-failed"
	CodeAutoAcceptOff   = "auto-accept-off"
	CodePersistent      = "persistent-option"
	CodeDeclineOnly     = "decline-only"
	CodeNotYes          = "not-yes"
	CodeUnknownOption   = "unknown-option"
	CodeNoDeclineOption = "no-decline-option"
	CodeWriteFailed     = "write-failed"
	CodeNotAgentDialog  = "not-agent-dialog"
	declinePrefix       = "[brain] declined: "
	maxBrainReason      = maxVerdictReason
)

const (
	CodeAPIKeyNotEngaged = "api-key-not-engaged"
	apiKeyMaxArrows      = 2
)

var declineOnlySkips = map[string]bool{
	SkipJudgeDeny: true,
	SkipRisky:     true,
	SkipPowerDeny: true,
}

var (
	declineTellRe  = regexp.MustCompile(`(?i)^No, and tell Claude\b`)
	declinePlainRe = regexp.MustCompile(`(?i)^No(?: \((?:Recommended|esc)\))?$`)
)

type AnswerRequest struct {
	SessionID string
	StateKey  string
	Action    string
	Option    string
	Reason    string
	DialogID  string
}

type AnswerResult struct {
	Kind     string
	Digit    string
	FollowUp string
}

type AnswerError struct {
	Code string
	Err  error
}

func (e *AnswerError) Error() string {
	if e.Err != nil {
		return "accept: answer refused: " + e.Code + ": " + e.Err.Error()
	}
	return "accept: answer refused: " + e.Code
}

func (e *AnswerError) Unwrap() error { return e.Err }

func refuse(code string) error { return &AnswerError{Code: code} }

func AnswerCode(err error) string {
	var ae *AnswerError
	if errors.As(err, &ae) {
		return ae.Code
	}
	return ""
}

func BrainReason(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.Cf, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector) {
			return -1
		}
		return r
	}, cleanText(s))
	s = strings.Join(strings.Fields(s), " ")
	return truncate(s, maxBrainReason)
}

type brainRow struct {
	req    AnswerRequest
	held   *heldEntry
	digit  string
	label  string
	reason string
	title  string
	detail string
}

func (b brainRow) event(now time.Time, kind, result, code string) Event {
	ev := Event{
		At: now, SessionID: b.req.SessionID, Title: b.title, Kind: kind, Keys: b.digit, Label: b.label,
		Result: result, StateKey: truncate(cleanRow(b.req.StateKey), maxLabel), BrainReason: b.reason, Code: code,
		Detail: b.detail,
	}
	if b.held != nil {
		ev.HeldReason, ev.Excerpt = b.held.Reason, truncate(b.held.Excerpt, maxExcerpt)
	}
	return ev
}

func kindOf(action string) string {
	switch action {
	case ActionApprove:
		return KindBrainApprove
	case ActionChoose:
		return KindBrainChoose
	case ActionDecline:
		return KindBrainDecline
	}
	return kindBrainRefused
}

func (e *Engine) Answer(ctx context.Context, t Target, req AnswerRequest) (AnswerResult, error) {
	b := brainRow{req: req, reason: BrainReason(req.Reason)}
	res, err := e.answer(ctx, t, &b)
	if err != nil {
		e.emit(ctx, b.event(e.cfg.Now(), kindOf(req.Action), ResultRefused, AnswerCode(err)))
		return AnswerResult{}, err
	}
	result := ResultAnswered
	if b.held != nil && b.held.APIKeyPrompt {
		result = ResultSent
	}
	e.emit(ctx, b.event(e.cfg.Now(), res.Kind, result, ""))
	return res, nil
}

func (e *Engine) answer(ctx context.Context, t Target, b *brainRow) (AnswerResult, error) {
	h, err := e.answerHeld(b)
	if err != nil {
		return AnswerResult{}, err
	}
	opt, err := pickAnswer(h, b.req)
	if err != nil {
		return AnswerResult{}, err
	}
	b.digit, b.label = opt.Digit, opt.Label
	if h.APIKeyPrompt {
		if res, done, err := e.pendingApproval(b, h); done {
			return res, err
		}
	}
	return e.answerLane(ctx, t, b, h)
}

func (e *Engine) answerLane(ctx context.Context, t Target, b *brainRow, h heldEntry) (AnswerResult, error) {
	req := b.req
	release, ok := t.TryInputLane()
	if !ok {
		return AnswerResult{}, refuse(CodeInputBusy)
	}
	w := &acceptWork{e: e, ctx: ctx, t: t, lane: &laneHold{t: t, release: release}, start: e.cfg.Now()}
	defer w.lane.free()
	if e.workerRunning(req.SessionID) {
		return AnswerResult{}, refuse(CodeInputBusy)
	}
	opt, err := e.answerRecheck(req, h)
	if err != nil {
		return AnswerResult{}, err
	}
	b.digit, b.label = opt.Digit, opt.Label
	screen, err := e.verifyHeld(ctx, w, h)
	if err != nil {
		return AnswerResult{}, err
	}
	b.title = w.v.Title
	if h.APIKeyPrompt {
		return e.approveAPIKey(b, h, w.since, screen)
	}
	return e.answerWrite(ctx, w, b, h, opt)
}

func (e *Engine) answerWrite(ctx context.Context, w *acceptWork, b *brainRow, h heldEntry, opt HeldOption) (AnswerResult, error) {
	req := b.req
	w.tomb, w.tombSig = true, h.sig
	out, werr := w.guardedWrite(opt.Digit)
	if err := answerKeyRefusal(ctx, out, werr); err != nil {
		return AnswerResult{}, err
	}
	e.act.answeredKey(req.SessionID, e.cfg.Now())
	res := AnswerResult{Kind: kindOf(req.Action), Digit: opt.Digit}
	if req.Action == ActionDecline {
		res.FollowUp = declinePrefix + b.reason
	}
	return res, nil
}

func (e *Engine) answerHeld(b *brainRow) (heldEntry, error) {
	req := b.req
	if err := validAnswer(req, b.reason, e.apiKeyHeld(req)); err != nil {
		return heldEntry{}, err
	}
	if !e.AutoAccept(req.SessionID) {
		return heldEntry{}, refuse(CodeAutoAcceptOff)
	}
	h, ok := e.heldFor(req.SessionID)
	if !ok {
		return heldEntry{}, refuse(CodeNoHeld)
	}
	b.held = &h
	if !h.APIKeyPrompt && !h.agentRaised {
		return heldEntry{}, refuse(CodeNotAgentDialog)
	}
	if h.StateKey != req.StateKey && !e.approvalKnown(req.SessionID, h) {
		return heldEntry{}, refuse(CodeStateMismatch)
	}
	if req.DialogID != "" && req.DialogID != dialogIDRound(h.sig, h.round) {
		return heldEntry{}, refuse(CodeDialogChanged)
	}
	return h, nil
}

func (e *Engine) answerRecheck(req AnswerRequest, h heldEntry) (HeldOption, error) {
	cur, ok := e.heldFor(req.SessionID)
	switch {
	case !ok:
		return HeldOption{}, refuse(CodeNoHeld)
	case cur.StateKey != h.StateKey:
		return HeldOption{}, refuse(CodeStateMismatch)
	case cur.sig != h.sig:
		return HeldOption{}, refuse(CodeDialogChanged)
	}
	return pickAnswer(cur, req)
}

func answerKeyRefusal(ctx context.Context, out keyOutcome, werr error) error {
	switch out {
	case keyStateChanged:
		return refuse(CodeStateMismatch)
	case keyNotAllowed:
		if ctx.Err() != nil {
			return refuse(CodeBlocked)
		}
		return refuse(CodeAutoAcceptOff)
	case keyWriteFailed:
		return &AnswerError{Code: CodeWriteFailed, Err: werr}
	}
	return nil
}

func (e *Engine) NoteRouteRefusal(ctx context.Context, sessionID, action, code string) {
	e.emit(ctx, Event{
		At: e.cfg.Now(), SessionID: truncate(cleanRow(sessionID), maxLabel), Kind: kindOf(action),
		Result: ResultRefused, Code: truncate(cleanRow(code), maxLabel),
	})
}

func (e *Engine) workerRunning(id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.inflight[id]
}

func (e *Engine) apiKeyHeld(req AnswerRequest) bool {
	h, ok := e.heldFor(req.SessionID)
	return ok && h.APIKeyPrompt
}

func validAnswer(req AnswerRequest, reason string, apiKey bool) error {
	switch req.Action {
	case ActionApprove, ActionChoose:
		if strings.TrimSpace(req.Option) == "" && !(apiKey && req.Action == ActionApprove) {
			return refuse(CodeBadRequest)
		}
	case ActionDecline:
		if reason == "" {
			return refuse(CodeBadRequest)
		}
	default:
		return refuse(CodeBadRequest)
	}
	return nil
}

func pickAPIKeyAnswer(h heldEntry, req AnswerRequest) (HeldOption, error) {
	yes := plainYesDigit(h.Options)
	if req.Action != ActionApprove || !h.APIFallback || h.declineOnly || h.Reason != SkipAPIKeyPrompt || yes == "" {
		return HeldOption{}, refuse(CodeAPIKeyNotEngaged)
	}
	given := strings.TrimSpace(req.Option)
	if given == "" || given == yes {
		return HeldOption{Label: apiKeyYesLabel}, nil
	}
	for _, o := range h.Options {
		if o.Digit == given {
			return HeldOption{}, refuse(CodeNotYes)
		}
	}
	return HeldOption{}, refuse(CodeUnknownOption)
}

func pickAnswer(h heldEntry, req AnswerRequest) (HeldOption, error) {
	if h.APIKeyPrompt {
		return pickAPIKeyAnswer(h, req)
	}
	if !h.agentRaised {
		return HeldOption{}, refuse(CodeNotAgentDialog)
	}
	if req.Action == ActionDecline {
		return declineOption(h.Options)
	}
	var opt HeldOption
	found := false
	for _, o := range h.Options {
		if o.Digit == strings.TrimSpace(req.Option) {
			opt, found = o, true
			break
		}
	}
	switch {
	case !found:
		return opt, refuse(CodeUnknownOption)
	case opt.Persistent:
		return opt, refuse(CodePersistent)
	case h.declineOnly:
		return opt, refuse(CodeDeclineOnly)
	case req.Action == ActionApprove && opt.Digit != plainYesDigit(h.Options):
		return opt, refuse(CodeNotYes)
	}
	return opt, nil
}

func plainYesDigit(opts []HeldOption) string {
	for _, o := range opts {
		if o.plain && !o.Persistent {
			return o.Digit
		}
	}
	return ""
}

func declineOption(opts []HeldOption) (HeldOption, error) {
	for _, re := range []*regexp.Regexp{declineTellRe, declinePlainRe} {
		for _, o := range opts {
			if !o.Persistent && re.MatchString(o.Label) {
				return o, nil
			}
		}
	}
	return HeldOption{}, refuse(CodeNoDeclineOption)
}

func (e *Engine) verifyHeld(ctx context.Context, w *acceptWork, h heldEntry) (string, error) {
	if err := e.verifyView(w, h); err != nil {
		return "", err
	}
	raw, cols, rows, err := w.t.CaptureRepaint(ctx, e.cfg.Capture)
	if err != nil {
		return "", refuse(CodeCaptureFailed)
	}
	screen := chatbridge.RenderScreen(string(raw), cols, rows, rows)
	snap, ok := snapshotDialog(screen)
	if err := verifySnap(h, snap, ok, w.v); err != nil {
		return "", err
	}
	return screen, nil
}

func (e *Engine) verifyView(w *acceptWork, h heldEntry) error {
	v := w.t.AcceptView()
	if h.APIKeyPrompt && !v.APIFallback {
		return refuse(CodeAPIKeyNotEngaged)
	}
	if !viewHolds(v, h) {
		return refuse(CodeStateMismatch)
	}
	w.v = v
	if w.t.AcceptBlocked(e.cfg.Settle) != "" {
		return refuse(CodeBlocked)
	}
	if h.APIKeyPrompt && w.since.IsZero() {
		w.since = e.cfg.Now()
	}
	return nil
}

func viewHolds(v terminal.AcceptView, h heldEntry) bool {
	if v.StateKey != h.StateKey {
		return false
	}
	return actionable(v) || (h.APIKeyPrompt && v.APIKeyStart())
}

func verifySnap(h heldEntry, snap heldSnap, ok bool, v terminal.AcceptView) error {
	if h.APIKeyPrompt {
		if err := apiKeyScreenRefusal(snap, ok, v); err != nil {
			return err
		}
	}
	if !ok || snap.sig != h.sig {
		return refuse(CodeDialogChanged)
	}
	return nil
}

func apiKeyScreenRefusal(snap heldSnap, ok bool, v terminal.AcceptView) error {
	switch {
	case !ok:
		return refuse(CodeCaptureFailed)
	case !snap.apiKeyPrompt:
		return refuse(CodeDialogChanged)
	case !tailMatches(snap.tailHash, v.APIKeyFingerprint):
		return refuse(CodeAPIKeyNotEngaged)
	}
	return nil
}

func (e *Engine) NoteFollowUp(ctx context.Context, sessionID, stateKey string, sent bool, detail string) {
	result := ResultDropped
	if sent {
		result = ResultSent
	}
	e.emit(ctx, Event{
		At: e.cfg.Now(), SessionID: sessionID, Kind: KindBrainFollowUp, Result: result,
		StateKey: truncate(cleanRow(stateKey), maxLabel), Detail: truncate(cleanRow(detail), maxLabel),
	})
}
