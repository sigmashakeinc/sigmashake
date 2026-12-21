package fleetmanage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/fleetsig"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
)

const (
	policyKind           = "policy_bundle"
	policyPath           = "/api/v1/agents/policy"
	policyDirName        = "_policy"
	policyBundleFile     = "bundle" + rulesync.CompiledBundleSuffix
	legacyBundleName     = "fleet-bundle.json"
	legacyBundleMetaName = "fleet-bundle-meta.json"
)

var policyIDRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)

type polDesired struct {
	ID          string `json:"id"`
	ContentHash string `json:"content_hash"`
	URL         string `json:"url"`
}

type polPayload struct {
	ID            string          `json:"id"`
	OrgID         string          `json:"org_id"`
	TeamID        *string         `json:"team_id"`
	ContentHash   string          `json:"content_hash"`
	CreatedAt     *int64          `json:"created_at"`
	CompiledRules json.RawMessage `json:"compiled_rules"`
}

type polReport struct {
	ID            *string `json:"id"`
	ContentHash   *string `json:"content_hash"`
	State         string  `json:"state"`
	ErrorCode     *string `json:"error_code"`
	RuleCount     int     `json:"rule_count"`
	RejectedAllow int     `json:"rejected_allow"`
	TeamID        *string `json:"team_id,omitempty"`
	CreatedAt     int64   `json:"created_at,omitempty"`
}

type policyReconciler struct {
	mu         sync.Mutex
	fallbackMu sync.Mutex
	env        *Env
	now        func() time.Time

	st struct {
		id, hash      string
		teamID        string
		createdAt     int64
		ruleCount     int
		rejectedAllow int
		state         string
		errorCode     string
	}
	failedKey string
	failedAt  time.Time
	probedAt  time.Time
}

func newPolicyReconciler() *policyReconciler {
	r := &policyReconciler{now: time.Now}
	r.st.state = StateUnmanaged
	return r
}

func init() { Register(newPolicyReconciler()) }

func NewPolicyReconciler() Reconciler { return newPolicyReconciler() }

func (r *policyReconciler) Kind() string { return policyKind }

func (r *policyReconciler) Start(_ context.Context, env *Env) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.env = env
	st, err := LoadState(env.StateDir)
	if err != nil {
		env.logf("manage: policy_bundle: state file ignored: %v", err)
	}
	r.restore(st.Report(policyKind))
}

func (r *policyReconciler) restore(raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var rep polReport
	if json.Unmarshal(raw, &rep) != nil {
		return
	}
	switch rep.State {
	case StateApplied, StateFailed, StateUnmanaged, StateNoTrustAnchor:
	default:
		return
	}
	r.st.id, r.st.hash = deref(rep.ID), deref(rep.ContentHash)
	r.st.teamID, r.st.createdAt = deref(rep.TeamID), rep.CreatedAt
	r.st.ruleCount, r.st.rejectedAllow = rep.RuleCount, rep.RejectedAllow
	r.st.state, r.st.errorCode = rep.State, deref(rep.ErrorCode)
}

func (r *policyReconciler) Report() json.RawMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	rep := polReport{
		ID: strPtr(r.st.id), ContentHash: strPtr(r.st.hash), State: r.st.state,
		ErrorCode: strPtr(r.st.errorCode), RuleCount: r.st.ruleCount,
		RejectedAllow: r.st.rejectedAllow, TeamID: strPtr(r.st.teamID), CreatedAt: r.st.createdAt,
	}
	if rep.State == "" {
		rep.State = StateUnmanaged
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		return nil
	}
	return raw
}

func (r *policyReconciler) applyLock(env *Env) *sync.Mutex {
	if env.ApplyMu != nil {
		return env.ApplyMu
	}
	return &r.fallbackMu
}

func (r *policyReconciler) failWith(code, key string) error {
	r.st.state, r.st.errorCode = StateFailed, code
	r.failedKey, r.failedAt = key, r.now()
	return fail(code)
}

func policyRoot() string { return filepath.Join(fleetRoot(), policyDirName) }

func policyBundleDir(id string) string { return filepath.Join(policyRoot(), id) }

func policyPointerPath() string { return filepath.Join(policyRoot(), activePointer) }

func readPolicyPointer() string {
	p := policyPointerPath()
	if fi, err := os.Lstat(p); err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	raw, err := os.ReadFile(p)
	if err != nil || len(raw) > 256 {
		return ""
	}
	return strings.TrimSpace(strings.SplitN(string(raw), "\n", 2)[0])
}

