package hook

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/askwait"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/goengine"
	"github.com/sigmashakeinc/ssg-go/internal/netallow"
	"github.com/sigmashakeinc/ssg-go/internal/rulesyncdeny"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

var daemonTimeout = 4 * time.Second

var daemonRecoveryWindow = 16 * time.Second

var healBudget = autostartBudget

var healMinInterval = 60 * time.Second

var healSupported = runtime.GOOS != "windows"

const (
	autostartPoll   = 15 * time.Millisecond
	autostartBudget = 500 * time.Millisecond

	SwapMarkerSuffix = ".swap"

	healStampSuffix = ".heal"

	swapMarkerMaxAge = 5 * time.Second

	swapRetryBudget = 4 * time.Second

	swapMarkerMaxBytes = 64
)

func swapInProgress() bool {
	path := config.DaemonSocketPath() + SwapMarkerSuffix
	fi, err := os.Stat(path)
	if err != nil || time.Since(fi.ModTime()) >= swapMarkerMaxAge {
		return false
	}
	raw, err := readSmallRegularFile(path, swapMarkerMaxBytes)
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	return err == nil && pidAlive(pid)
}

const (
	claudeCodeAskDashboardDefaultMs = 20_000
	claudeCodeAskDashboardCeilingMs = 45_000
)

func claudeCodeAskDashboardTimeoutMs() int {
	return askwait.TimeoutMs(claudeCodeAskDashboardDefaultMs, claudeCodeAskDashboardCeilingMs)
}

var osExit = os.Exit
var stdinReader io.Reader = os.Stdin

type EvalOptions struct {
	evalStart time.Time

	AskMode     string
	AskFallback string
	Client      string
	Adapter     string

	Verbose                   bool
	JSON                      bool
	RequireCompleteGovernance bool
	LocalFinalAuditOwner      bool
	DeferAsk                  bool
}

type EvaluationState string

const (
	EvaluationReady       EvaluationState = "ready"
	EvaluationBootstrap   EvaluationState = "bootstrap"
	EvaluationEmpty       EvaluationState = "empty"
	EvaluationMalformed   EvaluationState = "malformed"
	EvaluationOversized   EvaluationState = "oversized"
	EvaluationRefused     EvaluationState = "refused"
	EvaluationUnavailable EvaluationState = "unavailable"
)

type Evaluation struct {
	State   EvaluationState
	Request *wire.Request
	Result  *wire.EvalResult
	Err     error
	AuditID string
}

func Evaluate(raw []byte, opts EvalOptions) Evaluation {
	if ev, refused := evaluateRefuseTestBinary(); refused {
		return ev
	}

	if ev, done := evaluatePrecheck(raw); done {
		return ev
	}

	req, err := wire.Normalize(raw)
	if err != nil {
		logv(opts, "normalize: %v", err)
		return Evaluation{State: EvaluationMalformed, Err: err}
	}
	evaluateDecorateRequest(req, raw, opts)
	auditID := fallbackRandomUUID()

	if isBootstrapBypass(req) && !opts.RequireCompleteGovernance {
		return Evaluation{
			State:   EvaluationBootstrap,
			Request: req,
			Result:  &wire.EvalResult{Decision: wire.Allow},
			AuditID: auditID,
		}
	}

	if req.AskMode == "" {
		req.AskMode = pick(opts.AskMode, config.AskMode())
	}

	v := evaluateVerdict(req, opts)
	if !v.ok {
		return evaluateUnavailable(req, opts, v.daemonAnswered, auditID)
	}
	res := rewriteTTYGuardAgentOnlyDeny(req, v.res)
	res = applyInvisibleCharAsk(opts, req, res)
	if v.daemonVerdict {
		stampHookwEval()
	}
	return Evaluation{State: EvaluationReady, Request: req, Result: res, AuditID: auditID}
}

func evaluateRefuseTestBinary() (ev Evaluation, refused bool) {
	if config.RunningFromTestBinary() &&
		os.Getenv("SSG_DAEMON_SOCKET") == "" &&
		os.Getenv("SSG_NO_AUTOSTART") != "1" {
		exe, _ := os.Executable()
		return Evaluation{
			State: EvaluationRefused,
			Err: fmt.Errorf(
				"ssg hook eval: refusing to run from test binary (%s); set SSG_DAEMON_SOCKET to an isolated socket in tests",
				exe,
			),
		}, true
	}
	return Evaluation{}, false
}

