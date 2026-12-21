package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	hookruntime "github.com/sigmashakeinc/ssg-go/internal/hook"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
	"github.com/spf13/cobra"
)

const antigravityMaxStdinBytes = 5 << 20

var antigravityHookDeadline = 20 * time.Second

var antigravityComputeVerdictFn = antigravityComputeVerdict

type antigravityHookEnvelope struct {
	ToolCall       antigravityToolCall `json:"toolCall"`
	StepIdx        int                 `json:"stepIdx"`
	ConversationID string              `json:"conversationId"`
	WorkspacePaths []string            `json:"workspacePaths"`
}

type antigravityToolCall struct {
	Name string         `json:"name"`
	Args map[string]any `json:"args"`
}

type antigravityHookVerdict struct {
	Decision            string   `json:"decision"`
	Reason              string   `json:"reason,omitempty"`
	PermissionOverrides []string `json:"permissionOverrides,omitempty"`
}

var antigravityFieldMap = sync.OnceValue(func() map[string]map[string]string {
	return map[string]map[string]string{
		"run_command":                {"command": "CommandLine"},
		"send_command_input":         {"command": "Input"},
		"write_to_file":              {"path": "TargetFile", "content": "CodeContent"},
		"replace_file_content":       {"path": "TargetFile"},
		"multi_replace_file_content": {"path": "TargetFile"},
		"view_file":                  {"path": "AbsolutePath"},
		"list_dir":                   {"path": "DirectoryPath"},
		"grep_search":                {"path": "SearchPath", "command": "Query"},
		"read_url_content":           {"path": "Url"},
		"search_web":                 {"command": "query"},
		"browser_subagent":           {"command": "Task"},
		"generate_image":             {"command": "Prompt"},
	}
})

func newHookAntigravityCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "antigravity",
		Short: "Antigravity native hooks.json PreToolUse hook — reads {toolCall,...} from stdin, emits verdict JSON",
		Long: "Called by Antigravity's native hooks.json PreToolUse lifecycle-hook mechanism " +
			"(see .agents/hooks.json). Reads the toolCall envelope from stdin, evaluates it " +
			"against SSG governance rules via the daemon, and emits exactly one verdict JSON " +
			"object on stdout: {decision: allow|deny|ask, reason, permissionOverrides?}. " +
			"Fail-CLOSED unconditionally (deny) on any internal error, malformed input, or " +
			"timeout — this hook does not honor SSG_HOOK_FAIL_OPEN.",
		Run: func(_ *cobra.Command, _ []string) {
			runAntigravityHook()
		},
	}
}

func runAntigravityHook() {
	if os.Getenv("SSG_CLIENT") == "" {
		_ = os.Setenv("SSG_CLIENT", "antigravity")
	}

	compute := antigravityComputeVerdictFn
	resultCh := make(chan antigravityHookVerdict, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				resultCh <- antigravityHookVerdict{
					Decision: "deny",
					Reason:   fmt.Sprintf("internal error: %v", r),
				}
			}
		}()
		resultCh <- compute()
	}()

	select {
	case v := <-resultCh:
		antigravityEmitVerdict(v)
	case <-time.After(antigravityHookDeadline):
		antigravityEmitVerdict(antigravityHookVerdict{
			Decision: "deny",
			Reason:   "ssg evaluation timed out",
		})
	}
}

