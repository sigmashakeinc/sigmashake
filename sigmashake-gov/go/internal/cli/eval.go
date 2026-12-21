package cli

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/askwait"
	"github.com/sigmashakeinc/ssg-go/internal/auditcrypt"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/engine"
	"github.com/sigmashakeinc/ssg-go/internal/goengine"
	"github.com/sigmashakeinc/ssg-go/internal/guardrails"
	"github.com/sigmashakeinc/ssg-go/internal/jevassist"
	gmode "github.com/sigmashakeinc/ssg-go/internal/mode"
	"github.com/sigmashakeinc/ssg-go/internal/serialize"
	"github.com/sigmashakeinc/ssg-go/internal/tomlzero"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
	"github.com/spf13/cobra"
)

const (
	evalLoopGuardThreshold   = 3
	evalLoopGuardEnabled     = true
	evalAskTimeoutMs         = 60_000
	evalDefaultAskMode       = "native"
	evalDefaultDashboard     = "http://127.0.0.1:5599"
	evalHealthCheckTimeoutMs = 1000
	evalTriggerTimeoutMs     = 5000
	evalFreeTierDailyLimit   = 0
)

type evalFlags struct {
	verbose     bool
	askMode     string
	askFallback string
	askTimeout  string
	dashboard   string
}

func newEvalCmd() *cobra.Command {
	var f evalFlags
	cmd := &cobra.Command{
		Use:   "eval",
		Short: "Evaluate a single tool call (reads JSON {tool,input} on stdin)",
		Long: "Evaluate a single tool call. Reads stdin JSON {tool, input} (both the\n" +
			"SSG native and Claude Code wire formats are accepted), prints a JSON\n" +
			"EvalResult to stdout. Fail-CLOSED on invalid input and when the rules fail to load (the\n" +
			"`ssg hook eval` path is fail-open). Fires RUN/WEBHOOK triggers and\n" +
			"writes an audit row.",
		RunE: func(_ *cobra.Command, _ []string) error {
			return runEval(f)
		},
	}
	fl := cmd.Flags()
	fl.BoolVar(&f.verbose, "verbose", false, "log decision details to stderr")
	fl.StringVar(&f.askMode, "ask_mode", "", "ASK handler: native|tty|dashboard (default from config)")
	fl.StringVar(&f.askFallback, "ask_fallback", "",
		"decision when the ASK channel is unreachable: allow|deny (default from config, fail-closed \"deny\" if unset)")
	fl.StringVar(&f.askTimeout, "ask_timeout", "", "milliseconds to wait for human approval")
	fl.StringVar(&f.dashboard, "dashboard", "", "dashboard URL for dashboard ask mode (default: the serve of this data home, else "+evalDefaultDashboard+")")
	return cmd
}

func runEval(f evalFlags) error {

	req, early := evalPrepareRequest(f)
	if early != nil {
		return evalPrintResult(early, nil)
	}

	database := evalOpenDB(f)
	if database != nil {
		defer func() {
			if database != nil {
				_ = database.RotateAuditLog(context.Background())
				_ = database.Close()
			}
		}()
	}
	rules := oneShotEffectiveRules("eval", database, f.verbose)

	rules = evalMergeGlobalStoreRules(rules, f.verbose)

	t0 := time.Now()
	result := evalDecide(rules, req, f, database)

	result = evalDispatchAsk(req, result, f)

	evalFireTriggers(req, result, f.verbose)

	durationNs := time.Since(t0).Nanoseconds()
	result.DurationNs = durationNs

	session := evalRecordOutcome(database, req, result, durationNs)

	if f.verbose {
		ruleID := result.RuleID
		if ruleID == "" {
			ruleID = "none"
		}
		fmt.Fprintf(os.Stderr, "[ssg] tool=%s decision=%s rule=%s duration=%dns\n",
			req.Tool, result.Decision, ruleID, durationNs)
	}

	return evalPrintResult(result, session)
}

func evalPrepareRequest(f evalFlags) (*wire.Request, *wire.EvalResult) {
	raw, _ := io.ReadAll(io.LimitReader(os.Stdin, wire.MaxRequestBytes+1))
	if len(raw) > wire.MaxRequestBytes {
		return nil, &wire.EvalResult{
			Decision: wire.Block,
			Reason:   "Input exceeds 1MB limit",
		}
	}

	req, err := wire.Normalize(raw)
	if err != nil {
		if f.verbose {
			fmt.Fprintf(os.Stderr, "[ssg] Input parse/validation error: %v\n", err)
		}
		return nil, &wire.EvalResult{
			Decision: wire.Block,
			Reason:   "Invalid JSON input or tool call format",
		}
	}

	req.SeatRole, req.SeatID = wire.SeatFromProcess(req.Cwd)

	if hardBlock := evalCheckHardBlocks(req, config.HookRuleWriteEnforcement()); hardBlock != nil {
		return nil, hardBlock
	}
	return req, nil
}

