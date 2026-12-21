package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/sigmashakeinc/ssg-go/internal/rulechain"
	"github.com/spf13/cobra"
)

func newNewCmd() *cobra.Command {
	var (
		name       string
		decision   string
		target     string
		field      string
		op         string
		value      string
		message    string
		prompt     string
		substitute string
		runCmd     string
		webhook    string
		severity   string
		priority   int
		force      bool
	)

	cmd := &cobra.Command{
		Use:   "new",
		Short: "Scaffold a new .rules file from a template",
		Long: `Create a .rules file in the project rules directory.
All flags are optional except --name. The generated file is auto-linted.

Decisions: deny, allow, log, shadow, ask, force
Targets:   execution, read, write, edit, search, agent, network, any`,
		RunE: func(_ *cobra.Command, _ []string) error {
			return runNew(name, decision, target, field, op, value,
				message, prompt, substitute, runCmd, webhook,
				severity, priority, force)
		},
	}

	f := cmd.Flags()
	f.StringVar(&name, "name", "", "kebab-case rule ID (required, min 3 chars)")
	f.StringVar(&decision, "decision", "deny", "decision type: deny|allow|log|shadow|ask|force")
	f.StringVar(&target, "target", "execution", "capability target: execution|read|write|edit|search|agent|network|any")
	f.StringVar(&field, "field", "", "condition field (command, path, content, tool, input.<key>)")
	f.StringVar(&op, "op", "", "match operator: CONTAINS|EQUALS|STARTS_WITH|ENDS_WITH|GLOB|REGEX|WORD|LENGTH_GT|LENGTH_LT|TOKENS_GT|TOKENS_LT")
	f.StringVar(&value, "value", "", "match value")
	f.StringVar(&message, "message", "", "human-readable description of the rule")
	f.StringVar(&prompt, "prompt", "", "approval question (required for ask decision)")
	f.StringVar(&substitute, "substitute", "", "replacement command (required for force decision)")
	f.StringVar(&runCmd, "run", "", "fire-and-forget shell trigger on rule match")
	f.StringVar(&webhook, "webhook", "", "fire-and-forget HTTP POST trigger on rule match")
	f.StringVar(&severity, "severity", "error", "severity: error|warning|info")
	f.IntVar(&priority, "priority", 50, "priority 0–100 (higher = checked first)")
	f.BoolVar(&force, "force", false, "overwrite existing file")

	_ = cmd.MarkFlagRequired("name")
	return cmd
}

var validNameRe = lazyRe(`^[a-z0-9][a-z0-9-]*[a-z0-9]$`)

var validDecisions = sync.OnceValue(func() map[string]string {
	return map[string]string{
		"deny":   "DENY",
		"allow":  "ALLOW",
		"log":    "LOG",
		"shadow": "SHADOW",
		"ask":    "ASK",
		"force":  "FORCE",
	}
})

var validTargets = sync.OnceValue(func() map[string]bool {
	return map[string]bool{
		"execution": true, "read": true, "write": true, "edit": true,
		"search": true, "agent": true, "network": true, "any": true,
	}
})

var validSeverities = sync.OnceValue(func() map[string]bool {
	return map[string]bool{"error": true, "warning": true, "info": true}
})

var validOperators = sync.OnceValue(func() map[string]bool {
	return map[string]bool{
		"CONTAINS": true, "EQUALS": true, "STARTS_WITH": true, "ENDS_WITH": true,
		"GLOB": true, "REGEX": true, "WORD": true, "LINE_CONTAINS": true,
		"LINE_REGEX": true, "MATCHES": true,
		"LENGTH_GT": true, "LENGTH_LT": true, "TOKENS_GT": true, "TOKENS_LT": true,
	}
})

func newRuleInvalidError(ruleContent, name string) error {
	bad, _, _ := rulechain.Diagnose(ruleContent, name+".rules")
	if len(bad) == 0 {
		return nil
	}
	texts := make([]string, 0, len(bad))
	for _, e := range bad {
		texts = append(texts, "  "+e.Error())
	}
	return fmt.Errorf("the rule is invalid, nothing was written:\n%s", strings.Join(texts, "\n"))
}

