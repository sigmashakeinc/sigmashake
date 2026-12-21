package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/engine"
	"github.com/sigmashakeinc/ssg-go/internal/goengine"
	"github.com/sigmashakeinc/ssg-go/internal/serialize"
	"github.com/sigmashakeinc/ssg-go/internal/tomlupsert"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

const evalModeFrameRingCap = 500

var evalModeFrameRing = struct {
	sync.Mutex
	buf []json.RawMessage
}{}

func pushGoFrames(frames []json.RawMessage) {
	if len(frames) == 0 {
		return
	}
	evalModeFrameRing.Lock()
	defer evalModeFrameRing.Unlock()
	for _, f := range frames {
		if len(evalModeFrameRing.buf) >= evalModeFrameRingCap {
			copy(evalModeFrameRing.buf, evalModeFrameRing.buf[1:])
			evalModeFrameRing.buf = evalModeFrameRing.buf[:len(evalModeFrameRing.buf)-1]
		}
		evalModeFrameRing.buf = append(evalModeFrameRing.buf, f)
	}
}

func getGoFrames(traceID string, limit int) []json.RawMessage {
	evalModeFrameRing.Lock()
	src := evalModeFrameRing.buf
	cp := make([]json.RawMessage, len(src))
	copy(cp, src)
	evalModeFrameRing.Unlock()

	if traceID != "" {
		filtered := cp[:0:len(cp)]
		for _, raw := range cp {
			var hdr struct {
				TraceID string `json:"trace_id"`
			}
			if json.Unmarshal(raw, &hdr) == nil && hdr.TraceID == traceID {
				filtered = append(filtered, raw)
			}
		}
		cp = filtered
	}

	if limit <= 0 || limit >= len(cp) {
		return cp
	}
	return cp[len(cp)-limit:]
}

const (
	evalModeRearmCapMs int64 = 30 * 86_400_000

	evalModeBurstBatchMax    = 200
	evalModeFrameBatchMax    = evalModeBurstBatchMax * 4
	evalModeLifecycleMax     = 64
	evalModeToolUseIDMaxLen  = 128
	evalModeToolNameMaxBytes = 256
)

func (r *Router) registerEvalMode() {
	r.mux.HandleFunc("GET /api/json/mode", r.handleGetMode)
	r.mux.HandleFunc("POST /api/json/mode", r.handlePostMode)
	r.mux.HandleFunc("GET /api/json/ask-mode", r.handleGetAskMode)
	r.mux.HandleFunc("POST /api/json/ask-mode", r.handlePostAskMode)
	r.mux.HandleFunc("POST /api/json/eval-dry-run", r.handlePostEvalDryRun)
	r.mux.HandleFunc("POST /api/notify-eval", r.handlePostNotifyEval)
	r.mux.HandleFunc("POST /api/notify-tool-complete", r.handlePostNotifyToolComplete)
	r.mux.HandleFunc("POST /api/notify-daemon-ready", r.handlePostNotifyDaemonReady)
}