func evaluatePrecheck(raw []byte) (ev Evaluation, done bool) {
	if len(raw) == 0 {
		return Evaluation{State: EvaluationEmpty}, true
	}
	if len(raw) > wire.MaxRequestBytes {
		return Evaluation{
			State: EvaluationOversized,
			Err:   fmt.Errorf("request exceeds maximum size (%d bytes)", wire.MaxRequestBytes),
		}, true
	}
	return Evaluation{}, false
}

func evaluateDecorateRequest(req *wire.Request, raw []byte, opts EvalOptions) {
	req.PID = os.Getppid()
	ResolveSeat(req, req.Cwd)
	req.Input = goengine.ResolveSearchPathFromPayload(req.Tool, req.Input, raw)
	if opts.Client != "" {
		req.Client = opts.Client
	} else {
		req.Client = config.DetectClient()
	}
	if req.Client == "grok" {
		req.Tool = GrokAliasTool(req.Tool)
	}
	req.Adapter = wire.AdapterOrigin(opts.Adapter)
	if req.SessionID == "" {
		req.SessionID = os.Getenv("SSG_SESSION_ID")
		if req.SessionID != "" {
			req.Adapter = ""
		}
	}
}

type hookVerdict struct {
	res            *wire.EvalResult
	ok             bool
	daemonAnswered bool
	daemonVerdict  bool
}

func evaluateVerdict(req *wire.Request, opts EvalOptions) hookVerdict {
	var v hookVerdict
	if opts.evalStart.IsZero() {
		opts.evalStart = time.Now()
	}
	switch {
	case opts.LocalFinalAuditOwner:
		v.res, v.ok = evalLocalFallback(req, opts)
	case ShouldSkipGrokTerminalEval(req.Client, req.Tool):
		v.res, v.ok = &wire.EvalResult{
			Decision: wire.Allow,
			Reason:   "terminal eval disabled (ssg-eval-terminal=off)",
		}, true
	default:
		var viaLocalFallback bool
		v.res, v.ok, viaLocalFallback, v.daemonAnswered = evalWithFallback(req, opts)
		v.daemonVerdict = v.ok && !viaLocalFallback
		if v.ok && !viaLocalFallback && strictPermissiveDegraded(opts, v.res) {
			if fallbackRes, fallbackOK := evalLocalFallback(req, opts); fallbackOK {
				v.res, v.ok = fallbackRes, true
			}
		}
	}
	return v
}

func strictPermissiveDegraded(opts EvalOptions, res *wire.EvalResult) bool {
	return opts.RequireCompleteGovernance && res != nil &&
		(res.Decision == wire.Allow || res.Decision == wire.Log || res.Decision == wire.Shadow) &&
		(!res.DegradedKnown || res.Degraded)
}

func evaluateUnavailable(req *wire.Request, opts EvalOptions, daemonAnswered bool, auditID string) Evaluation {
	if needsPendingAudit(opts, daemonAnswered) {
		appendPendingAudit(req)
	}
	return Evaluation{
		State:   EvaluationUnavailable,
		Request: req,
		Err:     fmt.Errorf("governance daemon unreachable"),
		AuditID: auditID,
	}
}

func needsPendingAudit(opts EvalOptions, daemonAnswered bool) bool {
	return !opts.LocalFinalAuditOwner && !daemonAnswered
}

const (
	ttyGuardClientID             = "tty-guard"
	ruleProtectHardblockReason   = goengine.RuleProtectReason
	ruleSyncFloorHardblockReason = goengine.RuleSyncFloorReason
)

func rewriteTTYGuardAgentOnlyDeny(req *wire.Request, res *wire.EvalResult) *wire.EvalResult {
	if req == nil || res == nil || res.Decision != wire.Block {
		return res
	}
	if !strings.EqualFold(req.Client, ttyGuardClientID) {
		return res
	}
	switch res.RuleID {
	case "ssg_kernel_mode_off":
		return ttyGuardAllow(res)
	case "ssg_kernel_rule_sync":
		if ttyGuardLifecycleLine(req) {
			return ttyGuardAllow(res)
		}
		return res
	}
	if res.Reason == ruleSyncFloorHardblockReason && ttyGuardLifecycleLine(req) {
		return ttyGuardAllow(res)
	}
	return res
}

