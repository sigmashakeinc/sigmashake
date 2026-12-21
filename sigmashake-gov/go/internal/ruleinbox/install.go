package ruleinbox

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/rulechain"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
)

const (
	CodeStale        = "stale"
	CodeInvalid      = "invalid"
	CodeRegex        = "regex"
	CodeKernel       = "kernel"
	CodeNotFound     = "not_found"
	CodeConflict     = "conflict"
	CodeNeedsTarget  = "needs-target"
	CodeApplied      = "applied"
	CodeReconcile    = "reconcile"
	CodeIO           = "io"
	CodeLocked       = "locked"
	CodePlanRequired = "plan-required"
	CodeWouldRevert  = "would_revert"
)

type Error struct {
	Code    string
	Msg     string
	RuleIDs []string
	NewerID string
}

func (e *Error) Error() string { return e.Code + ": " + e.Msg }

func errf(code, format string, a ...any) *Error {
	return &Error{Code: code, Msg: fmt.Sprintf(format, a...)}
}

type ReconcileSummary struct {
	Upserted       int      `json:"upserted"`
	Pruned         int      `json:"pruned"`
	Rejected       []string `json:"rejected"`
	RejectedKernel int      `json:"rejectedKernel"`
	RejectedAllow  int      `json:"rejectedAllow"`
	LiveCount      int      `json:"liveCount"`
	FileErrors     []string `json:"fileErrors"`
}

func summaryOfResult(r rulesync.Result) ReconcileSummary {
	s := ReconcileSummary{
		Upserted: r.Upserted, Pruned: len(r.Pruned),
		Rejected: r.Rejected, RejectedKernel: r.RejectedKernel,
		RejectedAllow: r.RejectedAllow, LiveCount: r.LiveCount, FileErrors: r.FileErrors,
	}
	if s.Rejected == nil {
		s.Rejected = []string{}
	}
	if s.FileErrors == nil {
		s.FileErrors = []string{}
	}
	return s
}

type InstallResult struct {
	InstallID  string           `json:"installId"`
	ProposalID string           `json:"proposalId"`
	Target     string           `json:"target"`
	RuleIDs    []string         `json:"ruleIds"`
	Reconcile  ReconcileSummary `json:"reconcile"`
}

type UndoResult struct {
	InstallID string           `json:"installId"`
	Target    string           `json:"target"`
	RuleIDs   []string         `json:"ruleIds"`
	Reconcile ReconcileSummary `json:"reconcile"`
}

const (
	stateFile        = "state.json"
	maxHistory       = 200
	maxDismissed     = 4096
	installIDRE      = `^[0-9A-Za-z-]{1,64}$`
	exactInstallIDRE = `^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{12}$`
)

var (
	installIDPattern      = regexp.MustCompile(installIDRE)
	exactInstallIDPattern = regexp.MustCompile(exactInstallIDRE)
)

type historyEntry struct {
	Action       string   `json:"action"`
	InstallID    string   `json:"installId"`
	ProposalID   string   `json:"proposalId"`
	Target       string   `json:"target"`
	RuleIDs      []string `json:"ruleIds"`
	At           int64    `json:"at"`
	PrevSha      *string  `json:"prevSha,omitempty"`
	WrittenSha   string   `json:"writtenSha,omitempty"`
	BatchID      string   `json:"batchId,omitempty"`
	BatchTargets int      `json:"batchTargets,omitempty"`
	HiddenIDs    []string `json:"hiddenIds,omitempty"`
}

type dismissBatch struct {
	At  int64    `json:"at"`
	IDs []string `json:"ids"`
}

type installedRec struct {
	At        int64    `json:"at"`
	Order     int64    `json:"order"`
	Target    string   `json:"target"`
	Source    string   `json:"source"`
	RuleIDs   []string `json:"ruleIds"`
	Hash      string   `json:"hash"`
	InstallID string   `json:"installId"`
	Covers    []string `json:"covers,omitempty"`
	Origin    string   `json:"origin,omitempty"`
}

type archiveMove struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type archiveBatch struct {
	At    int64         `json:"at"`
	Moves []archiveMove `json:"moves"`
	State string        `json:"state,omitempty"`
}

