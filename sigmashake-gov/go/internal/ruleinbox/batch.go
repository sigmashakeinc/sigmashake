package ruleinbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/govguard"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
)

const (
	MaxDismissBatch   = 200
	MaxInstallBatch   = 50
	maxDismissBatches = 64

	CodeDigestMoved       = "digest_moved"
	CodeBatchCap          = "batch_cap"
	CodeBadBody           = "bad_body"
	CodeNotBulkSafe       = "not_bulk_safe"
	CodeCollision         = "collision"
	CodeNotAttempted      = "not_attempted"
	CodeDismissed         = "dismissed"
	CodeConflictsWithKept = "conflicts_with_kept"

	ItemInstalled      = "installed"
	ItemRefused        = "refused"
	CodeUndoUnrecorded = "undo_unrecorded"
)

type BatchItem struct {
	ID      string `json:"id"`
	SHA     string `json:"sha"`
	PlanSHA string `json:"planSha,omitempty"`
	Target  string `json:"target,omitempty"`
}

type ItemResult struct {
	ID        string   `json:"id"`
	OK        bool     `json:"ok"`
	Already   bool     `json:"already,omitempty"`
	Code      string   `json:"code,omitempty"`
	Error     string   `json:"error,omitempty"`
	Target    string   `json:"target,omitempty"`
	RuleIDs   []string `json:"ruleIds,omitempty"`
	InstallID string   `json:"installId,omitempty"`
	NewerID   string   `json:"newerId,omitempty"`
	Status    string   `json:"status,omitempty"`
	Reason    string   `json:"reason,omitempty"`
}

type Reject struct {
	RuleID string `json:"ruleId"`
	Reason string `json:"reason"`
}

type BatchResult struct {
	BatchID   string            `json:"batchId"`
	Results   []ItemResult      `json:"results"`
	Rejects   []Reject          `json:"rejects,omitempty"`
	Restored  []string          `json:"restored,omitempty"`
	Skipped   []string          `json:"skipped,omitempty"`
	Tag       string            `json:"tag"`
	Counts    Counts            `json:"counts"`
	Count     int               `json:"count,omitempty"`
	Digest    string            `json:"digest,omitempty"`
	Reconcile *ReconcileSummary `json:"reconcile,omitempty"`
	Installed *int              `json:"installed,omitempty"`
	Refused   *int              `json:"refused,omitempty"`
	Changed   bool              `json:"-"`
}

func finish(cfg Config, res *BatchResult) {
	invalidate()
	_, _ = scanLocked(cfg)
	res.Tag, res.Counts = tagLocked(), cache.list.Counts
}

func snapshot(res *BatchResult) {
	res.Tag, res.Counts = tagLocked(), cache.list.Counts
}

func checkItems(items []BatchItem, max int) *Error {
	switch {
	case len(items) == 0:
		return errf(CodeBadBody, "the batch has no item")
	case len(items) > max:
		return errf(CodeBatchCap, "a batch holds at most %d items, got %d", max, len(items))
	}
	seen := make(map[string]bool, len(items))
	for _, it := range items {
		if seen[it.ID] {
			return errf(CodeBadBody, "duplicate item %q", it.ID)
		}
		seen[it.ID] = true
	}
	return nil
}

func BatchDismiss(cfg Config, items []BatchItem) (BatchResult, error) {
	if e := checkItems(items, MaxDismissBatch); e != nil {
		return BatchResult{}, e
	}
	mu.Lock()
	defer mu.Unlock()
	all, err := scanLocked(cfg)
	if err != nil {
		return BatchResult{}, errf(CodeIO, "%v", err)
	}
	return dismissLocked(cfg, all, items)
}

func BatchDismissBucket(cfg Config, bucket, digest string) (BatchResult, error) {
	if !validBucket(bucket) {
		return BatchResult{}, errf(CodeBadBody, "unknown bucket %q", bucket)
	}
	mu.Lock()
	defer mu.Unlock()
	all, err := scanLocked(cfg)
	if err != nil {
		return BatchResult{}, errf(CodeIO, "%v", err)
	}
	rows, d := FilterBucket(cache.list, bucket)
	moved := BatchResult{Count: len(rows), Digest: d}
	switch {
	case d != digest:
		return moved, errf(CodeDigestMoved, "the %s bucket changed, it now holds %d rows", bucket, len(rows))
	case len(rows) > MaxDismissBatch:
		return moved, errf(CodeBatchCap, "the %s bucket holds %d rows, select at most %d", bucket, len(rows), MaxDismissBatch)
	}
	items := make([]BatchItem, len(rows))
	for i, p := range rows {
		items[i] = BatchItem{ID: p.ID, SHA: p.SHA}
	}
	return dismissLocked(cfg, all, items)
}

