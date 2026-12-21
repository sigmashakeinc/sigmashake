package fleetmanage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/fleetsig"
	"github.com/sigmashakeinc/ssg-go/internal/rulechain"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
	"github.com/sigmashakeinc/ssg-go/internal/synchash"
)

const (
	StateApplied       = "applied"
	StatePending       = "pending"
	StateFailed        = "failed"
	StateRolledBack    = "rolled_back"
	StateNoTrustAnchor = "no_trust_anchor"
	StateUnmanaged     = "unmanaged"
	StatePublisher     = "publisher"
)

const (
	rulesetKind       = "ruleset"
	keepVersions      = 2
	unmanagedKeep     = 7 * 24 * time.Hour
	failureRetryAfter = 10 * time.Minute
	maxLocalFileBytes = 2 * synchash.DigestMaxFileBytes
	activePointer     = "active"
)

var rulesetIDRe = regexp.MustCompile(`^rs_[A-Za-z0-9_-]{1,64}$`)

type rsDesired struct {
	RulesetID string `json:"ruleset_id"`
	Version   int    `json:"version"`
	Hash      string `json:"hash"`
	URL       string `json:"url"`
}

type rsApplied struct {
	RulesetID      string
	Version        int
	Hash           string
	AppliedAt      int64
	RuleCount      int
	RejectedAllow  int
	RejectedKernel int
	State          string
	ErrorCode      string
}

type rulesetReport struct {
	RulesetID      *string `json:"ruleset_id"`
	AppliedVersion int     `json:"applied_version,omitempty"`
	AppliedHash    *string `json:"applied_hash"`
	LocalHash      *string `json:"local_hash"`
	LocalHashError *string `json:"local_hash_error"`
	State          string  `json:"state"`
	ErrorCode      *string `json:"error_code"`
	AppliedAt      int64   `json:"applied_at,omitempty"`
	RuleCount      int     `json:"rule_count"`
	RejectedAllow  int     `json:"rejected_allow"`
	RejectedKernel int     `json:"rejected_kernel"`
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

type applyError struct{ code string }

func (e *applyError) Error() string { return e.code }

func fail(code string) error { return &applyError{code: code} }

type rulesetManifest struct {
	RulesetID   string `json:"ruleset_id"`
	Version     int    `json:"version"`
	RulesetHash string `json:"ruleset_hash"`
	Files       []struct {
		Path   string `json:"path"`
		SHA256 string `json:"sha256"`
		Size   int    `json:"size"`
	} `json:"files"`
}

type rulesetReconciler struct {
	mu         sync.Mutex
	fallbackMu sync.Mutex
	env        *Env
	st         rsApplied
	desired    *rsDesired
	failedKey  string
	failedAt   time.Time
	now        func() time.Time
}

func newRulesetReconciler() *rulesetReconciler {
	return &rulesetReconciler{now: time.Now, st: rsApplied{State: StateUnmanaged}}
}

func init() { Register(newRulesetReconciler()) }

func NewRulesetReconciler() Reconciler { return newRulesetReconciler() }

func (r *rulesetReconciler) Kind() string { return rulesetKind }

func (r *rulesetReconciler) Start(_ context.Context, env *Env) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.env = env
	st, err := LoadState(env.StateDir)
	if err != nil {
		env.logf("manage: ruleset: state file ignored: %v", err)
	}
	r.restore(st.Report(rulesetKind))
	r.sweepStaging()
	r.sweepStale()
}