func (r *policyReconciler) Reconcile(ctx context.Context, env *Env, desired json.RawMessage) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.env = env
	return r.reconcile(ctx, env, desired)
}

func (r *policyReconciler) ProbePublisher(ctx context.Context, env *Env) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if env == nil || env.HTTP == nil || r.now().Sub(r.probedAt) < publisherProbeEvery {
		return
	}
	r.probedAt = r.now()
	etag := ""
	if r.st.state == StateApplied && r.st.hash != "" {
		etag = r.st.hash
	}
	status, body, hdr, err := env.HTTP.GetJSONHeader(ctx, policyPath, etag)
	if err != nil {
		return
	}
	applyPublisherSignal(env, readPublisherSignal(status, hdr, body))
}

func (r *policyReconciler) reconcile(ctx context.Context, env *Env, desired json.RawMessage) error {
	if isJSONNull(desired) {
		return nil
	}
	d, valid := reconcileParseDesired(desired)
	if !valid {
		return r.failWith("bad_desired", "")
	}
	key := d.ID + "@" + d.ContentHash
	if done, err := r.reconcileGuard(env, d); done {
		return err
	}
	if r.reconcileSkip(d, key) {
		return nil
	}
	if code := r.apply(ctx, env, d); code != "" {
		r.st.id, r.st.hash = d.ID, d.ContentHash
		return r.failWith(code, key)
	}
	r.failedKey = ""
	return nil
}

func reconcileParseDesired(desired json.RawMessage) (polDesired, bool) {
	var d polDesired
	if err := json.Unmarshal(desired, &d); err != nil || !policyIDRe.MatchString(d.ID) ||
		strings.Contains(d.ID, "..") || d.ContentHash == "" {
		return d, false
	}
	return d, true
}

func (r *policyReconciler) reconcileGuard(env *Env, d polDesired) (done bool, err error) {
	switch {
	case env.Trust == nil || len(env.Trust.Kids()) == 0:
		r.st.id, r.st.hash = d.ID, d.ContentHash
		r.st.state, r.st.errorCode = StateNoTrustAnchor, fleetsig.CodeNoTrustAnchor
		return true, fail(fleetsig.CodeNoTrustAnchor)
	case env.DB == nil:
		return true, r.failWith("db_unavailable", "")
	case env.HTTP == nil:
		return true, r.failWith("no_client", "")
	}
	return false, nil
}

func (r *policyReconciler) reconcileSkip(d polDesired, key string) bool {
	live := readPolicyPointer() == d.ID && policyIsRealFile(filepath.Join(policyBundleDir(d.ID), policyBundleFile))
	if r.st.state == StateApplied && r.st.id == d.ID && r.st.hash == d.ContentHash && live {
		return true
	}
	return r.failedKey == key && r.now().Sub(r.failedAt) < failureRetryAfter
}

func policyIsRealFile(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.Mode().IsRegular()
}

func (r *policyReconciler) apply(ctx context.Context, env *Env, d polDesired) string {
	body, done, code := r.applyFetch(ctx, env, d)
	if done {
		return code
	}
	p, rawPayload, team, code := r.applyVerify(env, d, body)
	if code != "" {
		return code
	}
	bundleDoc, nAccepted, rejAllow, rejKernel, code := applyMap(env, p)
	if code != "" {
		return code
	}
	sw, code := r.applyPlace(env, p.ID, bundleDoc)
	if code != "" {
		return code
	}
	r.applyFinish(env, p, rawPayload, team, sw)
	r.st.ruleCount, r.st.rejectedAllow = nAccepted, rejAllow
	env.logf("manage: policy bundle %s applied (%d rules, %d allow rejected, %d kernel rejected)",
		p.ID, nAccepted, rejAllow, rejKernel)
	return ""
}

func (r *policyReconciler) applyFetch(ctx context.Context, env *Env, d polDesired) (body []byte, done bool, code string) {
	etag := ""
	if r.st.state == StateApplied && r.st.id != "" &&
		readPolicyPointer() == r.st.id &&
		policyIsRealFile(filepath.Join(policyBundleDir(r.st.id), policyBundleFile)) {
		etag = r.st.hash
	}
	status, body, hdr, err := env.HTTP.GetJSONHeader(ctx, policyPath, etag)
	if err != nil {
		return nil, true, "fetch_failed"
	}
	r.probedAt = r.now()
	applyPublisherSignal(env, readPublisherSignal(status, hdr, body))
	if code, done := r.applyFetchStatus(status, d, etag); done {
		return nil, true, code
	}
	return body, false, ""
}

