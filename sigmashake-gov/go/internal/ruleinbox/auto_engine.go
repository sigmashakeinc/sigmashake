package ruleinbox

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
)

const maxAutoPerRun = 10

//goperf:ignore GP001 wire key order
type AutoInfo struct {
	Eligible  bool    `json:"eligible"`
	Reason    string  `json:"reason"`
	InstallAt *string `json:"installAt"`
	Hold      bool    `json:"hold"`
	InstallID *string `json:"installId"`
}

type AutoDeps struct {
	Now      func() time.Time
	Evidence func(props []Proposal) map[string]Evidence
	Install  func(cfg Config, p Proposal) (InstallResult, error)
	Ctx      context.Context
}

func (d AutoDeps) stopped() bool { return d.Ctx != nil && d.Ctx.Err() != nil }

func (d AutoDeps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d AutoDeps) install(cfg Config, p Proposal) (InstallResult, error) {
	if d.Install != nil {
		return d.Install(cfg, p)
	}
	scope := AutoScope(cfg)
	return InstallStrictOpts(cfg, p.ID, p.SHA, p.PlanSHA, InstallOpts{
		RequirePending: true,
		Precheck:       func() error { return autoPrecheck(cfg.StateDir, scope, p.ID) },
	})
}

type AutoOutcome struct {
	Proposal Proposal
	Result   InstallResult
	Err      error
}

type AutoView struct {
	enabled, paused      bool
	stateErr, installErr bool
	doc                  autoDoc
	now                  time.Time
	dir                  string
}

const AutoStoppedUnreadable = "state-unreadable"

func LoadAutoView(dir, scope string, now time.Time) AutoView {
	autoMu.Lock()
	doc, err := loadAutoDoc(dir, scope)
	autoMu.Unlock()
	_, ierr := loadStateStrict(dir)
	return AutoView{
		enabled: LoadAutoSettings(dir).Enabled, paused: AutoPaused(dir) || err != nil || ierr != nil,
		stateErr: err != nil, installErr: ierr != nil, doc: doc, now: now, dir: dir,
	}
}

func (v AutoView) Enabled() bool { return v.enabled }
func (v AutoView) Paused() bool  { return v.paused }

func (v AutoView) Hold(id string) bool { _, ok := v.doc.Hold[id]; return ok }

func (v AutoView) input(p Proposal, ev Evidence) AutoInput {
	in := AutoInput{
		Enabled: v.enabled, Paused: v.paused,
		Bucket: p.Bucket, BulkSafe: p.BulkSafe, ReviewRequired: p.ReviewRequired,
		WouldRevert: len(p.WouldRevert) > 0, Loosens: p.Kind != KindAdd, Destructive: p.Risk.Destructive,
		Kernel: proposalKernel(p), Ask: proposalAsk(p), Evidence: ev,
		Hold: v.Hold(p.ID), Now: v.now, Grace: AutoGraceSeconds * time.Second,
	}
	if p.Status != StatusPending {
		in.Bucket = ""
	} else {
		in.KnowledgeOnly = KnowledgeOnly(p)
	}
	if _, ok := v.doc.Attempts[p.ID]; ok {
		in.Attempted = true
	}
	in.AttemptLimit = len(v.doc.Attempts) >= maxAutoAttempts
	active := v.doc.ActiveAt != 0 && v.now.Sub(time.UnixMilli(v.doc.ActiveAt)) <= autoGap
	if ms, ok := v.doc.FirstSeen[p.ID]; ok && active {
		in.FirstSeen = time.UnixMilli(ms)
	}
	return in
}

func (v AutoView) Decide(p Proposal, ev Evidence) AutoVerdict {
	return DecideAuto(v.input(p, ev))
}

func (v AutoView) Info(p Proposal, ev Evidence) AutoInfo {
	verdict := v.Decide(p, ev)
	info := AutoInfo{Eligible: verdict.Eligible, Reason: verdict.Reason, Hold: v.Hold(p.ID)}
	if !verdict.InstallAt.IsZero() {
		s := verdict.InstallAt.UTC().Format(time.RFC3339)
		info.InstallAt = &s
	}
	if id := v.autoInstallID(p); id != "" && p.Status != StatusPending {
		info.InstallID = &id
	}
	return info
}

