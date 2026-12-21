package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/db"
)

type remoteConfirmedCtxKey struct{}

func remoteWeakeningConfirmed(req *http.Request) bool {
	v, _ := req.Context().Value(remoteConfirmedCtxKey{}).(bool)
	return v && isRemoteListenerRequest(req)
}

const (
	remoteDeviceIDHeader = "X-SSG-Device-Id"
	remoteConfirmHeader  = "X-SSG-Remote-Confirm"
	remoteGuardBodyMax   = 64 << 10
	remoteConfirmTTL     = 60 * time.Second
	remoteConfirmMax     = 256
	remoteAuditTool      = "remote.settings"
	remoteAuditClient    = "ssg-remote"
	remoteAuditValueMax  = 64
)

var remoteGuardNow = time.Now

var remoteDeviceIDRe = lazyRe(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

type remoteChange struct {
	Key       string
	Old, New  any
	Refuse    string
	Weakening bool
	NoBody    bool
	Audit     bool
}

func (c remoteChange) summary() string {
	if c.Old == nil {
		return fmt.Sprintf("%s → %v", c.Key, c.New)
	}
	return fmt.Sprintf("%s: %v → %v", c.Key, c.Old, c.New)
}

type remoteBody map[string]json.RawMessage

func parseRemoteBody(raw []byte) remoteBody {
	var m map[string]json.RawMessage
	if err := json.NewDecoder(bytes.NewReader(raw)).Decode(&m); err != nil {
		return nil
	}
	if m == nil {
		return remoteBody{}
	}
	return m
}

func (b remoteBody) values(key string) []json.RawMessage {
	var names []string
	for k := range b {
		if strings.EqualFold(k, key) {
			names = append(names, k)
		}
	}
	slices.Sort(names)
	out := make([]json.RawMessage, 0, len(names))
	for _, k := range names {
		out = append(out, b[k])
	}
	return out
}

func (b remoteBody) keys() []string {
	out := make([]string, 0, len(b))
	for k := range b {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func scalar(v json.RawMessage) any {
	var x any
	if json.Unmarshal(v, &x) != nil {
		return "<invalid>"
	}
	switch t := x.(type) {
	case nil, bool, float64:
		return t
	case string:
		if r := []rune(t); len(r) > remoteAuditValueMax {
			return string(r[:remoteAuditValueMax])
		}
		return t
	}
	return "<object>"
}

func (b remoteBody) first(key string) any {
	if vs := b.values(key); len(vs) > 0 {
		return scalar(vs[0])
	}
	return nil
}

func (b remoteBody) anyValue(key string, pred func(any) bool) bool {
	for _, v := range b.values(key) {
		if pred(scalar(v)) {
			return true
		}
	}
	return false
}

type remoteClassifier func(rt *Router, body remoteBody, segs []string) remoteChange

func keysOnly(key string) remoteClassifier {
	return func(_ *Router, b remoteBody, _ []string) remoteChange {
		return remoteChange{Key: key, New: b.keys()}
	}
}

func boolField(key, field string, weakWhen bool, absentWeakens bool, old func(*Router) any) remoteClassifier {
	return func(rt *Router, b remoteBody, _ []string) remoteChange {
		c := remoteChange{Key: key, New: b.first(field)}
		if old != nil {
			c.Old = old(rt)
		}
		if len(b.values(field)) == 0 {
			c.Weakening = absentWeakens && b != nil
		} else {
			c.Weakening = b.anyValue(field, func(v any) bool {
				if bv, ok := v.(bool); ok {
					return bv == weakWhen
				}
				return absentWeakens
			})
		}
		if c.Weakening {
			c.New = weakWhen
		}
		return c
	}
}

func boolPlain(key, field string, old func(*Router) any) remoteClassifier {
	return func(rt *Router, b remoteBody, _ []string) remoteChange {
		c := remoteChange{Key: key, New: b.first(field)}
		if old != nil {
			c.Old = old(rt)
		}
		return c
	}
}

func enumField(key, field string, weak []string, old func(*Router) any) remoteClassifier {
	return func(rt *Router, b remoteBody, _ []string) remoteChange {
		c := remoteChange{Key: key, New: b.first(field)}
		if old != nil {
			c.Old = old(rt)
		}
		c.Weakening = b.anyValue(field, func(v any) bool {
			s, _ := v.(string)
			return slices.Contains(weak, s)
		})
		return c
	}
}

func passThrough(key string) remoteClassifier {
	return func(*Router, remoteBody, []string) remoteChange { return remoteChange{Key: key} }
}

var weakPermissionModes = []string{"bypassPermissions", "dontAsk"}

func classifySessionCreate(_ *Router, b remoteBody, _ []string) remoteChange {
	c := remoteChange{Key: "session.create", New: b.keys()}
	c.Weakening = b.anyValue("govern", func(v any) bool { bv, ok := v.(bool); return ok && !bv }) ||
		b.anyValue("permissionMode", func(v any) bool {
			s, _ := v.(string)
			return slices.Contains(weakPermissionModes, s)
		})
	return c
}

func classifySessionRestore(rt *Router, _ remoteBody, segs []string) remoteChange {
	c := remoteChange{Key: "session.restore", NoBody: true, Audit: true, New: "live"}
	if rt != nil && rt.termHub != nil && len(segs) > 3 {
		if sess := rt.termHub.Get(segs[3]); sess != nil {
			c.Old = "live"
			if sess.IsDormant() {
				c.Old = "dormant"
			}
		}
	}
	return c
}

func remoteBodyIsEmpty(raw []byte) bool {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 {
		return true
	}
	var m map[string]json.RawMessage
	return json.Unmarshal(t, &m) == nil && len(m) == 0
}

func remoteBodyRefused(w http.ResponseWriter, change remoteChange, raw []byte) bool {
	if !change.NoBody || remoteBodyIsEmpty(raw) {
		return false
	}
	writeJSON(w, http.StatusBadRequest, map[string]any{
		"error": "this route takes no body", "code": "body_not_allowed",
	})
	return true
}

func classifyAcceptSession(_ *Router, b remoteBody, _ []string) remoteChange {
	c := remoteChange{Key: "auto_accept.session", New: b.first("mode")}
	vs := b.values("mode")
	c.Weakening = len(vs) == 0 || b.anyValue("mode", func(v any) bool { s, _ := v.(string); return s != "off" })
	return c
}

func classifyPlugin(enable bool) remoteClassifier {
	return func(_ *Router, b remoteBody, _ []string) remoteChange {
		id, _ := b.first("id").(string)
		return remoteChange{Key: "plugin." + id, New: enable, Weakening: !enable}
	}
}

func classifyRuleSetEnabled(rt *Router, b remoteBody, _ []string) remoteChange {
	id, _ := b.first("ruleId").(string)
	c := remoteChange{
		Key: "rule." + id, New: b.first("enabled"),
		Weakening: b.anyValue("enabled", func(v any) bool { bv, ok := v.(bool); return ok && !bv }),
	}
	if c.Weakening && rt != nil && remoteSetEnabledHitsSelfProtection(rt, b) {
		c.Refuse = "DENY: this rule protects SSG itself. A person must turn it off at the host."
	}
	return c
}

func remoteSetEnabledHitsSelfProtection(rt *Router, b remoteBody) bool {
	dir := rt.rulesDir()
	files := b.rawStrings("file")
	for _, id := range b.rawStrings("ruleId") {
		if remoteRuleIDHitsSelfProtection(rt, dir, id, files) {
			return true
		}
	}
	return false
}

func (b remoteBody) rawStrings(key string) []string {
	var out []string
	for _, v := range b.values(key) {
		var s string
		if json.Unmarshal(v, &s) == nil {
			out = append(out, s)
		}
	}
	return out
}

func remoteRuleIDHitsSelfProtection(rt *Router, dir, id string, files []string) bool {
	id = rulesIDSanitize().ReplaceAllString(id, "")
	if id != "" && rt.rulesIDProtected(dir, id) {
		return true
	}
	candidates := files
	if rel := rulesFileMap(dir)[id]; rel != "" {
		candidates = append(slices.Clone(files), rel)
	}
	for _, f := range candidates {
		if full := rulesSafePath(dir, f); full != "" && rulesIsSelfProtectionFile(dir, full) {
			return true
		}
	}
	return false
}

func classifyBudget(_ *Router, b remoteBody, _ []string) remoteChange {
	cur := budgetReadConfig().Mode
	c := remoteChange{Key: "budget", New: b.keys()}
	if len(b.values("mode")) > 0 {
		c.Old, c.New = cur, b.first("mode")
	}
	c.Weakening = (cur != "off" && b.anyValue("mode", func(v any) bool {
		s, _ := v.(string)
		return !slices.Contains([]string{"monitor", "warn", "enforce"}, s)
	})) ||
		len(b.values("global")) > 0 || len(b.values("perClient")) > 0
	return c
}

func classifyAuditConfig(_ *Router, b remoteBody, _ []string) remoteChange {
	limits, hasCap := auditCurrentLimits()
	old, neu := map[string]any{}, map[string]any{}
	weak := false
	for _, field := range []string{"maxRows", "absoluteMaxRows", "minRetentionHours", "maxBytes"} {
		for _, raw := range b.values(field) {
			neu[field] = scalar(raw)
			if v, ok := limits[field]; ok {
				old[field] = v
			}
			if auditFieldWeakens(field, raw, limits[field], hasCap) {
				weak = true
			}
		}
	}
	return remoteChange{Key: "audit_config", Old: old, New: neu, Weakening: weak}
}

func auditCurrentLimits() (map[string]float64, bool) {
	cur := auditLoadConfig()
	limits := map[string]float64{
		"maxRows":           float64(cur.MaxRows),
		"absoluteMaxRows":   float64(cur.AbsoluteMaxRows),
		"minRetentionHours": cur.MinRetentionHours,
	}
	if cur.MaxBytes == nil {
		return limits, false
	}
	limits["maxBytes"] = float64(*cur.MaxBytes)
	return limits, true
}

func auditFieldWeakens(field string, raw json.RawMessage, limit float64, hasCap bool) bool {
	s := strings.TrimSpace(string(raw))
	if s == "null" && field == "maxBytes" {
		return false
	}
	n, err := strconv.ParseFloat(s, 64)
	switch {
	case err != nil:
		return true
	case field == "maxBytes" && !hasCap:
		return true
	}
	return n < limit
}

func classifyTerminalPrefs(_ *Router, b remoteBody, _ []string) remoteChange {
	c := remoteChange{Key: "terminal_prefs", New: b.keys()}
	if len(b.values("ssg_eval_terminal")) > 0 {
		c.Key = "ssg_eval_terminal"
		c.New = b.first("ssg_eval_terminal")
		c.Old = terminalPrefsEvalValue()
		c.Weakening = b.anyValue("ssg_eval_terminal", func(v any) bool { bv, ok := v.(bool); return !ok || !bv })
	}
	return c
}

const claudeNewSessionDefaultsRefuse = "DENY: the new-session defaults skip permission prompts. A person must turn them on at the host."

func classifyClaudeSettings(_ *Router, b remoteBody, _ []string) remoteChange {
	c := remoteChange{Key: "claude_accounts_settings", New: b.keys()}
	if claudeNewSessionDefaultsEnable(b) {
		c.Weakening = true
		c.Refuse = claudeNewSessionDefaultsRefuse
	}
	return c
}

func claudeNewSessionDefaultsEnable(b remoteBody) bool {
	notOff := func(v any) bool { return v != nil && v != false }
	for _, raw := range b.values("newSessionDefaults") {
		var inner map[string]json.RawMessage
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			continue
		}
		if json.Unmarshal(raw, &inner) != nil {
			return true
		}
		d := remoteBody(inner)
		if d.anyValue("permissionMode", func(v any) bool { return v != nil && v != "" }) ||
			d.anyValue("skipPermissionsEnv", notOff) || d.anyValue("ultracode", notOff) {
			return true
		}
	}
	return false
}

func terminalPrefsEvalValue() any {
	path, err := terminalPrefsFilePath()
	if err != nil {
		return nil
	}
	doc, err := readTerminalPrefs(path)
	if err != nil {
		return nil
	}
	raw, ok := doc.Prefs["ssg_eval_terminal"]
	if !ok {
		return nil
	}
	return scalar(raw)
}

type remoteGuard struct {
	route    remoteRoute
	settings bool
	classify remoteClassifier
}

func oldFromRouter(f func(*Router) any) func(*Router) any {
	return func(rt *Router) any {
		if rt == nil {
			return nil
		}
		return f(rt)
	}
}

var remoteWriteGuards = []remoteGuard{
	{rr("POST", "/api/json/mode"), true, enumField("mode", "mode", []string{"soft", "audit", "off"},
		func(*Router) any { return evalModeReadState().Mode })},
	{rr("POST", "/api/json/ask-mode"), true, enumField("ask_mode", "mode", nil,
		func(*Router) any { return evalModeReadAskMode(evalModeAskConfigPath()) })},
	{rr("POST", "/api/json/session-banner"), true, boolPlain("session_banner", "enabled",
		func(*Router) any { return sessionBannerReadEnabled(evalModeDashboardConfigPath()) })},
	{rr("POST", "/api/json/sleep-mode"), true, boolField("sleep_mode", "enabled", false, true,
		func(*Router) any { return sleepModeEffectiveState(remoteGuardNow().UnixMilli()).Active })},
	{rr("POST", "/api/json/self-protection"), true, boolPlain("self_protection", "enabled",
		oldFromRouter(func(rt *Router) any { return selfProtReadState(rt.rulesDir()).Enabled }))},
	{rr("POST", "/api/json/rule-write-enforcement"), true, boolField("rule_write_enforcement", "enforced", false, false,
		func(*Router) any { return rulesReadWriteEnforcement() })},
	{rr("POST", "/api/config-guard/enabled"), true, boolField("config_guard_enabled", "enabled", false, false,
		oldFromRouter(func(rt *Router) any { return rt.configGuard != nil && rt.configGuard.IsEnabled() }))},
	{rr("POST", "/api/memory-guard/enabled"), true, boolField("memory_guard_enabled", "enabled", false, false,
		oldFromRouter(func(rt *Router) any { return rt.memoryGuard != nil && rt.memoryGuard.IsEnabled() }))},
	{rr("POST", "/api/config-guard/mode"), true, enumField("config_guard_mode", "mode", nil,
		oldFromRouter(func(rt *Router) any { return string(rt.configGuard.GetMode()) }))},
	{rr("POST", "/api/memory-guard/mode"), true, enumField("memory_guard_mode", "mode", nil,
		oldFromRouter(func(rt *Router) any { return string(rt.memoryGuard.GetMode()) }))},
	{rr("POST", "/api/json/budget"), true, classifyBudget},
	{rr("PUT", "/api/json/tokenomics/target"), true, keysOnly("tokenomics_target")},
	{rr("POST", "/api/json/resource-limits"), true, keysOnly("resource_limits")},
	{rr("POST", "/api/json/limits"), true, keysOnly("limits")},
	{rr("POST", "/api/json/audit-config"), true, classifyAuditConfig},
	{rr("PUT", "/api/terminal/restore-policy"), true, boolPlain("restore_policy", "autoRestore",
		oldFromRouter(func(rt *Router) any { return rt.termHub != nil && rt.termHub.AutoRestore() }))},
	{rr("PUT", "/api/terminal/prefs"), true, classifyTerminalPrefs},
	{rr("PUT", "/api/terminal/claude-accounts/settings"), true, classifyClaudeSettings},
	{rr("POST", "/api/json/plugins/enable"), true, classifyPlugin(true)},
	{rr("POST", "/api/json/plugins/disable"), true, classifyPlugin(false)},
	{rr("POST", "/api/rules/set-enabled"), true, classifyRuleSetEnabled},
	{rr("POST", "/api/voice/s2s/settings"), true, keysOnly("voice_s2s_settings")},
	{rr("POST", "/api/agent-threads/settings"), true, keysOnly("agent_threads_settings")},
	{rr("PUT", "/api/json/workspace/settings"), true, keysOnly("workspace_settings")},

	{rr("POST", "/api/terminal/sessions"), false, classifySessionCreate},
	{rr("POST", "/api/terminal/sessions/cancel-create"), false, passThrough("session.cancel_create")},
	{rr("PATCH|DELETE", "/api/terminal/sessions/{}"), false, passThrough("session.update")},
	{rr("POST", "/api/terminal/sessions/{}/claude-account"), false, passThrough("session.claude_account")},
	{rr("PUT", "/api/terminal/sessions/{}/permission-mode"), false, enumField("permission_mode", "mode", weakPermissionModes, nil)},
	{rr("PUT", "/api/terminal/accept"), false, boolField("auto_accept", "enabled", true, false,
		oldFromRouter(func(rt *Router) any { return rt.acceptEngine != nil && rt.acceptEngine.Store().Enabled() }))},
	{rr("PUT", "/api/terminal/sessions/{}/accept"), false, classifyAcceptSession},
	{rr("POST|DELETE", "/api/remote/push-device"), false, passThrough("push_device")},
	{rr("POST", "/api/terminal/sessions/{}/accept/answer"), false, passThrough("session.accept_answer")},
	{rr("POST", "/api/terminal/sessions/{}/attention/decide"), false, passThrough("session.attention_decide")},
	{rr("POST", "/api/terminal/sessions/{}/failover"), false, passThrough("session.failover")},
	{rr("POST", "/api/terminal/sessions/{}/restore"), false, classifySessionRestore},
	{rr("POST", "/api/terminal/sessions/{}/ask"), false, passThrough("session.ask")},
	{rr("DELETE", "/api/terminal/sessions/{}/claude-account/hold"), false, passThrough("session.claude_account_hold")},
	{rr("POST", "/api/terminal/sessions/{}/claude-account/failover/now"), false, passThrough("session.claude_failover_now")},
	{rr("DELETE", "/api/terminal/sessions/{}/claude-account/failover"), false, passThrough("session.claude_failover_cancel")},
	{rr("POST", "/api/cloud/sessions"), false, passThrough("cloud.create")},
	{rr("POST", "/api/cloud/sessions/{}/send"), false, passThrough("cloud.send")},
}

func remoteGuardedRoutes() []string {
	var out []string
	for _, g := range remoteWriteGuards {
		for _, m := range g.route.methods {
			//goperf:ignore GP003 the count is the sum of the methods of every guard, not known before the loop
			out = append(out, m+" /"+strings.Join(g.route.segs, "/"))
		}
	}
	return out
}

func remoteGuardFor(method, urlPath string) (*remoteGuard, []string) {
	if urlPath == "" || urlPath[0] != '/' || path.Clean(urlPath) != urlPath {
		return nil, nil
	}
	segs := strings.Split(strings.Trim(urlPath, "/"), "/")
	for i := range remoteWriteGuards {
		g := &remoteWriteGuards[i]
		if containsString(g.route.methods, method) && remoteSegsMatch(g.route.segs, segs) {
			return g, segs
		}
	}
	return nil, nil
}

func remoteAuditRoute(g *remoteGuard, method string, segs []string) (route, id string) {
	parts := make([]string, len(g.route.segs))
	for i, p := range g.route.segs {
		parts[i] = p
		if p == "{}" {
			parts[i] = "{id}"
			if id == "" {
				id = remoteSafeText(segs[i], remoteIDSegmentMax)
			}
		}
	}
	return method + " /" + strings.Join(parts, "/"), id
}

func remoteSafeText(s string, max int) string {
	var b strings.Builder
	for _, r := range s {
		if r == utf8.RuneError || unicode.IsControl(r) || unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) {
			r = '?'
		}
		if b.Len()+utf8.RuneLen(r) > max {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

func remoteSegsMatch(pattern, segs []string) bool {
	return len(pattern) == len(segs) && remoteRouteSegsFit(pattern, segs)
}

type remoteConfirm struct {
	device, method, path string
	bodyHash             [sha256.Size]byte
	expires              time.Time
}

var remoteConfirms = struct {
	sync.Mutex
	m map[string]remoteConfirm
}{m: map[string]remoteConfirm{}}

func remoteConfirmIssue(device, method, path string, hash [sha256.Size]byte) (string, time.Time) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic(fmt.Sprintf("server: remote confirm id: crypto/rand failed: %v", err))
	}
	id := hex.EncodeToString(raw[:])
	now := remoteGuardNow()
	exp := now.Add(remoteConfirmTTL)
	remoteConfirms.Lock()
	defer remoteConfirms.Unlock()
	for k, c := range remoteConfirms.m {
		if !now.Before(c.expires) {
			delete(remoteConfirms.m, k)
		}
	}
	for len(remoteConfirms.m) >= remoteConfirmMax {
		oldest, first := "", true
		var oldestAt time.Time
		for k, c := range remoteConfirms.m {
			if first || c.expires.Before(oldestAt) {
				oldest, oldestAt, first = k, c.expires, false
			}
		}
		delete(remoteConfirms.m, oldest)
	}
	remoteConfirms.m[id] = remoteConfirm{device, method, path, hash, exp}
	return id, exp
}

func remoteConfirmConsume(id, device, method, path string, hash [sha256.Size]byte) bool {
	remoteConfirms.Lock()
	c, ok := remoteConfirms.m[id]
	delete(remoteConfirms.m, id)
	remoteConfirms.Unlock()
	return ok && remoteGuardNow().Before(c.expires) &&
		c.device == device && c.method == method && c.path == path && c.bodyHash == hash
}

type remoteGuardInfo struct {
	settings  bool
	deviceID  string
	route     string
	sessionID string
	change    remoteChange
	confirmID string
}

func remoteWriteGuard(w http.ResponseWriter, r *http.Request) (ok bool) {
	_, ok = remoteGuardCheck(w, r, nil)
	return ok
}

func remoteGuardCheck(w http.ResponseWriter, req *http.Request, rt *Router) (*remoteGuardInfo, bool) {
	if req.Method == http.MethodGet || req.Method == http.MethodHead || req.Method == http.MethodOptions {
		return nil, true
	}
	g, segs, device, raw, ok := remoteGuardPrecheck(w, req)
	if !ok {
		return nil, false
	}
	change := g.classify(rt, parseRemoteBody(raw), segs)
	if remoteBodyRefused(w, change, raw) {
		return nil, false
	}
	route, id := remoteAuditRoute(g, req.Method, segs)
	info := &remoteGuardInfo{
		settings: g.settings, deviceID: device,
		route: route, sessionID: id, change: change,
	}
	if !change.Weakening {
		return info, true
	}
	if change.Refuse != "" {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": change.Refuse, "code": "harden_only",
		})
		return nil, false
	}
	hash := sha256.Sum256(raw)
	if id := req.Header.Get(remoteConfirmHeader); id != "" &&
		remoteConfirmConsume(id, device, req.Method, req.URL.Path, hash) {
		info.confirmID = id
		return info, true
	}
	id, exp := remoteConfirmIssue(device, req.Method, req.URL.Path, hash)
	writeJSON(w, http.StatusPreconditionRequired, map[string]any{
		"error":     "confirm_required",
		"code":      "confirm_required",
		"confirmId": id,
		"summary":   change.summary(),
		"expiresAt": exp.UTC().Format(time.RFC3339),
	})
	return nil, false
}

