package server

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/ruleinbox"
)

const (
	ruleInboxValueInterval = time.Second
	ruleInboxValueTimeout  = 2 * time.Second
	ruleInboxActorAuto     = "auto"
	ruleInboxActorHuman    = "human"
)

func ruleInboxAutoDir() string { return config.Path("rules-inbox") }

type ruleInboxValueWindow struct {
	Blocked *int `json:"blocked"`
	Asked   *int `json:"asked"`
}

type ruleInboxValue struct {
	AsOf            string               `json:"asOf"`
	H24             ruleInboxValueWindow `json:"h24"`
	D7              ruleInboxValueWindow `json:"d7"`
	AutoInstalled7d *int                 `json:"autoInstalled7d"`
	AwaitingReview  int                  `json:"awaitingReview"`
	LowEvidence     int                  `json:"lowEvidence"`
}

var ruleInboxWindowQueries atomic.Int64

type ruleInboxWindows struct {
	h24, d7 ruleInboxValueWindow
	ok      bool
}

func (r *Router) ruleInboxWindowCountsShared(ctx context.Context, sqlDB *sql.DB, now time.Time) ruleInboxWindows {
	return auditSnapDo(&r.auditSnap, "rule-inbox-window-counts", true, func() (ruleInboxWindows, bool) {
		h24, d7, ok := ruleInboxWindowCounts(ctx, sqlDB, now)
		return ruleInboxWindows{h24, d7, ok}, ok
	})
}

func ruleInboxWindowCounts(ctx context.Context, sqlDB *sql.DB, now time.Time) (h24, d7 ruleInboxValueWindow, ok bool) {
	ruleInboxWindowQueries.Add(1)
	ctx, cancel := context.WithTimeout(ctx, ruleInboxValueTimeout)
	defer cancel()
	since24 := now.Add(-24 * time.Hour).Unix()
	since7 := now.AddDate(0, 0, -7).Unix()
	var b24, a24, b7, a7 int
	err := sqlDB.QueryRowContext(ctx,
		`SELECT
		   COALESCE(SUM(CASE WHEN decision = 'block' AND timestamp >= ? THEN 1 ELSE 0 END), 0),
		   COALESCE(SUM(CASE WHEN decision = 'ask'   AND timestamp >= ? THEN 1 ELSE 0 END), 0),
		   COALESCE(SUM(CASE WHEN decision = 'block' THEN 1 ELSE 0 END), 0),
		   COALESCE(SUM(CASE WHEN decision = 'ask'   THEN 1 ELSE 0 END), 0)
		 FROM audit_log
		 WHERE timestamp >= ? AND decision IN ('block', 'ask')`,
		since24, since24, since7).Scan(&b24, &a24, &b7, &a7)
	if err != nil {
		return h24, d7, false
	}
	h24 = ruleInboxValueWindow{Blocked: &b24, Asked: &a24}
	d7 = ruleInboxValueWindow{Blocked: &b7, Asked: &a7}
	return h24, d7, true
}

func (r *Router) ruleInboxValueNow(ctx context.Context, compute bool) (ruleInboxValue, error) {
	now := ruleInboxNow()
	v := ruleInboxValue{AsOf: now.UTC().Format(time.RFC3339)}
	if sqlDB, ok := r.sqlDB(); ok {
		if w := r.ruleInboxWindowCountsShared(ctx, sqlDB, now); w.ok {
			v.H24, v.D7 = w.h24, w.d7
		}
	}
	cfg := r.ruleInboxConfig()
	l, err := ruleinbox.Scan(cfg)
	if err != nil {
		return v, err
	}
	view := ruleinbox.LoadAutoView(cfg.StateDir, ruleinbox.AutoScope(cfg), now)
	if n, ok := view.AutoInstalledCount(now.AddDate(0, 0, -7)); ok {
		v.AutoInstalled7d = &n
	}
	v.AwaitingReview, v.LowEvidence = view.CountAutoReview(l.Proposals, r.ruleInboxEvidence(ctx, l.Proposals, compute))
	return v, nil
}

func (r *Router) handleRulesInboxValue(w http.ResponseWriter, req *http.Request) {
	v, err := r.ruleInboxValueNow(req.Context(), true)
	if err != nil {
		writeError(w, http.StatusInternalServerError, ruleInboxScanFailure(req, err))
		return
	}
	w.Header().Set("Cache-Control", ruleInboxCacheControl(req))
	writeJSON(w, http.StatusOK, v)
}