func (v AutoView) autoInstallID(p Proposal) string {
	a, ok := v.doc.Attempts[p.ID]
	if !ok || p.installID == "" {
		return ""
	}
	if a.InstallID != "" {
		if p.installID != a.InstallID {
			return ""
		}
		return a.InstallID
	}
	if a.Code == "" && (time.Duration(p.installAt-a.At)*time.Millisecond).Abs() <= autoUnrecordedWindow {
		return p.installID
	}
	return ""
}

const autoUnrecordedWindow = 5 * time.Minute

func (v AutoView) InstalledBy(p Proposal) *string {
	if p.OlderKind != OlderInstalled && p.Status != StatusApplied {
		return nil
	}
	who := "human"
	if v.autoInstallID(p) != "" {
		who = "auto"
	}
	return &who
}

func (v AutoView) Stopped() string {
	switch {
	case v.stateErr || v.installErr:
		return AutoStoppedUnreadable
	case len(v.doc.Attempts) >= maxAutoAttempts:
		return AutoReasonAttemptLimit
	}
	return ""
}

func (v AutoView) AutoInstalledSince(since time.Time) int {
	n, _ := v.AutoInstalledCount(since)
	return n
}

func (v AutoView) AutoInstalledCount(since time.Time) (n int, ok bool) {
	if v.stateErr {
		return 0, false
	}
	cut := since.UnixMilli()
	var live map[string]installedRec
	read := false
	for id, a := range v.doc.Attempts {
		if a.InstallID == "" || a.At < cut {
			continue
		}
		if !read {
			st, err := loadStateStrict(v.dir)
			if err != nil {
				return 0, false
			}
			live, read = st.Installed, true
		}
		if rec, found := live[id]; found && rec.InstallID == a.InstallID {
			n++
		}
	}
	return n, true
}

func (v AutoView) CountAutoReview(props []Proposal, ev map[string]Evidence) (awaiting, low int) {
	for _, p := range props {
		if p.Status != StatusPending || p.Bucket != BucketInstall {
			continue
		}
		e, ok := ev[p.ID]
		if !ok {
			e = NewEvidence(nil)
		}
		verdict := v.Decide(p, e)
		switch {
		case e.Low:
			low++
		case verdict.Eligible || verdict.Reason == AutoReasonInGrace:
		default:
			awaiting++
		}
	}
	return awaiting, low
}

func proposalKernel(p Proposal) bool {
	for _, b := range p.Blocks {
		if rulesync.IsKernelID(b.RuleID) ||
			strings.HasPrefix(b.RuleID, "ssg_kernel_") || strings.HasPrefix(b.RuleID, "ssg_self_preservation") {
			return true
		}
	}
	return false
}

func proposalAsk(p Proposal) bool {
	if p.Preview == nil {
		return false
	}
	return slices.Contains(p.Preview.Decisions, "ASK")
}

func pendingInstall(l Listing) []Proposal {
	var out []Proposal
	for _, p := range l.Proposals {
		if p.Status == StatusPending && p.Bucket == BucketInstall {
			out = append(out, p)
		}
	}
	return out
}

func ListedIDs(l Listing) []string {
	ids := make([]string, 0, len(l.Proposals)+len(l.Older))
	for _, group := range [][]Proposal{l.Proposals, l.Older} {
		for _, p := range group {
			ids = append(ids, p.ID)
		}
	}
	return ids
}

func stagedIDs(cfg Config) ([]string, error) {
	mu.Lock()
	defer mu.Unlock()
	all, err := scanLocked(cfg)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(all))
	for i, p := range all {
		ids[i] = p.ID
	}
	return ids, nil
}

func RunAuto(cfg Config, deps AutoDeps) ([]AutoOutcome, error) {
	dir := cfg.StateDir
	if !AutoActive(dir) {
		return nil, nil
	}
	var out []AutoOutcome
	for i := 0; i < maxAutoPerRun; i++ {
		if deps.stopped() {
			return out, nil
		}
		p, ok, err := autoNext(cfg, deps)
		if err != nil {
			return out, err
		}
		if !ok {
			return out, nil
		}
		oc, err := autoAttemptInstall(cfg, deps, p)
		if errors.Is(err, errAutoAbort) {
			return out, nil
		}
		if oc.Proposal.ID != "" {
			out = append(out, oc)
		}
		if err != nil {
			return out, err
		}
	}
	return out, nil
}

