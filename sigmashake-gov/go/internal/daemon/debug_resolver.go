package daemon

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/debugframe"
)

//goperf:ignore GP001 wire key order
type debugEnvelope struct {
	OK           bool   `json:"ok"`
	URI          string `json:"uri"`
	FetchedAtMs  int64  `json:"fetched_at_ms"`
	SnapshotHash string `json:"snapshot_hash"`
	Lens         string `json:"lens"`
	Data         any    `json:"data"`
	Stale        bool   `json:"stale,omitempty"`
	AgeMs        int64  `json:"age_ms,omitempty"`
	Unchanged    bool   `json:"unchanged,omitempty"`
}

type debugErrorEnvelope struct {
	OK    bool   `json:"ok"`
	URI   string `json:"uri,omitempty"`
	Error string `json:"error"`
}

func debugError(uri, msg string) debugErrorEnvelope {
	return debugErrorEnvelope{OK: false, URI: uri, Error: msg}
}

func newDebugEnvelope(uri, lens string, data any, nowMs int64) debugEnvelope {
	return debugEnvelope{
		OK:           true,
		URI:          uri,
		FetchedAtMs:  nowMs,
		SnapshotHash: debugframe.FastHash(data),
		Lens:         lens,
		Data:         data,
	}
}

func maybeUnchanged(env debugEnvelope, since string) debugEnvelope {
	if since != "" && since == env.SnapshotHash {
		return debugEnvelope{
			OK:           true,
			URI:          env.URI,
			FetchedAtMs:  env.FetchedAtMs,
			SnapshotHash: env.SnapshotHash,
			Lens:         env.Lens,
			Data:         nil,
			Unchanged:    true,
		}
	}
	return env
}

const (
	debugCacheTTL        = 30 * time.Second
	debugCacheMaxEntries = 256
)

type debugCacheEntry struct {
	env debugEnvelope
	at  time.Time
}

type debugCache struct {
	mu      sync.Mutex
	entries map[string]debugCacheEntry
	order   []string
}

func (c *debugCache) set(uri string, env debugEnvelope, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]debugCacheEntry, debugCacheMaxEntries)
	}
	if _, exists := c.entries[uri]; exists {
		for i, k := range c.order {
			if k == uri {
				c.order = append(c.order[:i], c.order[i+1:]...)
				break
			}
		}
	} else if len(c.order) >= debugCacheMaxEntries {
		delete(c.entries, c.order[0])
		c.order = c.order[1:]
	}
	c.entries[uri] = debugCacheEntry{env: env, at: now}
	c.order = append(c.order, uri)
}

func (c *debugCache) get(uri string, now time.Time) (debugEnvelope, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[uri]
	if !ok {
		return debugEnvelope{}, false
	}
	age := now.Sub(e.at)
	if age > debugCacheTTL {
		return debugEnvelope{}, false
	}
	env := e.env
	env.Stale = true
	env.AgeMs = age.Milliseconds()
	return env, true
}

type debugURI struct {
	Source   string
	Segments []string
	Query    url.Values
}

func parseDebugURI(uri string) (debugURI, bool, string) {
	const scheme = "ssg://"
	if !strings.HasPrefix(uri, scheme) {
		return debugURI{}, false, "expected ssg:// URI, got " + uri
	}
	rest := uri[len(scheme):]
	pathPart, queryPart := rest, ""
	if i := strings.Index(rest, "?"); i >= 0 {
		pathPart, queryPart = rest[:i], rest[i+1:]
	}
	if pathPart == "" {
		return debugURI{}, false, "URI missing source: " + uri
	}
	parts := strings.Split(pathPart, "/")
	if parts[0] == "" {
		return debugURI{}, false, "URI missing source: " + uri
	}
	q, err := url.ParseQuery(queryPart)
	if err != nil {
		q = url.Values{}
	}
	return debugURI{Source: parts[0], Segments: parts[1:], Query: q}, true, ""
}

func debugQueryInt(q url.Values, key string, def, min, max int) int {
	raw := q.Get(key)
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v == 0 {
		v = def
	}
	if v < min {
		v = min
	}
	if v > max {
		v = max
	}
	return v
}