func ttyGuardAllow(res *wire.EvalResult) *wire.EvalResult {
	out := *res
	out.Decision = wire.Allow
	out.Reason = "tty-guard: operator governance mutation allowed"
	return &out
}

func ttyGuardLifecycleLine(req *wire.Request) bool {
	return isShellToolName(req.Tool) && commandContainsAgentOnlyLifecycleNeedle(commandFromToolInput(req.Input))
}

func isShellToolName(tool string) bool {
	return goengine.IsShellTool(tool)
}

func commandFromToolInput(input json.RawMessage) string {
	if len(input) == 0 {
		return ""
	}
	var fields struct {
		Command string `json:"command"`
	}
	if err := json.Unmarshal(input, &fields); err != nil {
		return ""
	}
	return fields.Command
}

func commandContainsAgentOnlyLifecycleNeedle(cmd string) bool {
	return rulesyncdeny.FloorMatchesAlone(cmd)
}

func RunEval(opts EvalOptions) {
	outcome := Evaluate(readStdin(), opts)
	if runEvalNonReady(outcome, opts) {
		return
	}

	if opts.JSON {
		handleDecisionJSON(outcome.Result, outcome.Request, opts)
		return
	}

	handleDecision(outcome.Result, outcome.Request, opts)
}

func runEvalNonReady(outcome Evaluation, opts EvalOptions) bool {
	switch outcome.State {
	case EvaluationRefused:
		fmt.Fprintln(os.Stderr, outcome.Err)
		osExit(2)
	case EvaluationEmpty:
		runEvalDeny(opts, "empty or missing request body")
	case EvaluationMalformed:
		runEvalDeny(opts, "malformed request: "+outcome.Err.Error())
	case EvaluationOversized:
		runEvalDeny(opts, outcome.Err.Error())
	case EvaluationBootstrap:
		if opts.JSON {
			emitVerdictJSON("allow", "", "")
		}
		osExit(0)
	case EvaluationUnavailable:
		runEvalUnavailable(opts)
	case EvaluationReady:
		return false
	default:
		if opts.JSON {
			emitVerdictJSON("deny", "internal hook evaluation state error", "")
		} else {
			fmt.Fprintln(os.Stderr, "ssg: internal hook evaluation state error")
		}
		osExit(2)
	}
	return true
}

func runEvalDeny(opts EvalOptions, reason string) {
	if opts.JSON {
		emitVerdictJSON("deny", reason, "")
	}
	osExit(2)
}

func runEvalUnavailable(opts EvalOptions) {
	if config.FailClosed() {
		if opts.JSON {
			emitVerdictJSON("deny", "governance daemon unreachable (fail-closed)", "")
		} else {
			fmt.Fprintln(os.Stderr, "ssg: governance daemon unreachable (fail-closed)")
		}
		osExit(2)
		return
	}
	if opts.JSON {
		emitVerdictJSON("allow", "governance daemon unreachable (fail-open)", "")
	}
	osExit(0)
}

func resolveAskFallback(optFallback string) string {
	v := pick(optFallback, config.AskFallback())
	if v == "allow" {
		return wire.Allow
	}
	return wire.Block
}

func handleDecisionJSON(res *wire.EvalResult, req *wire.Request, opts EvalOptions) {
	switch res.Decision {
	case wire.Ask:
		handleAskJSON(res, req, opts)

	case wire.Block, wire.Force:
		emitVerdictJSONFor(res, "deny", orDefault(res.Reason, "Blocked by SigmaShake governance"))
		osExit(2)

	default:
		handleAllowJSON(res)
	}
}