func dismissLocked(cfg Config, all []Proposal, items []BatchItem) (BatchResult, error) {
	byID := make(map[string]*Proposal, len(all))
	for i := range all {
		byID[all[i].ID] = &all[i]
	}
	res := BatchResult{Results: make([]ItemResult, len(items))}
	var okIDs []string
	for i, it := range items {
		r := ItemResult{ID: it.ID}
		p := byID[it.ID]
		if p != nil && p.Status == StatusDismissed {
			r.OK, r.Already = true, true
		} else if e := dismissCheck(it, p); e != nil {
			r.Code, r.Error = e.Code, e.Msg
		} else {
			r.OK = true
			okIDs = append(okIDs, it.ID)
		}
		res.Results[i] = r
	}
	if len(okIDs) == 0 {
		snapshot(&res)
		return res, nil
	}
	st, le := loadStateForWrite(cfg.StateDir)
	if le != nil {
		return BatchResult{}, le
	}
	now := time.Now().UnixMilli()
	hidden := withDuplicates(okIDs, byID)
	for _, id := range hidden {
		st.Dismissed[id] = now
	}
	res.BatchID = newInstallID()
	st.DismissedBatch[res.BatchID] = dismissBatch{At: now, IDs: hidden}
	if err := saveState(cfg.StateDir, st); err != nil {
		return BatchResult{}, errf(CodeIO, "cannot write state.json: %v", err)
	}
	finish(cfg, &res)
	return res, nil
}

func dismissCheck(it BatchItem, p *Proposal) *Error {
	if it.SHA == "" {
		switch {
		case p == nil:
			return errf(CodeNotFound, "unknown proposal %s", it.ID)
		case p.SHA != "" || p.Status != StatusInvalid:
			return errf(CodeStale, "an empty sha is valid only for a broken file")
		}
	} else if _, _, lerr := locateKnown(it.ID, it.SHA); lerr != nil {
		return lerr
	}
	return dismissRefusal(p)
}

func BatchUndismiss(cfg Config, batchID string) (BatchResult, error) {
	if !exactInstallIDPattern.MatchString(batchID) {
		return BatchResult{}, errf(CodeNotFound, "unknown batch %q", batchID)
	}
	mu.Lock()
	defer mu.Unlock()
	if _, err := scanLocked(cfg); err != nil {
		return BatchResult{}, errf(CodeIO, "%v", err)
	}
	st, le := loadStateForWrite(cfg.StateDir)
	if le != nil {
		return BatchResult{}, le
	}
	b, ok := st.DismissedBatch[batchID]
	if !ok {
		return BatchResult{}, errf(CodeNotFound, "unknown batch %q", batchID)
	}
	res := BatchResult{BatchID: batchID, Results: []ItemResult{}, Restored: []string{}, Skipped: []string{}}
	for _, id := range b.IDs {
		if at, hidden := st.Dismissed[id]; hidden && at == b.At {
			delete(st.Dismissed, id)
			res.Restored = append(res.Restored, id)
		} else {
			res.Skipped = append(res.Skipped, id)
		}
	}
	delete(st.DismissedBatch, batchID)
	if err := saveState(cfg.StateDir, st); err != nil {
		return BatchResult{}, errf(CodeIO, "cannot write state.json: %v", err)
	}
	finish(cfg, &res)
	return res, nil
}

type batchPlan struct {
	path    string
	content []byte
	pl      planned
}

type batchTarget struct {
	path       string
	idx        []int
	prev       []byte
	acc        []byte
	m          meta
	id         string
	bdir       string
	exists     bool
	keepBackup bool
}

func installCheck(pl planned, planSHA string) *Error {
	if e := planStatusError(pl); e != nil {
		return e
	}
	if planSHA != pl.prop.PlanSHA {
		return errf(CodeStale, "the target or the staged file changed since the list was read")
	}
	if pl.bulkWhy != "" {
		return errf(CodeNotBulkSafe, "%s", pl.bulkWhy)
	}
	return nil
}

func planStatusError(pl planned) *Error {
	switch pl.prop.Status {
	case StatusInvalid:
		return errf(CodeInvalid, "%s", pl.prop.Error)
	case StatusNeedsTarget:
		return errf(CodeNeedsTarget, "%s", pl.prop.Error)
	case StatusApplied:
		return errf(CodeApplied, "every block is in %s already", pl.prop.Target)
	case StatusSuperseded:
		return errf(CodeStale, "%s", pl.prop.Error)
	}
	return nil
}

func (t *batchTarget) combine(plans []*batchPlan) *Error {
	acc := t.prev
	for n, i := range t.idx {
		var e *Error
		if acc, e = t.merge(acc, n == 0, plans[i]); e != nil {
			return e
		}
	}
	t.acc = acc
	return nil
}

