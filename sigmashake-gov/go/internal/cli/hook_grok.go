package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	hookruntime "github.com/sigmashakeinc/ssg-go/internal/hook"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
	"github.com/spf13/cobra"
)

const grokMaxStdinBytes = 1 << 20

const (
	grokAskDashboardDefaultMs = 12_000
	grokAskDashboardCeilingMs = 15_000
)

func grokAskDashboardTimeoutMs() int {
	return hookAskDashboardTimeoutMs(grokAskDashboardDefaultMs, grokAskDashboardCeilingMs)
}

type grokDecision struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason,omitempty"`
}

func newHookGrokCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "grok",
		Short: "Grok Build PreToolUse hook — reads Grok camelCase JSON from stdin, emits a decision verdict",
		Long: "Called by Grok Build's PreToolUse hook. Reads the camelCase envelope from stdin " +
			"({hookEventName, toolName, toolInput}), evaluates it against SSG governance rules " +
			"via the daemon, and emits exactly one JSON object on stdout: " +
			"{decision: allow|deny|ask, reason?}. Deny/force and evaluation failures exit 2 " +
			"(Grok only honors deny when the process also exits 2); allow/ask exit 0. " +
			"Fail-closed when the daemon is down.",
		Args: cobra.NoArgs,
		Run: func(_ *cobra.Command, _ []string) {
			runGrokHook()
		},
	}
}

type grokOutcome struct {
	verdict grokDecision
	exit    int
}

func grokAllow() grokOutcome { return grokOutcome{verdict: grokDecision{Decision: "allow"}} }

func grokDeny(reason string) grokOutcome {
	return grokOutcome{verdict: grokDecision{Decision: "deny", Reason: reason}, exit: 2}
}

var grokHookDeadline = 27 * time.Second

var (
	grokEvalFn    = hookruntime.EvalWithFallback
	grokAskWaitFn = hookAskDashboardWaitSession
)

func runGrokHook() {
	if os.Getenv("SSG_CLIENT") == "" {
		_ = os.Setenv("SSG_CLIENT", "grok")
	}

	in := grokInputs{stdin: os.Stdin, eval: grokEvalFn, askWait: grokAskWaitFn}
	resultCh := make(chan grokOutcome, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				resultCh <- grokDeny(fmt.Sprintf("[ssg] internal error: %v", r))
			}
		}()
		resultCh <- grokComputeOutcome(in)
	}()

	var out grokOutcome
	select {
	case out = <-resultCh:
	case <-time.After(grokHookDeadline):
		out = grokDeny("[ssg] evaluation timed out")
	}
	grokEmit(out.verdict)
	if out.exit != 0 {
		osExit(out.exit)
	}
}

func grokFailOutcome(reason string) grokOutcome {
	if os.Getenv("SSG_HOOK_FAIL_OPEN") == "1" {
		return grokAllow()
	}
	return grokDeny(reason)
}

type grokInputs struct {
	stdin   io.Reader
	eval    func(*wire.Request, hookruntime.EvalOptions) (*wire.EvalResult, bool, bool)
	askWait func(tool string, input any, ruleID, ruleMessage, sessionID string, timeoutMs int) (string, bool)
}

func grokComputeOutcome(in grokInputs) grokOutcome {
	raw, err := io.ReadAll(io.LimitReader(in.stdin, grokMaxStdinBytes+1))
	if err != nil {
		return grokDeny("[ssg] stdin read error")
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return grokAllow()
	}
	if len(raw) > grokMaxStdinBytes {
		return grokFailOutcome("[ssg] oversized input")
	}

	tool, input, sessionID, permissionMode, ok := grokNormalize(raw)
	if !ok {
		return grokFailOutcome("[ssg] could not parse the Grok hook payload")
	}

	askMode := grokAskModeFromPermission(permissionMode)
	res, evalOK, _ := in.eval(&wire.Request{
		Tool:      hookruntime.GrokAliasTool(tool),
		Input:     input,
		PID:       os.Getppid(),
		Client:    "grok",
		Adapter:   wire.AdapterGrok,
		SessionID: sessionID,
		AskMode:   askMode,
	}, hookruntime.EvalOptions{Client: "grok", AskMode: askMode})
	if !evalOK {
		return grokFailOutcome("[ssg] evaluation failed")
	}

	return grokComputeOutcomeVerdict(in.askWait, res, tool, input, sessionID)
}