func handleAskJSON(res *wire.EvalResult, req *wire.Request, opts EvalOptions) {
	if opts.DeferAsk {
		emitVerdictJSONFor(res, "ask", orDefault(res.Reason, "Approval required"))
		osExit(3)
		return
	}
	if decision, ok := askDashboardDecision(res, req); ok {
		if decision == wire.Allow {
			emitVerdictJSONFor(res, "allow", "Approved via the SSG dashboard.")
			osExit(0)
			return
		}
		emitVerdictJSONFor(res, "deny", orDefault(res.Reason, "Approval required")+"\nDenied via the SSG dashboard.")
		osExit(2)
		return
	}
	if resolveAskFallback(opts.AskFallback) == wire.Allow {
		emitVerdictJSONFor(res, "allow",
			orDefault(res.Reason, "Approval required")+" (ASK channel unreachable; ask_fallback=allow)")
		osExit(0)
		return
	}
	emitVerdictJSONFor(res, "deny",
		orDefault(res.Reason, "Approval required")+
			"\nApproval required — dashboard/ASK channel unreachable; start `ssg serve` or "+
			"set ask_fallback=\"allow\" (config [hook].ask_fallback, SSG_ASK_FALLBACK, or "+
			"--ask_fallback=allow) to restore fail-open.")
	osExit(2)
}

func askDashboardDecision(res *wire.EvalResult, req *wire.Request) (decision string, ok bool) {
	if req == nil {
		return "", false
	}
	return askwait.WaitWithSession(
		req.Tool, req.Input, res.RuleID, res.Reason, req.SessionID, claudeCodeAskDashboardTimeoutMs(),
	)
}

func handleAllowJSON(res *wire.EvalResult) {
	if res.Degraded {
		if config.FailClosed() {
			emitVerdictJSON("deny", "governance daemon is DEGRADED (rules not fully loaded)", "")
			osExit(2)
		}
	}
	emitVerdictJSONFor(res, "allow", res.Reason)
	osExit(0)
}

func emitVerdictJSON(decision, reason, source string) {
	emitVerdictJSONRule(decision, reason, source, "")
}

func emitVerdictJSONFor(res *wire.EvalResult, decision, reason string) {
	emitVerdictJSONRule(decision, reason, res.SourceFile, res.RuleID)
}

func emitVerdictJSONRule(decision, reason, source, ruleID string) {
	type verdict struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
		Source   string `json:"source"`
		RuleID   string `json:"rule_id,omitempty"`
	}
	v := verdict{Decision: decision, Reason: reason, Source: source, RuleID: ruleID}
	if b, err := json.Marshal(v); err == nil {
		fmt.Fprintln(os.Stdout, string(b))
	}
}

func handleDecision(res *wire.EvalResult, req *wire.Request, opts EvalOptions) {
	switch res.Decision {
	case wire.Ask:
		handleAskNative(res, req)

	case wire.Block, wire.Force:
		msg := orDefault(res.Reason, "Blocked by SigmaShake governance")
		if res.SourceFile != "" {
			msg += "\nSource: " + res.SourceFile
		}
		fmt.Fprintln(os.Stderr, msg)
		osExit(2)

	default:
		handleAllowNative(res)
	}
}

func handleAskNative(res *wire.EvalResult, req *wire.Request) {
	if decision, ok := askDashboardDecision(res, req); ok {
		if decision == wire.Allow {
			osExit(0)
			return
		}
		msg := orDefault(res.Reason, "Approval required")
		if res.SourceFile != "" {
			msg += "\nSource: " + res.SourceFile
		}
		fmt.Fprintln(os.Stderr, msg)
		fmt.Fprintln(os.Stderr, "Denied via the SSG dashboard.")
		osExit(2)
		return
	}
	reason := orDefault(res.Reason, "Approval required")
	if !res.AskRecorded {
		reason = wire.MarkAskUnrecorded(reason)
	}
	emitHookOutput(map[string]any{
		"hookSpecificOutput": map[string]any{
			"hookEventName":            "PreToolUse",
			"permissionDecision":       "ask",
			"permissionDecisionReason": reason,
		},
	})
	osExit(0)
}

func handleAllowNative(res *wire.EvalResult) {
	if res.Degraded {
		if config.FailClosed() {
			fmt.Fprintln(os.Stderr, "ssg: governance daemon is DEGRADED (rules not fully loaded); blocking (fail-closed)")
			fmt.Fprintln(os.Stderr, degradedActionLine(res.DegradedReason))
			osExit(2)
		}
		fmt.Fprintln(os.Stderr, "ssg: warning — governance daemon is DEGRADED (rules not fully loaded); allowing without full governance")
		fmt.Fprintln(os.Stderr, degradedActionLine(res.DegradedReason))
	}
	if res.Context != "" {
		emitHookOutput(map[string]any{
			"hookSpecificOutput": map[string]any{
				"hookEventName":     "PreToolUse",
				"additionalContext": res.Context,
			},
		})
	}
	osExit(0)
}