func (t *batchTarget) merge(acc []byte, first bool, p *batchPlan) ([]byte, *Error) {
	if first && !t.exists {
		return p.content, nil
	}
	tgt := parseText(t.path, string(acc))
	if tgt.err != nil {
		return nil, errf(CodeInvalid, "target %s does not parse: %v", t.path, tgt.err)
	}
	return mergeBlocks(tgt, parseText(p.path, string(p.content))), nil
}

func failItem(res *BatchResult, i int, e *Error) {
	r := &res.Results[i]
	r.Code, r.Error = e.Code, e.Msg
	if e.Code == CodeWouldRevert {
		r.RuleIDs, r.NewerID = e.RuleIDs, e.NewerID
	}
}

func firstFailure(res *BatchResult) *Error {
	for _, r := range res.Results {
		if r.Code != "" && r.Code != CodeNotAttempted && r.Status != ItemRefused {
			return &Error{Code: r.Code, Msg: r.Error}
		}
	}
	return nil
}

func markRest(res *BatchResult, msg string) {
	for i := range res.Results {
		if res.Results[i].Code == "" {
			res.Results[i].Code, res.Results[i].Error = CodeNotAttempted, msg
		}
	}
}

func rejectsFor(res rulesync.Result, ids map[string]bool) []Reject {
	var out []Reject
	for _, reason := range res.Rejected {
		id, text, ok := strings.Cut(reason, ":")
		if ok && ids[id] {
			out = append(out, Reject{RuleID: id, Reason: strings.TrimSpace(text)})
		}
	}
	return out
}

func BatchInstall(cfg Config, items []BatchItem) (BatchResult, error) {
	return batchInstall(cfg, items, false)
}

func BatchInstallPartial(cfg Config, items []BatchItem) (BatchResult, error) {
	return batchInstall(cfg, items, true)
}

func batchInstall(cfg Config, items []BatchItem, partial bool) (BatchResult, error) {
	if e := checkBatchInstallItems(items); e != nil {
		return BatchResult{}, e
	}
	mu.Lock()
	defer mu.Unlock()
	if e := batchInstallPrepareLocked(cfg); e != nil {
		return BatchResult{}, e
	}
	unlock, lockErr := allowrule.LockFiles()
	if lockErr != nil {
		return BatchResult{}, errf(CodeLocked, "the rules file is locked by another process, try again")
	}
	defer unlock()

	res := BatchResult{Results: make([]ItemResult, len(items))}
	plans, floor := planItems(cfg, items, &res, partial)
	checkBatchShadow(&res, plans, floor)
	targets := groupTargets(plans)
	if partial {
		targets = settleTargets(&res, targets, plans)
		markRefused(&res)
		if len(targets) == 0 {
			countPartial(&res)
			snapshot(&res)
			return res, nil
		}
	} else {
		validateTargets(&res, targets, plans)
		if e := firstFailure(&res); e != nil {
			markRest(&res, "nothing was written, another item failed")
			return res, e
		}
	}

	w := &batchWriter{cfg: cfg, targets: targets, plans: plans, now: time.Now().UnixMilli(), batchID: newInstallID(), itemIDs: itemIDsOf(items, plans)}
	defer func() {
		if w.touched {
			invalidate()
		}
	}()
	res.BatchID = w.batchID
	rr, e := w.run(&res)
	if e != nil {
		return res, e
	}
	markInstalled(&res, items, plans, targets)
	if partial {
		countPartial(&res)
	}
	sum := summaryOfResult(rr)
	res.Reconcile = &sum
	w.touched = false
	finish(cfg, &res)
	return res, nil
}

func itemIDsOf(items []BatchItem, plans []*batchPlan) []string {
	ids := make([]string, 0, len(items))
	for i, it := range items {
		if plans[i] != nil {
			ids = append(ids, it.ID)
		}
	}
	return ids
}

type targetState struct {
	kept []int
	acc  []byte
}

func settleTargets(res *BatchResult, targets []*batchTarget, plans []*batchPlan) []*batchTarget {
	state := make(map[*batchTarget]*targetState, len(targets))
	owner := map[int]*batchTarget{}
	for _, t := range targets {
		state[t] = &targetState{}
		for _, i := range t.idx {
			owner[i] = t
		}
	}
	claimed := map[string]bool{}
	for i, p := range plans {
		if p == nil {
			continue
		}
		t := owner[i]
		next, e := t.tryAdd(plans, state[t], i, claimed)
		if e != nil {
			failItem(res, i, e)
			plans[i] = nil
			continue
		}
		state[t].kept, state[t].acc = append(state[t].kept, i), next
		for _, id := range p.pl.ruleIDs {
			claimed[id] = true
		}
	}
	out := make([]*batchTarget, 0, len(targets))
	for _, t := range targets {
		if s := state[t]; len(s.kept) > 0 {
			t.idx, t.acc = s.kept, s.acc
			out = append(out, t)
		}
	}
	return out
}