func (r *policyReconciler) applyFetchStatus(status int, d polDesired, etag string) (code string, done bool) {
	switch {
	case status == 304:
		return r.applyNotModified(d, etag), true
	case status == 404:
		return "not_found", true
	case status == 401 || status == 403:
		return "unauthorized", true
	case status != 200:
		return "fetch_failed", true
	}
	return "", false
}

func (r *policyReconciler) applyNotModified(d polDesired, etag string) string {
	if etag == "" {
		return "fetch_failed"
	}
	if d.ID != r.st.id || d.ContentHash != r.st.hash {
		return "desired_mismatch"
	}
	return ""
}

func (r *policyReconciler) applyVerify(env *Env, d polDesired, body []byte) (p polPayload, rawPayload []byte, team, code string) {
	rawPayload, orgID, code := r.applyVerifyEnvelope(env, body)
	if code != "" {
		return p, nil, "", code
	}
	p, code = applyPayloadCheck(rawPayload, d, orgID)
	if code != "" {
		return p, nil, "", code
	}
	team = deref(p.TeamID)
	if r.applyReplayRefused(p, team) {
		return p, nil, "", "replay_refused"
	}
	return p, rawPayload, team, ""
}

func (r *policyReconciler) applyVerifyEnvelope(env *Env, body []byte) (rawPayload []byte, orgID, code string) {
	var doc struct {
		Envelope *fleetsig.Envelope `json:"envelope"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return nil, "", fleetsig.CodeBadEnvelope
	}
	if doc.Envelope == nil || doc.Envelope.Envelope == "" {
		return nil, "", fleetsig.CodeNoEnvelope
	}
	agentID, orgID := env.Identity()
	rawPayload, verr := env.Trust.Verify(*doc.Envelope, fleetsig.Expect{
		Kind: fleetsig.KindPolicyBundle, OrgID: orgID, AgentID: agentID, Now: r.now(),
	})
	if verr != nil {
		if c := fleetsig.CodeOf(verr); c != "" {
			return nil, "", c
		}
		return nil, "", fleetsig.CodeBadEnvelope
	}
	return rawPayload, orgID, ""
}

func applyPayloadCheck(rawPayload []byte, d polDesired, orgID string) (polPayload, string) {
	p, ok := policyPayloadParse(rawPayload)
	if !ok {
		return p, fleetsig.CodeBadEnvelope
	}
	if p.OrgID != "" && p.OrgID != orgID {
		return p, fleetsig.CodeWrongOrg
	}
	if !policyIDRe.MatchString(p.ID) || strings.Contains(p.ID, "..") {
		return p, fleetsig.CodeBadEnvelope
	}
	if p.ID != d.ID || p.ContentHash != d.ContentHash {
		return p, "desired_mismatch"
	}
	return p, ""
}

func policyPayloadParse(raw []byte) (polPayload, bool) {
	var p polPayload
	if json.Unmarshal(raw, &p) != nil || p.ContentHash == "" || len(p.CompiledRules) == 0 ||
		!bytes.HasPrefix(bytes.TrimSpace(p.CompiledRules), []byte("[")) {
		return p, false
	}
	return p, true
}

func (r *policyReconciler) applyReplayRefused(p polPayload, team string) bool {
	return p.CreatedAt != nil && r.st.createdAt > 0 && team == r.st.teamID && *p.CreatedAt < r.st.createdAt
}

func applyMap(env *Env, p polPayload) (bundleDoc []byte, nAccepted, rejAllow, rejKernel int, code string) {
	bundleDoc, merr := json.Marshal(map[string]any{
		"id": p.ID, "org_id": p.OrgID, "compiled_rules": json.RawMessage(p.CompiledRules),
	})
	if merr != nil {
		return nil, 0, 0, 0, "parse_error"
	}
	bundleFile := filepath.Join(policyBundleDir(p.ID), policyBundleFile)
	accepted, rejected, perr := rulesync.RulesFromCompiledBundle(bundleDoc, bundleFile)
	if perr != nil {
		env.logf("manage: policy_bundle: %v", perr)
		return nil, 0, 0, 0, "parse_error"
	}
	for _, reason := range rejected {
		if strings.Contains(reason, "sealed kernel rule") {
			rejKernel++
		} else if strings.HasSuffix(reason, rulesync.BuiltinIDReason) {
			env.logf("manage: policy_bundle %s: rejected %s", p.ID, reason)
		} else {
			rejAllow++
		}
	}
	return bundleDoc, len(accepted), rejAllow, rejKernel, ""
}

func (r *policyReconciler) applyPlace(env *Env, id string, bundleDoc []byte) (*policySwap, string) {
	mu := r.applyLock(env)
	mu.Lock()
	sw, code := r.place(id, bundleDoc)
	if code == "" {
		if _, rerr := reconcileFleet(env); rerr != nil {
			code = "reconcile_failed"
		}
	}
	mu.Unlock()
	if code != "" {
		r.rollback(env, sw)
		return sw, code
	}
	if env.Reload != nil {
		env.Reload()
	}
	if code := healthCheck(env); code != "" {
		r.rollback(env, sw)
		return sw, code
	}
	return sw, ""
}

func (r *policyReconciler) applyFinish(env *Env, p polPayload, rawPayload []byte, team string, sw *policySwap) {
	if err := writeFileAtomic(filepath.Join(env.StateDir, legacyBundleName), rawPayload, 0o700); err != nil {
		env.logf("manage: policy_bundle: cannot write %s: %v", legacyBundleName, err)
	} else if meta, merr := json.Marshal(map[string]any{
		"version": p.ID, "fetched_at": r.now().UnixMilli(), "content_hash": p.ContentHash,
	}); merr == nil {
		if err := writeFileAtomic(filepath.Join(env.StateDir, legacyBundleMetaName), append(meta, '\n'), 0o700); err != nil {
			env.logf("manage: policy_bundle: cannot write %s: %v", legacyBundleMetaName, err)
		}
	}
	r.pruneBundles(p.ID, sw.prevPointer)
	r.st.id, r.st.hash, r.st.teamID = p.ID, p.ContentHash, team
	if p.CreatedAt != nil {
		r.st.createdAt = *p.CreatedAt
	}
	r.st.state, r.st.errorCode = StateApplied, ""
}

type policySwap struct {
	id          string
	prevPointer string
	hadDir      bool
	prevBytes   []byte
}

func (r *policyReconciler) place(id string, doc []byte) (*policySwap, string) {
	sw := &policySwap{id: id, prevPointer: readPolicyPointer()}
	dir := policyBundleDir(id)
	file := filepath.Join(dir, policyBundleFile)
	if isDirNoLink(dir) {
		sw.hadDir = true
		if b, err := os.ReadFile(file); err == nil {
			sw.prevBytes = b
		}
	}
	if err := writeFileAtomic(file, doc, 0o700); err != nil {
		return sw, "write_failed"
	}
	syncDir(dir)
	if err := writeFileAtomic(policyPointerPath(), []byte(id+"\n"), 0o700); err != nil {
		return sw, "pointer_failed"
	}
	return sw, ""
}

func (r *policyReconciler) rollback(env *Env, sw *policySwap) {
	mu := r.applyLock(env)
	mu.Lock()
	if sw.prevPointer != "" && policyIDRe.MatchString(sw.prevPointer) {
		_ = writeFileAtomic(policyPointerPath(), []byte(sw.prevPointer+"\n"), 0o700)
	} else {
		_ = os.Remove(policyPointerPath())
	}
	dir := policyBundleDir(sw.id)
	switch {
	case !sw.hadDir:
		_ = os.RemoveAll(dir)
	case sw.prevBytes != nil:
		_ = writeFileAtomic(filepath.Join(dir, policyBundleFile), sw.prevBytes, 0o700)
	}
	_, err := reconcileFleet(env)
	mu.Unlock()
	if err != nil {
		env.logf("manage: policy_bundle rollback: reconcile failed: %v", err)
	}
	if env.Reload != nil {
		env.Reload()
	}
	env.logf("manage: policy bundle change rolled back")
}

func (r *policyReconciler) pruneBundles(active, previous string) {
	entries, err := os.ReadDir(policyRoot())
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if name == active || name == previous || name == activePointer {
			continue
		}
		full := filepath.Join(policyRoot(), name)
		if fi, lerr := os.Lstat(full); lerr == nil && fi.IsDir() {
			_ = os.RemoveAll(full)
		}
	}
}

var _ = errors.New
var _ = fmt.Sprintf