func degradedActionLine(reason string) string {
	switch reason {
	case wire.ReasonRuleLoadTransient:
		return "Rule store is temporarily unavailable (daemon is retrying) — if this persists, run: ssg doctor --fix"
	case wire.ReasonRuleLoadFailed:
		return "Rule loading failed — run: ssg doctor --fix"
	case wire.ReasonRulesCorrupt:
		return "Rules database is corrupt — run: ssg doctor --fix (may require: ssg rule sync)"
	case wire.ReasonZeroRules:
		return "No enabled rules are loaded — run: ssg rule sync (or check: ssg status)"
	case wire.ReasonIncompleteCoverage:
		return "Some rules failed to load and were silently dropped — run: ssg lint && ssg rule sync"
	case wire.ReasonEvaluatorUnavailable:
		return "The eval engine is unavailable — run: ssg doctor --fix"
	case wire.ReasonSourceIncomplete:
		return "Governance source coverage is incomplete for this client — run: ssg doctor --fix"
	case "":
		if line, ok := foreignDaemonLine(); ok {
			return line
		}
		return "Run: ssg doctor --fix"
	default:
		return "Run: ssg doctor --fix"
	}
}

const pidFileMaxBytes = 4096

func readSmallRegularFile(path string, max int64) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	return io.ReadAll(io.LimitReader(f, max))
}

var SelfVersion string

func ForeignDaemon() (exe, version string, differs bool) {
	raw, err := readSmallRegularFile(config.DaemonPIDPath(), pidFileMaxBytes)
	if err != nil {
		return "", "", false
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) < 3 {
		return "", "", false
	}
	pid, perr := strconv.Atoi(strings.TrimSpace(lines[0]))
	if perr != nil || !pidAlive(pid) {
		return "", "", false
	}
	version, exe = strings.TrimSpace(lines[1]), strings.TrimSpace(lines[2])
	if version == "" || exe == "" {
		return "", "", false
	}
	if !sameExecutable(exe) {
		return exe, version, true
	}
	return exe, version, SelfVersion != "" && version != SelfVersion
}

func sameExecutable(exe string) bool {
	self, err := os.Executable()
	if err != nil || exe == self {
		return true
	}
	a, errA := os.Stat(exe)
	b, errB := os.Stat(self)
	return errA == nil && errB == nil && os.SameFile(a, b)
}

func foreignDaemonLine() (string, bool) {
	exe, version, differs := ForeignDaemon()
	if !differs {
		return "", false
	}
	start := "ssg daemon"
	if runtime.GOOS == "darwin" {
		start = "launchctl kickstart gui/$UID/com.sigmashake.daemon"
	}
	self, _ := os.Executable()
	if sameExecutable(exe) {
		return fmt.Sprintf("The daemon (%s) runs version %s, but this binary is version %s — run: ssg daemon --stop, then: %s",
			exe, version, SelfVersion, start), true
	}
	return fmt.Sprintf("The daemon runs from %s (version %s), not from this binary (%s) — run: ssg daemon --stop, then: %s",
		exe, version, self, start), true
}

func withPaneID(req *wire.Request) *wire.Request {
	if req == nil || req.TerminalSessionID != "" {
		return req
	}
	pane := strings.TrimSpace(os.Getenv(netallow.EnvPaneID))
	if pane == "" {
		return req
	}
	cp := *req
	cp.TerminalSessionID = pane
	return &cp
}

var seatFromProcess = wire.SeatFromProcess

func ResolveSeat(req *wire.Request, cwdHint string) {
	req.SeatRole, req.SeatID = seatFromProcess(cwdHint)
	req.SeatResolved = true
}

func EvalViaDaemon(req *wire.Request, opts EvalOptions) (*wire.EvalResult, bool) {
	return evalViaDaemonUntil(req, opts, time.Time{})
}

func evalViaDaemonUntil(req *wire.Request, opts EvalOptions, hard time.Time) (*wire.EvalResult, bool) {
	res, ok := evalDaemonRawUntil(req, opts, hard)
	if !ok {
		return nil, false
	}
	return res, true
}

func evalDaemonRaw(req *wire.Request, opts EvalOptions) (*wire.EvalResult, bool) {
	return evalDaemonRawUntil(req, opts, time.Time{})
}