func (t *batchTarget) tryAdd(plans []*batchPlan, s *targetState, i int, claimed map[string]bool) ([]byte, *Error) {
	p := plans[i]
	if id := firstUsed(p, claimed); id != "" {
		return nil, errf(CodeCollision, "rule id %q is in more than one item of the batch", id)
	}
	acc, e := t.extend(s.acc, len(s.kept) == 0, p)
	if e == nil || len(s.kept) == 0 {
		return acc, e
	}
	if _, own := t.extend(nil, true, p); own != nil {
		return nil, own
	}
	ids := make([]string, len(s.kept))
	for n, k := range s.kept {
		ids[n] = plans[k].pl.prop.ID
	}
	return nil, errf(CodeConflictsWithKept, "the item is valid alone, but it breaks %s together with the kept items %s: %s",
		t.path, strings.Join(ids, ", "), e.Msg)
}

func (t *batchTarget) extend(acc []byte, first bool, p *batchPlan) ([]byte, *Error) {
	if first {
		acc = t.prev
	}
	next, e := t.merge(acc, first, p)
	if e != nil {
		return nil, e
	}
	if e := validateFull(t.path, next); e != nil {
		return nil, e
	}
	return next, nil
}

func markRefused(res *BatchResult) {
	for i := range res.Results {
		if r := &res.Results[i]; r.Code != "" {
			r.Status, r.Reason = ItemRefused, r.Error
		}
	}
}

func countPartial(res *BatchResult) {
	installed, refused := 0, 0
	for i := range res.Results {
		if r := &res.Results[i]; r.OK {
			r.Status = ItemInstalled
			installed++
		} else {
			refused++
		}
	}
	res.Installed, res.Refused = &installed, &refused
}

func checkBatchInstallItems(items []BatchItem) *Error {
	if e := checkItems(items, MaxInstallBatch); e != nil {
		return e
	}
	for _, it := range items {
		if it.SHA == "" || it.PlanSHA == "" {
			return errf(CodePlanRequired, "each item must carry the sha and the planSha of the proposal")
		}
	}
	return nil
}

func batchInstallPrepareLocked(cfg Config) *Error {
	if cfg.Reconcile == nil {
		return errf(CodeReconcile, "no reconcile function")
	}
	if _, err := scanLocked(cfg); err != nil {
		return errf(CodeIO, "%v", err)
	}
	if rulesync.TouchesFleetRootResolved(cfg.RulesDir) {
		return errf(CodeInvalid, "the project rules dir touches the fleet rules root")
	}
	_, e := loadStateForWrite(cfg.StateDir)
	return e
}

func validateTargets(res *BatchResult, targets []*batchTarget, plans []*batchPlan) {
	for _, t := range targets {
		if e := t.combine(plans); e != nil {
			failTarget(res, t, e)
		} else if verr := validateFull(t.path, t.acc); verr != nil {
			failTarget(res, t, verr)
		}
	}
}

func markInstalled(res *BatchResult, items []BatchItem, plans []*batchPlan, targets []*batchTarget) {
	for _, t := range targets {
		for _, i := range t.idx {
			res.Results[i] = ItemResult{
				ID: items[i].ID, OK: true, Target: t.path,
				RuleIDs: plans[i].pl.ruleIDs, InstallID: t.id,
			}
		}
	}
}

func planItems(cfg Config, items []BatchItem, res *BatchResult, partial bool) ([]*batchPlan, shadowFloor) {
	scope := newScopeIndex(listScope(cfg.ScopeDirs))
	plans := planEach(cfg, scope, items, res)
	if !partial {
		failSharedRuleIDs(res, plans)
	}
	return plans, scope.floor
}

func firstUsed(p *batchPlan, ids map[string]bool) string {
	for _, id := range p.pl.ruleIDs {
		if ids[id] {
			return id
		}
	}
	return ""
}

func planEach(cfg Config, scope *scopeIndex, items []BatchItem, res *BatchResult) []*batchPlan {
	plans := make([]*batchPlan, len(items))
	for i, it := range items {
		res.Results[i].ID = it.ID
		path, content, lerr := locateKnown(it.ID, it.SHA)
		if lerr != nil {
			failItem(res, i, lerr)
			continue
		}
		row := cachedProposal(it.ID)
		if e := batchRefusal(row); e != nil {
			failItem(res, i, e)
			continue
		}
		pl, e := planFor(cfg, scope, row, path, content, it.PlanSHA, it.Target, false)
		if e == nil {
			e = installCheck(pl, it.PlanSHA)
		}
		if e != nil {
			failItem(res, i, e)
			continue
		}
		plans[i] = &batchPlan{path: path, content: pl.content, pl: pl}
	}
	return plans
}