type debugResolveOpts struct {
	Since string
	Lens  string
	Limit *int
}

func (d *Daemon) frameRing() *debugframe.Ring {
	if d.frames != nil {
		return d.frames
	}
	return debugframe.Default()
}

func (d *Daemon) resolveDebugURI(uri string, opts debugResolveOpts) any {
	now := time.Now()

	parsed, ok, parseErr := parseDebugURI(uri)
	if !ok {
		return debugError(uri, parseErr)
	}

	lens := opts.Lens
	if lens == "" {
		lens = parsed.Query.Get("lens")
	}
	if lens == "" {
		lens = "json"
	}

	if parsed.Source == "desktop" {
		if len(parsed.Segments) > 0 && parsed.Segments[0] == "screenshot" {
			data, err := resolveDesktopScreenshot(parsed.Query)
			if err != nil {
				return debugError(uri, err.Error())
			}
			env := newDebugEnvelope(uri, lens, data, now.UnixMilli())
			return maybeUnchanged(env, opts.Since)
		}
		return debugError(uri, "unresolvable URI: "+uri)
	}

	data, lensOut, err := d.resolveFresh(parsed, lens, opts)
	if err != nil {
		if cached, hit := d.debugCache.get(uri, now); hit {
			return cached
		}
		return debugError(uri, err.Error())
	}

	env := newDebugEnvelope(uri, lensOut, data, now.UnixMilli())
	d.debugCache.set(uri, env, now)
	return maybeUnchanged(env, opts.Since)
}

type debugUnsupportedError struct{ msg string }

func (e *debugUnsupportedError) Error() string { return e.msg }

func unsupported(uri, reason string) error {
	return &debugUnsupportedError{msg: "unsupported: " + uri + " — " + reason}
}

func (d *Daemon) resolveFresh(u debugURI, lens string, opts debugResolveOpts) (any, string, error) {
	uri := "ssg://" + u.Source + "/" + strings.Join(u.Segments, "/")
	sub := ""
	if len(u.Segments) > 0 {
		sub = u.Segments[0]
	}

	var (
		data    any
		outLens string
		handled bool
		err     error
	)
	switch u.Source {
	case "daemon":
		data, outLens, handled, err = d.resolveFreshDaemon(sub, lens)
	case "audit":
		data, outLens, handled, err = d.resolveFreshAudit(u, sub, lens, opts)
	case "frames":
		data, outLens, handled, err = d.resolveFreshFrames(u, sub, lens, opts)
	case "rules":
		data, outLens, handled, err = d.resolveFreshRules(u, sub, lens)
	case "rca":
		data, outLens, handled, err = d.resolveFreshRCA(sub)
	case "native":
		if sub == "stats" {
			return d.handleNativeStats(), "gauges", nil
		}
	}
	if handled {
		return data, outLens, err
	}
	return nil, lens, unsupported(uri, "no such source/path in this daemon; try ssg://daemon/state, ssg://audit/recent, ssg://frames/recent, ssg://rules/list or ssg://rca/current")
}

func (d *Daemon) resolveFreshDaemon(sub, lens string) (data any, outLens string, handled bool, err error) {
	switch sub {
	case "state":
		return d.handleDaemonState(), lens, true, nil
	case "metrics":
		return d.handleDaemonMetrics(), "gauges", true, nil
	}
	return nil, lens, false, nil
}

func (d *Daemon) resolveFreshAudit(u debugURI, sub, lens string, opts debugResolveOpts) (data any, outLens string, handled bool, err error) {
	if sub == "recent" {
		data, err := d.handleAuditRecent(u.Query, opts.Limit)
		return data, lens, true, err
	}
	if sub != "" && len(u.Segments) == 1 {
		data, err := d.handleAuditByID(sub)
		return data, lens, true, err
	}
	return nil, lens, false, nil
}

