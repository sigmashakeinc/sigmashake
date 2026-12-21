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

const cursorMaxStdinBytes = 1 << 20

const (
	cursorAskDashboardDefaultMs = 20_000
	cursorAskDashboardCeilingMs = 25_000
)

func cursorAskDashboardTimeoutMs() int {
	return hookAskDashboardTimeoutMs(cursorAskDashboardDefaultMs, cursorAskDashboardCeilingMs)
}

type cursorPermission struct {
	Permission   string `json:"permission"`
	UserMessage  string `json:"user_message,omitempty"`
	AgentMessage string `json:"agent_message,omitempty"`
}

func newHookCursorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "cursor",
		Short: "Cursor native hooks.json lifecycle hook — reads the Cursor envelope from stdin, emits a permission verdict",
		Long: "Called by Cursor 1.7+'s native .cursor/hooks.json lifecycle-hook mechanism. " +
			"Reads the per-event envelope from stdin, evaluates it against SSG governance " +
			"rules via the daemon, and emits exactly one JSON object on stdout: " +
			"{permission: allow|deny|ask, user_message?, agent_message?}. Before-hooks are " +
			"fail-closed (hooks.json sets failClosed:true, timeout:30s); after-hooks are " +
			"observational. ASK decisions are routed to the SSG dashboard first (deadline " +
			"below 30s, override via SSG_ASK_DASHBOARD_TIMEOUT_MS); on any dashboard " +
			"failure this falls back to Cursor's own Allow/Deny dialog exactly as before.",
		Args: cobra.NoArgs,
		Run: func(_ *cobra.Command, _ []string) {
			runCursorHook()
		},
	}
}

func runCursorHook() {
	if os.Getenv("SSG_CLIENT") == "" {
		_ = os.Setenv("SSG_CLIENT", "cursor")
	}
	failOpen := os.Getenv("SSG_HOOK_FAIL_OPEN") == "1"

	raw, ok := cursorReadHookInput(failOpen)
	if !ok {
		return
	}

	event, tool, input, sessionID, ok := cursorNormalize(raw)
	if !ok {
		cursorDenyUnlessFailOpen(failOpen, "[ssg] could not parse the Cursor hook payload")
		return
	}

	isAfterHook := event == "afterShellExecution" || event == "afterMCPExecution" ||
		event == "afterFileEdit" || event == "postToolUse"

	res, evalOK, _ := hookruntime.EvalWithFallback(&wire.Request{
		Tool:      tool,
		Input:     input,
		PID:       os.Getppid(),
		Client:    "cursor",
		Adapter:   wire.AdapterCursor,
		SessionID: sessionID,
	}, hookruntime.EvalOptions{})
	if !evalOK {
		cursorDenyUnlessFailOpen(failOpen || isAfterHook, "[ssg] evaluation failed")
		return
	}

	if isAfterHook {
		cursorEmit(cursorPermission{Permission: "allow"})
		return
	}

	cursorEmitDecision(res, tool, input, sessionID)
}

func cursorDenyUnlessFailOpen(failOpen bool, msg string) {
	if failOpen {
		cursorEmit(cursorPermission{Permission: "allow"})
		return
	}
	cursorEmit(cursorPermission{Permission: "deny", UserMessage: msg})
	osExit(2)
}

func cursorReadHookInput(failOpen bool) (raw []byte, ok bool) {
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, cursorMaxStdinBytes+1))
	if err != nil {
		cursorEmit(cursorPermission{Permission: "deny", UserMessage: "[ssg] stdin read error"})
		osExit(2)
		return nil, false
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		cursorEmit(cursorPermission{Permission: "allow"})
		return nil, false
	}
	if len(raw) > cursorMaxStdinBytes {
		cursorDenyUnlessFailOpen(failOpen, "[ssg] oversized input")
		return nil, false
	}
	return raw, true
}