func (r *rulesetReconciler) restore(raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var rep rulesetReport
	if json.Unmarshal(raw, &rep) != nil {
		return
	}
	switch rep.State {
	case StateApplied, StatePending, StateFailed, StateRolledBack, StateNoTrustAnchor, StateUnmanaged:
	default:
		return
	}
	r.st = rsApplied{
		RulesetID: deref(rep.RulesetID), Version: rep.AppliedVersion, Hash: deref(rep.AppliedHash),
		AppliedAt: rep.AppliedAt, RuleCount: rep.RuleCount, RejectedAllow: rep.RejectedAllow,
		RejectedKernel: rep.RejectedKernel, State: rep.State, ErrorCode: deref(rep.ErrorCode),
	}
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (r *rulesetReconciler) Report() json.RawMessage {
	r.mu.Lock()
	env := r.env
	st := r.st
	r.mu.Unlock()

	rep := rulesetReport{
		RulesetID: strPtr(st.RulesetID), AppliedVersion: st.Version, AppliedHash: strPtr(st.Hash),
		State: st.State, ErrorCode: strPtr(st.ErrorCode), AppliedAt: st.AppliedAt,
		RuleCount: st.RuleCount, RejectedAllow: st.RejectedAllow, RejectedKernel: st.RejectedKernel,
	}
	if rep.State == "" {
		rep.State = StateUnmanaged
	}
	if env != nil {
		hash, errCode := localRulesHash(env.StateDir)
		rep.LocalHash, rep.LocalHashError = strPtr(hash), strPtr(errCode)
		if fc, err := ReadFleetConfig(env.StateDir); err == nil && fc.Publisher != nil &&
			fc.Publisher.Enabled && fc.Publisher.RulesetID != "" {
			rep.State = StatePublisher
			rep.RulesetID = strPtr(fc.Publisher.RulesetID)
			rep.AppliedHash = rep.LocalHash
		}
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		return nil
	}
	return raw
}

func (r *rulesetReconciler) Reconcile(ctx context.Context, env *Env, desired json.RawMessage) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.env = env
	if isJSONNull(desired) {
		r.desired = nil
		return r.prune(env)
	}
	var d rsDesired
	if err := json.Unmarshal(desired, &d); err != nil || !rulesetIDRe.MatchString(d.RulesetID) ||
		d.Version < 1 || !strings.HasPrefix(d.Hash, "ssg-sync-source-v1-sha256:") {
		r.setFailure("bad_desired", "")
		return fail("bad_desired")
	}
	r.desired = &d
	return r.apply(ctx, env, d, false)
}

func (r *rulesetReconciler) ForceResync(ctx context.Context, env *Env) (string, int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.env = env
	if r.desired == nil {
		return r.st.Hash, r.st.Version, fail("no_desired_ruleset")
	}
	err := r.apply(ctx, env, *r.desired, true)
	return r.st.Hash, r.st.Version, err
}

func isJSONNull(raw json.RawMessage) bool {
	return len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null"
}

func (r *rulesetReconciler) setFailure(code, key string) {
	r.st.State = StateFailed
	r.st.ErrorCode = code
	r.failedKey = key
	r.failedAt = r.now()
}

func (r *rulesetReconciler) applyLock(env *Env) *sync.Mutex {
	if env.ApplyMu != nil {
		return env.ApplyMu
	}
	return &r.fallbackMu
}

func (r *rulesetReconciler) apply(ctx context.Context, env *Env, d rsDesired, force bool) error {
	key := fmt.Sprintf("%s@%d@%s", d.RulesetID, d.Version, d.Hash)
	if err := r.applyGuard(env); err != nil {
		return err
	}
	if r.applyAlready(d, force) || (!force && r.applyRecentFailure(key)) {
		return nil
	}
	if r.applyIsReplay(d) {
		r.setFailure("replay_refused", key)
		return fail("replay_refused")
	}

	files, code := r.fetchVerified(ctx, env, d, force)
	if code != "" {
		return r.applyFetchFailed(key, code)
	}

	staged, serr := r.stage(d, files)
	if serr != nil {
		r.setFailure(serr.Error(), key)
		return serr
	}
	sw, err := r.applySwap(env, d, staged.dir, key)
	if err != nil {
		return err
	}
	if err := r.applyHealth(env, sw, key); err != nil {
		return err
	}
	sw.finish()
	r.st = rsApplied{
		RulesetID: d.RulesetID, Version: d.Version, Hash: d.Hash, AppliedAt: r.now().UnixMilli(),
		RuleCount: staged.rules, RejectedAllow: staged.rejAllow, RejectedKernel: staged.rejKernel, State: StateApplied,
	}
	r.failedKey = ""
	r.pruneVersions(d.RulesetID)
	env.logf("manage: ruleset %s v%d applied (%d rules, %d allow rejected, %d kernel rejected, %d reserved id rejected)",
		d.RulesetID, d.Version, staged.rules, staged.rejAllow, staged.rejKernel, staged.rejReserved)
	return nil
}