func evalOpenDB(f evalFlags) *db.DB {
	dbPath := config.DBPath()
	d, openErr := db.Open(dbPath)
	if openErr != nil {
		if f.verbose {
			fmt.Fprintf(os.Stderr, "[ssg] Database unavailable, loading from files: %v\n", openErr)
		}
		return nil
	}
	return d
}

func evalDecide(rules []db.Rule, req *wire.Request, f evalFlags, database *db.DB) *wire.EvalResult {
	var result *wire.EvalResult
	if evalLoopGuardEnabled && database != nil {
		result = evalCheckLoopGuard(database, req)
	}
	if result == nil {
		result = evalEvaluate(rules, req, f.verbose)
	}

	if govMode := modeReadFull().Mode; govMode != "off" && result != nil && result.Decision == wire.Allow && jevassist.Enabled() {
		result = jevassist.Apply(result, jevassist.ResolveKey(), req.Tool, req.Input)
		evalApplyMode(result, govMode)
	}
	return result
}

func evalRecordOutcome(database *db.DB, req *wire.Request, result *wire.EvalResult, durationNs int64) map[string]any {
	var session map[string]any
	if database != nil {
		session = evalWriteAudit(database, req, result, durationNs)
	}

	if result.Decision == wire.Block && result.RuleID != "" {
		evalFirstBlock(req, result)
	}

	if result.Decision == wire.Force && result.RuleID != "" && database != nil {
		evalNoisyRuleNudge(database, result)
	}
	return session
}

func evalPrintResult(result *wire.EvalResult, session map[string]any) error {
	b, err := json.Marshal(result)
	if err != nil {
		fmt.Fprintln(os.Stdout, `{"decision":"block","reason":"Evaluation failed"}`)
		return fmt.Errorf("eval: marshal result: %w", err)
	}
	if session != nil {
		var m map[string]any
		if json.Unmarshal(b, &m) == nil {
			m["session"] = session
			if merged, mErr := json.Marshal(m); mErr == nil {
				b = merged
			}
		}
	}
	fmt.Fprintln(os.Stdout, string(b))
	return nil
}

func evalRulesFromFiles(verbose bool) []db.Rule {
	dir := defaultRulesDir()
	if dir == "" {
		if cwd, err := os.Getwd(); err == nil {
			dir = findRulesDir(cwd)
		}
	}
	return loadGatingDBRules(dir, verbose)
}

var goEngineLoadRules = func(eng *goengine.Engine, rules []db.Rule, meta []engine.RuleMeta) error {
	return eng.LoadRules(rules, meta, true)
}

var evalStreamLive = func() bool {
	return wire.StreamLive(filepath.Join(config.Dir(), wire.StreamLiveFile))
}

func evalAgentContext(req *wire.Request) wire.AgentContext {
	c := req.Context()
	c.StreamLive = evalStreamLive()
	return c
}

func addStreamLiveFlag(cmd *cobra.Command) {
	cmd.Flags().Bool("stream-live", false, "treat the call as live (true) or off-air (false), read by rules as input.ssg_stream_live (default: the stream-live state file)")
}

func overrideStreamLive(cmd *cobra.Command) func() {
	if !cmd.Flags().Changed("stream-live") {
		return func() {}
	}
	live, _ := cmd.Flags().GetBool("stream-live")
	old := evalStreamLive
	evalStreamLive = func() bool { return live }
	return func() { evalStreamLive = old }
}

func evalEvaluate(rules []db.Rule, req *wire.Request, verbose bool) *wire.EvalResult {
	allow := &wire.EvalResult{Decision: wire.Allow}

	mode := modeReadFull().Mode
	if mode == "off" {
		return allow
	}

	if len(rules) == 0 {
		return allow
	}

	rules = guardrails.ApplyToRules(rules)

	_, _, ruleMeta, _, serErr := serialize.BuildWire(rules)
	if serErr != nil {
		ruleMeta = make([]engine.RuleMeta, len(rules))
	}
	eng := goengine.NewConfigured()
	if loadErr := goEngineLoadRules(eng, rules, ruleMeta); loadErr != nil {
		if config.FailClosed() {
			return &wire.EvalResult{
				Decision: wire.Block,
				Reason:   "governance rules failed to load (fail-closed): " + loadErr.Error(),
			}
		}
		fmt.Fprintf(os.Stderr, "[ssg] go engine load rules: %v (fail-open: allowing)\n", loadErr)
		return allow
	}
	resp := eng.Evaluate(goengine.EvalRequest{
		Tool:                 req.Tool,
		Input:                wire.InjectAgentContext(req.Input, evalAgentContext(req)),
		PID:                  os.Getppid(),
		Cwd:                  req.Cwd,
		RuleWriteEnforcement: true,
	})
	if !resp.Matched || resp.Result == nil {
		return allow
	}
	evalApplyMode(resp.Result, mode)
	return resp.Result
}