const archiveMoving = "moving"

const archivePartial = "partial"

type stateDoc struct {
	Dismissed      map[string]int64        `json:"dismissed"`
	DismissedBatch map[string]dismissBatch `json:"dismissedBatch,omitempty"`
	History        []historyEntry          `json:"history"`
	Installed      map[string]installedRec `json:"installed,omitempty"`
	Restored       map[string]int64        `json:"restored,omitempty"`
	Archived       map[string]archiveBatch `json:"archived,omitempty"`
	BackfilledAt   int64                   `json:"backfilledAt,omitempty"`
	Read           map[string]int64        `json:"read,omitempty"`
}

const (
	maxInstalled      = 8192
	maxRestored       = 4096
	maxArchiveBatches = 64
	maxCovers         = 500
)

var stateSaves atomic.Uint64

func loadState(dir string) stateDoc {
	st := stateDoc{}
	if data, err := os.ReadFile(filepath.Join(dir, stateFile)); err == nil {
		_ = json.Unmarshal(data, &st)
	}
	return normalizeState(st)
}

func loadStateStrict(dir string) (stateDoc, error) {
	st := stateDoc{}
	data, err := os.ReadFile(filepath.Join(dir, stateFile))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return normalizeState(st), nil
	case err != nil:
		return stateDoc{}, err
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return stateDoc{}, err
	}
	return normalizeState(st), nil
}

func loadStateForWrite(dir string) (stateDoc, *Error) {
	st, err := loadStateStrict(dir)
	if err != nil {
		return stateDoc{}, errf(CodeIO, "state.json cannot be read, nothing is written: %v", err)
	}
	return st, nil
}

func normalizeState(st stateDoc) stateDoc {
	if st.Dismissed == nil {
		st.Dismissed = map[string]int64{}
	}
	if st.DismissedBatch == nil {
		st.DismissedBatch = map[string]dismissBatch{}
	}
	if st.Installed == nil {
		st.Installed = map[string]installedRec{}
	}
	if st.Restored == nil {
		st.Restored = map[string]int64{}
	}
	if st.Archived == nil {
		st.Archived = map[string]archiveBatch{}
	}
	if st.Read == nil {
		st.Read = map[string]int64{}
	}
	return st
}

func capState(st *stateDoc) {
	capInstalled(st)
	if len(st.Restored) > maxRestored {
		st.Restored = newestDismissed(st.Restored, maxRestored)
	}
	capArchived(st)
	if len(st.Read) > maxRead {
		st.Read = newestDismissed(st.Read, maxRead)
	}
}

func capInstalled(st *stateDoc) {
	over := len(st.Installed) - maxInstalled
	if over <= 0 {
		return
	}
	live := liveRecordIDs(st.Installed)
	for _, id := range sortedRecordIDs(st.Installed) {
		if over == 0 {
			break
		}
		if !live[id] {
			delete(st.Installed, id)
			over--
		}
	}
}

func capArchived(st *stateDoc) {
	over := len(st.Archived) - maxArchiveBatches
	if over <= 0 {
		return
	}
	for _, id := range archivedByAge(st.Archived) {
		if over == 0 {
			break
		}
		if !batchHoldsFiles(st.Archived[id]) {
			delete(st.Archived, id)
			over--
		}
	}
}

func archivedByAge(batches map[string]archiveBatch) []string {
	ids := make([]string, 0, len(batches))
	for id := range batches {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := batches[ids[i]], batches[ids[j]]
		if a.At != b.At {
			return a.At < b.At
		}
		return ids[i] < ids[j]
	})
	return ids
}

func liveRecordIDs(recs map[string]installedRec) map[string]bool {
	best := map[string]string{}
	for id, rec := range recs {
		for _, r := range rec.RuleIDs {
			k := rec.Target + "\x00" + r
			if cur, ok := best[k]; !ok || newerRecord(recs, id, cur) {
				best[k] = id
			}
		}
	}
	live := make(map[string]bool, len(best))
	for _, id := range best {
		live[id] = true
	}
	return live
}