func (r *rulesetReconciler) applyGuard(env *Env) error {
	switch {
	case env.DB == nil:
		r.setFailure("db_unavailable", "")
		return fail("db_unavailable")
	case env.HTTP == nil:
		r.setFailure("no_client", "")
		return fail("no_client")
	case env.Trust == nil || len(env.Trust.Kids()) == 0:
		r.st.State = StateNoTrustAnchor
		r.st.ErrorCode = fleetsig.CodeNoTrustAnchor
		return fail(fleetsig.CodeNoTrustAnchor)
	}
	return nil
}

func (r *rulesetReconciler) applyAlready(d rsDesired, force bool) bool {
	pointerOK := readPointers()[d.RulesetID] == "v"+strconv.Itoa(d.Version) &&
		isDirNoLink(versionDir(d.RulesetID, d.Version))
	sameApplied := r.st.RulesetID == d.RulesetID && r.st.Version == d.Version && r.st.Hash == d.Hash && pointerOK
	if force || !sameApplied {
		return false
	}
	if r.st.State != StateApplied {
		r.st.State, r.st.ErrorCode = StateApplied, ""
	}
	return true
}

func (r *rulesetReconciler) applyRecentFailure(key string) bool {
	return r.failedKey == key && r.now().Sub(r.failedAt) < failureRetryAfter
}

func (r *rulesetReconciler) applyIsReplay(d rsDesired) bool {
	if r.st.RulesetID != d.RulesetID || r.st.Version <= 0 {
		return false
	}
	return d.Version < r.st.Version || (d.Version == r.st.Version && d.Hash != r.st.Hash)
}

func (r *rulesetReconciler) applyFetchFailed(key, code string) error {
	if code == "version_superseded" || code == "fetch_failed" {
		r.st.State, r.st.ErrorCode = StatePending, code
		r.failedKey, r.failedAt = key, r.now()
	} else {
		r.setFailure(code, key)
	}
	return fail(code)
}

func (r *rulesetReconciler) applySwap(env *Env, d rsDesired, stagedDir, key string) (*swapRecord, error) {
	mu := r.applyLock(env)
	mu.Lock()
	sw, perr := r.place(d, stagedDir)
	if perr == nil {
		perr = swapPointers(d.RulesetID, d.Version)
	}
	var rerr error
	if perr == nil {
		_, rerr = reconcileFleet(env)
	}
	mu.Unlock()
	if perr == nil && rerr == nil {
		return sw, nil
	}
	code := "pointer_failed"
	if perr == nil {
		code = "reconcile_failed"
	} else if _, isApply := perr.(*applyError); isApply {
		code = perr.Error()
	}
	if sw != nil {
		r.rollback(env, sw)
	}
	_ = os.RemoveAll(stagedDir)
	r.st.State, r.st.ErrorCode = StateRolledBack, code
	if sw == nil {
		r.st.State = StateFailed
	}
	r.failedKey, r.failedAt = key, r.now()
	return nil, fail(code)
}

func (r *rulesetReconciler) applyHealth(env *Env, sw *swapRecord, key string) error {
	if env.Reload != nil {
		env.Reload()
	}
	if code := healthCheck(env); code != "" {
		r.rollback(env, sw)
		r.st.State, r.st.ErrorCode = StateRolledBack, code
		r.failedKey, r.failedAt = key, r.now()
		return fail(code)
	}
	return nil
}

func (r *rulesetReconciler) fetchVerified(ctx context.Context, env *Env, d rsDesired, force bool) (map[string][]byte, string) {
	body, code := r.fetchVerifiedGet(ctx, env, d)
	if code != "" {
		return nil, code
	}
	var doc struct {
		Envelope fleetsig.Envelope `json:"envelope"`
		Files    map[string]string `json:"files"`
	}
	if json.Unmarshal(body, &doc) != nil || doc.Envelope.Envelope == "" {
		return nil, fleetsig.CodeNoEnvelope
	}
	m, code := r.fetchVerifiedManifest(env, d, force, doc.Envelope)
	if code != "" {
		return nil, code
	}
	norm, code := fetchVerifiedFiles(m, doc.Files)
	if code != "" {
		return nil, code
	}
	if code := fetchVerifiedDigest(norm, m, d); code != "" {
		return nil, code
	}
	return norm, ""
}