type evalModeState struct {
	Mode    string `json:"mode"`
	SetAt   int64  `json:"setAt"`
	RearmAt int64  `json:"rearmAt,omitempty"`
	SetBy   string `json:"setBy,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

func evalModeIsValid(v string) bool {
	switch v {
	case "on", "soft", "audit", "off":
		return true
	}
	return false
}

func evalModeIsValidSetBy(v string) bool {
	switch v {
	case "cli", "dashboard", "api", "rearm":
		return true
	}
	return false
}

func evalModeStatePath() string { return config.Path("mode-state.json") }

func evalModeReadState() evalModeState {
	def := evalModeState{Mode: "on", SetAt: 0}
	data, err := os.ReadFile(evalModeStatePath())
	if err != nil {
		return def
	}
	var raw struct {
		Mode    string  `json:"mode"`
		SetAt   float64 `json:"setAt"`
		RearmAt float64 `json:"rearmAt"`
		SetBy   string  `json:"setBy"`
		Reason  string  `json:"reason"`
	}
	if json.Unmarshal(data, &raw) != nil {
		return def
	}
	if !evalModeIsValid(raw.Mode) {
		return def
	}
	st := evalModeState{Mode: raw.Mode, SetAt: int64(raw.SetAt)}
	if raw.RearmAt > 0 {
		st.RearmAt = int64(raw.RearmAt)
	}
	if evalModeIsValidSetBy(raw.SetBy) {
		st.SetBy = raw.SetBy
	}
	if raw.Reason != "" {
		st.Reason = raw.Reason
	}
	now := time.Now().UnixMilli()
	if st.RearmAt != 0 && now >= st.RearmAt {
		return evalModeState{Mode: "on", SetAt: st.SetAt}
	}
	return st
}

func evalModeWriteState(state evalModeState) error {
	p := evalModeStatePath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func (r *Router) handleGetMode(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, evalModeReadState())
}

type evalModePostBody struct {
	Mode   string   `json:"mode"`
	ForMs  *float64 `json:"forMs"`
	Reason *string  `json:"reason"`
}

func (r *Router) handlePostMode(w http.ResponseWriter, req *http.Request) {
	var body evalModePostBody
	if err := readJSONBody(req, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	if !evalModeIsValid(body.Mode) {
		writeError(w, http.StatusBadRequest, `mode must be "on", "soft", "audit", or "off"`)
		return
	}

	now := time.Now().UnixMilli()

	rearmAt := evalModeRearmAt(body.ForMs, now)

	state := evalModeState{
		Mode:  body.Mode,
		SetAt: now,
		SetBy: "dashboard",
	}
	if body.Mode != "on" && rearmAt != 0 {
		state.RearmAt = rearmAt
	}
	if body.Reason != nil {
		state.Reason = *body.Reason
	}

	_ = evalModeWriteState(state)

	r.hub.Broadcast("mode-changed", map[string]any{"mode": body.Mode})

	writeJSON(w, http.StatusOK, evalModeReadState())
}

func evalModeRearmAt(forMs *float64, now int64) int64 {
	if forMs == nil {
		return 0
	}
	fm := *forMs
	if fm > 0 && !math.IsInf(fm, 0) && !math.IsNaN(fm) {
		capped := int64(fm)
		if capped > evalModeRearmCapMs {
			capped = evalModeRearmCapMs
		}
		return now + capped
	}
	return 0
}

func evalModeDashboardConfigPath() string {
	if os.Getenv("SSG_DESKTOP") != "" {
		return config.Path("config.toml")
	}
	rel := filepath.Join(".sigmashake", "config.toml")
	if abs, err := filepath.Abs(rel); err == nil {
		return abs
	}
	return rel
}

func evalModeAskConfigPath() string {
	if os.Getenv("SSG_DESKTOP") != "" {
		return config.Path("config.toml")
	}
	return filepath.Join(config.ProjectRoot(), ".sigmashake", "config.toml")
}

func evalModeIsValidAskMode(v string) bool {
	switch v {
	case "native", "tty", "dashboard":
		return true
	}
	return false
}

func evalModeReadAskMode(configPath string) string {
	f, err := os.Open(configPath)
	if err != nil {
		return "native"
	}
	defer func() { _ = f.Close() }()

	cur := ""
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			cur = strings.TrimSpace(line[1 : len(line)-1])
			continue
		}
		if cur != "hook" {
			continue
		}
		if val := evalModeReadAskModeValue(line); val != "" {
			return val
		}
	}
	return "native"
}

func evalModeReadAskModeValue(line string) string {
	eq := strings.IndexByte(line, '=')
	if eq < 0 {
		return ""
	}
	if strings.TrimSpace(line[:eq]) != "ask_mode" {
		return ""
	}
	val := line[eq+1:]
	if i := strings.IndexByte(val, '#'); i >= 0 {
		val = val[:i]
	}
	val = strings.TrimSpace(val)
	return strings.Trim(val, `"'`)
}

func evalModeWriteAskMode(configPath, mode string) error {
	return tomlupsert.Upsert(configPath, "hook", "ask_mode", `"`+mode+`"`)
}

func evalModeAtomicWrite(path, content string) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (r *Router) handleGetAskMode(w http.ResponseWriter, _ *http.Request) {
	mode := evalModeReadAskMode(evalModeAskConfigPath())
	writeJSON(w, http.StatusOK, map[string]any{"mode": mode})
}