func ruleIDUses(plans []*batchPlan) map[string]int {
	uses := map[string]int{}
	for _, p := range plans {
		if p != nil {
			for _, id := range p.pl.ruleIDs {
				uses[id]++
			}
		}
	}
	return uses
}

func failSharedRuleIDs(res *BatchResult, plans []*batchPlan) {
	uses := ruleIDUses(plans)
	for i, p := range plans {
		if p == nil {
			continue
		}
		for _, id := range p.pl.ruleIDs {
			if uses[id] > 1 {
				failItem(res, i, errf(CodeCollision, "rule id %q is in more than one item of the batch", id))
				plans[i] = nil
				break
			}
		}
	}
}

func checkBatchShadow(res *BatchResult, plans []*batchPlan, base shadowFloor) {
	var flat []batchRef
	for i, prs := range stageBatchRules(plans) {
		for _, pr := range prs {
			//goperf:ignore GP003 flat holds the rules of every plan, so its count is not known before the loop
			flat = append(flat, batchRef{i, pr})
		}
	}
	after := make([]shadowFloor, len(flat)+1)
	after[len(flat)] = govguard.NewShadowFloor()
	for k := len(flat) - 1; k >= 0; k-- {
		after[k] = after[k+1]
		after[k].LowerRule(flat[k].pr)
	}
	prior := govguard.NewShadowFloor()
	for k, r := range flat {
		if plans[r.item] != nil {
			if why := batchShadowWhy(flat, k, base, prior.Merge(after[k+1])); why != "" {
				failItem(res, r.item, errf(CodeNotBulkSafe, "%s", why))
				plans[r.item] = nil
			}
		}
		prior.LowerRule(r.pr)
	}
}

type batchRef struct {
	item int
	pr   rules.ParsedRule
}

func batchShadowWhy(flat []batchRef, k int, base, others shadowFloor) string {
	pr := flat[k].pr
	why := ruleShadowWhy(pr, base.Merge(others))
	if why == "" {
		return ""
	}
	if installed := ruleShadowWhy(pr, base); installed != "" {
		return installed
	}
	if named := peerShadowWhy(flat, k); named != "" {
		return named
	}
	return why
}

func peerShadowWhy(flat []batchRef, k int) string {
	pr := flat[k].pr
	for _, d := range govguard.RuleDecisions(pr) {
		for j, o := range flat {
			if j == k {
				continue
			}
			if e, ok := hiddenDecision(labelOf(d), pr.Priority, o.pr); ok {
				head := "Rule " + pr.ID + " (" + labelOf(d) + ", priority " + strconv.Itoa(govguard.ClampPriority(pr.Priority)) +
					") can hide rule " + o.pr.ID + " (" + labelOf(e) + ", priority " + strconv.Itoa(govguard.ClampPriority(o.pr.Priority)) + ")"
				if o.item == flat[k].item {
					return head + " of the same proposal. Review it on its own row"
				}
				return head + " of this batch. Install them one by one"
			}
		}
	}
	return ""
}

func hiddenDecision(dec string, p int, o rules.ParsedRule) (string, bool) {
	for _, e := range govguard.RuleDecisions(o) {
		q := o
		q.Decision, q.Branches = e, nil
		f := govguard.NewShadowFloor()
		f.LowerRule(q)
		if _, bad := f.Check(dec, p); bad {
			return e, true
		}
	}
	return "", false
}

func stageBatchRules(plans []*batchPlan) [][]rules.ParsedRule {
	staged := make([][]rules.ParsedRule, len(plans))
	for i, p := range plans {
		if p != nil {
			staged[i] = parseText(p.path, string(p.content)).rules
		}
	}
	return staged
}

func groupTargets(plans []*batchPlan) []*batchTarget {
	var out []*batchTarget
	byPath := map[string]*batchTarget{}
	for i, p := range plans {
		if p == nil {
			continue
		}
		path := p.pl.prop.Target
		t := byPath[path]
		if t == nil {
			t = &batchTarget{path: path, exists: p.pl.exists, prev: p.pl.prevText}
			byPath[path] = t
			out = append(out, t)
		}
		t.idx = append(t.idx, i)
	}
	return out
}

func failTarget(res *BatchResult, t *batchTarget, e *Error) {
	for _, i := range t.idx {
		failItem(res, i, e)
	}
}

type batchWriter struct {
	cfg     Config
	targets []*batchTarget
	plans   []*batchPlan
	now     int64
	batchID string
	itemIDs []string
	written []*batchTarget
	touched bool
}