func newerRecord(recs map[string]installedRec, a, b string) bool {
	x, y := recs[a], recs[b]
	switch {
	case x.Order != y.Order:
		return x.Order > y.Order
	case x.At != y.At:
		return x.At > y.At
	}
	return a > b
}

func batchHoldsFiles(b archiveBatch) bool {
	for _, m := range b.Moves {
		if _, err := os.Lstat(m.To); err == nil {
			return true
		}
	}
	return false
}

func recordInstalled(st *stateDoc, p *Proposal, pl planned, target, installID string, at int64) {
	if p == nil {
		return
	}
	lines := make([]string, 0, len(pl.prop.Blocks))
	for _, b := range pl.prop.Blocks {
		lines = append(lines, ruleLines(b.NewText))
	}
	ids := append([]string(nil), pl.ruleIDs...)
	for _, d := range p.Dropped {
		ids = append(ids, d.RuleID)
	}
	covers := coversOf(p.ID)
	if len(covers) > maxCovers {
		covers = covers[:maxCovers]
	}
	st.Installed[p.ID] = installedRec{
		At: at, Order: p.ProposedAt, Target: target, Source: p.Source, RuleIDs: ids,
		Hash: shaHex([]byte(strings.Join(lines, "\n"))), InstallID: installID, Covers: covers,
	}
	delete(st.Restored, p.ID)
}

func dropInstalled(st *stateDoc, installID string) {
	for id, rec := range st.Installed {
		if rec.InstallID == installID {
			delete(st.Installed, id)
		}
	}
}

func saveState(dir string, st stateDoc) error {
	var dropped []historyEntry
	if len(st.History) > maxHistory {
		dropped = st.History[:len(st.History)-maxHistory]
		st.History = st.History[len(st.History)-maxHistory:]
	}
	if len(st.Dismissed) > maxDismissed {
		st.Dismissed = newestDismissed(st.Dismissed, maxDismissed)
	}
	st.DismissedBatch = liveBatches(st.DismissedBatch, st.Dismissed)
	capState(&st)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if err := allowrule.WriteFileAtomic(filepath.Join(dir, stateFile), data, 0o600); err != nil {
		return err
	}
	stateSaves.Add(1)
	pruneBackups(dir, dropped, st.History)
	return nil
}

func liveBatches(in map[string]dismissBatch, dismissed map[string]int64) map[string]dismissBatch {
	type kv struct {
		id string
		b  dismissBatch
	}
	keep := make([]kv, 0, len(in))
	for id, b := range in {
		for _, rid := range b.IDs {
			if _, ok := dismissed[rid]; ok {
				keep = append(keep, kv{id, b})
				break
			}
		}
	}
	if len(keep) == len(in) && len(keep) <= maxDismissBatches {
		return in
	}
	sort.Slice(keep, func(i, j int) bool {
		if keep[i].b.At != keep[j].b.At {
			return keep[i].b.At > keep[j].b.At
		}
		return keep[i].id < keep[j].id
	})
	if len(keep) > maxDismissBatches {
		keep = keep[:maxDismissBatches]
	}
	out := make(map[string]dismissBatch, len(keep))
	for _, e := range keep {
		out[e.id] = e.b
	}
	return out
}

func newestDismissed(m map[string]int64, n int) map[string]int64 {
	type kv struct {
		id string
		at int64
	}
	all := make([]kv, 0, len(m))
	for id, at := range m {
		all = append(all, kv{id, at})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].at != all[j].at {
			return all[i].at > all[j].at
		}
		return all[i].id < all[j].id
	})
	out := make(map[string]int64, n)
	for _, e := range all[:n] {
		out[e.id] = e.at
	}
	return out
}

func pruneBackups(dir string, dropped, kept []historyEntry) {
	if len(dropped) == 0 {
		return
	}
	live := map[string]bool{}
	for _, h := range kept {
		live[h.InstallID] = true
	}
	for _, h := range dropped {
		if live[h.InstallID] || !installIDPattern.MatchString(h.InstallID) {
			continue
		}
		_ = os.RemoveAll(filepath.Join(dir, "backups", h.InstallID))
	}
}