func evalApplyMode(res *wire.EvalResult, m string) {
	gmode.Apply(res, m)
}

func evalCoerceFallback(v string) string {
	if v == "allow" {
		return wire.Allow
	}
	return wire.Block
}

func evalSSGClientOwnsAsk(client string) bool {
	return strings.EqualFold(strings.TrimSpace(client), "grok")
}

func evalDispatchAsk(req *wire.Request, result *wire.EvalResult, f evalFlags) *wire.EvalResult {
	if result == nil || result.Decision != wire.Ask {
		return result
	}
	if evalSSGClientOwnsAsk(os.Getenv("SSG_CLIENT")) {
		return result
	}
	if f.askMode == "" {
		f.askMode = config.AskMode()
	}
	if f.askFallback == "" {
		f.askFallback = config.AskFallback()
	}
	return evalAskHandler(req, result, f)
}

func evalHandleAsk(req *wire.Request, result *wire.EvalResult, f evalFlags) *wire.EvalResult {
	mode := f.askMode
	if mode == "" {
		mode = evalDefaultAskMode
	}
	if mode == "dashboard" {
		return evalHandleAskDashboard(req, result, f)
	}
	return evalHandleAskTty(req, result, f)
}

var evalAskHandler = evalHandleAsk

func evalAskTimeout(f evalFlags) int {
	if f.askTimeout != "" {
		if ms, err := strconv.Atoi(f.askTimeout); err == nil && ms > 0 {
			return ms
		}
	}
	return evalAskTimeoutMs
}

func evalAskDetail(req *wire.Request) (label, detail string) {
	var m map[string]json.RawMessage
	_ = json.Unmarshal(req.Input, &m)
	if cmd := evalRawString(m["command"]); cmd != "" {
		return "Command", cmd
	}
	if fp := evalRawString(m["file_path"]); fp != "" {
		return "Path", fp
	}
	s := string(req.Input)
	if len(s) > 120 {
		s = s[:120]
	}
	return "Input", s
}

func evalRawString(r json.RawMessage) string {
	if len(r) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(r, &s) != nil {
		return ""
	}
	return s
}

var (
	errTTYUnavailable = errors.New("TTY unavailable")
	errTTYTimeout     = errors.New("TTY prompt timed out")
)

const evalWindowsConsoleIn = "CONIN$"

func evalOpenTTYReal() (io.ReadCloser, error) {
	return evalOpenTTYFor(runtime.GOOS, evalOpenTTYFile)
}

func evalOpenTTYFile(name string) (io.ReadCloser, error) {
	flag := os.O_RDONLY
	if name == evalWindowsConsoleIn {
		flag = os.O_RDWR
	}
	f, err := os.OpenFile(name, flag, 0)
	if err != nil {
		return nil, err
	}
	return f, nil
}

func evalOpenTTYFor(goos string, openFile func(string) (io.ReadCloser, error)) (io.ReadCloser, error) {
	dev := "/dev/tty"
	if goos == "windows" {
		dev = evalWindowsConsoleIn
	}
	tty, err := openFile(dev)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errTTYUnavailable, err)
	}
	return tty, nil
}

var evalOpenTTY = evalOpenTTYReal

func evalHandleAskTty(req *wire.Request, result *wire.EvalResult, f evalFlags) *wire.EvalResult {
	fallback := evalCoerceFallback(f.askFallback)
	timeout := evalAskTimeout(f)
	label, detail := evalAskDetail(req)

	ruleID := result.RuleID
	if ruleID == "" {
		ruleID = "unknown"
	}

	tty, openErr := evalOpenTTY()
	if openErr != nil {
		return evalAskTtyUnavailableFallback(req, result, ruleID, fallback, timeout)
	}
	readPending := false
	defer func() { evalCloseTTY(tty, readPending) }()

	fmt.Fprint(os.Stderr, "\x07")
	fmt.Fprintf(os.Stderr, "[ssg] ⚠ Approval required by rule '%s'\n", ruleID)
	fmt.Fprintf(os.Stderr, "[ssg]   Tool: %s\n", req.Tool)
	fmt.Fprintf(os.Stderr, "[ssg]   %s: %s\n", label, detail)
	if result.Reason != "" {
		fmt.Fprintf(os.Stderr, "[ssg]   Reason: %s\n", result.Reason)
	}
	fmt.Fprint(os.Stderr, "[ssg]   Allow? [y/N] ")

	answer, err := evalReadTtyLine(tty, time.Duration(timeout)*time.Millisecond)
	if err != nil {
		if errors.Is(err, errTTYTimeout) {
			readPending = true
			fmt.Fprintf(os.Stderr, "\n[ssg]   No response within %dms — %sing.\n", timeout, fallback)
			return evalAskFallback(fallback, ruleID, result.RuleID,
				fmt.Sprintf("no response to the TTY prompt within %dms", timeout),
				"Answer the prompt before it expires, or pass a longer --ask_timeout.")
		}
		fmt.Fprintln(os.Stderr)
		return evalAskTtyUnavailableFallback(req, result, ruleID, fallback, timeout)
	}

	approved := strings.ToLower(strings.TrimSpace(answer)) == "y"
	if approved {
		fmt.Fprintln(os.Stderr, "[ssg]   Approved.")
	} else {
		fmt.Fprintln(os.Stderr, "[ssg]   Denied.")
	}
	decision := wire.Block
	if approved {
		decision = wire.Allow
	}
	return &wire.EvalResult{
		Decision: decision,
		Reason:   result.Reason,
		RuleID:   result.RuleID,
	}
}