func attemptDialWait(hard time.Time) (time.Duration, bool) {
	if hard.IsZero() {
		return daemonTimeout, true
	}
	left := time.Until(hard)
	return min(daemonTimeout, left), left > 0
}

func attemptAnswerBy(hard time.Time) time.Time {
	until := time.Now().Add(daemonTimeout)
	if !hard.IsZero() && hard.Before(until) {
		return hard
	}
	return until
}

func evalDaemonRawUntil(req *wire.Request, opts EvalOptions, hard time.Time) (*wire.EvalResult, bool) {
	dial, ok := attemptDialWait(hard)
	if !ok {
		return nil, false
	}
	sock := config.ResolveDaemonSocket()
	conn, err := config.DialDaemon(sock, dial)
	if err != nil {
		logv(opts, "dial %s: %v", sock, err)
		return nil, false
	}
	defer conn.Close()
	_ = conn.SetDeadline(attemptAnswerBy(hard))

	payload, err := json.Marshal(withBuild(withPaneID(req)))
	if err != nil {
		return nil, false
	}
	payload = append(payload, '\n')
	if _, err := conn.Write(payload); err != nil {
		logv(opts, "write: %v", err)
		return nil, false
	}

	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		logv(opts, "read: %v", err)
		return nil, false
	}
	var res wire.EvalResult
	if err := json.Unmarshal(bytes.TrimSpace(line), &res); err != nil {
		logv(opts, "decode: %v", err)
		return nil, false
	}
	if res.Decision == "" {
		return noDecisionReply(&res)
	}
	return &res, true
}

func noDecisionReply(res *wire.EvalResult) (*wire.EvalResult, bool) {
	if isStaleDaemonReply(res) {
		return res, false
	}
	return nil, false
}

func isStaleDaemonReply(res *wire.EvalResult) bool {
	return res != nil && res.Decision == "" && res.Error == wire.ErrStaleImage
}

func EvalWithFallback(req *wire.Request, opts EvalOptions) (res *wire.EvalResult, ok bool, viaLocalFallback bool) {
	if !req.SeatResolved && req.SeatRole == "" && req.SeatID == "" {
		ResolveSeat(req, req.Cwd)
	}
	res, ok, viaLocalFallback, _ = evalWithFallback(req, opts)
	if ok {
		res = applyInvisibleCharAsk(opts, req, res)
	}
	return res, ok, viaLocalFallback
}

func evalWithFallback(req *wire.Request, opts EvalOptions) (res *wire.EvalResult, ok, viaLocalFallback, daemonAnswered bool) {
	if opts.evalStart.IsZero() {
		opts.evalStart = time.Now()
	}
	hard := opts.evalStart.Add(daemonRecoveryWindow)
	res, ok = evalDaemonWithRecovery(req, opts, hard)
	if ok {
		out, outOK, kind, local := skewVerdict(req, opts, res, hard)
		switch kind {
		case skewDaemonOlder:
			return out, outOK, local && outOK, !outOK
		case skewDaemonNewer:
			return res, true, false, false
		}
		res, viaLocalFallback = healOrLocalCheck(req, opts, res, hard)
		return res, true, viaLocalFallback, false
	}
	if !ok {
		if fallbackRes, fallbackOK := evalLocalFallback(req, opts); fallbackOK {
			res, ok, viaLocalFallback = fallbackRes, true, true
		}
	}
	return res, ok, viaLocalFallback, false
}

func evalDaemonWithRecovery(req *wire.Request, opts EvalOptions, hard time.Time) (*wire.EvalResult, bool) {
	res, ok := evalDaemonRawUntil(req, opts, hard)
	if isStaleDaemonReply(res) {
		logv(opts, "stale: the daemon runs from an executable file that changed; evaluating in process")
		startRefresh(opts)
		return nil, false
	}
	return recoverDaemonEval(req, opts, res, ok, hard)
}

func recoverDaemonEval(req *wire.Request, opts EvalOptions, res *wire.EvalResult, ok bool, hard time.Time) (*wire.EvalResult, bool) {
	if !ok && swapInProgress() {
		res, ok = evalWithRetryUntil(req, opts, swapRetryBudget, swapInProgress, hard)
	}
	if !ok && os.Getenv("SSG_NO_AUTOSTART") == "" && !autostartUnsafeFromTestBinary() {
		if autostartDaemon(opts) {
			res, ok = evalWithRetryUntil(req, opts, autostartBudget, nil, hard)
		}
	}
	return res, ok
}

