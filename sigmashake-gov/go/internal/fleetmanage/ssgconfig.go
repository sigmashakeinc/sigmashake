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
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/fleetsig"
	"github.com/sigmashakeinc/ssg-go/internal/hubmanifest"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
)

const (
	ssgConfigKind = "ssg_config"
	ssgConfigPath = "/api/v1/agents/ssg-config"

	guardConfig  = "config-guard"
	guardMemory  = "memory-guard"
	guardSelfPro = "self-protect"
	featEvalMode = "eval-mode"
	featRulePack = "rule-packs"
	featPlugin   = "plugin-deploy"
	featMCP      = "mcp_config"

	weakenRefused = "weaken_refused"
)

var evalModeRank = map[string]int{"off": 0, "audit": 1, "soft": 2, "on": 3}

var (
	ErrConfigUnsupported = errors.New("fleetmanage: not supported on this host")
	ErrPackVerify        = errors.New("fleetmanage: rule pack verification failed")
	ErrPackUnavailable   = errors.New("fleetmanage: rule pack unavailable")
	ErrPackPinMismatch   = errors.New("fleetmanage: rule pack does not match the pin")
)

type GuardState struct {
	Enabled bool
	Mode    string
}

type ConfigHost interface {
	GuardState(name string) (GuardState, error)
	SetGuardState(name string, st GuardState) error
	EvalMode() (string, error)
	SetEvalMode(mode string) error
	InstallRulePack(ctx context.Context, id, pin string) (undo func(), changed bool, err error)
}

type ssgDesired struct {
	ID          string `json:"id"`
	ContentHash string `json:"content_hash"`
	URL         string `json:"url"`
}

type ssgPayload struct {
	ID          string          `json:"id"`
	OrgID       string          `json:"org_id"`
	TeamID      *string         `json:"team_id"`
	ContentHash string          `json:"content_hash"`
	Config      json.RawMessage `json:"config"`
	ApprovedAt  *int64          `json:"approved_at"`
}

type ssgConfigReport struct {
	ID          *string  `json:"id"`
	ContentHash *string  `json:"content_hash"`
	State       string   `json:"state"`
	ErrorCode   *string  `json:"error_code"`
	Unsupported []string `json:"unsupported"`
	TeamID      *string  `json:"team_id,omitempty"`
	ApprovedAt  int64    `json:"approved_at,omitempty"`
}

type guardWant struct {
	enabled *bool
	mode    string
}

type ssgWant struct {
	guards      map[string]guardWant
	evalMode    string
	packs       map[string]string
	unsupported []string
}

type ssgVerified struct {
	id, hash string
	want     ssgWant
	packsOK  bool
	packsAt  time.Time
}

type ssgConfigReconciler struct {
	mu   sync.Mutex
	host ConfigHost
	env  *Env
	now  func() time.Time

	st struct {
		id, hash    string
		teamID      string
		approvedAt  int64
		state       string
		errorCode   string
		unsupported []string
	}
	verified   *ssgVerified
	failedKey  string
	failedAt   time.Time
	refusedLog string
}

func newSSGConfigReconciler(host ConfigHost) *ssgConfigReconciler {
	r := &ssgConfigReconciler{host: host, now: time.Now}
	r.st.state = StateUnmanaged
	return r
}

func init() { Register(newSSGConfigReconciler(nil)) }

func NewSSGConfigReconciler(host ConfigHost) Reconciler { return newSSGConfigReconciler(host) }

func (r *ssgConfigReconciler) Kind() string { return ssgConfigKind }

func (r *ssgConfigReconciler) Start(_ context.Context, env *Env) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.env = env
	st, err := LoadState(env.StateDir)
	if err != nil {
		env.logf("manage: ssg_config: state file ignored: %v", err)
	}
	r.restore(st.Report(ssgConfigKind))
}

func (r *ssgConfigReconciler) restore(raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var rep ssgConfigReport
	if json.Unmarshal(raw, &rep) != nil {
		return
	}
	switch rep.State {
	case StateApplied, StateFailed, StateUnmanaged, StateNoTrustAnchor:
	default:
		return
	}
	r.st.id, r.st.hash = deref(rep.ID), deref(rep.ContentHash)
	r.st.teamID = deref(rep.TeamID)
	r.st.approvedAt = rep.ApprovedAt
	r.st.state, r.st.errorCode = rep.State, deref(rep.ErrorCode)
	r.st.unsupported = rep.Unsupported
}