func evalCloseTTY(tty io.Closer, readPending bool) {
	if readPending && runtime.GOOS == "windows" {
		go func() { _ = tty.Close() }()
		return
	}
	_ = tty.Close()
}

func evalAskTtyUnavailableFallback(req *wire.Request, result *wire.EvalResult, ruleID, fallback string, timeout int) *wire.EvalResult {
	fmt.Fprintf(os.Stderr, "[ssg] TTY prompt unavailable for rule '%s' — trying the SSG dashboard before falling back.\n", ruleID)
	if decision, ok := hookAskDashboardWaitSession(req.Tool, req.Input, result.RuleID, result.Reason, req.SessionID, timeout); ok {
		if decision == wire.Allow {
			fmt.Fprintln(os.Stderr, "[ssg]   Approved via the SSG dashboard.")
		} else {
			fmt.Fprintln(os.Stderr, "[ssg]   Denied via the SSG dashboard.")
		}
		return &wire.EvalResult{Decision: decision, Reason: result.Reason, RuleID: result.RuleID}
	}
	return evalAskFallback(fallback, ruleID, result.RuleID,
		"the TTY prompt is unavailable (no controlling terminal) and the SSG dashboard is unreachable",
		"Start `ssg serve` so ASK prompts can reach a human.")
}

func evalWarnAskFallbackAllow(fallback, ruleID, cause string) {
	if fallback != wire.Allow {
		return
	}
	fmt.Fprintf(os.Stderr,
		"[ssg] ⚠ GOVERNANCE BYPASSED: rule '%s' resolved to ALLOW via ask_fallback (%s).\n",
		ruleID, cause)
}

func evalAskFallback(fallback, ruleID, resultRuleID, cause, remedy string) *wire.EvalResult {
	evalWarnAskFallbackAllow(fallback, ruleID, cause)
	return &wire.EvalResult{
		Decision: fallback,
		Reason: fmt.Sprintf(
			"Approval required by rule '%s' — %s. %s Set ask_fallback (config [hook].ask_fallback, "+
				"SSG_ASK_FALLBACK, or --ask_fallback) to control the default when no channel is reachable.",
			ruleID, cause, remedy),
		RuleID: resultRuleID,
	}
}

func evalReadTtyLine(tty io.Reader, timeout time.Duration) (string, error) {
	type res struct {
		line string
		err  error
	}
	ch := make(chan res, 1)
	go func() {
		r := bufio.NewReader(tty)
		line, rerr := r.ReadString('\n')
		ch <- res{line: line, err: rerr}
	}()
	select {
	case r := <-ch:
		if r.err != nil && r.line == "" {
			return "", fmt.Errorf("%w: %v", errTTYUnavailable, r.err)
		}
		return r.line, nil
	case <-time.After(timeout):
		return "", errTTYTimeout
	}
}

func evalSetDashboardAuth(req *http.Request) {
	if req == nil {
		return
	}
	if name, value := config.HookAuthHeader(); name != "" {
		req.Header.Set(name, value)
	}
}

func evalSetOwnerAuth(req *http.Request) {
	if req == nil {
		return
	}
	rec, err := config.ReadDashboardTokenFileOnly()
	if err != nil || rec.Token == "" {
		return
	}
	req.Header.Set(config.OwnerTokenHeader, rec.Token)
}

func evalResolveDashboard() string {
	if p, ok := serveOwnerRecordPort(); ok {
		return fmt.Sprintf("http://127.0.0.1:%d", p)
	}
	return evalDefaultDashboard
}