type evalModeAskModeBody struct {
	Mode string `json:"mode"`
}

func (r *Router) handlePostAskMode(w http.ResponseWriter, req *http.Request) {
	var body evalModeAskModeBody
	if err := readJSONBody(req, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	if !evalModeIsValidAskMode(body.Mode) {
		writeError(w, http.StatusBadRequest, `mode must be "native", "tty", or "dashboard"`)
		return
	}
	if err := evalModeWriteAskMode(evalModeAskConfigPath(), body.Mode); err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to persist ask_mode: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mode": body.Mode})
}

func (r *Router) handlePostEvalDryRun(w http.ResponseWriter, req *http.Request) {

	var raw map[string]any
	if err := readJSONBody(req, &raw); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	if msg := evalModeValidateToolCall(raw); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}

	tool, _ := raw["tool"].(string)
	inputObj, _ := raw["input"].(map[string]any)
	pidInt := evalModeDryRunPID(raw)
	inputJSON, err := json.Marshal(inputObj)
	if err != nil {
		inputJSON = json.RawMessage("{}")
	}
	inputJSON = wire.InjectAgentContext(inputJSON, wire.DryRunContext(raw))

	rulesEvaluated, evalResult := r.evalModeDryRunEval(req.Context(), tool, inputJSON, pidInt)

	writeJSON(w, http.StatusOK, evalModeDryRunResponse(rulesEvaluated, evalResult))
}

func evalModeDryRunPID(raw map[string]any) int {
	if pidRaw, ok := raw["pid"]; ok && pidRaw != nil {
		if f, ok := pidRaw.(float64); ok && !math.IsNaN(f) {
			return int(f)
		}
	}
	return 0
}

func (r *Router) evalModeDryRunEval(ctx context.Context, tool string, inputJSON []byte, pid int) (int, *wire.EvalResult) {
	goAdapter := r.lazyGoAdapter()
	if r.db == nil {
		return 0, nil
	}
	dbRules, listErr := r.db.ListRules(ctx)
	if listErr != nil {
		fmt.Fprintf(os.Stderr, "server: dry-run: list rules: %v\n", listErr)
		return 0, nil
	}
	return len(dbRules), evalModeDryRunMatch(goAdapter, dbRules, tool, inputJSON, pid)
}

func evalModeDryRunMatch(goAdapter *goengine.GoEvalAdapter, dbRules []db.Rule, tool string, inputJSON []byte, pid int) *wire.EvalResult {
	_, _, ruleMeta, _, serErr := serialize.BuildWire(dbRules)
	if serErr != nil {
		ruleMeta = make([]engine.RuleMeta, len(dbRules))
	}
	if loadErr := goAdapter.LoadRulesFromDB(dbRules, ruleMeta, true); loadErr != nil {
		return nil
	}
	resp := goAdapter.Engine().Evaluate(goengine.EvalRequest{
		Tool:                 tool,
		Input:                inputJSON,
		PID:                  pid,
		RuleWriteEnforcement: false,
	})
	if resp.Matched && resp.Result != nil {
		return resp.Result
	}
	return nil
}

func evalModeDryRunResponse(rulesEvaluated int, evalResult *wire.EvalResult) map[string]any {
	resp := map[string]any{
		"decision":        wire.Allow,
		"rule_id":         nil,
		"reason":          nil,
		"rules_evaluated": rulesEvaluated,
	}
	if evalResult != nil {
		resp["decision"] = evalResult.Decision
		if evalResult.RuleID != "" {
			resp["rule_id"] = evalResult.RuleID
		}
		if evalResult.Reason != "" {
			resp["reason"] = evalResult.Reason
		}
	}
	return resp
}

func evalModeValidateToolCall(obj map[string]any) string {
	if obj == nil {
		return "toolCall: expected object"
	}
	tool, ok := obj["tool"].(string)
	if !ok {
		return "toolCall.tool: expected string"
	}
	if len(tool) > evalModeToolNameMaxBytes {
		return "toolCall.tool: exceeds 256 chars"
	}
	if _, ok := obj["input"].(map[string]any); !ok {
		return "toolCall.input: expected object"
	}
	if pidRaw, present := obj["pid"]; present && pidRaw != nil {
		f, ok := pidRaw.(float64)
		if !ok || math.IsNaN(f) {
			return "toolCall.pid: expected number"
		}
	}
	return ""
}