func remoteGuardPrecheck(w http.ResponseWriter, req *http.Request) (g *remoteGuard, segs []string, device string, raw []byte, ok bool) {
	g, segs = remoteGuardFor(req.Method, req.URL.Path)
	if g == nil {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden", "code": "no_guard"})
		return nil, nil, "", nil, false
	}
	device, bad := remoteDeviceID(req, g.settings)
	if bad != "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": bad})
		return nil, nil, "", nil, false
	}
	raw, tooBig := readRemoteBody(req)
	if tooBig {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "body_too_large"})
		return nil, nil, "", nil, false
	}
	return g, segs, device, raw, true
}

func remoteDeviceID(req *http.Request, required bool) (id, errCode string) {
	vals := req.Header.Values(remoteDeviceIDHeader)
	if len(vals) == 0 || (len(vals) == 1 && vals[0] == "") {
		if required {
			return "", "device_id_required"
		}
		return "", ""
	}
	if len(vals) > 1 {
		return "", "device_id_invalid"
	}
	id = strings.ToLower(vals[0])
	if !remoteDeviceIDRe().MatchString(id) {
		return "", "device_id_invalid"
	}
	return id, ""
}

func readRemoteBody(req *http.Request) (raw []byte, tooBig bool) {
	if req.Body == nil || req.Body == http.NoBody {
		return nil, false
	}
	raw, _ = io.ReadAll(io.LimitReader(req.Body, remoteGuardBodyMax+1))
	_ = req.Body.Close()
	if len(raw) > remoteGuardBodyMax {
		return nil, true
	}
	req.Body = io.NopCloser(bytes.NewReader(raw))
	return raw, false
}

type remoteStatusWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (s *remoteStatusWriter) WriteHeader(code int) {
	if !s.wrote {
		s.status, s.wrote = code, true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *remoteStatusWriter) Write(b []byte) (int, error) {
	if !s.wrote {
		s.status, s.wrote = http.StatusOK, true
	}
	return s.ResponseWriter.Write(b)
}

func (s *remoteStatusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func (r *Router) serveRemoteGuarded(w http.ResponseWriter, req *http.Request, next http.Handler) {
	info, ok := remoteGuardCheck(w, req, r)
	if !ok {
		return
	}
	if info == nil || !(info.settings || info.change.Weakening || info.change.Audit) {
		next.ServeHTTP(w, req)
		return
	}
	if info.change.Weakening && info.confirmID != "" {
		req = req.WithContext(context.WithValue(req.Context(), remoteConfirmedCtxKey{}, true))
	}
	rec := &remoteStatusWriter{ResponseWriter: w, status: http.StatusOK}
	next.ServeHTTP(rec, req)
	if rec.status >= 200 && rec.status < 300 {
		r.remoteSettingsAudit(req, info)
	}
}

type remoteAuditInput struct {
	DeviceID  string `json:"deviceId"`
	Route     string `json:"route"`
	Key       string `json:"key"`
	Old       any    `json:"old"`
	New       any    `json:"new"`
	Weakening bool   `json:"weakening"`
	ConfirmID string `json:"confirmId,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
}

func (r *Router) remoteSettingsAudit(req *http.Request, info *remoteGuardInfo) {
	if r.db == nil {
		return
	}
	input, _ := json.Marshal(remoteAuditInput{
		DeviceID: info.deviceID, Route: info.route, Key: info.change.Key,
		Old: info.change.Old, New: info.change.New,
		Weakening: info.change.Weakening, ConfirmID: info.confirmID,
		SessionID: info.sessionID,
	})
	zero := int64(0)
	source, client := "daemon", remoteAuditClient
	entry := db.AuditEntry{
		ID:             randomUUID(),
		Tool:           remoteAuditTool,
		Input:          string(input),
		Decision:       "log",
		Timestamp:      remoteGuardNow().Unix(),
		DurationNS:     &zero,
		RulesEvaluated: &zero,
		Source:         &source,
		Client:         &client,
	}
	if host := acceptPeerHost(req.RemoteAddr); host != "" {
		entry.ClientIP = &host
	}
	if err := r.db.LogAudit(context.Background(), entry); err != nil {
		acceptLogf("[remote/settings] audit: route=%q key=%q device=%q: write failed: %v",
			info.route, info.change.Key, info.deviceID, err)
	}
}