func grokComputeOutcomeVerdict(askWait func(tool string, input any, ruleID, ruleMessage, sessionID string, timeoutMs int) (string, bool), res *wire.EvalResult, askTool string, input json.RawMessage, sessionID string) grokOutcome {
	ruleID := res.RuleID
	reason := res.Reason
	switch res.Decision {
	case wire.Block:
		return grokDeny(fmt.Sprintf("[ssg] Blocked by rule '%s': %s", ruleID, reason))
	case wire.Force:
		msg := fmt.Sprintf("[ssg] Redirected by rule '%s': %s", ruleID, reason)
		if res.Substitute != "" {
			msg += " — run instead: " + res.Substitute
		}
		return grokDeny(msg)
	case wire.Ask:
		return grokAskOutcome(askWait, askTool, input, ruleID, reason, sessionID)
	default:
		return grokAllow()
	}
}

func grokAskOutcome(askWait func(tool string, input any, ruleID, ruleMessage, sessionID string, timeoutMs int) (string, bool), tool string, input json.RawMessage, ruleID, reason, sessionID string) grokOutcome {
	decision, ok := askWait(tool, input, ruleID, reason, sessionID, grokAskDashboardTimeoutMs())
	switch {
	case !ok:
		return grokOutcome{verdict: grokDecision{
			Decision: "ask",
			Reason:   fmt.Sprintf("[ssg] Approval required (rule '%s'): %s", ruleID, reason),
		}}
	case decision == "allow":
		return grokAllow()
	default:
		return grokDeny(fmt.Sprintf("[ssg] Denied via SSG dashboard (rule '%s'): %s", ruleID, reason))
	}
}

func grokDenyUnlessFailOpen(failOpen bool, reason string) {
	if failOpen {
		grokEmit(grokDecision{Decision: "allow"})
		return
	}
	grokEmit(grokDecision{Decision: "deny", Reason: reason})
	osExit(2)
}

func grokReadHookInput(limit int, failOpen bool) (raw []byte, ok bool) {
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, int64(limit)+1))
	if err != nil {
		grokEmit(grokDecision{Decision: "deny", Reason: "[ssg] stdin read error"})
		osExit(2)
		return nil, false
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		grokEmit(grokDecision{Decision: "allow"})
		return nil, false
	}
	if len(raw) > limit {
		grokDenyUnlessFailOpen(failOpen, "[ssg] oversized input")
		return nil, false
	}
	return raw, true
}

func grokEmitDecision(res *wire.EvalResult, askTool string, input json.RawMessage, sessionID string) {
	out := grokComputeOutcomeVerdict(hookAskDashboardWaitSession, res, askTool, input, sessionID)
	grokEmit(out.verdict)
	if out.exit != 0 {
		osExit(out.exit)
	}
}

func grokNormalize(raw []byte) (tool string, input json.RawMessage, sessionID, permissionMode string, ok bool) {
	var parsed map[string]json.RawMessage
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", nil, "", "", false
	}
	sessionID = grokFirstString(parsed, "sessionId", "session_id")
	permissionMode = grokFirstString(parsed, "permissionMode", "permission_mode")

	tool = grokFirstString(parsed, "toolName", "tool_name")
	input = grokFirstInput(parsed, "toolInput", "tool_input")

	if tool == "" {
		var native struct {
			Tool  string          `json:"tool"`
			Input json.RawMessage `json:"input"`
		}
		if json.Unmarshal(raw, &native) != nil || native.Tool == "" {
			return "", nil, "", permissionMode, false
		}
		tool, input = native.Tool, native.Input
	}
	if len(input) == 0 {
		input = json.RawMessage("{}")
	}
	if tool == "" {
		return "", nil, "", permissionMode, false
	}
	return tool, input, sessionID, permissionMode, true
}

func grokFirstString(parsed map[string]json.RawMessage, keys ...string) string {
	for _, k := range keys {
		if v := grokRawString(parsed[k]); v != "" {
			return v
		}
	}
	return ""
}

func grokFirstInput(parsed map[string]json.RawMessage, keys ...string) json.RawMessage {
	for _, k := range keys {
		if ti, has := parsed[k]; has && len(ti) > 0 {
			return ti
		}
	}
	return nil
}

func grokAskModeFromPermission(mode string) string {
	switch grokCanonPermissionMode(mode) {
	case "plan":
		return "dashboard"
	default:
		return ""
	}
}

func grokCanonPermissionMode(mode string) string {
	s := strings.ToLower(strings.TrimSpace(mode))
	s = strings.ReplaceAll(s, "_", "-")
	return s
}

func grokRawString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

func grokEmit(p grokDecision) {
	b, err := json.Marshal(p)
	if err != nil {
		fmt.Println(`{"decision":"deny","reason":"[ssg] verdict marshal error"}`)
		return
	}
	fmt.Println(string(b))
}