func evalHandleAskDashboard(req *wire.Request, result *wire.EvalResult, f evalFlags) *wire.EvalResult {
	timeout := evalAskTimeout(f)
	dashboard := f.dashboard
	if dashboard == "" {
		dashboard = evalResolveDashboard()
	}
	fallback := evalCoerceFallback(f.askFallback)
	ruleID := result.RuleID
	if ruleID == "" {
		ruleID = "unknown"
	}

	fmt.Fprint(os.Stderr, "\x07")

	healthy, approverLive := askwait.Probe(dashboard)
	if !healthy {
		if f.verbose {
			fmt.Fprintln(os.Stderr, "[ssg] Dashboard unreachable, using fallback")
		}
		return evalAskFallback(fallback, ruleID, result.RuleID,
			"the dashboard is not running (health probe failed)",
			"Start `ssg serve`.")
	}
	if !approverLive {
		if f.verbose {
			fmt.Fprintln(os.Stderr, "[ssg] No approver is watching the dashboard, using fallback")
		}
		return evalAskFallback(fallback, ruleID, result.RuleID,
			"no approver is watching the dashboard",
			"Open the dashboard, or pass a TTY prompt, so an approver can answer.")
	}

	pendingID, failReason, failHint := evalPostPending(req, result, dashboard, f.verbose)
	if pendingID == "" {
		return evalAskFallback(fallback, ruleID, result.RuleID, failReason, failHint)
	}

	decision, ok := evalFetchDecision(dashboard, pendingID, timeout, f.verbose)
	if ok {
		return &wire.EvalResult{Decision: decision, Reason: result.Reason, RuleID: result.RuleID}
	}
	return evalAskFallback(fallback, ruleID, result.RuleID,
		fmt.Sprintf("no human decision was made within %dms", timeout),
		"Approve/deny in the dashboard sooner, or pass a longer --ask_timeout.")
}

func evalPostPending(req *wire.Request, result *wire.EvalResult, dashboard string, verbose bool) (id, failReason, failHint string) {
	var toolInput any
	_ = json.Unmarshal(req.Input, &toolInput)
	postBody, _ := json.Marshal(map[string]any{
		"toolCall": map[string]any{
			"tool":  req.Tool,
			"input": toolInput,
		},
		"ruleId":      result.RuleID,
		"ruleMessage": result.Reason,
	})
	client := &http.Client{Timeout: time.Duration(evalHealthCheckTimeoutMs) * time.Millisecond * 5}
	postReq, err := http.NewRequest(http.MethodPost, dashboard+"/api/pending", bytes.NewReader(postBody))
	if err != nil {
		if verbose {
			fmt.Fprintf(os.Stderr, "[ssg] POST /api/pending failed: %v\n", err)
		}
		return "", "the dashboard is unreachable (POST /api/pending failed)",
			"Start `ssg serve` and confirm it is reachable."
	}
	postReq.Header.Set("Content-Type", "application/json")
	evalSetDashboardAuth(postReq)
	postRes, err := client.Do(postReq)
	if err != nil {
		if verbose {
			fmt.Fprintf(os.Stderr, "[ssg] POST /api/pending failed: %v\n", err)
		}
		return "", "the dashboard is unreachable (POST /api/pending failed)",
			"Start `ssg serve` and confirm it is reachable."
	}
	var pending struct {
		ID string `json:"id"`
	}
	dec := json.NewDecoder(postRes.Body)
	decErr := dec.Decode(&pending)
	postRes.Body.Close()
	if decErr != nil || pending.ID == "" {
		if verbose {
			fmt.Fprintf(os.Stderr, "[ssg] invalid pending response: %v\n", decErr)
		}
		return "", "the dashboard returned an invalid /api/pending response",
			"Confirm `ssg serve` is healthy and up to date."
	}
	return pending.ID, "", ""
}

func evalFetchDecision(dashboard, id string, timeoutMs int, verbose bool) (string, bool) {
	clientTimeout := time.Duration(timeoutMs+5000) * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), clientTimeout)
	defer cancel()
	url := fmt.Sprintf("%s/api/pending/%s/wait?timeout=%d", dashboard, id, timeoutMs)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", false
	}
	evalSetDashboardAuth(httpReq)
	res, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		if verbose {
			fmt.Fprintf(os.Stderr, "[ssg] long-poll /wait failed: %v\n", err)
		}
		return "", false
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return "", false
	}
	var body struct {
		Status   string `json:"status"`
		Decision string `json:"decision"`
	}
	if json.NewDecoder(res.Body).Decode(&body) != nil {
		return "", false
	}
	if body.Status == "decided" && (body.Decision == "allow" || body.Decision == "block") {
		return body.Decision, true
	}
	return "", false
}

func evalDashboardHealthy(dashboard string) bool {
	client := &http.Client{Timeout: time.Duration(evalHealthCheckTimeoutMs) * time.Millisecond}
	res, err := client.Get(dashboard + "/api/health")
	if err != nil {
		return false
	}
	defer res.Body.Close()
	return res.StatusCode >= 200 && res.StatusCode < 300
}

var evalLoopGuardUnknown atomic.Int64

func evalCheckLoopGuard(database *db.DB, req *wire.Request) *wire.EvalResult {
	if req.Tool != "Bash" {
		return nil
	}
	var in struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(req.Input, &in) != nil || in.Command == "" {
		return nil
	}

	recent, ok := evalRecentBashInputs(database)
	if !ok {
		return nil
	}
	if len(recent) < evalLoopGuardThreshold-1 {
		return nil
	}

	if !evalAllSameCommand(recent, in.Command, string(req.Input)) {
		return nil
	}

	return &wire.EvalResult{
		Decision: wire.Block,
		RuleID:   "loop-guard",
		Reason: fmt.Sprintf("Bash command repeated %d times consecutively — possible agent loop. "+
			"Change approach or use a different command.", evalLoopGuardThreshold),
	}
}