func (w *batchWriter) run(res *BatchResult) (rulesync.Result, *Error) {
	if e := w.backups(); e != nil {
		return w.abort(res, e, false)
	}
	if e := w.writeTargets(); e != nil {
		return w.abort(res, e, false)
	}
	rr, err := w.cfg.Reconcile()
	if err != nil {
		return w.abort(res, errf(CodeReconcile, "reconcile failed: %v", err), true)
	}
	if e := w.checkReconcile(rr, res); e != nil {
		return w.abort(res, e, true)
	}
	if e := w.recordHistory(); e != nil {
		return w.abort(res, e, true)
	}
	return rr, nil
}

func (w *batchWriter) abort(res *BatchResult, cause *Error, reconciled bool) (rulesync.Result, *Error) {
	markRest(res, "the batch was rolled back")
	if msg := w.restore(); msg != "" {
		cause.Msg += " (the restore also failed: " + msg + ")"
		res.Changed = true
	}
	if reconciled {
		if _, rerr := w.cfg.Reconcile(); rerr != nil {
			res.Changed = true
		}
	}
	w.dropBackups()
	return rulesync.Result{}, cause
}

func (w *batchWriter) writeTargets() *Error {
	for _, t := range w.targets {
		w.touched = true
		if err := os.MkdirAll(filepath.Dir(t.path), 0o755); err != nil {
			return errf(CodeIO, "cannot create the target dir: %v", err)
		}
		if err := allowrule.WriteFileAtomic(t.path, t.acc, 0o644); err != nil {
			return errf(CodeIO, "cannot write %s: %v", t.path, err)
		}
		w.written = append(w.written, t)
	}
	return nil
}

func (w *batchWriter) recordHistory() *Error {
	st, le := loadStateForWrite(w.cfg.StateDir)
	if le != nil {
		return le
	}
	for _, id := range w.itemIDs {
		if p := entryByID(id); p != nil {
			hideDuplicates(&st, p.dupIDs(), time.UnixMilli(w.now))
		}
	}
	for _, t := range w.targets {
		var hidden []string
		for _, i := range t.idx {
			if p := entryByID(w.plans[i].pl.prop.ID); p != nil {
				hidden = append(hidden, p.dupIDs()...)
				recordInstalled(&st, p, w.plans[i].pl, t.path, t.id, w.now)
			}
		}
		st.History = append(st.History, historyEntry{
			Action: "install", InstallID: t.id, ProposalID: t.m.ProposalID,
			Target: t.path, RuleIDs: t.m.RuleIDs, At: w.now,
			PrevSha: t.m.PrevSha, WrittenSha: t.m.WrittenSha,
			BatchID: w.batchID, BatchTargets: len(w.targets), HiddenIDs: hidden,
		})
	}
	if err := saveState(w.cfg.StateDir, st); err != nil {
		return errf(CodeIO, "cannot record the install: %v", err)
	}
	return nil
}

func (w *batchWriter) backups() *Error {
	for _, t := range w.targets {
		t.id = newInstallID()
		t.bdir = backupDir(w.cfg, t.id)
		ids := make([]string, 0, len(t.idx))
		var ruleIDs []string
		for _, i := range t.idx {
			ids = append(ids, w.plans[i].pl.prop.ID)
			//goperf:ignore GP003 a nil RuleIDs is persisted as null in the install meta record, so the count stays unallocated
			ruleIDs = append(ruleIDs, w.plans[i].pl.ruleIDs...)
		}
		t.m = meta{
			Target: t.path, ProposalID: strings.Join(ids, ","), WrittenSha: shaHex(t.acc),
			At: w.now, RuleIDs: ruleIDs,
		}
		if err := os.MkdirAll(t.bdir, 0o700); err != nil {
			return errf(CodeIO, "cannot create the backup dir: %v", err)
		}
		if t.exists {
			prev := shaHex(t.prev)
			t.m.PrevSha = &prev
			if err := allowrule.WriteFileAtomic(filepath.Join(t.bdir, backupFile), t.prev, 0o600); err != nil {
				return errf(CodeIO, "cannot write the backup: %v", err)
			}
		}
		if err := writeMeta(t.bdir, t.m); err != nil {
			return errf(CodeIO, "cannot write the backup record: %v", err)
		}
	}
	return nil
}

func (w *batchWriter) checkReconcile(rr rulesync.Result, res *BatchResult) *Error {
	ids := map[string]bool{}
	owner := map[string]int{}
	for i, p := range w.plans {
		if p == nil {
			continue
		}
		for _, id := range p.pl.ruleIDs {
			ids[id] = true
			owner[id] = i
		}
	}
	res.Rejects = rejectsFor(rr, ids)
	for _, rj := range res.Rejects {
		failItem(res, owner[rj.RuleID], errf(CodeKernel, "reconcile rejected a rule: %s: %s", rj.RuleID, rj.Reason))
	}
	for _, t := range w.targets {
		if bad := fileErrorFor(rr, t.path); bad != "" {
			failTarget(res, t, errf(CodeInvalid, "reconcile skipped the target: %s", bad))
		}
	}
	return firstFailure(res)
}