func healForeignDegraded(req *wire.Request, opts EvalOptions, res *wire.EvalResult, hard time.Time) *wire.EvalResult {
	if !isHealCandidate(res) {
		return res
	}
	if deadlinePast(hard) {
		logv(opts, "heal: the recovery window is over; the first verdict stays")
		return res
	}
	if _, _, foreign := ForeignDaemon(); !foreign {
		return res
	}
	logv(opts, "heal: the daemon is foreign and degraded; starting a handoff successor")
	since := time.Now().Add(-daemonTimeout).Unix()
	if !healDaemon(opts) || !waitStartLockReleasedUntil(healBudget, hard) {
		return res
	}
	if healed, ok := evalViaDaemonUntil(req, opts, hard); ok {
		if classifySkew(healed.DaemonBuild) == skewDaemonOlder {
			logv(opts, "heal: the daemon that took over is an older build; its verdict is not used")
			return res
		}
		supersedeForeignAuditUntil(opts, req, res, since, hard)
		return healed
	}
	return res
}

func healOrLocalCheck(req *wire.Request, opts EvalOptions, first *wire.EvalResult, hard time.Time) (res *wire.EvalResult, viaLocal bool) {
	foreign := foreignDegradedCandidate(first)
	since := time.Now().Add(-daemonTimeout).Unix()
	res = healForeignDegraded(req, opts, first, hard)
	if foreign && healCutShort(opts, first, res, hard) {
		if fallbackRes, fallbackOK, audited := evalLocalFallbackAudited(req, opts); fallbackOK {
			if audited {
				markForeignAuditAfterLocal(opts, req, first, since)
			}
			return carryDegraded(fallbackRes, first), true
		}
	}
	return res, false
}

func healLocalMarkWait(evalStart time.Time) time.Duration {
	return healLocalMarkWaitAt(evalStart, time.Now())
}

func healLocalMarkWaitAt(evalStart, now time.Time) time.Duration {
	if evalStart.IsZero() {
		return healAuditWait
	}
	return min(healAuditWait, evalStart.Add(daemonRecoveryWindow+goengine.HardBlockBudget()).Sub(now))
}

func markForeignAuditAfterLocal(opts EvalOptions, req *wire.Request, first *wire.EvalResult, since int64) {
	wait := healLocalMarkWait(opts.evalStart)
	if wait <= 0 {
		logv(opts, "heal: no time is left for the audit mark; both audit rows stay")
		return
	}
	_ = supersedeForeignAuditFor(opts, req, first, since, wait)
}

func healCutShort(opts EvalOptions, first, healed *wire.EvalResult, hard time.Time) bool {
	if healed != first || !deadlinePast(hard) {
		return false
	}
	return !opts.RequireCompleteGovernance && !config.FailClosed()
}

func foreignDegradedCandidate(res *wire.EvalResult) bool {
	if !isHealCandidate(res) {
		return false
	}
	_, _, foreign := ForeignDaemon()
	return foreign
}

func isHealCandidate(res *wire.EvalResult) bool {
	if !healSupported || res == nil || !res.Degraded || os.Getenv("SSG_NO_AUTOSTART") != "" {
		return false
	}
	return isPermissiveDecision(res.Decision)
}

func waitStartLockReleased(budget time.Duration) bool {
	return waitStartLockReleasedUntil(budget, time.Time{})
}

func deadlinePast(hard time.Time) bool {
	return !hard.IsZero() && time.Until(hard) <= 0
}

func capToDeadline(d time.Duration, hard time.Time) time.Duration {
	if hard.IsZero() {
		return d
	}
	return min(d, max(time.Until(hard), 0))
}

func waitStartLockReleasedUntil(budget time.Duration, hard time.Time) bool {
	lock := config.DaemonLockPath()
	start := time.Now()
	ceiling := capToDeadline(swapRetryBudget, hard)
	budget = capToDeadline(budget, hard)
	for {
		if _, err := os.Stat(lock); errors.Is(err, os.ErrNotExist) {
			return true
		}
		elapsed := time.Since(start)
		if elapsed >= ceiling || (elapsed >= budget && !swapInProgress()) {
			return false
		}
		time.Sleep(autostartPoll)
	}
}

