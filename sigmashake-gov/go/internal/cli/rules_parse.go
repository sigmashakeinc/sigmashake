package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	dslrules "github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/spf13/cobra"
)

func newRulesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rules",
		Short: "Machine-readable .rules parsing and native-compat checks for editor tooling",
		Long: `Read-only, local, auth-exempt tooling that parses a single .rules file and
emits JSON — the surface the .rules LSP (tools/lsp/) and other editor
integrations shell out to instead of importing engine internals.`,
	}
	cmd.AddCommand(newRulesParseCmd())
	cmd.AddCommand(newRulesNativeCompatCmd())
	return cmd
}

func readRulesSource(arg string) (content, sourceFile string, err error) {
	if arg == "-" {
		data, rerr := io.ReadAll(os.Stdin)
		if rerr != nil {
			return "", "", fmt.Errorf("read stdin: %w", rerr)
		}
		return string(data), "<stdin>", nil
	}
	data, rerr := os.ReadFile(arg)
	if rerr != nil {
		return "", "", fmt.Errorf("read %s: %w", arg, rerr)
	}
	return string(data), arg, nil
}

type rulesParseDiagnostic struct {
	Severity string `json:"severity"`
	Line     int    `json:"line"`
	Message  string `json:"message"`
}

type rulesParseRuleJSON struct {
	ID        string `json:"id"`
	Priority  int    `json:"priority"`
	Severity  string `json:"severity"`
	Decision  string `json:"decision"`
	Target    string `json:"target"`
	Message   string `json:"message"`
	Prompt    string `json:"prompt,omitempty"`
	Ambient   bool   `json:"ambient"`
	Enabled   bool   `json:"enabled"`
	Category  string `json:"category,omitempty"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
}

type rulesParseOutput struct {
	Rules       []rulesParseRuleJSON   `json:"rules"`
	Diagnostics []rulesParseDiagnostic `json:"diagnostics"`
}

var rulesParseExit = os.Exit

func newRulesParseCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "parse <file|->",
		Short: "Parse a .rules file to JSON — {rules, diagnostics}",
		Long: `Parse a single .rules file (or stdin, with "-") into the rule-header JSON view
used by editor tooling. Always emits JSON on stdout; exits 1 if the file fails
to parse (in which case "rules" is empty and "diagnostics" carries the error).

This command is read-only and never touches the daemon, the rule DB, or the
network — it only reads the file path (or stdin) given.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRulesParse(cmd.OutOrStdout(), args[0])
		},
	}
	var jsonOut bool
	cmd.Flags().BoolVar(&jsonOut, "json", true, "machine-readable JSON output (always on for this command)")
	return cmd
}

func runRulesParse(out io.Writer, arg string) error {
	content, sourceFile, err := readRulesSource(arg)
	if err != nil {
		printRulesParseJSON(out, nil, []rulesParseDiagnostic{{
			Severity: "error",
			Line:     0,
			Message:  err.Error(),
		}})
		rulesParseExit(1)
		return nil
	}

	parsed, perr := dslrules.ParseRulesText(content, sourceFile)
	if perr != nil {
		re := dslrules.AsRuleError(perr)
		line, msg := re.Line, re.Message
		if re.Hint != "" {
			msg += " [" + re.Code + "]. Hint: " + re.Hint
		}
		printRulesParseJSON(out, nil, []rulesParseDiagnostic{{
			Severity: "error",
			Line:     line,
			Message:  msg,
		}})
		rulesParseExit(1)
		return nil
	}

	rulesOut := make([]rulesParseRuleJSON, 0, len(parsed))
	for _, r := range parsed {
		rulesOut = append(rulesOut, rulesParseRuleJSON{
			ID:        r.ID,
			Priority:  r.Priority,
			Severity:  r.Severity,
			Decision:  r.Decision,
			Target:    r.Target,
			Message:   r.Message,
			Prompt:    r.Prompt,
			Ambient:   r.Ambient,
			Enabled:   r.Enabled,
			Category:  r.Category,
			StartLine: r.StartLine,
			EndLine:   r.EndLine,
		})
	}
	printRulesParseJSON(out, rulesOut, []rulesParseDiagnostic{})
	return nil
}

func printRulesParseJSON(out io.Writer, rulesOut []rulesParseRuleJSON, diags []rulesParseDiagnostic) {
	if rulesOut == nil {
		rulesOut = []rulesParseRuleJSON{}
	}
	b, _ := json.MarshalIndent(rulesParseOutput{Rules: rulesOut, Diagnostics: diags}, "", "  ")
	fmt.Fprintln(out, string(b))
}