func (w *batchWriter) restore() string {
	var failed []string
	for i := len(w.written) - 1; i >= 0; i-- {
		t := w.written[i]
		var err error
		if t.exists {
			err = allowrule.WriteFileAtomic(t.path, t.prev, 0o644)
		} else {
			err = os.Remove(t.path)
		}
		if err != nil {
			t.keepBackup = true
			failed = append(failed, err.Error())
		}
	}
	return strings.Join(failed, "; ")
}

func (w *batchWriter) dropBackups() {
	for _, t := range w.targets {
		if t.bdir != "" && !t.keepBackup {
			_ = os.RemoveAll(t.bdir)
		}
	}
}

type undoJob struct {
	h       historyEntry
	m       meta
	bdir    string
	cur     []byte
	prev    []byte
	hasPrev bool
}

func BatchUndo(cfg Config, batchID string) (BatchResult, error) {
	if !exactInstallIDPattern.MatchString(batchID) {
		return BatchResult{}, errf(CodeNotFound, "unknown batch %q", batchID)
	}
	mu.Lock()
	defer mu.Unlock()
	if e := batchUndoPrepareLocked(cfg); e != nil {
		return BatchResult{}, e
	}
	unlock, lockErr := allowrule.LockFiles()
	if lockErr != nil {
		return BatchResult{}, errf(CodeLocked, "the rules file is locked by another process, try again")
	}
	defer unlock()

	st, le := loadStateForWrite(cfg.StateDir)
	if le != nil {
		return BatchResult{}, le
	}
	jobs, skipped, e := batchUndoLoad(cfg, st, batchID)
	if e != nil {
		return BatchResult{}, e
	}
	res := BatchResult{BatchID: batchID, Results: []ItemResult{}, Skipped: skipped}
	touched, dirty := false, false
	defer func() {
		if touched {
			invalidate()
		}
	}()
	rr, e := runUndo(cfg, batchID, jobs, st, &touched, &dirty)
	if e != nil && e.Code != CodeUndoUnrecorded {
		return batchUndoFailed(batchID, e, dirty)
	}
	res.Results = append(res.Results, undoItemResults(jobs)...)
	sum := summaryOfResult(rr)
	res.Reconcile = &sum
	touched = false
	finish(cfg, &res)
	if e != nil {
		res.Changed = true
		return res, e
	}
	return res, nil
}

func batchUndoPrepareLocked(cfg Config) *Error {
	if cfg.Reconcile == nil {
		return errf(CodeReconcile, "no reconcile function")
	}
	if _, err := scanLocked(cfg); err != nil {
		return errf(CodeIO, "%v", err)
	}
	_, e := loadStateForWrite(cfg.StateDir)
	return e
}

func batchUndoLoad(cfg Config, st stateDoc, batchID string) ([]*undoJob, []string, *Error) {
	var ents []historyEntry
	for _, h := range st.History {
		if h.Action == "install" && h.BatchID == batchID {
			ents = append(ents, h)
		}
	}
	if len(ents) == 0 {
		return nil, nil, errf(CodeNotFound, "unknown batch %q", batchID)
	}
	if len(ents) < ents[0].BatchTargets {
		return nil, nil, errf(CodeConflict, "part of this batch left the undo window. "+
			"Undo each remaining target alone")
	}
	jobs, skipped, e := undoJobs(cfg, ents)
	if e != nil {
		return nil, nil, e
	}
	if len(jobs) == 0 {
		return nil, nil, errf(CodeConflict, "batch %s was undone already", batchID)
	}
	return jobs, skipped, nil
}

func batchUndoFailed(batchID string, e *Error, dirty bool) (BatchResult, error) {
	if dirty {
		return BatchResult{BatchID: batchID, Results: []ItemResult{}, Changed: true}, e
	}
	return BatchResult{}, e
}

func undoItemResults(jobs []*undoJob) []ItemResult {
	if len(jobs) == 0 {
		return nil
	}
	out := make([]ItemResult, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, ItemResult{
			ID: j.h.InstallID, OK: true, Target: j.m.Target, RuleIDs: j.m.RuleIDs,
		})
	}
	return out
}

func undoJobs(cfg Config, ents []historyEntry) ([]*undoJob, []string, *Error) {
	var jobs []*undoJob
	var skipped []string
	for _, h := range ents {
		j, e := readUndoJob(cfg, h)
		if e != nil {
			return nil, nil, e
		}
		if j.m.UndoneAt != 0 {
			skipped = append(skipped, h.InstallID)
			continue
		}
		if e := j.loadFiles(h.InstallID); e != nil {
			return nil, nil, e
		}
		jobs = append(jobs, j)
	}
	return jobs, skipped, nil
}