func (r *ssgConfigReconciler) Report() json.RawMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	uns := append([]string{}, r.st.unsupported...)
	if len(uns) == 0 {
		uns = []string{featMCP}
	}
	rep := ssgConfigReport{
		ID: strPtr(r.st.id), ContentHash: strPtr(r.st.hash), State: r.st.state,
		ErrorCode: strPtr(r.st.errorCode), Unsupported: uns,
		TeamID: strPtr(r.st.teamID), ApprovedAt: r.st.approvedAt,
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

func (r *ssgConfigReconciler) hostFor() ConfigHost {
	if r.host != nil {
		return r.host
	}
	return fileConfigHost{}
}

func (r *ssgConfigReconciler) fail(code, key string) error {
	r.st.state, r.st.errorCode = StateFailed, code
	r.failedKey, r.failedAt = key, r.now()
	return fail(code)
}

func (r *ssgConfigReconciler) Reconcile(ctx context.Context, env *Env, desired json.RawMessage) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.env = env
	if isJSONNull(desired) {
		r.reconcileReset()
		return nil
	}
	var d ssgDesired
	if err := json.Unmarshal(desired, &d); err != nil || d.ID == "" || d.ContentHash == "" {
		return r.fail("bad_desired", "")
	}
	key := d.ID + "@" + d.ContentHash
	if env.Trust == nil || len(env.Trust.Kids()) == 0 {
		r.st.id, r.st.hash = d.ID, d.ContentHash
		r.st.state, r.st.errorCode = StateNoTrustAnchor, fleetsig.CodeNoTrustAnchor
		return fail(fleetsig.CodeNoTrustAnchor)
	}
	if r.reconcileHeld(d) {
		return r.applyVerified(ctx, env, r.verified, key, false)
	}
	if r.reconcileSkip(d, key) {
		return nil
	}
	return r.reconcileFresh(ctx, env, d, key)
}

func (r *ssgConfigReconciler) reconcileHeld(d ssgDesired) bool {
	return r.verified != nil && r.verified.id == d.ID && r.verified.hash == d.ContentHash
}

func (r *ssgConfigReconciler) reconcileReset() {
	r.verified = nil
	r.st.id, r.st.hash, r.st.teamID, r.st.approvedAt = "", "", "", 0
	r.st.state, r.st.errorCode, r.st.unsupported = StateUnmanaged, "", nil
}

func (r *ssgConfigReconciler) reconcileSkip(d ssgDesired, key string) bool {
	if r.failedKey == key && r.now().Sub(r.failedAt) < failureRetryAfter {
		return true
	}
	return r.st.state == StateApplied && r.st.id == d.ID && r.st.hash == d.ContentHash
}

func (r *ssgConfigReconciler) reconcileFresh(ctx context.Context, env *Env, d ssgDesired, key string) error {
	v, payload, code := r.fetchVerified(ctx, env, d)
	if code != "" {
		r.st.id, r.st.hash = d.ID, d.ContentHash
		return r.fail(code, key)
	}
	team := deref(payload.TeamID)
	if payload.ApprovedAt != nil && r.st.approvedAt > 0 && team == r.st.teamID &&
		*payload.ApprovedAt < r.st.approvedAt {
		r.st.id, r.st.hash = d.ID, d.ContentHash
		return r.fail("replay_refused", key)
	}
	r.verified = v
	r.st.teamID = team
	if payload.ApprovedAt != nil {
		r.st.approvedAt = *payload.ApprovedAt
	}
	r.st.id, r.st.hash = d.ID, d.ContentHash
	return r.applyVerified(ctx, env, v, key, true)
}