func (r *Router) ruleInboxWithAuto(ctx context.Context, in []ruleinbox.Proposal) []ruleinbox.Proposal {
	out := make([]ruleinbox.Proposal, len(in))
	copy(out, in)
	cfg := r.ruleInboxConfig()
	view := ruleinbox.LoadAutoView(cfg.StateDir, ruleinbox.AutoScope(cfg), ruleInboxNow())
	ev := r.ruleInboxEvidence(ctx, out, true)
	for i := range out {
		e := ev[out[i].ID]
		info := view.Info(out[i], e)
		out[i].Auto, out[i].Evidence = &info, &e
		out[i].InstalledBy = view.InstalledBy(out[i])
	}
	return out
}

func (r *Router) ruleInboxAutoBody(dir string) map[string]any {
	s := ruleinbox.LoadAutoSettings(dir)
	body := map[string]any{
		"enabled":      s.Enabled,
		"paused":       ruleinbox.AutoPaused(dir),
		"graceSeconds": ruleinbox.AutoGraceSeconds,
		"updatedAt":    nil,
		"updatedBy":    nil,
		"stopped":      nil,
	}
	if why := ruleinbox.LoadAutoView(dir, ruleinbox.AutoScope(r.ruleInboxConfig()), ruleInboxNow()).Stopped(); why != "" {
		body["stopped"] = why
	}
	if s.UpdatedAt != "" {
		body["updatedAt"] = s.UpdatedAt
	}
	if s.UpdatedBy != "" {
		body["updatedBy"] = s.UpdatedBy
	}
	return body
}

func (r *Router) handleRulesInboxAutoGet(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Cache-Control", ruleInboxCacheControl(req))
	writeJSON(w, http.StatusOK, r.ruleInboxAutoBody(ruleInboxAutoDir()))
}

func (r *Router) handleRulesInboxAutoPut(w http.ResponseWriter, req *http.Request) {
	if r.rulesInboxHumanDenied(w, req) {
		return
	}
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := readJSONBody(req, &body); err != nil || body.Enabled == nil {
		writeError(w, http.StatusBadRequest, "body must be JSON with a boolean enabled")
		return
	}
	dir := ruleInboxAutoDir()
	if _, err := ruleinbox.SaveAutoSettings(dir, *body.Enabled, ruleInboxActorHuman, ruleInboxNow()); err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save the setting")
		return
	}
	action := "auto-disable"
	if *body.Enabled {
		action = "auto-enable"
	}
	r.ruleInboxAuditEntry(req, "log", ruleInboxAuditInput{Action: action, Actor: ruleInboxActorHuman})
	r.ruleInboxValueNudge()
	writeJSON(w, http.StatusOK, r.ruleInboxAutoBody(dir))
}

func (r *Router) handleRulesInboxHold(w http.ResponseWriter, req *http.Request) {
	if r.rulesInboxHumanDenied(w, req) || ruleInboxNonCanonical(w, req) {
		return
	}
	var body struct {
		Hold *bool `json:"hold"`
	}
	if err := readJSONBody(req, &body); err != nil || body.Hold == nil {
		writeError(w, http.StatusBadRequest, "body must be JSON with a boolean hold")
		return
	}
	id := req.PathValue("id")
	cfg := r.ruleInboxConfig()
	l, err := ruleinbox.Scan(cfg)
	if err != nil {
		writeError(w, http.StatusInternalServerError, ruleInboxScanFailure(req, err))
		return
	}
	if !slices.Contains(ruleinbox.ListedIDs(l), id) {
		ruleInboxFail(w, &ruleinbox.Error{Code: ruleinbox.CodeNotFound, Msg: "unknown proposal " + id})
		return
	}
	if err := ruleinbox.SetHold(cfg.StateDir, ruleinbox.AutoScope(cfg), id, *body.Hold, ruleInboxNow()); err != nil {
		if errors.Is(err, ruleinbox.ErrAutoHoldLimit) {
			writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "code": "hold_limit", "error": "too many held proposals"})
			return
		}
		writeError(w, http.StatusInternalServerError, "cannot save the hold")
		return
	}
	action := "hold"
	if !*body.Hold {
		action = "release-hold"
	}
	r.ruleInboxAuditEntry(req, "log", ruleInboxAuditInput{Action: action, ProposalID: id, Actor: ruleInboxActorHuman})
	r.ruleInboxValueNudge()
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "hold": *body.Hold})
}

type ruleInboxValueEvents struct {
	mu        sync.Mutex
	now       func() time.Time
	after     func(d time.Duration, f func())
	send      func()
	last      time.Time
	scheduled bool
	stopped   bool
}

func newRuleInboxValueEvents(now func() time.Time, after func(time.Duration, func()), send func()) *ruleInboxValueEvents {
	return &ruleInboxValueEvents{now: now, after: after, send: send}
}

func (e *ruleInboxValueEvents) Notify() {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.scheduled || e.stopped {
		return
	}
	wait := e.last.Add(ruleInboxValueInterval).Sub(e.now())
	if wait < 0 {
		wait = 0
	}
	e.scheduled = true
	e.after(wait, e.fire)
}