type evalRecentRow struct {
	input string
	fp    sql.NullString
}

func evalRecentBashInputs(database *db.DB) ([]evalRecentRow, bool) {
	rows, err := database.SQLDB().QueryContext(context.Background(),
		`SELECT input, input_fp FROM audit_log WHERE rowid IN (`+
			`SELECT rowid FROM audit_log WHERE tool = ? ORDER BY timestamp DESC, rowid DESC LIMIT ?`+
			`) ORDER BY timestamp DESC, rowid DESC`,
		"Bash", evalLoopGuardThreshold-1)
	if err != nil {
		return nil, false
	}
	defer rows.Close()

	var recent []evalRecentRow
	for rows.Next() {
		var row evalRecentRow
		if rows.Scan(&row.input, &row.fp) != nil {
			return nil, false
		}
		recent = append(recent, row)
	}
	if rows.Err() != nil {
		return nil, false
	}
	return recent, true
}

func evalAllSameCommand(recent []evalRecentRow, command, rawInput string) bool {
	var (
		fpKey   []byte
		fpTried bool
		wantFP  string
	)
	for _, row := range recent {
		if !auditcrypt.IsCiphertext(row.input) {
			if db.LoopGuardKey("Bash", row.input) != command {
				return false
			}
			continue
		}
		if !fpTried {
			fpTried = true
			if k, err := auditcrypt.ReadInputFPKey(config.Path("keys", "audit-keyring.json")); err == nil && len(k) > 0 {
				fpKey = k
				wantFP = db.InputFingerprint(fpKey, "Bash", db.PrepareAuditInput(rawInput))
			}
		}
		if fpKey == nil || !row.fp.Valid || row.fp.String == "" {
			evalLoopGuardUnknown.Add(1)
			return false
		}
		if row.fp.String != wantFP {
			return false
		}
	}
	return true
}

func evalWriteAudit(database *db.DB, req *wire.Request, result *wire.EvalResult, durationNs int64) map[string]any {
	source := "cli"
	entry := db.AuditEntry{
		ID:        evalRandomUUID(),
		Tool:      req.Tool,
		Input:     string(req.Input),
		Decision:  result.Decision,
		Timestamp: time.Now().Unix(),
		Source:    &source,
	}
	if result.RuleID != "" {
		rid := result.RuleID
		entry.RuleID = &rid
	}
	if result.Reason != "" {
		reason := result.Reason
		entry.Reason = &reason
	}
	if durationNs > 0 {
		dn := durationNs
		entry.DurationNS = &dn
	}
	if c := os.Getenv("SSG_CLIENT"); c != "" {
		cl := c
		entry.Client = &cl
	}
	if err := database.LogAudit(context.Background(), entry); err != nil {
		return nil
	}

	return evalSessionStats(database)
}

func evalSessionStats(database *db.DB) map[string]any {
	sessionStart := evalSessionStart()
	row := database.SQLDB().QueryRowContext(context.Background(), `
		SELECT COUNT(*) AS evals,
		  SUM(CASE WHEN decision='block' THEN 1 ELSE 0 END) AS blocked,
		  SUM(CASE WHEN decision='force' THEN 1 ELSE 0 END) AS forced,
		  COALESCE(CAST(AVG(COALESCE(duration_ns, duration_ms * 1000000)) AS INTEGER), 0) AS avg_ns
		FROM audit_log WHERE timestamp >= ? AND source = 'daemon'`, sessionStart)
	var evals, blocked, forced, avgNs int64
	if err := row.Scan(&evals, &blocked, &forced, &avgNs); err != nil {
		return nil
	}
	return map[string]any{
		"evals":   evals,
		"blocked": blocked,
		"forced":  forced,
		"avg_ns":  avgNs,
	}
}

func evalStartOfTodayEpoch() int64 {
	now := time.Now()
	y, m, d := now.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, now.Location()).Unix()
}

func evalRandomUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("eval-%d", time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%s-%s-%s-%s-%s",
		hex.EncodeToString(b[0:4]),
		hex.EncodeToString(b[4:6]),
		hex.EncodeToString(b[6:8]),
		hex.EncodeToString(b[8:10]),
		hex.EncodeToString(b[10:16]))
}

func evalSessionStart() int64 {
	if v := os.Getenv("SSG_SESSION_START"); v != "" {
		if ts, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && ts > 0 {
			return ts
		}
	}
	if data, err := os.ReadFile(config.Path("session-start")); err == nil {
		if ts, perr := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64); perr == nil && ts > 0 {
			return ts
		}
	}
	return time.Now().Unix() - 3600
}

