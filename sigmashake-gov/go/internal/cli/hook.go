package cli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/hook"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
	"github.com/spf13/cobra"
)

func newHookCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "hook",
		Short: "AI agent lifecycle hooks (PreToolUse governance, etc.)",
	}
	cmd.AddCommand(newHookEvalCmd())
	cmd.AddCommand(newHookPostEvalCmd())
	cmd.AddCommand(newHookHealthCmd())
	cmd.AddCommand(newHookSessionStartCmd())
	cmd.AddCommand(newHookSessionEndCmd())
	cmd.AddCommand(newHookStopCmd())
	cmd.AddCommand(newHookSubagentStopCmd())
	cmd.AddCommand(newHookPreCompactCmd())
	cmd.AddCommand(newHookClaudeStateCmd())
	cmd.AddCommand(newHookOpenCodeCmd())
	cmd.AddCommand(newHookAntigravityCmd())
	cmd.AddCommand(newHookCodexCmd())
	cmd.AddCommand(newHookCursorCmd())
	cmd.AddCommand(newHookGrokCmd())
	cmd.AddCommand(newHookGrokBotCmd())
	cmd.AddCommand(newHookCopilotCmd())
	return cmd
}

func newHookEvalCmd() *cobra.Command {
	var (
		opts       hook.EvalOptions
		askTimeout string
	)
	cmd := &cobra.Command{
		Use:   "eval",
		Short: "PreToolUse check — reads a tool call as JSON on stdin, exits 0 or 2",
		Run: func(_ *cobra.Command, _ []string) {
			hook.RunEval(opts)
		},
	}
	f := cmd.Flags()
	f.StringVar(&opts.AskMode, "ask_mode", "", "ASK handler: native|tty|dashboard (default from config)")
	f.StringVar(&opts.AskFallback, "ask_fallback", "",
		"decision when the ASK channel is unreachable: allow|deny (default from config, fail-closed \"deny\" if unset)")
	f.StringVar(&askTimeout, "ask_timeout", "", "milliseconds to wait for human approval")
	f.BoolVar(&opts.Verbose, "verbose", false, "verbose stderr logging")
	f.BoolVar(&opts.JSON, "json", false, "emit a single JSON verdict line; exit 0 for allow/log/shadow, 2 for block/force, and — for ask — 2 by default (resolved via the dashboard/ask_fallback) or 3 with --defer_ask (returned unresolved)")
	f.BoolVar(&opts.DeferAsk, "defer_ask", false, "with --json: emit an unresolved ASK verdict as {\"decision\":\"ask\"} with exit 3 instead of resolving it via the dashboard/ask_fallback — only for callers that own an interactive approval prompt (the governed terminal). Flag-only; no config or env equivalent.")
	_ = askTimeout
	return cmd
}

const (
	codexHookSourceNative = "native"
	codexHookSourcePlugin = "plugin"
)

const (
	codexAskDashboardDefaultMs = 20_000
	codexAskDashboardCeilingMs = 25_000
)

func codexAskDashboardTimeoutMs() int {
	return hookAskDashboardTimeoutMs(codexAskDashboardDefaultMs, codexAskDashboardCeilingMs)
}

var codexEvaluateFn = hook.Evaluate

func newHookCodexCmd() *cobra.Command {
	var source, client string
	cmd := &cobra.Command{
		Use:   "codex",
		Short: "Codex governance hook — reads a tool call as JSON on stdin, exits 0 or 2",
		Long: "Called by Codex native hooks or the ssg-governance Codex plugin. " +
			"Allows silently with exit 0; blocks, forced substitutions, ASK decisions, " +
			"and evaluation failures with exit 2 plus stderr guidance. The hook never " +
			"emits updatedInput. Plugin mode rejects a simultaneous native SSG hook " +
			"installation so each tool call is governed exactly once.",
		Args: cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			code := runCodexHookWithClient(
				cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr(), source, client,
			)
			if code != 0 {
				osExit(code)
			}
		},
	}
	cmd.Flags().StringVar(
		&source,
		"source",
		codexHookSourceNative,
		"hook delivery source: native|plugin",
	)
	cmd.Flags().StringVar(
		&client,
		"client",
		"",
		"explicit audit client attribution (for example codex or codex-desktop)",
	)
	return cmd
}

func runCodexHook(stdin io.Reader, stdout io.Writer, stderr io.Writer, source string) int {
	return runCodexHookWithClient(stdin, stdout, stderr, source, "")
}

func runCodexHookWithClient(stdin io.Reader, _ io.Writer, stderr io.Writer, source, explicitClient string) int {
	if source != codexHookSourceNative && source != codexHookSourcePlugin {
		fmt.Fprintf(stderr, "ssg hook codex: invalid --source %q (want native or plugin)\n", source)
		return 2
	}
	if source == codexHookSourcePlugin {
		if err := codexCheckPluginNativeConflict(); err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
	}

	raw, err := codexReadHookInput(stdin)
	if err != nil {
		fmt.Fprintf(stderr, "ssg hook codex: %v\n", err)
		return 2
	}

	client := strings.TrimSpace(explicitClient)
	if client == "" {
		client = os.Getenv("SSG_CLIENT")
	}
	if client == "" {
		client = "codex"
	}
	outcome := codexEvaluateFn(raw, hook.EvalOptions{
		Client:                    client,
		Adapter:                   wire.AdapterCodex,
		RequireCompleteGovernance: true,
		LocalFinalAuditOwner:      true,
	})
	code := codexRenderHookOutcome(outcome, stderr)
	if err := hook.WriteFinalCodexAudit(outcome, code); err != nil {
		fmt.Fprintf(stderr, "ssg hook codex: final audit persistence failed: %v; blocking (fail-closed)\n", err)
		return 2
	}
	return code
}

