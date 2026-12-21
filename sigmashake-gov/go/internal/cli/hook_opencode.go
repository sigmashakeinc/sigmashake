package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	hookruntime "github.com/sigmashakeinc/ssg-go/internal/hook"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
	"github.com/spf13/cobra"
)

type opencodeHookEnvelope struct {
	Hook            string         `json:"hook"`
	Tool            string         `json:"tool"`
	Args            map[string]any `json:"args"`
	SessionID       string         `json:"sessionID"`
	ToolUseID       string         `json:"toolUseID"`
	MessageID       string         `json:"messageID"`
	Agent           string         `json:"agent"`
	ParentSessionID string         `json:"parentSessionID"`
	RootSessionID   string         `json:"rootSessionID"`
	Subagent        bool           `json:"subagent"`
}

type opencodeHookVerdict struct {
	Decision   string `json:"decision"`
	RuleID     string `json:"ruleId"`
	Message    string `json:"message"`
	Substitute string `json:"substitute,omitempty"`
}

var opencodeBootstrapTools = sync.OnceValue(func() map[string]bool {
	return map[string]bool{
		"ssg_evaluate": true,
		"ssg_check":    true,
		"ssg_status":   true,
		"ssg_rules":    true,
		"ssg_pending":  true,
		"ssg_decide":   true,
		"ssg_mode":     true,
		"ssg_counters": true,
		"ssg_health":   true,
		"ssg_activity": true,
		"ssg_eval_dry": true,
	}
})

func isOpencodeBootstrapTool(tool string) bool {
	return opencodeBootstrapTools()[tool]
}

func newHookOpenCodeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "opencode",
		Short: "opencode plugin hook — reads {hook,tool,args,sessionID} from stdin, emits verdict JSON",
		Long: "Called by .opencode/plugins/ssg-governance.js for every tool.execute.before and " +
			"tool.execute.after event. Reads the plugin envelope from stdin, evaluates the tool " +
			"call against SSG governance rules (daemon-first, direct fallback), and emits a " +
			"verdict JSON object on stdout. Fail-closed by default (SSG_HOOK_FAIL_OPEN=1 for " +
			"fail-open). Exact-name bootstrap calls are always allowed.",
		Run: func(_ *cobra.Command, _ []string) {
			runOpenCodeHook()
		},
	}
}

const opencodeMaxStdinBytes = wire.MaxRequestBytes

func opencodeReadBoundedStdin() ([]byte, error) {
	limited := io.LimitReader(os.Stdin, opencodeMaxStdinBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("stdin read error: %v", err)
	}
	if len(data) > opencodeMaxStdinBytes {
		return nil, fmt.Errorf("stdin exceeds maximum size (%d bytes)", opencodeMaxStdinBytes)
	}
	return data, nil
}

func runOpenCodeHook() {
	if os.Getenv("SSG_CLIENT") == "" {
		_ = os.Setenv("SSG_CLIENT", "opencode")
	}

	raw, sizeErr := opencodeReadBoundedStdin()
	if sizeErr != nil {
		opencodeEmitVerdict(opencodeHookFailPolicy(sizeErr.Error()))
		return
	}

	if len(bytes.TrimSpace(raw)) == 0 {
		opencodeEmitVerdict(opencodeHookFailPolicy("empty or whitespace-only stdin — no tool-call envelope to evaluate"))
		return
	}

	env, envErr := opencodeNormalizeEnvelope(raw)
	if envErr != nil {
		opencodeEmitVerdict(opencodeHookFailPolicy(fmt.Sprintf("envelope normalize error: %v", envErr)))
		return
	}

	if isOpencodeBootstrapTool(env.Tool) {
		opencodeEmitVerdict(opencodeHookVerdict{
			Decision: "allow",
			Message:  "ssg bootstrap tool — always allowed",
		})
		return
	}

	if env.Hook == "tool.execute.after" {
		opencodeAuditAfter(env)
		opencodeEmitVerdict(opencodeHookVerdict{
			Decision: "log",
			Message:  "post-tool audit recorded",
		})
		return
	}

	input := env.Args
	if input == nil {
		input = map[string]any{}
	}
	input = opencodeInputWithMetadata(input, env)

	verdict := opencodeEvaluate(env.Tool, input, env.SessionID)
	opencodeEmitVerdict(verdict)
}

func opencodeInputWithMetadata(input map[string]any, env opencodeHookEnvelope) map[string]any {
	meta := map[string]any{}
	if env.ToolUseID != "" {
		meta["toolUseID"] = env.ToolUseID
	}
	if env.MessageID != "" {
		meta["messageID"] = env.MessageID
	}
	if env.Agent != "" {
		meta["agent"] = env.Agent
	}
	if env.ParentSessionID != "" {
		meta["parentSessionID"] = env.ParentSessionID
	}
	if env.RootSessionID != "" {
		meta["rootSessionID"] = env.RootSessionID
	}
	if env.Subagent {
		meta["subagent"] = true
	}
	if len(meta) == 0 {
		return input
	}
	out := make(map[string]any, len(input)+1)
	for k, v := range input {
		out[k] = v
	}
	out["_opencode"] = meta
	return out
}