type meta struct {
	Target     string   `json:"target"`
	ProposalID string   `json:"proposalId"`
	PrevSha    *string  `json:"prevSha"`
	WrittenSha string   `json:"writtenSha"`
	At         int64    `json:"at"`
	RuleIDs    []string `json:"ruleIds"`
	UndoneAt   int64    `json:"undoneAt,omitempty"`
}

const (
	metaFile   = "meta.json"
	backupFile = "backup.rules"
)

func backupDir(cfg Config, installID string) string {
	return filepath.Join(cfg.StateDir, "backups", installID)
}

func newInstallID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return time.Now().UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(b[:])
}

func locate(cfg Config, id, sha string) (string, []byte, *Error) {
	if _, err := scanLocked(cfg); err != nil {
		return "", nil, errf(CodeIO, "%v", err)
	}
	return locateKnown(id, sha)
}

func locateKnown(id, sha string) (string, []byte, *Error) {
	path, ok := known[id]
	if !ok {
		return "", nil, errf(CodeNotFound, "unknown proposal %s", id)
	}
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return "", nil, errf(CodeNotFound, "staged file is gone: %s", path)
	}
	if fi.Size() > MaxFileBytes {
		return "", nil, errf(CodeInvalid, "file exceeds %d bytes", MaxFileBytes)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", nil, errf(CodeNotFound, "cannot read staged file: %v", err)
	}
	if shaHex(data) != sha || proposalID(path, data) != id {
		return "", nil, errf(CodeStale, "the staged file changed since the list was read")
	}
	return path, data, nil
}

func validateFull(target string, content []byte) *Error {
	return validateContent(target, content, false)
}

func validateContent(target string, content []byte, allowEmpty bool) *Error {
	bad, _, prs := rulechain.Diagnose(string(content), target)
	if len(bad) > 0 {
		code := CodeInvalid
		texts := make([]string, 0, len(bad))
		for _, e := range bad {
			texts = append(texts, e.Error())
			if e.Code == rulechain.CodeRegexQuantifiedAlt || e.Code == rulechain.CodeRegexRejected {
				code = CodeRegex
			}
		}
		return errf(code, "%s", strings.Join(texts, "; "))
	}
	if len(prs) == 0 && !allowEmpty {
		return errf(CodeInvalid, "the new file has no rule")
	}
	return validateKernelRules(prs)
}

func validateKernelRules(prs []rules.ParsedRule) *Error {
	for _, pr := range prs {
		if pr.Ambient {
			continue
		}
		groups, gerr := pr.GroupsJSON()
		if gerr != nil {
			return errf(CodeInvalid, "rule %q: %v", pr.ID, gerr)
		}
		r := db.Rule{ID: pr.ID, Decision: pr.Decision, Enabled: 1, Groups: groups}
		if !pr.Enabled {
			r.Enabled = 0
		}
		if reason := rulesync.RejectReason(r); reason != "" {
			return errf(CodeKernel, "rule %q: %s", pr.ID, reason)
		}
	}
	return nil
}

func Install(cfg Config, id, sha string) (InstallResult, error) {
	return InstallPinned(cfg, id, sha, "")
}

func InstallPinned(cfg Config, id, sha, planSHA string) (InstallResult, error) {
	return install(cfg, id, sha, planSHA, false, InstallOpts{})
}

func InstallStrict(cfg Config, id, sha, planSHA string) (InstallResult, error) {
	return install(cfg, id, sha, planSHA, true, InstallOpts{})
}

type InstallOpts struct {
	Target         string
	ConfirmRevert  bool
	RequirePending bool
	Precheck       func() error
}

func InstallStrictOpts(cfg Config, id, sha, planSHA string, o InstallOpts) (InstallResult, error) {
	return install(cfg, id, sha, planSHA, true, o)
}