func (r *rulesetReconciler) fetchVerifiedGet(ctx context.Context, env *Env, d rsDesired) ([]byte, string) {
	path := fmt.Sprintf("/api/v1/agents/rulesets/%s/versions/%d", d.RulesetID, d.Version)
	status, body, _, err := env.HTTP.GetJSON(ctx, path, "")
	if err != nil {
		return nil, "fetch_failed"
	}
	switch {
	case status == 410:
		return nil, "version_superseded"
	case status == 404:
		return nil, "not_found"
	case status == 401 || status == 403:
		return nil, "unauthorized"
	case status != 200:
		return nil, "fetch_failed"
	}
	return body, ""
}

func (r *rulesetReconciler) fetchVerifiedManifest(env *Env, d rsDesired, force bool, envelope fleetsig.Envelope) (rulesetManifest, string) {
	var m rulesetManifest
	agentID, orgID := env.Identity()
	payload, verr := env.Trust.Verify(envelope, fleetsig.Expect{
		Kind: fleetsig.KindRulesetManifest, OrgID: orgID, AgentID: agentID, Now: r.now(),
		RulesetID: d.RulesetID, Version: d.Version, AllowSameVersion: force,
	})
	if verr != nil {
		if c := fleetsig.CodeOf(verr); c != "" {
			return m, c
		}
		return m, fleetsig.CodeBadEnvelope
	}
	if json.Unmarshal(payload, &m) != nil || m.RulesetID != d.RulesetID || m.Version != d.Version {
		return m, fleetsig.CodeBadEnvelope
	}
	if m.RulesetHash != d.Hash {
		return m, "hash_mismatch"
	}
	return m, ""
}

func fetchVerifiedFiles(m rulesetManifest, docFiles map[string]string) (map[string][]byte, string) {
	if len(m.Files) == 0 || len(m.Files) != len(docFiles) {
		return nil, "path_mismatch"
	}
	norm := make(map[string][]byte, len(docFiles))
	for _, f := range m.Files {
		text, ok := docFiles[f.Path]
		if !ok || f.Path == "autopilot.rules" {
			return nil, "path_mismatch"
		}
		if _, dup := norm[f.Path]; dup {
			return nil, "path_mismatch"
		}
		n := bytes.ReplaceAll([]byte(text), []byte("\r\n"), []byte("\n"))
		sum := sha256.Sum256(n)
		if hex.EncodeToString(sum[:]) != strings.ToLower(f.SHA256) || len(n) != f.Size {
			return nil, "file_mismatch"
		}
		norm[f.Path] = n
	}
	return norm, ""
}

func fetchVerifiedDigest(norm map[string][]byte, m rulesetManifest, d rsDesired) string {
	list := make([]synchash.File, 0, len(norm))
	for p, c := range norm {
		list = append(list, synchash.File{Path: p, Content: c})
	}
	got, derr := synchash.DigestFiles(list)
	if derr != nil {
		return digestErrorCode(derr)
	}
	if got != m.RulesetHash || got != d.Hash {
		return "hash_mismatch"
	}
	return ""
}

func digestErrorCode(err error) string {
	var se *synchash.Error
	if errors.As(err, &se) {
		switch se.Code {
		case synchash.CodeInvalidSyntax, synchash.CodeDuplicateID, synchash.CodeEmptyCorpus:
			return "parse_error"
		case synchash.CodeInvalidPath, synchash.CodeDuplicatePath:
			return "bad_path"
		case synchash.CodeInvalidUTF8:
			return "invalid_utf8"
		case synchash.CodeSizeLimit:
			return "size_limit"
		}
	}
	return "invalid_ruleset"
}

type swapRecord struct {
	before     map[string]string
	verDir     string
	oldDir     string
	createdNew bool
}

func (s *swapRecord) finish() {
	if s.oldDir != "" {
		_ = os.RemoveAll(s.oldDir)
	}
}