func antigravityComputeVerdict() antigravityHookVerdict {
	raw, err := antigravityReadBoundedStdin()
	if err != nil {
		return antigravityHookVerdict{Decision: "deny", Reason: err.Error()}
	}

	var env antigravityHookEnvelope
	if jsonErr := json.Unmarshal(raw, &env); jsonErr != nil {
		return antigravityHookVerdict{
			Decision: "deny",
			Reason:   fmt.Sprintf("stdin parse error: %v", jsonErr),
		}
	}
	if env.ToolCall.Name == "" {
		return antigravityHookVerdict{
			Decision: "deny",
			Reason:   "stdin missing toolCall.name",
		}
	}

	input := antigravityBuildEvalInput(env.ToolCall.Name, env.ToolCall.Args)
	inputBytes, mErr := json.Marshal(input)
	if mErr != nil {
		return antigravityHookVerdict{
			Decision: "deny",
			Reason:   fmt.Sprintf("marshal error: %v", mErr),
		}
	}

	req := &wire.Request{
		Tool:      env.ToolCall.Name,
		Input:     json.RawMessage(inputBytes),
		Client:    "antigravity",
		Adapter:   wire.AdapterAntigravity,
		SessionID: env.ConversationID,
	}
	hookruntime.ResolveSeat(req, antigravitySeatHint(env.WorkspacePaths))
	res, ok := hookruntime.EvalViaDaemonChecked(req, hookruntime.EvalOptions{})
	if !ok {
		return antigravityHookVerdict{
			Decision: "deny",
			Reason:   "ssg evaluation unavailable (daemon unreachable or evaluation failed)",
		}
	}

	if res.Decision == "ask" {
		if decision, ok := hookAskDashboardWaitSession(
			env.ToolCall.Name, input, res.RuleID, res.Reason, env.ConversationID, antigravityAskDashboardTimeoutMs(),
		); ok {
			if decision == "allow" {
				return antigravityHookVerdict{Decision: "allow", Reason: antigravityOrDefault(res.Reason, "Approved via SSG dashboard")}
			}
			return antigravityHookVerdict{Decision: "deny", Reason: antigravityOrDefault(res.Reason, "Denied via SSG dashboard")}
		}
	}

	return antigravityDecisionToVerdict(res.Decision, res.Reason)
}

func antigravitySeatHint(workspacePaths []string) string {
	if len(workspacePaths) == 0 {
		return ""
	}
	return workspacePaths[0]
}

const (
	antigravityAskDashboardDefaultMs = 15_000
	antigravityAskDashboardCeilingMs = 18_000
)

func antigravityAskDashboardTimeoutMs() int {
	return hookAskDashboardTimeoutMs(antigravityAskDashboardDefaultMs, antigravityAskDashboardCeilingMs)
}

func antigravityReadBoundedStdin() ([]byte, error) {
	limited := io.LimitReader(os.Stdin, antigravityMaxStdinBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("stdin read error: %w", err)
	}
	if len(data) > antigravityMaxStdinBytes {
		return nil, fmt.Errorf("stdin exceeds maximum size (%d bytes)", antigravityMaxStdinBytes)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, fmt.Errorf("empty stdin")
	}
	return data, nil
}

func antigravityBuildEvalInput(toolName string, args map[string]any) map[string]any {
	fields, known := antigravityFieldMap()[toolName]
	if !known {
		if args == nil {
			return map[string]any{}
		}
		return args
	}
	out := make(map[string]any, len(fields))
	for ssgField, argField := range fields {
		if v, ok := args[argField]; ok {
			out[ssgField] = v
		}
	}
	return out
}

func antigravityDecisionToVerdict(decision, reason string) antigravityHookVerdict {
	switch decision {
	case "block", "deny":
		return antigravityHookVerdict{Decision: "deny", Reason: antigravityOrDefault(reason, "Blocked by SSG governance rule")}
	case "force":
		return antigravityHookVerdict{Decision: "deny", Reason: antigravityOrDefault(reason, "Substitution required by SSG governance rule; original call denied")}
	case "ask":
		return antigravityHookVerdict{Decision: "ask", Reason: antigravityOrDefault(reason, "Approval required by SSG governance rule")}
	case "allow", "log", "shadow":
		return antigravityHookVerdict{Decision: "allow", Reason: reason}
	default:
		return antigravityHookVerdict{Decision: "deny", Reason: fmt.Sprintf("unrecognized ssg decision %q", decision)}
	}
}

func antigravityOrDefault(s, def string) string {
	if s != "" {
		return s
	}
	return def
}

var antigravityStdout io.Writer = os.Stdout

func antigravityEmitVerdict(v antigravityHookVerdict) {
	b, err := json.Marshal(v)
	if err != nil {
		fmt.Fprintln(antigravityStdout, `{"decision":"deny","reason":"verdict marshal error"}`)
		return
	}
	fmt.Fprintln(antigravityStdout, string(b))
}