func evalFirstBlock(req *wire.Request, result *wire.EvalResult) {
	marker := filepath.Join(config.Dir(), ".first-block")
	if _, err := os.Stat(marker); err == nil {
		return
	}
	var m map[string]json.RawMessage
	_ = json.Unmarshal(req.Input, &m)
	detail := req.Tool
	if cmd := evalRawString(m["command"]); cmd != "" {
		detail = evalTrunc(cmd, 80)
	} else if fp := evalRawString(m["file_path"]); fp != "" {
		detail = evalTrunc(fp, 80)
	}
	fmt.Fprintf(os.Stderr, "\n[ssg] \U0001f6e1️  First block! Prevented: %s\n", detail)
	fmt.Fprintf(os.Stderr, "[ssg]    Rule: %s\n", result.RuleID)
	fmt.Fprintln(os.Stderr, "[ssg]    View all blocks: ssg blocked")
	fmt.Fprintln(os.Stderr, "[ssg]    Tune your rules: ssg tune")
	fmt.Fprintln(os.Stderr)
	_ = os.MkdirAll(config.Dir(), 0o755)
	_ = os.WriteFile(marker, []byte(strconv.FormatInt(time.Now().UnixMilli(), 10)), 0o600)
}

func evalNoisyRuleNudge(database *db.DB, result *wire.EvalResult) {
	sessionStart := evalSessionStart()
	var cnt int64
	row := database.SQLDB().QueryRowContext(context.Background(),
		`SELECT COUNT(*) FROM audit_log WHERE rule_id = ? AND decision = 'force' AND timestamp >= ?`,
		result.RuleID, sessionStart)
	if row.Scan(&cnt) != nil {
		return
	}
	if cnt >= 5 && cnt%5 == 0 {
		fmt.Fprintf(os.Stderr, "[ssg] ⚠️  Rule '%s' was force-allowed %d× this session.\n", result.RuleID, cnt)
		fmt.Fprintln(os.Stderr, "[ssg]    Consider disabling or tuning it: ssg tune")
	}
}

func evalTrunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func evalFireTriggers(req *wire.Request, result *wire.EvalResult, verbose bool) {
	if result.Run == "" && result.Webhook == "" {
		return
	}

	var input any
	_ = json.Unmarshal(req.Input, &input)
	payload, _ := json.Marshal(map[string]any{
		"tool":            req.Tool,
		"input":           input,
		"rule_id":         result.RuleID,
		"decision":        result.Decision,
		"matched_pattern": result.MatchedPattern,
	})

	if result.Run != "" {
		if os.Getenv("SSG_TRIGGERS_ENABLED") != "1" {
			if verbose {
				fmt.Fprintf(os.Stderr, "[ssg] RUN trigger skipped (opt-in required via SSG_TRIGGERS_ENABLED=1): %s\n",
					evalTrunc(result.Run, 80))
			}
		} else {
			evalRunTrigger(req, result, payload, verbose)
		}
	}

	if result.Webhook != "" {
		go func(url string, body []byte) {
			client := &http.Client{Timeout: time.Duration(evalTriggerTimeoutMs) * time.Millisecond}
			res, err := client.Post(url, "application/json", bytes.NewReader(body))
			if err != nil {
				fmt.Fprintf(os.Stderr, "[ssg] Trigger WEBHOOK failed: %v\n", err)
				return
			}
			res.Body.Close()
		}(result.Webhook, payload)
	}
}

func evalRunTrigger(req *wire.Request, result *wire.EvalResult, payload []byte, verbose bool) {
	if evalExternalRuleRe().MatchString(result.RuleID) {
		fmt.Fprintf(os.Stderr,
			"[ssg] ⚠️  RUN trigger from external/hub rule '%s' — verify this ruleset is trusted before enabling SSG_TRIGGERS_ENABLED=1\n",
			result.RuleID)
	}
	evalLogSecurityEvent(req, result)

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd.exe", "/d", "/s", "/c", result.Run)
	} else {
		cmd = exec.Command("sh", "-c", result.Run)
	}
	cmd.Stdin = bytes.NewReader(payload)
	cmd.Stdout = nil
	cmd.Stderr = nil
	winhide.Hide(cmd)
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "[ssg] Trigger RUN failed: %v\n", err)
		return
	}
	go func() {
		timer := time.AfterFunc(10*time.Second, func() {
			_ = cmd.Process.Kill()
		})
		_ = cmd.Wait()
		timer.Stop()
	}()
	if verbose {
		fmt.Fprintf(os.Stderr, "[ssg] Trigger RUN fired: %s\n", result.Run)
	}
}