func opencodeEvaluate(tool string, evalInput map[string]any, sessionID string) opencodeHookVerdict {
	inputBytes, err := json.Marshal(evalInput)
	if err != nil {
		return opencodeHookFailPolicy(fmt.Sprintf("marshal error: %v", err))
	}

	res, ok, _ := hookruntime.EvalWithFallback(&wire.Request{
		Tool:      tool,
		Input:     json.RawMessage(inputBytes),
		PID:       os.Getppid(),
		Client:    "opencode",
		Adapter:   wire.AdapterOpencode,
		SessionID: sessionID,
	}, hookruntime.EvalOptions{})
	if !ok {
		return opencodeHookFailPolicy("daemon unreachable and local rule evaluation failed")
	}
	if res.Decision == "ask" {
		if decision, ok := hookAskDashboardWaitSession(
			tool, evalInput, res.RuleID, res.Reason, sessionID, opencodeAskDashboardTimeoutMs(),
		); ok {
			if decision == "allow" {
				return opencodeHookVerdict{Decision: "allow", RuleID: res.RuleID, Message: opencodeOrDefault(res.Reason, "Approved via SSG dashboard")}
			}
			return opencodeHookVerdict{Decision: "block", RuleID: res.RuleID, Message: opencodeOrDefault(res.Reason, "Denied via SSG dashboard")}
		}
	}
	return opencodeDecisionToVerdict(res.Decision, res.RuleID, res.Reason, res.Substitute)
}

const (
	opencodeAskDashboardDefaultMs = 60_000
	opencodeAskDashboardCeilingMs = 60_000
)

func opencodeAskDashboardTimeoutMs() int {
	return hookAskDashboardTimeoutMs(opencodeAskDashboardDefaultMs, opencodeAskDashboardCeilingMs)
}

func opencodeDecisionToVerdict(decision, ruleID, reason, substitute string) opencodeHookVerdict {
	switch decision {
	case "allow":
		return opencodeHookVerdict{Decision: "allow", RuleID: ruleID, Message: reason}
	case "deny", "block":
		return opencodeHookVerdict{
			Decision: "block",
			RuleID:   ruleID,
			Message:  opencodeOrDefault(reason, "Blocked by SSG governance rule"),
		}
	case "force":
		return opencodeHookVerdict{
			Decision:   "force",
			RuleID:     ruleID,
			Message:    opencodeOrDefault(reason, "Substituted by SSG governance rule"),
			Substitute: substitute,
		}
	case "ask":
		return opencodeHookVerdict{
			Decision: "ask",
			RuleID:   ruleID,
			Message:  opencodeOrDefault(reason, "Approval required"),
		}
	case "log":
		return opencodeHookVerdict{Decision: "log", RuleID: ruleID, Message: reason}
	case "shadow":
		return opencodeHookVerdict{Decision: "shadow", RuleID: ruleID, Message: reason}
	default:
		detail := fmt.Sprintf("SSG daemon returned an unrecognized decision %q", decision)
		if strings.TrimSpace(decision) == "" {
			detail = "SSG daemon returned no decision (missing or null)"
		}
		reasonSuffix := ""
		if strings.TrimSpace(reason) != "" {
			reasonSuffix = ": " + reason
		}
		if os.Getenv("SSG_HOOK_FAIL_OPEN") == "1" {
			return opencodeHookVerdict{
				Decision: "allow",
				RuleID:   ruleID,
				Message:  "SSG hook error (fail-open): " + detail + reasonSuffix,
			}
		}
		return opencodeHookVerdict{
			Decision: "block",
			RuleID:   ruleID,
			Message:  "SSG hook error (fail-closed): " + detail + reasonSuffix,
		}
	}
}

func opencodeHookFailPolicy(reason string) opencodeHookVerdict {
	if os.Getenv("SSG_HOOK_FAIL_OPEN") == "1" {
		return opencodeHookVerdict{
			Decision: "allow",
			Message:  "SSG hook error (fail-open): " + reason,
		}
	}
	return opencodeHookVerdict{
		Decision: "block",
		Message:  "SSG hook error (fail-closed): " + reason,
	}
}

func opencodeAuditAfter(env opencodeHookEnvelope) {
	port := lifecycleServePort()
	notifyURL := fmt.Sprintf("http://127.0.0.1:%d/api/notify-tool-complete", port)
	payload := map[string]any{
		"ts_ms":   time.Now().UnixMilli(),
		"tool":    env.Tool,
		"client":  "opencode",
		"session": env.SessionID,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return
	}
	headers := map[string]string{"Content-Type": "application/json"}
	lifecycleSetHookAuth(headers)
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, notifyURL, bytes.NewReader(body))
	if err != nil {
		return
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
}

func opencodeEmitVerdict(v opencodeHookVerdict) {
	b, err := json.Marshal(v)
	if err != nil {
		fmt.Println(`{"decision":"allow","ruleId":"","message":"verdict marshal error"}`)
		return
	}
	fmt.Println(string(b))
}

func opencodeOrDefault(s, def string) string {
	if strings.TrimSpace(s) != "" {
		return s
	}
	return def
}