func (d *Daemon) resolveFreshFrames(u debugURI, sub, lens string, opts debugResolveOpts) (data any, outLens string, handled bool, err error) {
	switch {
	case sub == "recent":
		return d.handleFramesRecent(u.Query, opts.Limit), "timeline", true, nil
	case sub != "" && len(u.Segments) >= 2 && u.Segments[1] != "":
		return d.handleFrameByID(sub, u.Segments[1]), lens, true, nil
	case sub != "":
		return d.handleFramesForTrace(sub, u.Query, opts.Limit), "timeline", true, nil
	}
	return nil, lens, false, nil
}

func (d *Daemon) resolveFreshRules(u debugURI, sub, lens string) (data any, outLens string, handled bool, err error) {
	if sub == "" || sub == "list" {
		data, err := d.handleRulesList(u.Query)
		return data, lens, true, err
	}
	data, err = d.handleRuleByID(sub)
	return data, "rule-source", true, err
}

func (d *Daemon) resolveFreshRCA(sub string) (data any, outLens string, handled bool, err error) {
	if sub == "" || sub == "current" {
		return d.handleRcaCurrent(), "rca-pack", true, nil
	}
	return d.handleRcaByID(sub), "rca-pack", true, nil
}

func (d *Daemon) handleDaemonState() map[string]any {
	degraded, degradedReason := d.isDegradedWithReason("")
	ring := d.frameRing()

	return map[string]any{
		"uptime_ms":          time.Since(d.startedAt).Milliseconds(),
		"pid":                os.Getpid(),
		"version":            d.version,
		"rules_loaded":       d.rulesLoaded.Load(),
		"rules_enabled":      d.rulesEnabled.Load(),
		"engine_available":   d.eval != nil,
		"audit_worker_ready": d.audit != nil,
		"db_available":       d.database != nil,
		"degraded":           degraded,
		"degraded_reason":    degradedReason,
		"frame_ring_size":    ring.Count(),
		"frame_ring_dropped": ring.Dropped(),
		"frame_ring_cap":     debugframe.RingMax,
		"rca_pack_count":     d.rca.count(),
		"daily_eval_count":   d.evalsToday.Load(),
		"eval_limit":         nil,
		"evals_total":        d.evals.Load(),
		"blocked_total":      d.blocked.Load(),
		"forced_total":       d.forced.Load(),
		"debug_enabled":      debugframe.Enabled(),
	}
}

func (d *Daemon) handleDaemonMetrics() map[string]any {
	m := d.evalObservabilityJSON()
	delete(m, "ok")
	m["uptime_ms"] = time.Since(d.startedAt).Milliseconds()
	m["evals_total"] = d.evals.Load()
	m["blocked_total"] = d.blocked.Load()
	m["forced_total"] = d.forced.Load()
	m["latency_percentiles"] = nil
	m["latency_percentiles_note"] = "not available: this daemon keeps an explicit-bucket histogram, not raw latency samples — use eval_latency_by_decision"
	return m
}

func (d *Daemon) handleAuditRecent(q url.Values, override *int) (map[string]any, error) {
	limit := debugQueryInt(q, "limit", 20, 1, 200)
	if override != nil {
		limit = *override
		if limit < 1 {
			limit = 1
		}
		if limit > 200 {
			limit = 200
		}
	}
	if d.database == nil {
		return map[string]any{"rows": []db.AuditRow{}, "count": 0, "note": "db unavailable"}, nil
	}
	rows, err := d.database.QueryAuditRecent(context.Background(), limit)
	if err != nil {
		return nil, err
	}
	return map[string]any{"rows": rows, "count": len(rows)}, nil
}

func (d *Daemon) handleAuditByID(id string) (map[string]any, error) {
	if d.database == nil {
		return map[string]any{"row": nil, "note": "db unavailable"}, nil
	}
	row, err := d.database.QueryAuditByID(context.Background(), id)
	if err != nil {
		return nil, err
	}
	return map[string]any{"row": row}, nil
}

func debugFrameLimit(q url.Values, override *int, def int) int {
	if override != nil {
		v := *override
		if v < 1 {
			v = def
		}
		if v > 5000 {
			v = 5000
		}
		return v
	}
	return debugQueryInt(q, "limit", def, 1, 5000)
}