func install(cfg Config, id, sha, planSHA string, requirePlan bool, o InstallOpts) (InstallResult, error) {
	mu.Lock()
	defer mu.Unlock()
	defer invalidate()
	path, content, row, gerr := installGate(cfg, id, sha, o)
	if gerr != nil {
		return InstallResult{}, gerr
	}
	unlock, lockErr := allowrule.LockFiles()
	if lockErr != nil {
		return InstallResult{}, errf(CodeLocked, "the rules file is locked by another process, try again")
	}
	defer unlock()
	pl, perr := installPlan(cfg, row, path, content, planSHA, requirePlan, o)
	if perr != nil {
		return InstallResult{}, perr
	}
	return installWrite(cfg, id, pl)
}

func installGate(cfg Config, id, sha string, o InstallOpts) (string, []byte, *Proposal, error) {
	path, content, lerr := installLocate(cfg, id, sha)
	if lerr != nil {
		return "", nil, nil, lerr
	}
	row := cachedProposal(id)
	if o.RequirePending && (row == nil || row.Status != StatusPending) {
		return "", nil, nil, errf(CodeStale, "the proposal is not pending any more")
	}
	if o.Precheck != nil {
		if err := o.Precheck(); err != nil {
			return "", nil, nil, err
		}
	}
	if _, e := loadStateForWrite(cfg.StateDir); e != nil {
		return "", nil, nil, e
	}
	if e := installRefusal(row, o); e != nil {
		return "", nil, nil, e
	}
	return path, content, row, nil
}

func installPlan(cfg Config, row *Proposal, path string, content []byte, planSHA string, requirePlan bool, o InstallOpts) (planned, *Error) {
	scope := newScopeIndex(listScope(cfg.ScopeDirs))
	pl, perr := planFor(cfg, scope, row, path, content, planSHA, o.Target, o.ConfirmRevert)
	if perr != nil {
		return planned{}, perr
	}
	if e := installCheckPlan(pl, planSHA, requirePlan); e != nil {
		return planned{}, e
	}
	return pl, nil
}

func installWrite(cfg Config, id string, pl planned) (InstallResult, error) {
	target := pl.prop.Target

	installID := newInstallID()
	m := meta{
		Target: target, ProposalID: id, WrittenSha: shaHex(pl.newContent),
		At: time.Now().UnixMilli(), RuleIDs: pl.ruleIDs,
	}
	a := &installAttempt{bdir: backupDir(cfg, installID)}
	defer a.cleanup()
	if e := a.apply(pl, target, &m); e != nil {
		return InstallResult{}, e
	}
	res, e := installReconcile(cfg, pl, target)
	if e != nil {
		return a.rollback(cfg, pl, target, e)
	}
	if e := installRecord(cfg, installID, id, target, pl, m); e != nil {
		return a.rollback(cfg, pl, target, e)
	}
	a.done = true
	return InstallResult{
		InstallID: installID, ProposalID: id, Target: target,
		RuleIDs: pl.ruleIDs, Reconcile: summaryOfResult(res),
	}, nil
}

func installRefusal(row *Proposal, o InstallOpts) *Error {
	if row != nil && row.Status == StatusDismissed {
		return errf(CodeStale, "the proposal was dismissed")
	}
	if e := supersededRefusal(row); e != nil {
		return e
	}
	if e := recordedRefusal(row); e != nil {
		return e
	}
	if e := replacedRefusal(row); e != nil {
		return e
	}
	if e := revertError(row); e != nil && !o.ConfirmRevert {
		return e
	}
	return nil
}

func (a *installAttempt) apply(pl planned, target string, m *meta) *Error {
	if err := os.MkdirAll(a.bdir, 0o700); err != nil {
		return errf(CodeIO, "cannot create the backup dir: %v", err)
	}
	if e := installBackup(pl, a.bdir, m); e != nil {
		return e
	}
	return installWriteTarget(target, pl.newContent)
}

func installLocate(cfg Config, id, sha string) (string, []byte, *Error) {
	if cfg.Reconcile == nil {
		return "", nil, errf(CodeReconcile, "no reconcile function")
	}
	path, content, lerr := locate(cfg, id, sha)
	if lerr != nil {
		return "", nil, lerr
	}
	if rulesync.TouchesFleetRootResolved(cfg.RulesDir) {
		return "", nil, errf(CodeInvalid, "the project rules dir touches the fleet rules root")
	}
	return path, content, nil
}