func (s *swapRecord) undoDirs() {
	switch {
	case s.oldDir != "":
		_ = os.RemoveAll(s.verDir)
		_ = os.Rename(s.oldDir, s.verDir)
	case s.createdNew:
		_ = os.RemoveAll(s.verDir)
	}
}

func fleetRoot() string { return rulesync.FleetRulesRoot() }

func rulesetDir(id string) string { return filepath.Join(fleetRoot(), id) }

func versionDir(id string, version int) string {
	return filepath.Join(rulesetDir(id), "v"+strconv.Itoa(version))
}

func isDirNoLink(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.IsDir()
}

func readPointers() map[string]string {
	out := map[string]string{}
	entries, err := os.ReadDir(fleetRoot())
	if err != nil {
		return out
	}
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "rs_") {
			continue
		}
		p := filepath.Join(fleetRoot(), e.Name(), activePointer)
		if fi, err := os.Lstat(p); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		raw, err := os.ReadFile(p)
		if err != nil || len(raw) > 256 {
			continue
		}
		out[e.Name()] = strings.TrimSpace(strings.SplitN(string(raw), "\n", 2)[0])
	}
	return out
}

type stagedSet struct {
	dir                        string
	rules, rejAllow, rejKernel int
	rejReserved                int
}

func (r *rulesetReconciler) stage(d rsDesired, files map[string][]byte) (*stagedSet, error) {
	rsDir := rulesetDir(d.RulesetID)
	tmp := versionDir(d.RulesetID, d.Version) + ".tmp"
	if err := os.MkdirAll(rsDir, 0o700); err != nil {
		return nil, fail("write_failed")
	}
	_ = os.RemoveAll(tmp)
	if err := os.Mkdir(tmp, 0o700); err != nil {
		return nil, fail("write_failed")
	}
	out := &stagedSet{dir: tmp}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	if err := stageWrite(tmp, files, paths); err != nil {
		_ = os.RemoveAll(tmp)
		return nil, err
	}
	total, err := stageParse(tmp, paths, out)
	if err != nil {
		_ = os.RemoveAll(tmp)
		return nil, err
	}
	out.rules = total - out.rejAllow - out.rejKernel - out.rejReserved
	return out, nil
}

func stageWrite(tmp string, files map[string][]byte, paths []string) error {
	for _, p := range paths {
		dst := filepath.Join(tmp, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return fail("write_failed")
		}
		if err := writeNewFile(dst, files[p]); err != nil {
			return fail("write_failed")
		}
	}
	return nil
}

func stageParse(tmp string, paths []string, out *stagedSet) (int, error) {
	total := 0
	for _, p := range paths {
		dst := filepath.Join(tmp, filepath.FromSlash(p))
		raw, err := os.ReadFile(dst)
		if err != nil {
			return 0, fail("write_failed")
		}
		bad, _, parsed := rulechain.Diagnose(string(raw), dst)
		for _, be := range bad {
			if be.Code != rulechain.CodeReservedID {
				return 0, fail("parse_error")
			}
		}
		n, terr := out.tally(parsed)
		if terr != nil {
			return 0, fail("parse_error")
		}
		total += n
	}
	return total, nil
}

func (s *stagedSet) tally(parsed []rules.ParsedRule) (int, error) {
	total := 0
	for _, pr := range parsed {
		if pr.Ambient {
			continue
		}
		total++
		enabled := 0
		if pr.Enabled {
			enabled = 1
		}
		groups, gerr := pr.GroupsJSON()
		if gerr != nil {
			return 0, gerr
		}
		reason := rulesync.RejectReason(db.Rule{ID: pr.ID, Decision: pr.Decision, Enabled: enabled, Groups: groups})
		switch {
		case strings.Contains(reason, "sealed kernel rule"):
			s.rejKernel++
		case reason == rulesync.BuiltinIDReason:
			s.rejReserved++
		case reason != "":
			s.rejAllow++
		}
	}
	return total, nil
}