func debugSinceMs(q url.Values) *int64 {
	raw := q.Get("since_ms")
	if raw == "" {
		return nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return nil
	}
	return &v
}

func mergeFrames(persisted, ring []debugframe.Frame, limit int) []debugframe.Frame {
	seen := make(map[string]struct{}, len(ring))
	for _, f := range ring {
		seen[f.FrameID] = struct{}{}
	}
	merged := make([]debugframe.Frame, 0, len(persisted)+len(ring))
	for _, f := range persisted {
		if _, dup := seen[f.FrameID]; !dup {
			merged = append(merged, f)
		}
	}
	merged = append(merged, ring...)
	sort.SliceStable(merged, func(i, j int) bool {
		return frameStartBefore(merged[i], merged[j])
	})
	if limit > 0 && len(merged) > limit {
		merged = merged[len(merged)-limit:]
	}
	return merged
}

func frameStartBefore(a, b debugframe.Frame) bool {
	if len(a.TsStartNs) != len(b.TsStartNs) {
		return len(a.TsStartNs) < len(b.TsStartNs)
	}
	return a.TsStartNs < b.TsStartNs
}

func framesFromRows(rows []db.DebugFrameRow) []debugframe.Frame {
	out := make([]debugframe.Frame, 0, len(rows))
	for _, r := range rows {
		f := debugframe.Frame{
			FrameID:      r.FrameID,
			TraceID:      r.TraceID,
			Stage:        debugframe.Stage(r.Stage),
			Tool:         r.Tool,
			TsStartNs:    r.TsStartNs,
			TsEndNs:      r.TsEndNs,
			Result:       debugframe.Result(r.Result),
			SnapshotHash: r.SnapshotHash,
		}
		if r.ParentFrameID != nil {
			f.ParentFrameID = *r.ParentFrameID
		}
		if r.RuleID != nil {
			f.RuleID = *r.RuleID
		}
		if r.InputPreview != nil {
			f.InputPreview = *r.InputPreview
		}
		if r.ErrorJSON != nil && *r.ErrorJSON != "" {
			var fe debugframe.FrameError
			if json.Unmarshal([]byte(*r.ErrorJSON), &fe) == nil {
				f.Error = &fe
			}
		}
		out = append(out, f)
	}
	return out
}

func (d *Daemon) persistedFrames(traceID string, sinceMs *int64, limit int) []debugframe.Frame {
	if d.database == nil {
		return nil
	}
	rows, err := d.database.QueryDebugFrames(context.Background(), db.DebugFrameQuery{
		TraceID: traceID, SinceMs: sinceMs, Limit: limit,
	})
	if err != nil {
		return nil
	}
	return framesFromRows(rows)
}

func filterSinceMs(frames []debugframe.Frame, sinceMs *int64) []debugframe.Frame {
	if sinceMs == nil {
		return frames
	}
	out := frames[:0:0]
	for _, f := range frames {
		if f.StartMs() >= *sinceMs {
			out = append(out, f)
		}
	}
	return out
}

func (d *Daemon) handleFramesForTrace(traceID string, q url.Values, override *int) map[string]any {
	limit := debugFrameLimit(q, override, 128)
	sinceMs := debugSinceMs(q)
	ring := d.frameRing().Get(debugframe.GetOpts{TraceID: traceID, Limit: limit})

	if len(ring) < limit {
		if persisted := d.persistedFrames(traceID, sinceMs, limit); len(persisted) > 0 {
			merged := mergeFrames(persisted, ring, limit)
			return map[string]any{"trace_id": traceID, "frames": merged, "count": len(merged)}
		}
	}
	frames := filterSinceMs(ring, sinceMs)
	return map[string]any{"trace_id": traceID, "frames": frames, "count": len(frames)}
}