func installCheckPlan(pl planned, planSHA string, requirePlan bool) *Error {
	if e := planStatusError(pl); e != nil {
		return e
	}
	if requirePlan && planSHA == "" {
		return errf(CodePlanRequired, "the install body must carry the planSha of the proposal")
	}
	if planSHA != "" && planSHA != pl.prop.PlanSHA {
		return errf(CodeStale, "the target or the staged file changed since the list was read")
	}
	return validateFull(pl.prop.Target, pl.newContent)
}

type installAttempt struct {
	bdir       string
	done       bool
	keepBackup bool
}

func (a *installAttempt) cleanup() {
	if !a.done && !a.keepBackup {
		_ = os.RemoveAll(a.bdir)
	}
}

func (a *installAttempt) rollback(cfg Config, pl planned, target string, cause *Error) (InstallResult, error) {
	var rerr error
	if pl.exists {
		rerr = allowrule.WriteFileAtomic(target, pl.prevText, 0o644)
	} else {
		rerr = os.Remove(target)
	}
	_, _ = cfg.Reconcile()
	if rerr != nil {
		a.keepBackup = true
		cause.Msg += " (the restore also failed: " + rerr.Error() + ")"
	}
	return InstallResult{}, cause
}

func installBackup(pl planned, bdir string, m *meta) *Error {
	if pl.exists {
		prev := shaHex(pl.prevText)
		m.PrevSha = &prev
		if err := allowrule.WriteFileAtomic(filepath.Join(bdir, backupFile), pl.prevText, 0o600); err != nil {
			return errf(CodeIO, "cannot write the backup: %v", err)
		}
	}
	if err := writeMeta(bdir, *m); err != nil {
		return errf(CodeIO, "cannot write the backup record: %v", err)
	}
	return nil
}

func installWriteTarget(target string, content []byte) *Error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return errf(CodeIO, "cannot create the target dir: %v", err)
	}
	if err := allowrule.WriteFileAtomic(target, content, 0o644); err != nil {
		return errf(CodeIO, "cannot write %s: %v", target, err)
	}
	return nil
}

func installReconcile(cfg Config, pl planned, target string) (rulesync.Result, *Error) {
	res, err := cfg.Reconcile()
	if err != nil {
		return res, errf(CodeReconcile, "reconcile failed: %v", err)
	}
	if bad := rejectedFor(res, pl.ruleIDs); bad != "" {
		return res, errf(CodeKernel, "reconcile rejected a rule: %s", bad)
	}
	if bad := fileErrorFor(res, target); bad != "" {
		return res, errf(CodeInvalid, "reconcile skipped the target: %s", bad)
	}
	return res, nil
}

func installRecord(cfg Config, installID, id, target string, pl planned, m meta) *Error {
	st, le := loadStateForWrite(cfg.StateDir)
	if le != nil {
		return le
	}
	var hidden []string
	if p := entryByID(id); p != nil {
		hidden = p.dupIDs()
		hideDuplicates(&st, hidden, time.UnixMilli(m.At))
		recordInstalled(&st, p, pl, target, installID, m.At)
	}
	st.History = append(st.History, historyEntry{
		Action: "install", InstallID: installID, ProposalID: id,
		Target: target, RuleIDs: pl.ruleIDs, At: m.At,
		PrevSha: m.PrevSha, WrittenSha: m.WrittenSha, HiddenIDs: hidden,
	})
	if err := saveState(cfg.StateDir, st); err != nil {
		return errf(CodeIO, "cannot record the install: %v", err)
	}
	return nil
}

func rejectedFor(res rulesync.Result, ids []string) string {
	for _, reason := range res.Rejected {
		for _, id := range ids {
			if strings.HasPrefix(reason, id+":") {
				return reason
			}
		}
	}
	return ""
}

func fileErrorFor(res rulesync.Result, target string) string {
	for _, msg := range res.FileErrors {
		if strings.Contains(msg, target) {
			return msg
		}
	}
	return ""
}