func cursorEmitDecision(res *wire.EvalResult, tool string, input json.RawMessage, sessionID string) {
	ruleID := res.RuleID
	reason := res.Reason
	switch res.Decision {
	case wire.Allow, wire.Log, wire.Shadow:
		cursorEmit(cursorPermission{Permission: "allow"})
	case wire.Block:
		cursorEmit(cursorPermission{
			Permission:   "deny",
			UserMessage:  fmt.Sprintf("[ssg] Blocked by rule '%s': %s", ruleID, reason),
			AgentMessage: fmt.Sprintf("This action was blocked by SigmaShake governance rule '%s'. %s", ruleID, reason),
		})
	case wire.Force:
		msg := fmt.Sprintf("[ssg] Redirected by rule '%s': %s", ruleID, reason)
		agentMsg := fmt.Sprintf("SigmaShake rule '%s' blocks this. %s", ruleID, reason)
		if res.Substitute != "" {
			msg += " — run instead: " + res.Substitute
			agentMsg = fmt.Sprintf("SigmaShake rule '%s' blocks this. Run this instead: %s", ruleID, res.Substitute)
		}
		cursorEmit(cursorPermission{Permission: "deny", UserMessage: msg, AgentMessage: agentMsg})
	case wire.Ask:
		cursorEmitAsk(tool, input, sessionID, ruleID, reason)
	default:
		cursorEmit(cursorPermission{Permission: "allow"})
	}
}

func cursorEmitAsk(tool string, input json.RawMessage, sessionID, ruleID, reason string) {
	if decision, ok := hookAskDashboardWaitSession(tool, input, ruleID, reason, sessionID, cursorAskDashboardTimeoutMs()); ok {
		if decision == "allow" {
			cursorEmit(cursorPermission{Permission: "allow"})
		} else {
			cursorEmit(cursorPermission{
				Permission:   "deny",
				UserMessage:  fmt.Sprintf("[ssg] Denied via SSG dashboard (rule '%s'): %s", ruleID, reason),
				AgentMessage: fmt.Sprintf("SigmaShake rule '%s' was denied via the SSG dashboard. %s", ruleID, reason),
			})
		}
		return
	}
	cursorEmit(cursorPermission{
		Permission:  "ask",
		UserMessage: fmt.Sprintf("[ssg] Approval required (rule '%s'): %s", ruleID, reason),
	})
}

func cursorNormalize(raw []byte) (event, tool string, input json.RawMessage, sessionID string, ok bool) {
	var parsed map[string]json.RawMessage
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", "", nil, "", false
	}
	event = cursorFirstString(parsed, "hook_event_name", "hookEventName")
	sessionID = cursorFirstString(parsed, "conversation_id", "conversationId")

	tool, input, ok = cursorToolAndInput(event, parsed, raw)
	if !ok || tool == "" {
		return "", "", nil, "", false
	}
	return event, tool, input, sessionID, true
}

func cursorFirstString(parsed map[string]json.RawMessage, keys ...string) string {
	for _, k := range keys {
		if v := cursorRawString(parsed[k]); v != "" {
			return v
		}
	}
	return ""
}

func cursorToolAndInput(event string, parsed map[string]json.RawMessage, raw []byte) (tool string, input json.RawMessage, ok bool) {
	_, hasFilePath := parsed["file_path"]
	_, hasToolName := parsed["tool_name"]

	switch {
	case event == "beforeShellExecution" || event == "afterShellExecution":
		b, _ := json.Marshal(map[string]any{"command": cursorRawString(parsed["command"])})
		return "Bash", b, true
	case event == "beforeReadFile" || (hasFilePath && !hasToolName):
		b, _ := json.Marshal(map[string]any{"file_path": cursorRawString(parsed["file_path"])})
		return "Read", b, true
	case event == "subagentStart":
		return "Agent", cursorSubagentInput(parsed), true
	case hasToolName:
		tool = cursorRawString(parsed["tool_name"])
		if ti, has := parsed["tool_input"]; has && len(ti) > 0 {
			return tool, ti, true
		}
		return tool, json.RawMessage("{}"), true
	default:
		return cursorNativeToolInput(raw)
	}
}

func cursorSubagentInput(parsed map[string]json.RawMessage) json.RawMessage {
	rest := map[string]any{}
	for k, v := range parsed {
		if k == "hook_event_name" || k == "hookEventName" || k == "conversation_id" || k == "conversationId" {
			continue
		}
		var decoded any
		if json.Unmarshal(v, &decoded) == nil {
			rest[k] = decoded
		}
	}
	b, _ := json.Marshal(rest)
	return b
}

func cursorNativeToolInput(raw []byte) (tool string, input json.RawMessage, ok bool) {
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

func cursorRawString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

func cursorEmit(p cursorPermission) {
	b, err := json.Marshal(p)
	if err != nil {
		fmt.Println(`{"permission":"deny","user_message":"[ssg] verdict marshal error"}`)
		return
	}
	fmt.Println(string(b))
}