func readUndoJob(cfg Config, h historyEntry) (*undoJob, *Error) {
	if !exactInstallIDPattern.MatchString(h.InstallID) {
		return nil, errf(CodeConflict, "the history holds a malformed install id %q", h.InstallID)
	}
	j := &undoJob{h: h, bdir: backupDir(cfg, h.InstallID)}
	raw, err := os.ReadFile(filepath.Join(j.bdir, metaFile))
	if err != nil {
		return nil, errf(CodeIO, "the record of install %s is missing", h.InstallID)
	}
	if err := json.Unmarshal(raw, &j.m); err != nil || j.m.Target == "" {
		return nil, errf(CodeIO, "the record of install %s is damaged", h.InstallID)
	}
	if gerr := checkUndoRecord(cfg, h.InstallID, j.m); gerr != nil {
		return nil, gerr
	}
	return j, nil
}

func (j *undoJob) loadFiles(installID string) *Error {
	var err error
	if j.cur, err = os.ReadFile(j.m.Target); err != nil || shaHex(j.cur) != j.m.WrittenSha {
		return errf(CodeConflict, "%s changed after the batch", j.m.Target)
	}
	if j.m.PrevSha != nil {
		j.hasPrev = true
		j.prev, err = os.ReadFile(filepath.Join(j.bdir, backupFile))
		if err != nil || shaHex(j.prev) != *j.m.PrevSha {
			return errf(CodeIO, "the backup of install %s is missing or damaged", installID)
		}
		if verr := validateContent(j.m.Target, j.prev, true); verr != nil {
			verr.Msg = "the backup of install " + installID + " fails validation, the target is untouched: " + verr.Msg
			return verr
		}
	}
	return nil
}

func runUndo(cfg Config, batchID string, jobs []*undoJob, st stateDoc, touched, dirty *bool) (rulesync.Result, *Error) {
	restored, e := restoreUndoTargets(jobs, touched)
	if e != nil {
		return putBack(cfg, restored, e, dirty)
	}
	rr, rerr := cfg.Reconcile()
	if rerr != nil {
		return putBack(cfg, restored, errf(CodeReconcile, "reconcile failed: %v", rerr), dirty)
	}
	now := time.Now().UnixMilli()
	if e := writeUndoMeta(jobs, now); e != nil {
		return putBack(cfg, restored, e, dirty)
	}
	if e := recordUndoHistory(cfg, batchID, jobs, st, now); e != nil {
		return rr, e
	}
	return rr, nil
}

func putBack(cfg Config, restored []*undoJob, cause *Error, dirty *bool) (rulesync.Result, *Error) {
	for i := len(restored) - 1; i >= 0; i-- {
		j := restored[i]
		if berr := allowrule.WriteFileAtomic(j.m.Target, j.cur, 0o644); berr != nil {
			cause.Msg += " (the file " + j.m.Target + " could not be put back: " + berr.Error() + ")"
			*dirty = true
		}
	}
	if _, rerr := cfg.Reconcile(); rerr != nil {
		*dirty = true
	}
	return rulesync.Result{}, cause
}

func restoreUndoTargets(jobs []*undoJob, touched *bool) ([]*undoJob, *Error) {
	var restored []*undoJob
	for i := len(jobs) - 1; i >= 0; i-- {
		j := jobs[i]
		*touched = true
		var werr error
		if j.hasPrev {
			werr = allowrule.WriteFileAtomic(j.m.Target, j.prev, 0o644)
		} else {
			werr = os.Remove(j.m.Target)
		}
		if werr != nil {
			return restored, errf(CodeIO, "cannot restore %s: %v", j.m.Target, werr)
		}
		restored = append(restored, j)
	}
	return restored, nil
}

func writeUndoMeta(jobs []*undoJob, now int64) *Error {
	for n, j := range jobs {
		m := j.m
		m.UndoneAt = now
		if err := writeMeta(j.bdir, m); err != nil {
			for _, d := range jobs[:n] {
				_ = writeMeta(d.bdir, d.m)
			}
			return errf(CodeIO, "cannot record the undo: %v", err)
		}
	}
	return nil
}

func recordUndoHistory(cfg Config, batchID string, jobs []*undoJob, st stateDoc, now int64) *Error {
	for _, j := range jobs {
		showHidden(&st, &j.h)
		dropInstalled(&st, j.h.InstallID)
		st.History = append(st.History, historyEntry{
			Action: "undo", InstallID: j.h.InstallID, ProposalID: j.m.ProposalID,
			Target: j.m.Target, RuleIDs: j.m.RuleIDs, At: now, BatchID: batchID,
		})
	}
	if err := saveState(cfg.StateDir, st); err != nil {
		return errf(CodeUndoUnrecorded, "undo done, but state.json was not written: %v", err)
	}
	return nil
}