func runNew(name, decision, target, field, op, value, message, prompt, substitute, runCmd, webhook, severity string, priority int, force bool) error {
	dslDecision, err := runNewValidate(name, decision, target, op, severity, priority)
	if err != nil {
		return err
	}

	var conditionLine string
	if field != "" && op != "" && value != "" {
		conditionLine = fmt.Sprintf("IF %s %s %q", field, strings.ToUpper(op), value)
	} else {
		conditionLine = `IF command CONTAINS "TODO: add your condition"`
	}

	msgText := message
	if msgText == "" {
		msgText = fmt.Sprintf("TODO: describe what %s does", name)
	}

	extra := runNewExtraLines(dslDecision, prompt, substitute, runCmd, webhook)

	ruleContent := runNewRender(name, dslDecision, target, severity, conditionLine, msgText, priority, extra)

	if err := newRuleInvalidError(ruleContent, name); err != nil {
		return err
	}

	outPath, err := runNewWriteFile(name, ruleContent, force)
	if err != nil {
		return err
	}

	res := lintFile(outPath)
	if len(res.Errors) > 0 {
		fmt.Fprintf(os.Stderr, "Lint warning: %s\n", strings.Join(res.Errors, "; "))
		fmt.Fprintln(os.Stderr, "Edit the file to fix TODO placeholders, then run: ssg lint")
	} else {
		fmt.Fprintf(os.Stderr, "Lint: %d rule(s) valid\n", res.Rules)
	}

	fmt.Print(ruleContent)
	return nil
}

func runNewRender(name, dslDecision, target, severity, conditionLine, msgText string, priority int, extra []string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "rule %s {\n", name)
	fmt.Fprintf(&sb, "  priority %d\n", priority)
	fmt.Fprintf(&sb, "  severity %s\n", strings.ToLower(severity))
	fmt.Fprintf(&sb, "  %s %s\n", dslDecision, strings.ToLower(target))
	fmt.Fprintf(&sb, "  %s\n", conditionLine)
	fmt.Fprintf(&sb, "  MESSAGE %q\n", msgText)
	for _, e := range extra {
		fmt.Fprintln(&sb, e)
	}
	fmt.Fprintln(&sb, "}")
	fmt.Fprintln(&sb)
	return sb.String()
}

func runNewWriteFile(name, ruleContent string, force bool) (string, error) {
	rulesDir, isGlobal := resolveRulesDir()
	if isGlobal {
		fmt.Fprintf(os.Stderr, "Note: no project .sigmashake/rules found above the current directory.\n"+
			"      Writing to the GLOBAL rules directory %s.\n"+
			"      This rule applies to every project on this machine.\n"+
			"      To scope it to one project, create .sigmashake/rules there and run ssg new again.\n", rulesDir)
	}
	if err := os.MkdirAll(rulesDir, 0o755); err != nil {
		return "", fmt.Errorf("new: create rules dir: %w", err)
	}

	outPath := filepath.Join(rulesDir, name+".rules")
	if _, err := os.Stat(outPath); err == nil && !force {
		return "", fmt.Errorf("file already exists: %s — use --force to overwrite", outPath)
	}

	if err := os.WriteFile(outPath, []byte(ruleContent), 0o644); err != nil {
		return "", fmt.Errorf("new: write %s: %w", outPath, err)
	}
	fmt.Fprintf(os.Stderr, "Created %s\n", outPath)
	return outPath, nil
}

func runNewValidate(name, decision, target, op, severity string, priority int) (string, error) {
	if !validNameRe().MatchString(name) || len(name) < 3 {
		return "", fmt.Errorf("invalid rule name %q: must be kebab-case, 3+ chars, alphanumeric and hyphens only", name)
	}

	dslDecision, ok := validDecisions()[strings.ToLower(decision)]
	if !ok {
		return "", fmt.Errorf("invalid decision %q — valid: deny, allow, log, shadow, ask, force", decision)
	}

	if !validTargets()[strings.ToLower(target)] {
		return "", fmt.Errorf("invalid target %q — valid: execution, read, write, edit, search, agent, network, any", target)
	}

	if !validSeverities()[strings.ToLower(severity)] {
		return "", fmt.Errorf("invalid severity %q — valid: error, warning, info", severity)
	}

	if priority < 0 || priority > 100 {
		return "", fmt.Errorf("invalid priority %d — must be 0–100", priority)
	}

	if op != "" && !validOperators()[strings.ToUpper(op)] {
		return "", fmt.Errorf("invalid operator %q — valid: CONTAINS, EQUALS, STARTS_WITH, ENDS_WITH, GLOB, REGEX, WORD", op)
	}
	return dslDecision, nil
}

func runNewExtraLines(dslDecision, prompt, substitute, runCmd, webhook string) []string {
	var extra []string
	if dslDecision == "ASK" {
		promptText := prompt
		if promptText == "" {
			promptText = "TODO: add approval question"
		}
		extra = append(extra, fmt.Sprintf("  PROMPT %q", promptText))
	}
	if dslDecision == "FORCE" {
		subText := substitute
		if subText == "" {
			subText = "TODO: add substitute command"
		}
		extra = append(extra, fmt.Sprintf("  SUBSTITUTE %q", subText))
	}
	if runCmd != "" {
		extra = append(extra, fmt.Sprintf("  RUN %q", runCmd))
	}
	if webhook != "" {
		extra = append(extra, fmt.Sprintf("  WEBHOOK %q", webhook))
	}
	return extra
}