func autostartUnsafeFromTestBinary() bool {
	return config.RunningFromTestBinary()
}

func evalWithRetry(req *wire.Request, opts EvalOptions) (*wire.EvalResult, bool) {
	return evalWithRetryFor(req, opts, autostartBudget, nil)
}

func evalWithRetryFor(req *wire.Request, opts EvalOptions, budget time.Duration, keepWaiting func() bool) (*wire.EvalResult, bool) {
	return evalWithRetryUntil(req, opts, budget, keepWaiting, time.Time{})
}

func evalWithRetryUntil(req *wire.Request, opts EvalOptions, budget time.Duration, keepWaiting func() bool, hard time.Time) (*wire.EvalResult, bool) {
	deadline := time.Now().Add(budget)
	if !hard.IsZero() && hard.Before(deadline) {
		deadline = hard
	}
	for time.Now().Before(deadline) {
		waiting := keepWaiting == nil || keepWaiting()
		if res, ok := evalViaDaemonUntil(req, opts, hard); ok {
			return res, true
		}
		if !waiting {
			return nil, false
		}
		time.Sleep(autostartPoll)
	}
	return nil, false
}

func readStdin() []byte {
	b, _ := io.ReadAll(io.LimitReader(stdinReader, wire.MaxRequestBytes))
	return b
}

func isBootstrapBypass(req *wire.Request) bool {
	if req.Tool != "Bash" {
		return false
	}
	cmd, ok := bootstrapBashCommand(req.Input)
	if !ok {
		return false
	}
	if strings.ContainsAny(cmd, ";&|<>`$()\n") {
		return false
	}
	first, rest := splitFirst(strings.TrimSpace(cmd))
	if isEnvAssign(first) || first != "ssg" {
		return false
	}
	sub, rest := splitFirst(strings.TrimSpace(rest))
	rest = strings.TrimSpace(rest)
	return bootstrapSubcommandOK(sub, rest)
}

func bootstrapBashCommand(input json.RawMessage) (cmd string, ok bool) {
	var in struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(input, &in) != nil || in.Command == "" {
		return "", false
	}
	return in.Command, true
}

func bootstrapSubcommandOK(sub, rest string) bool {
	switch {
	case sub == "":
		return true
	case rest == "":
		switch sub {
		case "serve", "daemon", "autostart", "doctor", "status",
			"--version", "-v", "--help", "-h", "help":
			return true
		}
		return false
	}
	return sub == "daemon" && rest == "--status"
}

func appendPendingAudit(req *wire.Request) {
	entry := map[string]any{
		"id":     fallbackRandomUUID(),
		"ts":     time.Now().Unix(),
		"tool":   req.Tool,
		"input":  json.RawMessage(req.Input),
		"source": "fail-open",
	}
	if req.Client != "" {
		entry["client"] = req.Client
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return
	}
	_ = os.MkdirAll(config.Dir(), 0o755)
	f, err := os.OpenFile(config.PendingAuditPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(line, '\n'))
}

func emitHookOutput(v map[string]any) {
	if b, err := json.Marshal(v); err == nil {
		fmt.Fprintln(os.Stdout, string(b))
	}
}

func splitFirst(s string) (head, rest string) {
	s = strings.TrimLeft(s, " \t")
	i := strings.IndexAny(s, " \t")
	if i < 0 {
		return s, ""
	}
	return s[:i], s[i+1:]
}

func isEnvAssign(tok string) bool {
	eq := strings.IndexByte(tok, '=')
	if eq <= 0 {
		return false
	}
	name := tok[:eq]
	name = strings.TrimSuffix(name, "+")
	if name == "" {
		return false
	}
	for _, c := range name {
		if !envNameRuneOK(c) {
			return false
		}
	}
	return true
}

func envNameRuneOK(c rune) bool {
	return c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
}

func pick(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func orDefault(s, d string) string {
	if s != "" {
		return s
	}
	return d
}

func logv(opts EvalOptions, format string, args ...any) {
	if opts.Verbose {
		fmt.Fprintf(os.Stderr, "ssg-hook: "+format+"\n", args...)
	}
}