type evalModeNotifyEvalBody struct {
	Bursts    []json.RawMessage `json:"bursts"`
	Frames    []json.RawMessage `json:"frames"`
	Lifecycle []json.RawMessage `json:"lifecycle"`
}

func (r *Router) handlePostNotifyEval(w http.ResponseWriter, req *http.Request) {
	var body evalModeNotifyEvalBody
	_ = readJSONBody(req, &body)

	bursts := evalModeCap(body.Bursts, evalModeBurstBatchMax)
	frames := evalModeCap(body.Frames, evalModeFrameBatchMax)
	lifecycle := evalModeCap(body.Lifecycle, evalModeLifecycleMax)

	if len(bursts) > 0 {
		r.hub.Broadcast("eval-burst", map[string]any{"bursts": bursts})
	}
	if len(frames) > 0 {
		pushGoFrames(frames)
		r.hub.Broadcast("debug-frame", map[string]any{"frames": frames})
	}
	if len(lifecycle) > 0 {
		r.hub.Broadcast("session-lifecycle", map[string]any{"events": lifecycle})
	}

	r.store.UpdateLastEval()

	r.auditSnap.invalidate()
	r.announceAuditRows()

	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (r *Router) announceAuditRows() {
	r.hub.Broadcast("activity-updated", nil)
	r.hub.Broadcast("counters-updated", nil)
	if r.store.claimPendingChange() {
		r.hub.Broadcast("pending-changed", nil)
	}
}

func evalModeCap(s []json.RawMessage, n int) []json.RawMessage {
	if len(s) > n {
		return s[:n]
	}
	return s
}

type evalModeToolCompleteBody struct {
	ToolUseID  *string  `json:"tool_use_id"`
	OutputTok  *float64 `json:"output_tokens"`
	TsMs       *float64 `json:"ts_ms"`
	DurationMs *float64 `json:"duration_ms"`
}

func (r *Router) handlePostNotifyToolComplete(w http.ResponseWriter, req *http.Request) {
	var body evalModeToolCompleteBody
	if err := readJSONBody(req, &body); err == nil {
		if payload := evalModeBuildCompletePayload(&body); payload != nil {
			r.hub.Broadcast("eval-burst-complete", payload)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func evalModeBuildCompletePayload(b *evalModeToolCompleteBody) map[string]any {
	if b.ToolUseID == nil || b.OutputTok == nil || b.TsMs == nil {
		return nil
	}
	tuid := *b.ToolUseID
	out := *b.OutputTok
	ts := *b.TsMs
	if !evalModeCompleteFieldsValid(tuid, out, ts) {
		return nil
	}
	const maxSafeInt = float64(1<<53 - 1)
	roundedOut := math.Round(math.Min(out, maxSafeInt))

	payload := map[string]any{
		"ts_ms":         ts,
		"tool_use_id":   tuid,
		"output_tokens": int64(roundedOut),
	}
	if b.DurationMs != nil {
		dm := *b.DurationMs
		if !evalModeNotFinite(dm) && dm >= 0 {
			payload["duration_ms"] = int64(math.Round(dm))
		}
	}
	return payload
}

func evalModeCompleteFieldsValid(tuid string, out, ts float64) bool {
	if len(tuid) == 0 || len(tuid) > evalModeToolUseIDMaxLen {
		return false
	}
	if evalModeNotFinite(out) || out < 0 {
		return false
	}
	return !evalModeNotFinite(ts) && ts > 0
}

func evalModeNotFinite(v float64) bool {
	return math.IsNaN(v) || math.IsInf(v, 0)
}

func (r *Router) handlePostNotifyDaemonReady(w http.ResponseWriter, _ *http.Request) {
	r.store.SetDaemonStatus("running")

	r.hub.Broadcast("counters-updated", nil)
	r.hub.Broadcast("runtime-tick", nil)

	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