func codexReadHookInput(stdin io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(stdin, wire.MaxRequestBytes+1))
	if err != nil {
		return nil, fmt.Errorf("stdin read error: %w", err)
	}
	if len(raw) > wire.MaxRequestBytes {
		return nil, fmt.Errorf("stdin exceeds maximum size (%d bytes)", wire.MaxRequestBytes)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, fmt.Errorf("empty or missing request body")
	}
	return raw, nil
}

func codexRenderHookOutcome(outcome hook.Evaluation, stderr io.Writer) int {
	if code, done := codexRenderEvaluationState(outcome, stderr); done {
		return code
	}

	if outcome.Result == nil {
		fmt.Fprintln(stderr, "ssg hook codex: evaluation returned no decision (fail-closed)")
		return 2
	}
	res := outcome.Result
	switch res.Decision {
	case wire.Allow, wire.Log, wire.Shadow:
		if !res.DegradedKnown {
			return codexOperationalFailure(stderr, "governance degraded state is unknown (response omitted degraded)", nil)
		}
		if res.Degraded {
			return codexOperationalFailure(stderr, "governance is degraded (rules not fully loaded)", nil)
		}
		return 0
	case wire.Block, "deny":
		fmt.Fprintln(stderr, codexDecisionReason(res, "Blocked by SigmaShake governance"))
		return 2
	case wire.Force:
		return codexRenderForce(res, stderr)
	case wire.Ask:
		return codexRenderAsk(outcome, res, stderr)
	default:
		fmt.Fprintf(stderr, "ssg hook codex: unknown governance decision %q (fail-closed)\n", res.Decision)
		return 2
	}
}

func codexRenderEvaluationState(outcome hook.Evaluation, stderr io.Writer) (code int, done bool) {
	switch outcome.State {
	case hook.EvaluationBootstrap:
		fmt.Fprintln(stderr, "ssg hook codex: bootstrap bypass did not produce a governed decision; blocking (fail-closed)")
		return 2, true
	case hook.EvaluationUnavailable:
		return codexOperationalFailure(stderr, "governance evaluation unavailable", outcome.Err), true
	case hook.EvaluationEmpty:
		fmt.Fprintln(stderr, "ssg hook codex: empty or missing request body")
		return 2, true
	case hook.EvaluationMalformed:
		fmt.Fprintf(stderr, "ssg hook codex: malformed request: %v\n", outcome.Err)
		return 2, true
	case hook.EvaluationOversized:
		fmt.Fprintf(stderr, "ssg hook codex: %v\n", outcome.Err)
		return 2, true
	case hook.EvaluationRefused:
		fmt.Fprintf(stderr, "ssg hook codex: evaluation refused: %v\n", outcome.Err)
		return 2, true
	case hook.EvaluationReady:
		return 0, false
	default:
		fmt.Fprintf(stderr, "ssg hook codex: unknown evaluation state %q (fail-closed)\n", outcome.State)
		return 2, true
	}
}

func codexRenderForce(res *wire.EvalResult, stderr io.Writer) int {
	fmt.Fprintln(stderr, codexDecisionReason(res, "Substitution required by SigmaShake governance"))
	if strings.TrimSpace(res.Substitute) != "" {
		fmt.Fprintf(stderr, "Use this substitute instead: %s\n", res.Substitute)
	} else {
		fmt.Fprintln(stderr, "The original action is denied; no substitute was provided.")
	}
	return 2
}

func codexRenderAsk(outcome hook.Evaluation, res *wire.EvalResult, stderr io.Writer) int {
	if outcome.Request != nil {
		if decision, ok := hookAskDashboardWaitSession(
			outcome.Request.Tool, outcome.Request.Input, res.RuleID, res.Reason,
			outcome.Request.SessionID, codexAskDashboardTimeoutMs(),
		); ok {
			if decision == wire.Allow {
				return 0
			}
			fmt.Fprintln(stderr, codexDecisionReason(res, "Approval required by SigmaShake governance"))
			fmt.Fprintln(stderr, "Denied via the SSG dashboard.")
			return 2
		}
	}
	fmt.Fprintln(stderr, codexDecisionReason(res, "Approval required by SigmaShake governance"))
	fmt.Fprintln(
		stderr,
		`Approval required. Ask the operator to review the pending request in the SSG dashboard; do not try to waive the rule yourself.`,
	)
	return 2
}

func codexOperationalFailure(stderr io.Writer, description string, cause error) int {
	detail := description
	if cause != nil && strings.TrimSpace(cause.Error()) != "" {
		detail += ": " + cause.Error()
	}
	if os.Getenv("SSG_FAIL_OPEN") == "1" {
		fmt.Fprintf(stderr, "ssg hook codex: warning: %s; allowing because SSG_FAIL_OPEN=1\n", detail)
		return 0
	}
	fmt.Fprintf(stderr, "ssg hook codex: %s; blocking (fail-closed)\n", detail)
	return 2
}

func codexDecisionReason(res *wire.EvalResult, fallback string) string {
	reason := strings.TrimSpace(res.Reason)
	if reason == "" {
		reason = fallback
	}
	if source := strings.TrimSpace(res.SourceFile); source != "" {
		reason += "\nSource: " + source
	}
	return reason
}