func (r *rulesetReconciler) place(d rsDesired, tmp string) (*swapRecord, error) {
	rsDir := rulesetDir(d.RulesetID)
	verDir := versionDir(d.RulesetID, d.Version)
	sw := &swapRecord{before: readPointers(), verDir: verDir}
	if isDirNoLink(verDir) {
		if got, code := dirDigest(verDir); code == "" && got == d.Hash {
			_ = os.RemoveAll(tmp)
			return sw, nil
		}
		old := verDir + ".old"
		_ = os.RemoveAll(old)
		if err := os.Rename(verDir, old); err != nil {
			return nil, fail("write_failed")
		}
		sw.oldDir = old
	} else {
		_ = os.RemoveAll(verDir)
		sw.createdNew = true
	}
	if err := os.Rename(tmp, verDir); err != nil {
		sw.undoDirs()
		return nil, fail("write_failed")
	}
	syncDir(rsDir)
	return sw, nil
}

func writeNewFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}

func swapPointers(id string, version int) error {
	if err := writeFileAtomic(filepath.Join(rulesetDir(id), activePointer),
		[]byte("v"+strconv.Itoa(version)+"\n"), 0o700); err != nil {
		return err
	}
	for other := range readPointers() {
		if other != id {
			if err := os.Remove(filepath.Join(rulesetDir(other), activePointer)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

func restorePointers(before map[string]string) {
	for id := range readPointers() {
		if _, had := before[id]; !had {
			_ = os.Remove(filepath.Join(rulesetDir(id), activePointer))
		}
	}
	for id, line := range before {
		if !rulesetIDRe.MatchString(id) || line == "" {
			continue
		}
		_ = writeFileAtomic(filepath.Join(rulesetDir(id), activePointer), []byte(line+"\n"), 0o700)
	}
}

func reconcileFleet(env *Env) (rulesync.Result, error) {
	return rulesync.ReconcileScoped(env.DB, rulesync.DefaultLoadDirs(), rulesync.DefaultPruneScope(), rulesync.Options{})
}

func (r *rulesetReconciler) rollback(env *Env, sw *swapRecord) {
	mu := r.applyLock(env)
	mu.Lock()
	sw.undoDirs()
	restorePointers(sw.before)
	_, err := reconcileFleet(env)
	mu.Unlock()
	if err != nil {
		env.logf("manage: ruleset rollback: reconcile failed: %v", err)
	}
	if env.Reload != nil {
		env.Reload()
	}
	env.logf("manage: ruleset change rolled back")
}

func healthCheck(env *Env) string {
	rows, err := env.DB.ListRules(context.Background())
	if err != nil {
		return "health_failed"
	}
	byID := make(map[string]db.Rule, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}
	kernel, kerr := rulesync.KernelDBRules()
	if kerr != nil {
		return "health_failed"
	}
	for _, want := range kernel {
		row, ok := byID[want.ID]
		if !ok || row.Enabled == 0 || !strings.EqualFold(row.Decision, want.Decision) {
			return "kernel_missing"
		}
	}
	if env.Probe == nil {
		return "probe_unavailable"
	}
	if err := env.Probe(); err != nil {
		return "probe_failed"
	}
	return ""
}

func (r *rulesetReconciler) prune(env *Env) error {
	pointers := readPointers()
	if len(pointers) == 0 && r.st.State == StateUnmanaged {
		r.sweepStale()
		return nil
	}
	if env.DB == nil {
		r.setFailure("db_unavailable", "")
		return fail("db_unavailable")
	}
	mu := r.applyLock(env)
	mu.Lock()
	for id := range pointers {
		_ = os.Remove(filepath.Join(rulesetDir(id), activePointer))
	}
	_, err := reconcileFleet(env)
	mu.Unlock()
	if err != nil {
		restorePointers(pointers)
		r.setFailure("reconcile_failed", "")
		return fail("reconcile_failed")
	}
	if env.Reload != nil {
		env.Reload()
	}
	r.st = rsApplied{State: StateUnmanaged}
	r.failedKey = ""
	now := r.now()
	for id := range pointers {
		_ = os.Chtimes(rulesetDir(id), now, now)
	}
	r.sweepStale()
	env.logf("manage: the fleet ruleset was removed by the server")
	return nil
}

type pruneVersionsEntry struct {
	n    int
	name string
}

func pruneVersionsScan(id string, entries []os.DirEntry) []pruneVersionsEntry {
	var vers []pruneVersionsEntry
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() {
			continue
		}
		if strings.HasSuffix(name, ".old") || strings.HasSuffix(name, ".tmp") {
			_ = os.RemoveAll(filepath.Join(rulesetDir(id), name))
			continue
		}
		if len(name) > 1 && name[0] == 'v' {
			if n, err := strconv.Atoi(name[1:]); err == nil {
				vers = append(vers, pruneVersionsEntry{n: n, name: name})
			}
		}
	}
	return vers
}

func (r *rulesetReconciler) pruneVersions(id string) {
	entries, err := os.ReadDir(rulesetDir(id))
	if err != nil {
		return
	}
	vers := pruneVersionsScan(id, entries)
	sort.Slice(vers, func(i, j int) bool { return vers[i].n > vers[j].n })
	active := readPointers()[id]
	for i, v := range vers {
		if i < keepVersions || v.name == active {
			continue
		}
		_ = os.RemoveAll(filepath.Join(rulesetDir(id), v.name))
	}
}

func (r *rulesetReconciler) sweepStaging() {
	entries, err := os.ReadDir(fleetRoot())
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), "rs_") {
			r.pruneVersions(e.Name())
		}
	}
}