func (d *Daemon) handleFramesRecent(q url.Values, override *int) map[string]any {
	limit := debugFrameLimit(q, override, 256)
	sinceMs := debugSinceMs(q)
	ring := d.frameRing().Get(debugframe.GetOpts{Limit: limit})

	if len(ring) < limit {
		if persisted := d.persistedFrames("", sinceMs, limit); len(persisted) > 0 {
			merged := mergeFrames(persisted, ring, limit)
			return map[string]any{
				"frames": merged, "count": len(merged), "dropped": d.frameRing().Dropped(),
			}
		}
	}
	frames := filterSinceMs(ring, sinceMs)
	return map[string]any{
		"frames": frames, "count": len(frames), "dropped": d.frameRing().Dropped(),
	}
}

func (d *Daemon) handleFrameByID(traceID, frameID string) map[string]any {
	if f, ok := d.frameRing().GetByID(traceID, frameID); ok {
		return map[string]any{"frame": f}
	}
	for _, f := range d.persistedFrames(traceID, nil, 5000) {
		if f.FrameID == frameID {
			return map[string]any{"frame": f}
		}
	}
	return map[string]any{"frame": nil}
}

type debugRuleView struct {
	ID       string `json:"id"`
	Decision string `json:"decision"`
	Priority int    `json:"priority"`
	Target   string `json:"target"`
	Enabled  bool   `json:"enabled"`
	Severity string `json:"severity,omitempty"`
	Message  string `json:"message,omitempty"`
	Source   string `json:"source_file,omitempty"`
}

func ruleView(r db.Rule) debugRuleView {
	v := debugRuleView{
		ID: r.ID, Decision: r.Decision, Priority: r.Priority,
		Target: r.Target, Enabled: r.Enabled != 0,
		Severity: r.Severity, Message: r.Message,
	}
	if r.SourceFile != nil {
		v.Source = *r.SourceFile
	}
	return v
}

func (d *Daemon) handleRulesList(q url.Values) (map[string]any, error) {
	if d.database == nil {
		return map[string]any{"rules": []debugRuleView{}, "count": 0, "note": "db unavailable"}, nil
	}
	rules, err := d.database.ListRules(context.Background())
	if err != nil {
		return nil, err
	}
	filter := strings.ToLower(q.Get("filter"))
	out := make([]debugRuleView, 0, len(rules))
	for _, r := range rules {
		if filter != "" && !strings.Contains(strings.ToLower(r.ID), filter) {
			continue
		}
		out = append(out, ruleView(r))
	}
	return map[string]any{"rules": out, "count": len(out)}, nil
}

func (d *Daemon) handleRuleByID(ruleID string) (map[string]any, error) {
	if d.database == nil {
		return map[string]any{"rule": nil, "note": "db unavailable"}, nil
	}
	rules, err := d.database.ListRules(context.Background())
	if err != nil {
		return nil, err
	}
	for _, r := range rules {
		if r.ID == ruleID {
			return map[string]any{"rule": ruleView(r)}, nil
		}
	}
	return map[string]any{"rule": nil}, nil
}

func (d *Daemon) handleRcaCurrent() map[string]any {
	if p, ok := d.rca.latest(); ok {
		return map[string]any{"pack": p}
	}
	return map[string]any{"pack": nil}
}

func (d *Daemon) handleRcaByID(id string) map[string]any {
	if p, ok := d.rca.byTraceID(id); ok {
		return map[string]any{"pack": p}
	}
	if p, ok := d.rca.byID(id); ok {
		return map[string]any{"pack": p}
	}
	return map[string]any{"pack": nil}
}

func (d *Daemon) handleNativeStats() map[string]any {
	return map[string]any{
		"available": false,
		"engine":    "go-inprocess",
		"note":      "Native eval engine removed (Go cutover 2026-06-10); the pure-Go in-process engine emits no native spans.",
	}
}

const (
	desktopCaptureDefaultTimeout = 2500 * time.Millisecond
	desktopCapturePollInterval   = 100 * time.Millisecond
)

var desktopCaptureMaxTimeout = 9 * time.Second

type desktopCaptureError struct{ msg string }

func (e *desktopCaptureError) Error() string { return e.msg }