func (e *ruleInboxValueEvents) fire() {
	e.mu.Lock()
	e.scheduled = false
	if e.stopped {
		e.mu.Unlock()
		return
	}
	e.last = e.now()
	e.mu.Unlock()
	e.send()
}

func (e *ruleInboxValueEvents) Stop() {
	if e == nil {
		return
	}
	e.mu.Lock()
	e.stopped = true
	e.mu.Unlock()
}

type ruleInboxAutoRunner struct {
	events *ruleInboxValueEvents
	stopCh chan struct{}
	ctx    context.Context
	cancel context.CancelFunc
	once   sync.Once
	wg     sync.WaitGroup
}

func (r *Router) ruleInboxValueNudge() {
	if run := r.inboxAuto; run != nil {
		run.events.Notify()
	}
}

func (r *Router) sendRuleInboxValue() {
	if r.hub == nil || r.hub.ClientCount() == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(r.ruleInboxRunCtx(), 2*ruleInboxValueTimeout)
	defer cancel()
	v, err := r.ruleInboxValueNow(ctx, ruleinbox.LoadAutoSettings(ruleInboxAutoDir()).Enabled)
	if err != nil {
		return
	}
	r.hub.Broadcast("rule-inbox-value", v)
}

func (r *Router) startRuleInboxAutoOutsideTests() {
	if testing.Testing() {
		return
	}
	r.startRuleInboxAuto()
}

func (r *Router) startRuleInboxAuto() {
	run := &ruleInboxAutoRunner{stopCh: make(chan struct{})}
	run.ctx, run.cancel = context.WithCancel(context.Background())
	run.events = newRuleInboxValueEvents(time.Now,
		func(d time.Duration, f func()) { time.AfterFunc(d, f) }, r.sendRuleInboxValue)
	r.inboxAuto = run
	run.wg.Add(1)
	go func() {
		defer run.wg.Done()
		t := time.NewTicker(ruleInboxAutoTickEvery)
		defer t.Stop()
		for {
			select {
			case <-run.stopCh:
				return
			case <-t.C:
				r.ruleInboxAutoStepSafe()
			}
		}
	}()
}

var ruleInboxAutoTickEvery = 30 * time.Second

var ruleInboxAutoStep = (*Router).ruleInboxAutoRun

func (r *Router) ruleInboxAutoStepSafe() {
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("[rules/inbox] auto run panicked, the next tick runs again: %v", rec)
		}
	}()
	ruleInboxAutoStep(r)
}

func (r *Router) stopRuleInboxAuto() {
	if r == nil || r.inboxAuto == nil {
		return
	}
	run := r.inboxAuto
	run.events.Stop()
	run.once.Do(func() {
		close(run.stopCh)
		run.cancel()
	})
	run.wg.Wait()
}

func (r *Router) ruleInboxRunCtx() context.Context {
	if run := r.inboxAuto; run != nil && run.ctx != nil {
		return run.ctx
	}
	return context.Background()
}

var ruleInboxAutoInstall func(cfg ruleinbox.Config, p ruleinbox.Proposal) (ruleinbox.InstallResult, error)

func (r *Router) ruleInboxAutoRun() {
	cfg := r.ruleInboxConfig()
	if !ruleinbox.AutoActive(cfg.StateDir) {
		return
	}
	runCtx := r.ruleInboxRunCtx()
	outs, err := ruleinbox.RunAuto(cfg, ruleinbox.AutoDeps{
		Now:     ruleInboxNow,
		Ctx:     runCtx,
		Install: ruleInboxAutoInstall,
		Evidence: func(props []ruleinbox.Proposal) map[string]ruleinbox.Evidence {
			ctx, cancel := context.WithTimeout(runCtx, 2*ruleInboxValueTimeout)
			defer cancel()
			return r.ruleInboxEvidence(ctx, props, true)
		},
	})
	if err != nil {
		acceptLogf("[rules/inbox] auto run stopped: %v", err)
	}
	installed := false
	for _, o := range outs {
		in := ruleInboxAuditInput{Action: "auto-install", ProposalID: o.Proposal.ID, Actor: ruleInboxActorAuto}
		if o.Err != nil {
			in.Action, in.Code = "auto-install-refused", ruleinbox.AutoErrCode(o.Err)
			r.ruleInboxWriteAudit("deny", in, "")
			continue
		}
		in.ProposalID, in.Target, in.RuleIDs = o.Result.ProposalID, o.Result.Target, o.Result.RuleIDs
		r.ruleInboxWriteAudit("log", in, "")
		installed = true
	}
	if installed {
		ruleInboxReloadDaemon()
		if r.hub != nil {
			r.hub.Broadcast("rules-changed", nil)
		}
	}
	if len(outs) > 0 {
		r.ruleInboxValueNudge()
	}
}