var evalExternalRuleRe = lazyRe(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func evalSecurityEventsPath() string {
	return config.Path("security_events.jsonl")
}

func evalLogSecurityEvent(req *wire.Request, result *wire.EvalResult) {
	defer func() { _ = recover() }()
	run := result.Run
	if len(run) > 256 {
		run = run[:256]
	}
	event := map[string]any{
		"timestamp": time.Now().UnixMilli(),
		"type":      "run_trigger",
		"rule_id":   result.RuleID,
		"tool":      req.Tool,
		"run":       run,
	}
	b, err := json.Marshal(event)
	if err != nil {
		return
	}
	path := evalSecurityEventsPath()
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

func evalCheckHardBlocks(req *wire.Request, ruleWriteEnforcement bool) *wire.EvalResult {
	var m map[string]json.RawMessage
	_ = json.Unmarshal(req.Input, &m)
	command := evalRawString(m["command"])
	path := evalRawString(m["file_path"])
	if path == "" {
		path = evalRawString(m["path"])
	}
	if path == "" {
		path = evalRawString(m["notebook_path"])
	}

	code, slow := goengine.CheckHardBlocksCwdBounded(req.Tool, command, path, req.Cwd, ruleWriteEnforcement)
	if slow {
		return &wire.EvalResult{
			Decision: wire.Block,
			RuleID:   "tamper-protect",
			Reason:   goengine.HardBlockSlowReason,
		}
	}
	switch code {
	case goengine.HardBlockTamperProtect:
		return &wire.EvalResult{
			Decision: wire.Block,
			RuleID:   "tamper-protect",
			Reason:   "Hard-blocked: access to governance-protected files or environment variables is restricted to prevent governance tampering.",
		}
	case goengine.HardBlockRuleProtect:
		return &wire.EvalResult{
			Decision: wire.Block,
			RuleID:   "rule-protect",
			Reason:   "Hard-blocked: modifying or destructively affecting governance rule files is restricted. Rules can only be changed by humans directly.",
		}
	}
	return nil
}

type evalDatabaseConfig struct {
	globalStore          bool
	globalDBPath         string
	globalPriorityOffset int
}

const evalGlobalDBDefaultPriorityOffset = -10

func evalConfigTOMLPath() string {
	if os.Getenv("SSG_DESKTOP") != "" {
		return config.Path("config.toml")
	}
	return filepath.Join(config.ProjectRoot(), ".sigmashake", "config.toml")
}

func evalReadDatabaseConfig() evalDatabaseConfig {
	cfg := evalDatabaseConfig{
		globalStore:          false,
		globalDBPath:         config.Path("global.db"),
		globalPriorityOffset: evalGlobalDBDefaultPriorityOffset,
	}
	raw, err := os.ReadFile(evalConfigTOMLPath())
	if err != nil {
		return cfg
	}
	doc, err := tomlzero.Parse(raw)
	if err != nil {
		return cfg
	}
	database, ok := doc.Root["database"].(map[string]any)
	if !ok {
		return cfg
	}
	evalApplyDatabaseSection(&cfg, database)
	return cfg
}

func evalApplyDatabaseSection(cfg *evalDatabaseConfig, database map[string]any) {
	if v, exists := database["global_store"]; exists {
		if b, valid := v.(bool); valid {
			cfg.globalStore = b
		}
	}
	if v, exists := database["global_db_path"]; exists {
		if s, valid := v.(string); valid && strings.TrimSpace(s) != "" {
			cfg.globalDBPath = s
		}
	}
	if v, exists := database["global_priority_offset"]; exists {
		if n, valid := v.(int64); valid {
			cfg.globalPriorityOffset = int(n)
		}
	}
}

func evalMergeGlobalStoreRules(rules []db.Rule, verbose bool) []db.Rule {
	dbCfg := evalReadDatabaseConfig()
	if !dbCfg.globalStore {
		if verbose {
			fmt.Fprintln(os.Stderr,
				"[ssg] legacy global-store rules not merged (opt-in via [database].global_store = true in config.toml)")
		}
		return rules
	}

	globalDB, err := db.Open(dbCfg.globalDBPath)
	if err != nil {
		fmt.Fprintf(os.Stderr,
			"[ssg] ⚠ [database].global_store is enabled but the global rule store could not be opened (%s): %v — continuing WITHOUT global rules\n",
			dbCfg.globalDBPath, err)
		return rules
	}
	defer globalDB.Close()

	globalRules, listErr := globalDB.ListRules(context.Background())
	if listErr != nil {
		fmt.Fprintf(os.Stderr,
			"[ssg] ⚠ [database].global_store is enabled but the global rule store could not be read (%s): %v — continuing WITHOUT global rules\n",
			dbCfg.globalDBPath, listErr)
		return rules
	}

	localIDs := make(map[string]struct{}, len(rules))
	for _, r := range rules {
		localIDs[r.ID] = struct{}{}
	}
	merged := append([]db.Rule(nil), rules...)
	for _, r := range globalRules {
		if _, exists := localIDs[r.ID]; exists {
			continue
		}
		r.Priority += dbCfg.globalPriorityOffset
		merged = append(merged, r)
	}
	return merged
}