func autoNext(cfg Config, deps AutoDeps) (Proposal, bool, error) {
	if _, err := loadStateStrict(cfg.StateDir); err != nil {
		return Proposal{}, false, fmt.Errorf("ruleinbox: state.json cannot be read, the engine stops: %w", err)
	}
	now := deps.now()
	props, err := autoObservePending(cfg, now)
	if err != nil || len(props) == 0 {
		return Proposal{}, false, err
	}
	props = autoCandidates(LoadAutoView(cfg.StateDir, AutoScope(cfg), now), props)
	if len(props) == 0 {
		return Proposal{}, false, nil
	}
	var ev map[string]Evidence
	if deps.Evidence != nil {
		ev = deps.Evidence(props)
	}
	return autoFirstEligible(cfg, props, ev, now)
}

func autoCandidates(view AutoView, props []Proposal) []Proposal {
	if !view.enabled || view.paused {
		return nil
	}
	seen := 1
	probe := NewEvidence(&seen)
	var out []Proposal
	for _, p := range props {
		if view.Decide(p, probe).Eligible {
			out = append(out, p)
		}
	}
	return out
}

func autoObservePending(cfg Config, now time.Time) ([]Proposal, error) {
	l, err := Scan(cfg)
	if err != nil {
		return nil, err
	}
	props := pendingInstall(l)
	ids := make([]string, len(props))
	for i, p := range props {
		ids[i] = p.ID
	}
	staged, err := stagedIDs(cfg)
	if err != nil {
		return nil, err
	}
	if err := autoObserve(cfg.StateDir, AutoScope(cfg), ids, append(ListedIDs(l), staged...), now); err != nil {
		return nil, err
	}
	return props, nil
}

func autoFirstEligible(cfg Config, props []Proposal, ev map[string]Evidence, now time.Time) (Proposal, bool, error) {
	view := LoadAutoView(cfg.StateDir, AutoScope(cfg), now)
	if !view.enabled || view.paused {
		return Proposal{}, false, nil
	}
	for _, p := range props {
		e, ok := ev[p.ID]
		if !ok {
			e = NewEvidence(nil)
		}
		if view.Decide(p, e).Eligible {
			return p, true, nil
		}
	}
	return Proposal{}, false, nil
}

func autoAttemptInstall(cfg Config, deps AutoDeps, p Proposal) (AutoOutcome, error) {
	dir, scope := cfg.StateDir, AutoScope(cfg)
	at := deps.now().UnixMilli()
	if err := autoBeginAttempt(dir, scope, p.ID, at); err != nil {
		if errors.Is(err, errAutoAbort) {
			return AutoOutcome{}, err
		}
		return AutoOutcome{}, fmt.Errorf("ruleinbox: cannot record the automatic attempt: %w", err)
	}
	res, ierr := deps.install(cfg, p)
	if errors.Is(ierr, errAutoAbort) {
		if err := autoClearAttempt(dir, scope, p.ID); err != nil {
			return AutoOutcome{}, fmt.Errorf("ruleinbox: cannot clear the stopped attempt: %w", err)
		}
		return AutoOutcome{}, errAutoAbort
	}
	if ierr != nil && AutoErrCode(ierr) == CodeLocked {
		if err := autoClearAttempt(dir, scope, p.ID); err != nil {
			return AutoOutcome{}, fmt.Errorf("ruleinbox: cannot clear the locked attempt: %w", err)
		}
		return AutoOutcome{}, errAutoAbort
	}
	rec := autoAttempt{At: at}
	if ierr != nil {
		rec.Code = AutoErrCode(ierr)
	} else {
		rec.InstallID = res.InstallID
	}
	if err := autoRecordAttempt(dir, scope, p.ID, rec); err != nil {
		return AutoOutcome{Proposal: p, Result: res, Err: ierr}, fmt.Errorf("ruleinbox: cannot record the automatic result: %w", err)
	}
	return AutoOutcome{Proposal: p, Result: res, Err: ierr}, nil
}

func AutoErrCode(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return CodeIO
}