func writeMeta(dir string, m meta) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return allowrule.WriteFileAtomic(filepath.Join(dir, metaFile), data, 0o600)
}

func Undo(cfg Config, installID string) (UndoResult, error) {
	mu.Lock()
	defer mu.Unlock()
	defer invalidate()
	if e := undoPrecheck(cfg, installID); e != nil {
		return UndoResult{}, e
	}
	unlock, lockErr := allowrule.LockFiles()
	if lockErr != nil {
		return UndoResult{}, errf(CodeLocked, "the rules file is locked by another process, try again")
	}
	defer unlock()
	bdir, m, e := undoRecord(cfg, installID)
	if e != nil {
		return UndoResult{}, e
	}
	cur, prev, e := undoRead(bdir, installID, m)
	if e != nil {
		return UndoResult{}, e
	}
	if e := undoRestore(m, prev); e != nil {
		return UndoResult{}, e
	}
	res, rerr := cfg.Reconcile()
	if rerr != nil {
		return undoPutBack(cfg, m, cur, errf(CodeReconcile, "reconcile failed: %v", rerr))
	}
	m.UndoneAt = time.Now().UnixMilli()
	if err := writeMeta(bdir, m); err != nil {
		return undoPutBack(cfg, m, cur, errf(CodeIO, "cannot record the undo: %v", err))
	}
	if e := undoRecordState(cfg, installID, m); e != nil {
		return UndoResult{}, e
	}
	return UndoResult{InstallID: installID, Target: m.Target, RuleIDs: m.RuleIDs, Reconcile: summaryOfResult(res)}, nil
}

func undoPrecheck(cfg Config, installID string) *Error {
	if cfg.Reconcile == nil {
		return errf(CodeReconcile, "no reconcile function")
	}
	if !exactInstallIDPattern.MatchString(installID) {
		return errf(CodeNotFound, "unknown install %q", installID)
	}
	_, e := loadStateForWrite(cfg.StateDir)
	return e
}

func undoRecord(cfg Config, installID string) (string, meta, *Error) {
	bdir := backupDir(cfg, installID)
	if filepath.Base(bdir) != installID {
		return "", meta{}, errf(CodeNotFound, "unknown install %q", installID)
	}
	raw, err := os.ReadFile(filepath.Join(bdir, metaFile))
	if err != nil {
		return "", meta{}, errf(CodeNotFound, "unknown install %q", installID)
	}
	var m meta
	if err := json.Unmarshal(raw, &m); err != nil || m.Target == "" {
		return "", meta{}, errf(CodeNotFound, "the record of install %q is damaged", installID)
	}
	if gerr := checkUndoRecord(cfg, installID, m); gerr != nil {
		return "", meta{}, gerr
	}
	if m.UndoneAt != 0 {
		return "", meta{}, errf(CodeConflict, "install %s was undone already", installID)
	}
	return bdir, m, nil
}

func undoRead(bdir, installID string, m meta) (cur, prev []byte, e *Error) {
	cur, err := os.ReadFile(m.Target)
	if err != nil || shaHex(cur) != m.WrittenSha {
		return nil, nil, errf(CodeConflict, "%s changed after the install", m.Target)
	}
	if m.PrevSha != nil {
		prev, err = os.ReadFile(filepath.Join(bdir, backupFile))
		if err != nil || shaHex(prev) != *m.PrevSha {
			return nil, nil, errf(CodeIO, "the backup of install %s is missing or damaged", installID)
		}
		if verr := validateContent(m.Target, prev, true); verr != nil {
			verr.Msg = "the backup of install " + installID + " fails validation, the target is untouched: " + verr.Msg
			return nil, nil, verr
		}
	}
	return cur, prev, nil
}

func undoRestore(m meta, prev []byte) *Error {
	var werr error
	if m.PrevSha != nil {
		werr = allowrule.WriteFileAtomic(m.Target, prev, 0o644)
	} else {
		werr = os.Remove(m.Target)
	}
	if werr != nil {
		return errf(CodeIO, "cannot restore %s: %v", m.Target, werr)
	}
	return nil
}