func (r *rulesetReconciler) sweepStale() {
	entries, err := os.ReadDir(fleetRoot())
	if err != nil {
		return
	}
	pointers := readPointers()
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "rs_") {
			continue
		}
		if _, active := pointers[e.Name()]; active {
			continue
		}
		fi, err := e.Info()
		if err != nil || r.now().Sub(fi.ModTime()) < unmanagedKeep {
			continue
		}
		_ = os.RemoveAll(filepath.Join(fleetRoot(), e.Name()))
	}
}

func localRulesHash(stateDir string) (hash, errCode string) {
	dir := rulesync.ProjectRulesDir()
	if fc, err := ReadFleetConfig(stateDir); err != nil {
		return "", "fleet_config_invalid"
	} else if fc.LocalRulesDir != "" {
		if !filepath.IsAbs(fc.LocalRulesDir) {
			return "", "bad_local_rules_dir"
		}
		dir = fc.LocalRulesDir
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", "bad_local_rules_dir"
	}
	root, _ := filepath.Abs(fleetRoot())
	if abs == root || strings.HasPrefix(abs, root+string(filepath.Separator)) ||
		strings.HasPrefix(root, abs+string(filepath.Separator)) {
		return "", "local_dir_in_fleet_root"
	}
	return dirDigest(abs)
}

func dirDigest(dir string) (hash, errCode string) {
	files, err := collectRuleFiles(dir)
	if err != nil {
		return "", rulesErrCode(err)
	}
	h, derr := synchash.DigestFiles(files)
	if derr != nil {
		return "", rulesErrCode(derr)
	}
	return h, ""
}

type localError struct{ code string }

func (e *localError) Error() string { return e.code }

func rulesErrCode(err error) string {
	var se *synchash.Error
	var le *localError
	switch {
	case errors.As(err, &se):
		return string(se.Code)
	case errors.As(err, &le):
		return le.code
	case errors.Is(err, fs.ErrNotExist):
		return "missing_dir"
	}
	return "unreadable"
}

func collectRuleFiles(dir string) ([]synchash.File, error) {
	fi, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, &localError{"not_a_directory"}
	}
	var files []synchash.File
	werr := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return collectRuleVisit(dir, path, d, &files)
	})
	if werr != nil {
		return nil, werr
	}
	return files, nil
}

func collectRuleVisit(dir, path string, d fs.DirEntry, files *[]synchash.File) error {
	if d.IsDir() || !d.Type().IsRegular() || !strings.HasSuffix(d.Name(), ".rules") {
		return nil
	}
	if len(*files) >= synchash.DigestMaxFiles {
		return &localError{string(synchash.CodeSizeLimit)}
	}
	info, err := d.Info()
	if err != nil {
		return err
	}
	if info.Size() > maxLocalFileBytes {
		return &localError{string(synchash.CodeSizeLimit)}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return err
	}
	*files = append(*files, synchash.File{Path: filepath.ToSlash(rel), Content: raw})
	return nil
}