func (r *ssgConfigReconciler) fetchVerified(ctx context.Context, env *Env, d ssgDesired) (*ssgVerified, ssgPayload, string) {
	var zero ssgPayload
	body, code := ssgFetchGet(ctx, env)
	if code != "" {
		return nil, zero, code
	}
	var doc struct {
		Envelope *fleetsig.Envelope `json:"envelope"`
		Config   json.RawMessage    `json:"config"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return nil, zero, fleetsig.CodeBadEnvelope
	}
	if doc.Envelope == nil || doc.Envelope.Envelope == "" {
		return nil, zero, fleetsig.CodeNoEnvelope
	}
	p, code := r.fetchVerifiedPayload(env, d, *doc.Envelope)
	if code != "" {
		return nil, zero, code
	}
	want, perr := parseSSGConfig(p.Config)
	if perr != nil {
		return nil, zero, "bad_config"
	}
	return &ssgVerified{id: p.ID, hash: p.ContentHash, want: want}, p, ""
}

func ssgFetchGet(ctx context.Context, env *Env) ([]byte, string) {
	if env.HTTP == nil {
		return nil, "no_client"
	}
	status, body, _, err := env.HTTP.GetJSON(ctx, ssgConfigPath, "")
	if err != nil {
		return nil, "fetch_failed"
	}
	switch {
	case status == 401 || status == 403:
		return nil, "unauthorized"
	case status != 200:
		return nil, "fetch_failed"
	}
	return body, ""
}

func (r *ssgConfigReconciler) fetchVerifiedPayload(env *Env, d ssgDesired, envelope fleetsig.Envelope) (ssgPayload, string) {
	var zero ssgPayload
	agentID, orgID := env.Identity()
	raw, verr := env.Trust.Verify(envelope, fleetsig.Expect{
		Kind: fleetsig.KindSSGConfig, OrgID: orgID, AgentID: agentID, Now: r.now(),
	})
	if verr != nil {
		if c := fleetsig.CodeOf(verr); c != "" {
			return zero, c
		}
		return zero, fleetsig.CodeBadEnvelope
	}
	p, ok := ssgPayloadParse(raw)
	if !ok {
		return zero, fleetsig.CodeBadEnvelope
	}
	if p.OrgID != "" && p.OrgID != orgID {
		return zero, fleetsig.CodeWrongOrg
	}
	if p.ID != d.ID || p.ContentHash != d.ContentHash {
		return zero, "desired_mismatch"
	}
	return p, ""
}

func ssgPayloadParse(raw []byte) (ssgPayload, bool) {
	var p ssgPayload
	if json.Unmarshal(raw, &p) != nil || p.ID == "" || p.ContentHash == "" || len(p.Config) == 0 {
		return p, false
	}
	return p, true
}

var packIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

func parseSSGConfig(raw json.RawMessage) (ssgWant, error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
		return ssgWant{}, errors.New("config is not an object")
	}
	w := ssgWant{guards: map[string]guardWant{}, packs: map[string]string{}}
	uns := map[string]bool{featMCP: true}
	parseSSGUnknown(doc, uns)
	if err := parseSSGPlugins(doc["plugins"], uns); err != nil {
		return ssgWant{}, err
	}
	if err := parseSSGGuards(doc["guards"], w.guards, uns); err != nil {
		return ssgWant{}, err
	}
	if err := parseSSGEvalMode(doc["eval_mode"], &w, uns); err != nil {
		return ssgWant{}, err
	}
	if err := parseSSGPins(doc["rule_pack_pins"], w.packs); err != nil {
		return ssgWant{}, err
	}
	for k := range uns {
		w.unsupported = append(w.unsupported, k)
	}
	sort.Strings(w.unsupported)
	return w, nil
}

func ssgPresent(raw json.RawMessage) bool {
	return len(raw) > 0 && !isJSONNull(raw)
}

func parseSSGUnknown(doc map[string]json.RawMessage, uns map[string]bool) {
	known := map[string]bool{"id": true, "org_id": true, "version": true, "compiled_at": true,
		"plugins": true, "guards": true, "eval_mode": true, "rule_pack_pins": true}
	for k := range doc {
		if !known[k] {
			uns[k] = true
		}
	}
}

func parseSSGPlugins(p json.RawMessage, uns map[string]bool) error {
	if !ssgPresent(p) {
		return nil
	}
	var plugins map[string]json.RawMessage
	if json.Unmarshal(p, &plugins) != nil {
		return errors.New("plugins is not an object")
	}
	if len(plugins) > 0 {
		uns[featPlugin] = true
	}
	return nil
}

func parseSSGGuards(g json.RawMessage, out map[string]guardWant, uns map[string]bool) error {
	if !ssgPresent(g) {
		return nil
	}
	var guards map[string]json.RawMessage
	if json.Unmarshal(g, &guards) != nil {
		return errors.New("guards is not an object")
	}
	for k, v := range guards {
		parseGuardEntry(k, v, out, uns)
	}
	return nil
}

func parseSSGEvalMode(e json.RawMessage, w *ssgWant, uns map[string]bool) error {
	if !ssgPresent(e) {
		return nil
	}
	var mode string
	if json.Unmarshal(e, &mode) != nil {
		return errors.New("eval_mode is not a string")
	}
	switch mode {
	case "ask", "deny", "allow":
		w.evalMode = mode
	default:
		uns[featEvalMode] = true
	}
	return nil
}

func parseSSGPins(p json.RawMessage, packs map[string]string) error {
	if !ssgPresent(p) {
		return nil
	}
	var pins map[string]json.RawMessage
	if json.Unmarshal(p, &pins) != nil {
		return errors.New("rule_pack_pins is not an object")
	}
	for id, v := range pins {
		var pin string
		if !packIDRe.MatchString(id) || json.Unmarshal(v, &pin) != nil || pin == "" {
			return errors.New("rule_pack_pins holds an invalid entry")
		}
		packs[id] = pin
	}
	return nil
}

var legacyGuardKeys = map[string][2]string{
	"config_guard_enabled": {guardConfig, "enabled"},
	"config_guard_mode":    {guardConfig, "mode"},
	"memory_guard_enabled": {guardMemory, "enabled"},
	"memory_guard_mode":    {guardMemory, "mode"},
	"self_protect_enabled": {guardSelfPro, "enabled"},
}

func parseGuardEntry(key string, raw json.RawMessage, out map[string]guardWant, uns map[string]bool) {
	if lg, ok := legacyGuardKeys[key]; ok {
		if !parseGuardSet(out, lg[0], lg[1], raw) {
			uns[lg[0]] = true
		}
		return
	}
	switch key {
	case guardConfig, guardMemory, guardSelfPro:
		parseGuardNamed(key, raw, out, uns)
	default:
		uns[key] = true
	}
}

func parseGuardSet(out map[string]guardWant, feature, field string, v json.RawMessage) bool {
	w := out[feature]
	switch field {
	case "enabled":
		var b bool
		if json.Unmarshal(v, &b) != nil {
			return false
		}
		w.enabled = &b
	case "mode":
		var m string
		if json.Unmarshal(v, &m) != nil || (m != "detect" && m != "prevent") || feature == guardSelfPro {
			return false
		}
		w.mode = m
	}
	out[feature] = w
	return true
}

func parseGuardNamed(key string, raw json.RawMessage, out map[string]guardWant, uns map[string]bool) {
	var b bool
	if json.Unmarshal(raw, &b) == nil {
		parseGuardSet(out, key, "enabled", raw)
		return
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		uns[key] = true
		return
	}
	for f, v := range obj {
		if (f != "enabled" && f != "mode") || !parseGuardSet(out, key, f, v) {
			uns[key] = true
		}
	}
}

type ssgApplyAcc struct {
	unsupported []string
	refused     []string
	firstErr    string
}

func (a *ssgApplyAcc) first(code string) {
	if a.firstErr == "" {
		a.firstErr = code
	}
}

func (r *ssgConfigReconciler) applyVerified(ctx context.Context, env *Env, v *ssgVerified, key string, fresh bool) error {
	host := r.hostFor()
	allowWeaken := false
	if fc, err := ReadFleetConfig(env.StateDir); err == nil {
		allowWeaken = fc.AllowWeaken
	} else {
		env.logf("manage: ssg_config: %v (allow_weaken stays false)", err)
	}
	acc := &ssgApplyAcc{unsupported: append([]string{}, v.want.unsupported...)}
	applyVerifiedGuards(env, host, v, allowWeaken, acc)
	applyVerifiedEvalMode(env, host, v, allowWeaken, acc)

	if fresh || (!v.packsOK && r.now().Sub(v.packsAt) >= failureRetryAfter) {
		v.packsAt = r.now()
		if code := r.installPacks(ctx, env, host, v); code != "" {
			acc.first(code)
		}
	}

	sort.Strings(acc.unsupported)
	r.st.unsupported = cfgDedupe(acc.unsupported)
	switch {
	case acc.firstErr != "":
		return r.fail(acc.firstErr, key)
	case len(acc.refused) > 0:
		if r.refusedLog != key {
			r.refusedLog = key
			env.logf("manage: ssg_config: refused to weaken %s (fleet.json allow_weaken is false)", strings.Join(acc.refused, ", "))
		}
		r.st.state, r.st.errorCode = StateFailed, weakenRefused
		return fail(weakenRefused)
	}
	r.st.state, r.st.errorCode = StateApplied, ""
	r.failedKey = ""
	return nil
}

func applyVerifiedGuards(env *Env, host ConfigHost, v *ssgVerified, allowWeaken bool, acc *ssgApplyAcc) {
	names := make([]string, 0, len(v.want.guards))
	for n := range v.want.guards {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		applyVerifiedGuard(env, host, name, v.want.guards[name], allowWeaken, acc)
	}
}

func guardNextState(cur GuardState, want guardWant) GuardState {
	next := cur
	if want.enabled != nil {
		next.Enabled = *want.enabled
	}
	if want.mode != "" {
		next.Mode = want.mode
	}
	return next
}

func applyVerifiedGuard(env *Env, host ConfigHost, name string, want guardWant, allowWeaken bool, acc *ssgApplyAcc) {
	cur, err := host.GuardState(name)
	if errors.Is(err, ErrConfigUnsupported) {
		acc.unsupported = append(acc.unsupported, name)
		return
	}
	if err != nil {
		acc.first("guard_read_failed")
		return
	}
	next := guardNextState(cur, want)
	if next == cur {
		return
	}
	if guardWeakens(cur, next) && !allowWeaken {
		acc.refused = append(acc.refused, "guards."+name)
		return
	}
	if err := host.SetGuardState(name, next); err != nil {
		if errors.Is(err, ErrConfigUnsupported) {
			acc.unsupported = append(acc.unsupported, name)
		} else {
			acc.first("guard_write_failed")
		}
		return
	}
	env.logf("manage: ssg_config: guard %s set (enabled=%v mode=%s)", name, next.Enabled, next.Mode)
}

func applyVerifiedEvalMode(env *Env, host ConfigHost, v *ssgVerified, allowWeaken bool, acc *ssgApplyAcc) {
	if v.want.evalMode == "" {
		return
	}
	target := "on"
	if v.want.evalMode == "allow" {
		target = "audit"
	}
	cur, err := host.EvalMode()
	switch {
	case errors.Is(err, ErrConfigUnsupported):
		acc.unsupported = append(acc.unsupported, featEvalMode)
	case err != nil:
		acc.first("mode_read_failed")
	case cur == target:
	case v.want.evalMode == "allow" && !allowWeaken:
		acc.refused = append(acc.refused, "eval_mode")
	default:
		applyVerifiedEvalModeSet(env, host, target, acc)
	}
}

func applyVerifiedEvalModeSet(env *Env, host ConfigHost, target string, acc *ssgApplyAcc) {
	err := host.SetEvalMode(target)
	switch {
	case err == nil:
		env.logf("manage: ssg_config: eval mode set to %s", target)
	case errors.Is(err, ErrConfigUnsupported):
		acc.unsupported = append(acc.unsupported, featEvalMode)
	default:
		acc.first("mode_write_failed")
	}
}

func (r *ssgConfigReconciler) installPacks(ctx context.Context, env *Env, host ConfigHost, v *ssgVerified) string {
	if len(v.want.packs) == 0 {
		v.packsOK = true
		return ""
	}
	ids := make([]string, 0, len(v.want.packs))
	for id := range v.want.packs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	undos, anyChanged, code := installPacksEach(ctx, host, v, ids)
	if !anyChanged {
		v.packsOK = code == ""
		return code
	}
	if env.DB == nil {
		cfgUndoAll(undos)
		return "db_unavailable"
	}
	mu := r.applyLock(env)
	mu.Lock()
	_, rerr := reconcileFleet(env)
	mu.Unlock()
	if rerr != nil {
		cfgUndoAll(undos)
		r.reconcileAfterUndo(env)
		return "reconcile_failed"
	}
	if env.Reload != nil {
		env.Reload()
	}
	if hc := healthCheck(env); hc != "" {
		cfgUndoAll(undos)
		r.reconcileAfterUndo(env)
		return hc
	}
	v.packsOK = code == ""
	return code
}

func installPacksEach(ctx context.Context, host ConfigHost, v *ssgVerified, ids []string) (undos []func(), anyChanged bool, code string) {
	for _, id := range ids {
		undo, changed, err := host.InstallRulePack(ctx, id, v.want.packs[id])
		if undo != nil {
			undos = append(undos, undo)
		}
		if changed {
			anyChanged = true
		}
		if err != nil && code == "" {
			code = packErrorCode(err)
		}
	}
	return undos, anyChanged, code
}

func packErrorCode(err error) string {
	switch {
	case errors.Is(err, ErrPackVerify):
		return "pack_verify_failed"
	case errors.Is(err, ErrPackPinMismatch):
		return "pack_pin_mismatch"
	case errors.Is(err, ErrConfigUnsupported):
		return "pack_unsupported"
	}
	return "pack_unavailable"
}

func (r *ssgConfigReconciler) reconcileAfterUndo(env *Env) {
	if env.DB == nil {
		return
	}
	mu := r.applyLock(env)
	mu.Lock()
	_, err := reconcileFleet(env)
	mu.Unlock()
	if err != nil {
		env.logf("manage: ssg_config: reconcile after undo failed: %v", err)
	}
	if env.Reload != nil {
		env.Reload()
	}
}

var ssgFallbackMu sync.Mutex

func (r *ssgConfigReconciler) applyLock(env *Env) *sync.Mutex {
	if env.ApplyMu != nil {
		return env.ApplyMu
	}
	return &ssgFallbackMu
}

func cfgUndoAll(undos []func()) {
	for i := len(undos) - 1; i >= 0; i-- {
		undos[i]()
	}
}

func guardWeakens(cur, next GuardState) bool {
	return (cur.Enabled && !next.Enabled) || (cur.Mode == "prevent" && next.Mode == "detect")
}

func cfgAppendUnique(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}

func cfgDedupe(list []string) []string {
	var out []string
	for _, s := range list {
		out = cfgAppendUnique(out, s)
	}
	return out
}

type fileConfigHost struct{}

func guardStatePath(name string) (string, bool) {
	switch name {
	case guardConfig:
		return config.Path("configguard", "state.json"), true
	case guardMemory:
		return config.Path("memoryguard", "state.json"), true
	}
	return "", false
}

func (fileConfigHost) GuardState(name string) (GuardState, error) {
	p, ok := guardStatePath(name)
	if !ok {
		return GuardState{}, ErrConfigUnsupported
	}
	st := GuardState{Enabled: true, Mode: "detect"}
	raw, err := readBounded(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return st, nil
		}
		return GuardState{}, err
	}
	var f struct {
		Enabled bool   `json:"enabled"`
		Mode    string `json:"mode"`
	}
	if json.Unmarshal(raw, &f) != nil {
		return GuardState{}, errors.New("guard state file is not valid JSON")
	}
	st.Enabled = f.Enabled
	if f.Mode == "prevent" {
		st.Mode = "prevent"
	}
	return st, nil
}

func (fileConfigHost) SetGuardState(name string, st GuardState) error {
	p, ok := guardStatePath(name)
	if !ok {
		return ErrConfigUnsupported
	}
	mode := st.Mode
	if mode != "prevent" {
		mode = "detect"
	}
	raw, err := json.Marshal(map[string]any{"enabled": st.Enabled, "mode": mode})
	if err != nil {
		return err
	}
	return writeFileAtomic(p, raw, 0o700)
}

func modeStatePath() string { return config.Path("mode-state.json") }

func (fileConfigHost) EvalMode() (string, error) {
	raw, err := readBounded(modeStatePath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "on", nil
		}
		return "", err
	}
	var f struct {
		Mode    string  `json:"mode"`
		RearmAt float64 `json:"rearmAt"`
	}
	if json.Unmarshal(raw, &f) != nil {
		return "", errors.New("mode state file is not valid JSON")
	}
	if _, ok := evalModeRank[f.Mode]; !ok {
		return "on", nil
	}
	if f.RearmAt > 0 && time.Now().UnixMilli() >= int64(f.RearmAt) {
		return "on", nil
	}
	return f.Mode, nil
}

func (fileConfigHost) SetEvalMode(mode string) error {
	if _, ok := evalModeRank[mode]; !ok {
		return fmt.Errorf("unknown eval mode %q", mode)
	}
	raw, err := json.MarshalIndent(map[string]any{
		"mode": mode, "setAt": time.Now().UnixMilli(), "setBy": "api", "reason": "fleet ssg_config",
	}, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(modeStatePath(), append(raw, '\n'), 0o700)
}

func pinMatches(entry hubmanifest.Ruleset, pin string) bool {
	if pin == "" {
		return false
	}
	h := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(pin), "sha256:"))
	if entry.ContentHash != "" && h == strings.ToLower(entry.ContentHash) {
		return true
	}
	return entry.UpdatedAt != "" && strings.TrimSpace(pin) == entry.UpdatedAt
}

var packFileRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}\.rules$`)

func (fileConfigHost) InstallRulePack(_ context.Context, id, pin string) (func(), bool, error) {
	res, err := hubmanifest.Resolve(id)
	if err != nil {
		var ve *hubmanifest.VerifyError
		if errors.As(err, &ve) {
			return nil, false, ErrPackVerify
		}
		return nil, false, ErrPackUnavailable
	}
	if !pinMatches(res.Entry, pin) {
		return nil, false, ErrPackPinMismatch
	}
	files := make(map[string][]byte, len(res.Files))
	for _, f := range res.Files {
		files[f.Filename] = []byte(f.Content)
	}
	return installPackFiles(filepath.Join(rulesync.PolicyUserRulesDir(), "hub-"+id), files)
}

func installPackFiles(dir string, files map[string][]byte) (func(), bool, error) {
	if !installPackFilesValid(files) {
		return nil, false, ErrPackVerify
	}
	old := installPackFilesOld(dir)
	if !installPackFilesChanged(old, files) {
		return nil, false, nil
	}
	undo := installPackFilesUndo(dir, files, old)
	for name, b := range files {
		if err := writeFileAtomic(filepath.Join(dir, name), b, 0o700); err != nil {
			undo()
			return nil, false, ErrPackUnavailable
		}
	}
	for name := range old {
		if _, keep := files[name]; !keep {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
	return undo, true, nil
}

func installPackFilesValid(files map[string][]byte) bool {
	for name := range files {
		if !packFileRe.MatchString(name) || strings.Contains(name, "..") {
			return false
		}
	}
	return true
}

func installPackFilesOld(dir string) map[string][]byte {
	old := map[string][]byte{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return old
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".rules") {
			continue
		}
		if b, rerr := os.ReadFile(filepath.Join(dir, e.Name())); rerr == nil {
			old[e.Name()] = b
		}
	}
	return old
}

func installPackFilesChanged(old, files map[string][]byte) bool {
	changed := len(old) != len(files)
	for name, b := range files {
		if prev, ok := old[name]; !ok || !bytes.Equal(prev, b) {
			changed = true
		}
	}
	return changed
}

func installPackFilesUndo(dir string, files, old map[string][]byte) func() {
	return func() {
		for name := range files {
			if _, had := old[name]; !had {
				_ = os.Remove(filepath.Join(dir, name))
			}
		}
		for name, b := range old {
			_ = writeFileAtomic(filepath.Join(dir, name), b, 0o700)
		}
	}
}