func undoPutBack(cfg Config, m meta, cur []byte, cause *Error) (UndoResult, error) {
	if berr := allowrule.WriteFileAtomic(m.Target, cur, 0o644); berr != nil {
		cause.Msg += " (the file could not be put back: " + berr.Error() + ")"
	}
	_, _ = cfg.Reconcile()
	return UndoResult{}, cause
}

func undoRecordState(cfg Config, installID string, m meta) *Error {
	st, le := loadStateForWrite(cfg.StateDir)
	if le != nil {
		return le
	}
	for i := range st.History {
		if h := &st.History[i]; h.Action == "install" && h.InstallID == installID {
			showHidden(&st, h)
		}
	}
	dropInstalled(&st, installID)
	st.History = append(st.History, historyEntry{
		Action: "undo", InstallID: installID, ProposalID: m.ProposalID,
		Target: m.Target, RuleIDs: m.RuleIDs, At: m.UndoneAt,
	})
	if err := saveState(cfg.StateDir, st); err != nil {
		return errf(CodeIO, "undo done, but state.json was not written: %v", err)
	}
	return nil
}

func checkUndoRecord(cfg Config, installID string, m meta) *Error {
	found, e := findInstallEntry(cfg, installID)
	if e != nil {
		return e
	}
	if !historyAgrees(found, m) {
		return errf(CodeConflict, "the backup record of install %s disagrees with the install history, no undo", installID)
	}
	return checkUndoTarget(cfg, installID, m)
}

func findInstallEntry(cfg Config, installID string) (*historyEntry, *Error) {
	var found *historyEntry
	st, le := loadStateForWrite(cfg.StateDir)
	if le != nil {
		return nil, le
	}
	for i := range st.History {
		h := &st.History[i]
		if h.Action != "install" || h.InstallID != installID {
			continue
		}
		if found != nil {
			return nil, errf(CodeConflict, "install %s is recorded twice in the history", installID)
		}
		found = h
	}
	if found == nil {
		return nil, errf(CodeConflict, "install %s is not in the install history, no undo", installID)
	}
	return found, nil
}

func historyAgrees(found *historyEntry, m meta) bool {
	return found.Target == m.Target && found.WrittenSha != "" && found.WrittenSha == m.WrittenSha &&
		samePrevSha(found.PrevSha, m.PrevSha)
}

func samePrevSha(a, b *string) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

func checkUndoTarget(cfg Config, installID string, m meta) *Error {
	if !strings.HasSuffix(m.Target, ".rules") || !filepath.IsAbs(m.Target) {
		return errf(CodeInvalid, "the target of install %s is not an absolute .rules path, no undo", installID)
	}
	if !underAny(filepath.Dir(m.Target), cfg.ScopeDirs) || !underAny(m.Target, cfg.ScopeDirs) {
		return errf(CodeInvalid, "the target of install %s is outside the rules scope, no undo", installID)
	}
	return nil
}

func dismissLocate(cfg Config, id, sha string) *Error {
	if sha != "" {
		if _, _, lerr := locate(cfg, id, sha); lerr != nil {
			return lerr
		}
		return dismissRefusal(cachedProposal(id))
	}
	all, err := scanLocked(cfg)
	if err != nil {
		return errf(CodeIO, "%v", err)
	}
	var found *Proposal
	for i := range all {
		if all[i].ID == id {
			found = &all[i]
		}
	}
	switch {
	case found == nil:
		return errf(CodeNotFound, "unknown proposal %s", id)
	case found.SHA != "" || found.Status != StatusInvalid:
		return errf(CodeStale, "an empty sha is valid only for a broken file")
	}
	return nil
}

func Dismiss(cfg Config, id, sha string) error {
	mu.Lock()
	defer mu.Unlock()
	defer invalidate()
	if e := dismissLocate(cfg, id, sha); e != nil {
		return e
	}
	st, le := loadStateForWrite(cfg.StateDir)
	if le != nil {
		return le
	}
	hideEntry(&st, id, time.Now())
	if err := saveState(cfg.StateDir, st); err != nil {
		return errf(CodeIO, "cannot write state.json: %v", err)
	}
	return nil
}