func resolveDesktopScreenshot(q url.Values) (any, error) {
	captureDir := filepath.Join(config.Dir(), "capture-requests")

	timeout := desktopCaptureTimeout(q)
	req := desktopCaptureRequest(q)

	uuid := debugframe.NewTraceID()
	req["uuid"] = uuid
	requestFile := filepath.Join(captureDir, uuid+".json")
	doneFile := filepath.Join(captureDir, uuid+".done.json")

	if err := os.MkdirAll(captureDir, 0o755); err != nil {
		return nil, &desktopCaptureError{msg: "desktop capture: cannot create " + captureDir + ": " + err.Error()}
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, &desktopCaptureError{msg: "desktop capture: " + err.Error()}
	}
	tmpFile := requestFile + ".tmp"
	err = os.WriteFile(tmpFile, payload, 0o600)
	if err == nil {
		err = os.Rename(tmpFile, requestFile)
	}
	if err != nil {
		_ = os.Remove(tmpFile)
		return nil, &desktopCaptureError{msg: "desktop capture: cannot write request: " + err.Error()}
	}
	defer os.Remove(requestFile)

	return desktopCapturePoll(doneFile, timeout)
}

func desktopCaptureTimeout(q url.Values) time.Duration {
	timeout := desktopCaptureDefaultTimeout
	if raw := q.Get("timeout"); raw != "" {
		if ms, err := strconv.Atoi(raw); err == nil && ms > 0 {
			timeout = time.Duration(ms) * time.Millisecond
			if timeout > desktopCaptureMaxTimeout {
				timeout = desktopCaptureMaxTimeout
			}
		}
	}
	return timeout
}

func desktopCaptureRequest(q url.Values) map[string]any {
	windowLabel := q.Get("window")
	if windowLabel == "" {
		windowLabel = "ade"
	}

	req := map[string]any{
		"uuid":            "",
		"window":          windowLabel,
		"selector":        nil,
		"full_page":       q.Get("full_page") == "true",
		"dpr":             nil,
		"requested_at_ms": time.Now().UnixMilli(),
	}
	if sel := q.Get("selector"); sel != "" {
		req["selector"] = sel
	}
	if raw := q.Get("dpr"); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil {
			req["dpr"] = v
		}
	}
	return req
}

func desktopCapturePoll(doneFile string, timeout time.Duration) (any, error) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		time.Sleep(desktopCapturePollInterval)
		raw, err := os.ReadFile(doneFile)
		if err != nil {
			continue
		}
		var resp struct {
			Status string `json:"status"`
			Result any    `json:"result"`
			Error  string `json:"error"`
		}
		if json.Unmarshal(raw, &resp) != nil {
			continue
		}
		os.Remove(doneFile)
		if resp.Status != "ok" {
			msg := resp.Error
			if msg == "" {
				msg = "capture failed"
			}
			return nil, &desktopCaptureError{msg: msg}
		}
		return resp.Result, nil
	}
	return nil, &desktopCaptureError{
		msg: "desktop capture timeout (" + strconv.FormatInt(timeout.Milliseconds(), 10) +
			"ms) — is SigmaShake Desktop running?",
	}
}

type debugURIListing struct {
	URI         string `json:"uri"`
	Description string `json:"description"`
}

func listDebugURIs() []debugURIListing {
	return []debugURIListing{
		{"ssg://daemon/state", "Live daemon state"},
		{"ssg://daemon/metrics", "Eval latency histogram + counters"},
		{"ssg://audit/recent", "Last N audit rows (?limit=, 1-200)"},
		{"ssg://audit/<id>", "One audit row by id"},
		{"ssg://frames/recent", "Newest debug frames across all traces (?limit=)"},
		{"ssg://frames/<trace_id>", "All debug frames for one eval"},
		{"ssg://frames/<trace_id>/<frame_id>", "One debug frame"},
		{"ssg://rules/list", "All loaded rules (?filter=)"},
		{"ssg://rules/<id>", "One rule by id"},
		{"ssg://rca/current", "Current top RCA pack"},
		{"ssg://rca/<trace_id>", "RCA pack for one trace"},
		{"ssg://native/stats", "Native span buffer stats (always offline on Go)"},
		{"ssg://desktop/screenshot?window=ade", "Capture ADE window PNG (desktop must be running)"},
	}
}
