package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"

	hookruntime "github.com/sigmashakeinc/ssg-go/internal/hook"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
	"github.com/spf13/cobra"
)

const copilotMaxStdinBytes = 1 << 20

const (
	copilotAskDashboardDefaultMs = 20_000
	copilotAskDashboardCeilingMs = 25_000
)

func copilotAskDashboardTimeoutMs() int {
	return hookAskDashboardTimeoutMs(copilotAskDashboardDefaultMs, copilotAskDashboardCeilingMs)
}

type copilotPermission struct {
	PermissionDecision       string `json:"permissionDecision"`
	PermissionDecisionReason string `json:"permissionDecisionReason,omitempty"`
}

func newHookCopilotCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "copilot",
		Short: "Copilot CLI native lifecycle hook — reads the Copilot envelope from stdin, emits a permissionDecision verdict",
		Long: "Called by GitHub Copilot CLI's native ~/.copilot/hooks lifecycle-hook mechanism. " +
			"Reads the per-event envelope from stdin, evaluates it against SSG governance " +
			"rules via the daemon, and emits exactly one JSON object on stdout: " +
			"{permissionDecision: allow|deny, permissionDecisionReason?}. postToolUse is " +
			"observational. ASK decisions are routed to the SSG dashboard first (deadline " +
			"below the 30s hook timeoutSec, override via SSG_ASK_DASHBOARD_TIMEOUT_MS); on " +
			"any dashboard failure this falls back to allow (Copilot has no native ask " +
			"verdict on preToolUse) exactly as before.",
		Args: cobra.NoArgs,
		Run: func(_ *cobra.Command, _ []string) {
			runCopilotHook()
		},
	}
}

func runCopilotHook() {
	if os.Getenv("SSG_CLIENT") == "" {
		_ = os.Setenv("SSG_CLIENT", "copilot")
	}
	failOpen := os.Getenv("SSG_HOOK_FAIL_OPEN") == "1"

	raw, ok := copilotReadHookInput(failOpen)
	if !ok {
		return
	}

	event, tool, input, sessionID, ok := copilotNormalize(raw)
	if !ok {
		copilotDenyUnlessFailOpen(failOpen, "[ssg] could not parse the Copilot hook payload")
		return
	}

	isAfterHook := event == "postToolUse"

	res, evalOK, _ := hookruntime.EvalWithFallback(&wire.Request{
		Tool:      tool,
		Input:     input,
		PID:       os.Getppid(),
		Client:    "copilot",
		Adapter:   copilotAdapterOrigin(raw),
		SessionID: sessionID,
	}, hookruntime.EvalOptions{})
	if !evalOK {
		copilotDenyUnlessFailOpen(failOpen || isAfterHook, "[ssg] evaluation failed")
		return
	}

	if isAfterHook {
		copilotEmit(copilotPermission{PermissionDecision: "allow"})
		return
	}

	copilotEmitDecision(res, tool, input, sessionID)
}

func copilotDeny(msg string, code int) {
	copilotEmit(copilotPermission{PermissionDecision: "deny", PermissionDecisionReason: msg})
	if code != 0 {
		osExit(code)
	}
}

func copilotDenyUnlessFailOpen(failOpen bool, msg string) {
	if failOpen {
		copilotEmit(copilotPermission{PermissionDecision: "allow"})
		return
	}
	copilotDeny(msg, 1)
}

func copilotReadHookInput(failOpen bool) (raw []byte, ok bool) {
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, copilotMaxStdinBytes+1))
	if err != nil {
		copilotDeny("[ssg] stdin read error", 1)
		return nil, false
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		copilotEmit(copilotPermission{PermissionDecision: "allow"})
		return nil, false
	}
	if len(raw) > copilotMaxStdinBytes {
		copilotDenyUnlessFailOpen(failOpen, "[ssg] oversized input")
		return nil, false
	}
	return raw, true
}

func copilotEmitDecision(res *wire.EvalResult, tool string, input json.RawMessage, sessionID string) {
	allow := func() { copilotEmit(copilotPermission{PermissionDecision: "allow"}) }
	ruleID := res.RuleID
	reason := res.Reason
	switch res.Decision {
	case wire.Block:
		copilotDeny(fmt.Sprintf("[ssg] Blocked by rule '%s': %s", ruleID, reason), 0)
	case wire.Force:
		msg := fmt.Sprintf("[ssg] Redirected by rule '%s': %s", ruleID, reason)
		if res.Substitute != "" {
			msg += " — run instead: " + res.Substitute
		}
		copilotDeny(msg, 0)
	case wire.Ask:
		if decision, ok := hookAskDashboardWaitSession(tool, input, ruleID, reason, sessionID, copilotAskDashboardTimeoutMs()); ok {
			if decision == "allow" {
				allow()
			} else {
				copilotDeny(fmt.Sprintf("[ssg] Denied via SSG dashboard (rule '%s'): %s", ruleID, reason), 0)
			}
			return
		}
		allow()
	default:
		allow()
	}
}

func copilotAdapterOrigin(raw []byte) string {
	var parsed map[string]json.RawMessage
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return wire.AdapterCopilot
	}
	if copilotRawString(parsed["session_id"]) == "" && copilotRawString(parsed["sessionId"]) == "" &&
		copilotRawString(parsed["conversation_id"]) != "" {
		return ""
	}
	return wire.AdapterCopilot
}

func copilotNormalize(raw []byte) (event, tool string, input json.RawMessage, sessionID string, ok bool) {
	var parsed map[string]json.RawMessage
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", "", nil, "", false
	}
	event = copilotFirstString(parsed, "hook_event_name", "hookEventName")
	sessionID = copilotFirstString(parsed, "session_id", "sessionId", "conversation_id")

	tool, input, ok = copilotToolAndInput(parsed, raw)
	if !ok || tool == "" {
		return "", "", nil, "", false
	}
	return event, tool, input, sessionID, true
}

func copilotFirstString(parsed map[string]json.RawMessage, keys ...string) string {
	for _, k := range keys {
		if v := copilotRawString(parsed[k]); v != "" {
			return v
		}
	}
	return ""
}

func copilotToolAndInput(parsed map[string]json.RawMessage, raw []byte) (tool string, input json.RawMessage, ok bool) {
	if _, has := parsed["tool_name"]; has {
		tool = copilotRawString(parsed["tool_name"])
		if ti, hasInput := parsed["tool_input"]; hasInput && len(ti) > 0 {
			return tool, ti, true
		}
		return tool, json.RawMessage("{}"), true
	}
	if cmd := copilotRawString(parsed["command"]); cmd != "" {
		b, _ := json.Marshal(map[string]any{"command": cmd})
		return "Bash", b, true
	}
	var native struct {
		Tool  string          `json:"tool"`
		Input json.RawMessage `json:"input"`
	}
	if json.Unmarshal(raw, &native) != nil || native.Tool == "" {
		return "", nil, false
	}
	input = native.Input
	if len(input) == 0 {
		input = json.RawMessage("{}")
	}
	return native.Tool, input, true
}

func copilotRawString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

func copilotEmit(p copilotPermission) {
	b, err := json.Marshal(p)
	if err != nil {
		fmt.Println(`{"permissionDecision":"deny","permissionDecisionReason":"[ssg] verdict marshal error"}`)
		return
	}
	fmt.Println(string(b))
}
