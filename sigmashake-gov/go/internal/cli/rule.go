package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	dslrules "github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
	"github.com/spf13/cobra"
)

func ruleOwnedInFile(filePath, id string) bool {
	shaped := allowrule.OwnedIDShaped(id)
	data, err := os.ReadFile(filePath)
	if err != nil {
		return shaped
	}
	parsed, err := dslrules.ParseRulesText(string(data), filePath)
	if err != nil {
		return shaped
	}
	for i := range parsed {
		if parsed[i].ID != id {
			continue
		}
		groups, gerr := parsed[i].GroupsJSON()
		return gerr != nil || allowrule.RuleUsesOwnedOperator(groups)
	}
	return false
}

func ruleRefuseOwned(filePath, id string) {
	if ruleOwnedInFile(filePath, id) {
		ruleEmitJSONErr(allowrule.OwnedChangeRefusal)
		osExit(1)
	}
}

var ruleDecisionToDSL = sync.OnceValue(func() map[string]string {
	return map[string]string{
		"allow":  "ALLOW",
		"block":  "DENY",
		"deny":   "DENY",
		"log":    "LOG",
		"shadow": "SHADOW",
		"ask":    "ASK",
		"force":  "FORCE",
	}
})

var ruleValidDecisions = []string{"allow", "block", "log", "shadow", "ask", "force"}

func ruleIsDecision(d string) bool {
	for _, v := range ruleValidDecisions {
		if d == v {
			return true
		}
	}
	return false
}

func newRuleCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rule",
		Short: "Non-interactive rule management",
		Long: `ssg rule — non-interactive rule management

Subcommands:
  list [--json]                   List all rules with file, status, decision
  disable <id>                    Disable a rule by ID
  enable <id>                     Enable a rule by ID
  set-decision <id> <decision>    Change rule decision type
  search <query> [--json]         Search rules by ID / message keyword
  sync [--json]                   Human-only optional force apply of .rules files → SQLite
  prune [--dry-run] [--yes]       Remove DB rules no longer in .rules files
  install <src> [--force]         Install .rules file(s) from <src> into the project rules dir
  uninstall <file.rules> ...      Remove .rules file(s) from the project rules dir
  generate --intent=... | --stack AI-assisted, self-validating rule generation
  propose <file> --reason "<why>" Put a rule in the rule inbox for operator approval (never installs)

Decisions: allow, block, log, shadow, ask, force`,
		RunE: unknownSubcommandRunE,
		PersistentPreRunE: func(c *cobra.Command, _ []string) error {
			if runningUnderGoTest() {
				return nil
			}
			switch c.Name() {
			case "sync", "install", "uninstall", "disable", "enable", "set-decision", "prune", "generate":
				jsonOut, _ := c.Flags().GetBool("json")
				return requireHumanGovernance(jsonOut, "mutate SSG rules via 'ssg rule "+c.Name()+"'")
			}
			return nil
		},
	}
	cmd.AddCommand(
		newRuleListCmd(),
		newRuleDisableCmd(),
		newRuleEnableCmd(),
		newRuleSetDecisionCmd(),
		newRuleSearchCmd(),
		newRuleSyncCmd(),
		newRulePruneCmd(),
		newRuleInstallCmd(),
		newRuleUninstallCmd(),
		newRuleGenerateCmd(),
		newRuleProposeCmd(),
	)
	return cmd
}

func ruleListFromFiles() []listRule {
	rulesDir := defaultRulesDir()
	rules, _ := rulesFromFiles(rulesDir)
	out := make([]listRule, 0, len(rules))
	for _, r := range rules {
		r.File = filepath.Base(r.File)
		out = append(out, r)
	}
	return out
}

func rulePrintTable(rules []listRule) {
	if len(rules) == 0 {
		fmt.Fprintln(os.Stdout, "No rules found.")
		return
	}
	header := fmt.Sprintf("%s %s %s %s MESSAGE",
		padRight("ID", 40), padRight("FILE", 35),
		padRight("DECISION", 10), padRight("ENABLED", 8))
	fmt.Fprintln(os.Stdout, header)
	fmt.Fprintln(os.Stdout, strings.Repeat("-", 130))
	for _, r := range rules {
		enabled := "no"
		if r.Enabled {
			enabled = "yes"
		}
		msg := r.Message
		if len(msg) > 60 {
			msg = msg[:57] + "..."
		}
		fmt.Fprintf(os.Stdout, "%s %s %s %s %s\n",
			padRight(r.ID, 40), padRight(r.File, 35),
			padRight(r.Decision, 10), padRight(enabled, 8), msg)
	}
	fmt.Fprintf(os.Stdout, "\n%d rule(s)\n", len(rules))
}

func ruleFileFindByID(rulesDir, id string) string {
	entries, err := os.ReadDir(rulesDir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".rules") {
			continue
		}
		full := filepath.Join(rulesDir, e.Name())
		data, rerr := os.ReadFile(full)
		if rerr != nil {
			continue
		}
		if ruleBlockHasID(string(data), id) {
			return full
		}
	}
	return ""
}

func ruleBlockHasID(src, id string) bool {
	for _, raw := range strings.Split(src, "\n") {
		line := strings.TrimSpace(raw)
		if !strings.HasPrefix(line, "rule ") || !strings.HasSuffix(line, "{") {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) >= 2 && parts[1] == id {
			return true
		}
	}
	return false
}

func ruleSplitEOL(content string) ([]string, string) {
	eol := "\n"
	if strings.Contains(content, "\r\n") {
		eol = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	return lines, eol
}

func ruleSetEnabledInFile(filePath, ruleName string, enabled bool) error {
	content, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}
	lines, eol := ruleSplitEOL(string(content))
	enabledStr := "false"
	if enabled {
		enabledStr = "true"
	}
	updated := strings.Join(ruleEnabledLines(lines, ruleName, enabledStr), eol)
	want := func(pr dslrules.ParsedRule) bool { return pr.Enabled == enabled }
	if err := allowrule.CheckRuleEdit(filePath, ruleName, string(content), updated, want, "enabled "+enabledStr); err != nil {
		return err
	}
	return atomicWrite(filePath, updated)
}

func ruleEnabledLines(lines []string, ruleName, enabledStr string) []string {
	result := make([]string, 0, len(lines)+1)
	for i := 0; i < len(lines); i++ {
		if !ruleLineOpensRule(strings.TrimSpace(lines[i]), ruleName) {
			result = append(result, lines[i])
			continue
		}
		end, closed := dslrules.RuleBlockEnd(lines, i)
		if !closed {
			result = append(result, lines[i:end+1]...)
		} else {
			result = append(result, ruleEnabledBlock(lines[i:end+1], enabledStr)...)
		}
		i = end
	}
	return result
}

func ruleEnabledBlock(block []string, enabledStr string) []string {
	out := make([]string, 0, len(block)+1)
	out = append(out, block[0])
	found := false
	for _, line := range block[1 : len(block)-1] {
		if strings.HasPrefix(strings.TrimSpace(line), "enabled ") {
			found = true
			indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
			line = indent + "enabled " + enabledStr
		}
		out = append(out, line)
	}
	if !found {
		out = append(out, "  enabled "+enabledStr)
	}
	return append(out, block[len(block)-1])
}

func ruleSetDecisionInFile(filePath, ruleName, newDecision string) error {
	dslKeyword, ok := ruleDecisionToDSL()[newDecision]
	if !ok {
		return fmt.Errorf("Unknown decision: %s", newDecision)
	}
	content, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}
	lines, eol := ruleSplitEOL(string(content))
	result, foundDecision := ruleRewriteDecision(lines, ruleName, dslKeyword)
	if !foundDecision {
		return fmt.Errorf("Rule %q not found or has no decision line in %s", ruleName, filePath)
	}
	updated := strings.Join(result, eol)
	wantName := newDecision
	if wantName == "deny" {
		wantName = "block"
	}
	want := func(pr dslrules.ParsedRule) bool { return len(pr.Branches) > 0 || pr.Decision == wantName }
	if err := allowrule.CheckRuleEdit(filePath, ruleName, string(content), updated, want, "decision "+newDecision); err != nil {
		return err
	}
	return atomicWrite(filePath, updated)
}

func ruleRewriteDecision(lines []string, ruleName, dslKeyword string) ([]string, bool) {
	result := make([]string, 0, len(lines)+1)
	found := false
	for i := 0; i < len(lines); i++ {
		if !ruleLineOpensRule(strings.TrimSpace(lines[i]), ruleName) {
			result = append(result, lines[i])
			continue
		}
		end, closed := dslrules.RuleBlockEnd(lines, i)
		if !closed {
			result = append(result, lines[i:end+1]...)
			found = false
			i = end
			continue
		}
		var block []string
		block, found = ruleRewriteBlock(lines[i:end+1], ruleName, dslKeyword)
		result = append(result, block...)
		i = end
	}
	return result, found
}

func ruleRewriteBlock(block []string, ruleName, dslKeyword string) ([]string, bool) {
	out := make([]string, 0, len(block)+1)
	out = append(out, block[0])
	found, hasPrompt, messageLine := false, false, ""
	for _, line := range block[1 : len(block)-1] {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToUpper(trimmed), "PROMPT ") {
			hasPrompt = true
		}
		if m := ruleMessageValue(trimmed); m != "" {
			messageLine = m
		}
		if indent, target, ok := ruleDecisionLineParts(line); ok && !found {
			found = true
			line = fmt.Sprintf("%s%s %s", indent, dslKeyword, target)
		}
		out = append(out, line)
	}
	if dslKeyword == "ASK" && !hasPrompt {
		promptText := fmt.Sprintf("Rule %q requires approval. Allow this action?", ruleName)
		if messageLine != "" {
			promptText = strings.TrimSuffix(messageLine, ".") + ". Allow this action?"
		}
		out = append(out, fmt.Sprintf("  PROMPT %q", promptText))
	}
	return append(out, block[len(block)-1]), found
}

func ruleLineOpensRule(trimmed, ruleName string) bool {
	if !strings.HasPrefix(trimmed, "rule ") || !strings.HasSuffix(trimmed, "{") {
		return false
	}
	parts := strings.Fields(trimmed)
	return len(parts) >= 2 && parts[1] == ruleName
}

func ruleMessageValue(trimmed string) string {
	if !strings.HasPrefix(strings.ToUpper(trimmed), "MESSAGE ") {
		return ""
	}
	return extractQuotedValue(strings.TrimSpace(trimmed[len("MESSAGE "):]))
}

func ruleDecisionLineParts(line string) (string, string, bool) {
	indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
	trimmed := strings.TrimSpace(line)
	parts := strings.Fields(trimmed)
	if len(parts) != 2 {
		return "", "", false
	}
	switch parts[0] {
	case "DENY", "ALLOW", "LOG", "SHADOW", "ASK", "FORCE":
	default:
		return "", "", false
	}
	switch parts[1] {
	case "execution", "read", "write", "edit", "search", "agent", "network", "any":
		return indent, parts[1], true
	}
	return "", "", false
}

func newRuleListCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List all rules with file, status, decision",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			rules := ruleListFromFiles()
			if jsonOut {
				b, _ := json.MarshalIndent(rules, "", "  ")
				fmt.Println(string(b))
				return nil
			}
			rulePrintTable(rules)
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func newRuleDisableCmd() *cobra.Command {
	return ruleEnableDisableCmd("disable", false)
}

func newRuleEnableCmd() *cobra.Command {
	return ruleEnableDisableCmd("enable", true)
}

func ruleEnableDisableCmd(verb string, enabled bool) *cobra.Command {
	short := "Disable a rule by ID"
	if enabled {
		short = "Enable a rule by ID"
	}
	return &cobra.Command{
		Use:   verb + " <id>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			id := args[0]
			filePath := ruleFileFindByID(defaultRulesDir(), id)
			if filePath == "" {
				ruleEmitJSONErr(fmt.Sprintf("Rule %q not found", id))
				osExit(1)
			}
			ruleRefuseOwned(filePath, id)
			if err := ruleSetEnabledInFile(filePath, id, enabled); err != nil {
				ruleEmitJSONErr(err.Error())
				osExit(2)
			}
			b, _ := json.Marshal(map[string]any{
				"ok": true, "rule": id, "enabled": enabled, "file": filePath,
			})
			fmt.Println(string(b))
			return nil
		},
	}
}

func newRuleSetDecisionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "set-decision <id> <decision>",
		Short: "Change rule decision type in the .rules file",
		Args:  cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			id, decision := args[0], args[1]
			normalised := decision
			if decision == "deny" {
				normalised = "block"
			}
			if !ruleIsDecision(normalised) {
				ruleEmitJSONErr(fmt.Sprintf("Unknown decision %q. Valid: %s",
					decision, strings.Join(ruleValidDecisions, ", ")))
				osExit(1)
			}
			filePath := ruleFileFindByID(defaultRulesDir(), id)
			if filePath == "" {
				ruleEmitJSONErr(fmt.Sprintf("Rule %q not found", id))
				osExit(1)
			}
			ruleRefuseOwned(filePath, id)
			if err := ruleSetDecisionInFile(filePath, id, normalised); err != nil {
				ruleEmitJSONErr(err.Error())
				osExit(2)
			}
			b, _ := json.Marshal(map[string]any{
				"ok": true, "rule": id, "decision": normalised,
				"dsl": ruleDecisionToDSL()[normalised], "file": filePath,
			})
			fmt.Println(string(b))
			return nil
		},
	}
}

func newRuleSearchCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "Search rules by ID / message keyword",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			query := args[0]
			q := strings.ToLower(query)
			all := ruleListFromFiles()
			results := make([]listRule, 0, len(all))
			for _, r := range all {
				if strings.Contains(strings.ToLower(r.ID), q) ||
					strings.Contains(strings.ToLower(r.Message), q) ||
					strings.Contains(strings.ToLower(r.File), q) {
					results = append(results, r)
				}
			}
			if jsonOut {
				b, _ := json.Marshal(map[string]any{"query": query, "results": results})
				fmt.Println(string(b))
				return nil
			}
			fmt.Fprintf(os.Stdout, "Search: %q — %d result(s)\n\n", query, len(results))
			rulePrintTable(results)
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func ruleSyncMessage(upserted int, pruned []string) string {
	message := fmt.Sprintf("Synced %d rules from files to SQLite", upserted)
	if len(pruned) > 0 {
		head := pruned
		suffix := ""
		if len(pruned) > 5 {
			head = pruned[:5]
			suffix = "…"
		}
		message += fmt.Sprintf("; pruned %d orphan(s): %s%s",
			len(pruned), strings.Join(head, ", "), suffix)
	}
	return message + "."
}

func ruleSyncReport(jsonOut bool, result rulesync.Result, message string) {
	if jsonOut {
		ruleSyncReportJSON(result, message)
	} else {
		ruleSyncReportText(result, message)
	}
	ruleSyncReportRefused(jsonOut, result.RefusedUnsafe)
	if len(result.Invalid) > 0 && !jsonOut {
		fmt.Fprintf(os.Stderr, "%d invalid rule(s) skipped — run: ssg lint\n", len(result.Invalid))
	}
	if len(result.Invalid) > 0 || len(result.RefusedUnsafe) > 0 {
		osExit(1)
	}
}

func ruleSyncReportJSON(result rulesync.Result, message string) {
	b, _ := json.Marshal(map[string]any{
		"ok": len(result.Invalid) == 0 && len(result.RefusedUnsafe) == 0, "synced": result.Upserted, "pruned_count": len(result.Pruned),
		"pruned": result.Pruned, "message": message, "warnings": result.Warnings,
		"invalid": rulesync.InvalidRules(result.Invalid, nil),
	})
	fmt.Println(string(b))
}

func ruleSyncReportText(result rulesync.Result, message string) {
	fmt.Fprintln(os.Stdout, message)
	for _, w := range result.Warnings {
		fmt.Fprintln(os.Stdout, "Warning:", w)
	}
	if len(result.Pruned) > 5 {
		fmt.Fprintln(os.Stdout, "Full pruned list:")
		for _, id := range result.Pruned {
			fmt.Fprintf(os.Stdout, "  - %s\n", id)
		}
	}
	for _, re := range result.Invalid {
		fmt.Fprintln(os.Stderr, "Skipped:", re.Error())
	}
}

func ruleSyncReportRefused(jsonOut bool, refused []string) {
	if len(refused) == 0 {
		return
	}
	if jsonOut {
		b, _ := json.Marshal(map[string]any{
			"ok":     false,
			"error":  fmt.Sprintf("%d unsafe pattern(s) made the sync refuse their rules files", len(refused)),
			"errors": refused,
		})
		fmt.Fprintln(os.Stderr, string(b))
		return
	}
	fmt.Fprintln(os.Stderr, "Refused rules file(s) with a pattern the engine will not run:")
	for _, m := range refused {
		fmt.Fprintln(os.Stderr, "  "+m)
	}
}

func newRuleSyncCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Human-only optional force apply of .rules files → SQLite",
		Long:  "Optional human TTY force-apply. Agents are DENY'd here — use ssg_apply_rule (MCP) or rely on daemon auto-reconcile. Not part of onboarding.",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return ruleRunSync(jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func ruleRunSync(jsonOut bool) error {
	database, err := db.Open(config.DBPath())
	if err != nil {
		ruleSyncReportDBError(jsonOut, err)
		osExit(1)
	}
	defer database.Close()

	result, rerr := rulesync.ReconcileWithOptions(database, ruleReconcileScopeDirs(),
		rulesync.Options{RefuseUnsafePatterns: true})
	if rerr != nil {
		ruleSyncReportDBError(jsonOut, rerr)
		osExit(1)
	}
	ruleSyncReport(jsonOut, result, ruleSyncMessage(result.Upserted, result.Pruned))
	return nil
}

func ruleSyncReportDBError(jsonOut bool, err error) {
	e := fmt.Sprintf("Cannot open rules DB — %v", err)
	if jsonOut {
		b, _ := json.Marshal(map[string]any{"ok": false, "error": e})
		fmt.Println(string(b))
	} else {
		fmt.Fprintln(os.Stderr, e)
	}
}

func newRulePruneCmd() *cobra.Command {
	var dryRun, yes bool
	cmd := &cobra.Command{
		Use:   "prune",
		Short: "Remove DB rules no longer in .rules files",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return ruleRunPrune(dryRun, yes)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&dryRun, "dry-run", false, "show orphans without deleting")
	f.BoolVar(&yes, "yes", false, "confirm deletion of orphaned DB rules")
	return cmd
}

func ruleRunPrune(dryRun, yes bool) error {
	fileRules := ruleLoadFileBacked()
	database, err := db.Open(config.DBPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: Cannot open rules DB — %v\n", err)
		osExit(1)
	}
	defer database.Close()

	toDelete := rulePruneOrphans(database, fileRules)

	if len(toDelete) == 0 {
		fmt.Fprintln(os.Stdout, "No orphaned rules to prune.")
		return nil
	}

	fmt.Fprintf(os.Stdout, "Orphaned rules (in DB but not in any .rules file): %d\n", len(toDelete))
	for _, id := range toDelete {
		fmt.Fprintf(os.Stdout, "  - %s\n", id)
	}

	if dryRun {
		fmt.Fprintln(os.Stdout, "\nDry run — no changes made. Re-run with --yes to prune.")
		return nil
	}
	if !yes {
		fmt.Fprintln(os.Stdout, "\nRe-run with --yes to delete these rules from the DB.")
		fmt.Fprintln(os.Stdout, "To change a DB-only rule instead: ssg rule disable <id> or ssg rule set-decision <id> <decision>")
		return nil
	}

	upserted, pruned, rerr := ruleReconcile(database, fileRules, ruleReconcileScopeDirs())
	if rerr != nil {
		fmt.Fprintf(os.Stderr, "Error: prune failed — %v\n", rerr)
		osExit(1)
	}
	fmt.Fprintf(os.Stdout, "Pruned %d orphan(s). Upserted %d rule(s).\n", len(pruned), upserted)
	return nil
}

func rulePruneOrphans(database *db.DB, fileRules []db.Rule) []string {
	incoming := make(map[string]bool, len(fileRules))
	for _, r := range fileRules {
		incoming[r.ID] = true
	}
	orphans, qerr := ruleFileBackedDBIDsInScope(database, ruleReconcileScopeDirs())
	if qerr != nil {
		fmt.Fprintf(os.Stderr, "Error: Cannot open rules DB — %v\n", qerr)
		osExit(1)
	}
	var toDelete []string
	for _, id := range orphans {
		if !incoming[id] {
			toDelete = append(toDelete, id)
		}
	}
	return toDelete
}

func newRuleInstallCmd() *cobra.Command {
	var force, jsonOut bool
	cmd := &cobra.Command{
		Use:   "install <src>",
		Short: "Install .rules file(s) from <src> into the project rules dir",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return ruleRunInstall(args[0], force, jsonOut)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&force, "force", false, "overwrite existing files")
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

type ruleInstallStaged struct {
	dest    string
	content string
	rules   int
}

func ruleRunInstall(src string, force, jsonOut bool) error {
	srcFiles := ruleInstallListSources(src)

	targetDir := findRulesDir(mustCwd())
	if targetDir == "" {
		targetDir = initDefaultRulesDir
	}

	plan := ruleInstallStage(srcFiles, targetDir, force)

	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		ruleEmitJSONErr(err.Error())
		osExit(2)
	}
	installed, ruleTotal := 0, 0
	files := make([]string, 0, len(plan))
	for _, s := range plan {
		if err := atomicWrite(s.dest, s.content); err != nil {
			ruleEmitJSONErr(err.Error())
			osExit(2)
		}
		installed++
		ruleTotal += s.rules
		files = append(files, filepath.Base(s.dest))
	}

	if jsonOut {
		b, _ := json.Marshal(map[string]any{
			"ok": true, "installed": installed, "rules": ruleTotal,
			"dir": targetDir, "files": files,
		})
		fmt.Println(string(b))
	} else {
		fmt.Fprintf(os.Stdout, "Installed %d rule file(s) (%d rules) into %s\n",
			installed, ruleTotal, targetDir)
	}
	return nil
}

func ruleInstallListSources(src string) []string {
	fi, statErr := os.Stat(src)
	if statErr != nil {
		ruleEmitJSONErr(fmt.Sprintf("Source not found: %s", src))
		osExit(1)
	}

	var srcFiles []string
	if fi.IsDir() {
		entries, _ := os.ReadDir(src)
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".rules") {
				srcFiles = append(srcFiles, filepath.Join(src, e.Name()))
			}
		}
		sort.Strings(srcFiles)
	} else {
		srcFiles = []string{src}
	}
	if len(srcFiles) == 0 {
		ruleEmitJSONErr(fmt.Sprintf("No .rules files in %s", src))
		osExit(1)
	}
	return srcFiles
}

func ruleInstallStage(srcFiles []string, targetDir string, force bool) []ruleInstallStaged {
	plan := make([]ruleInstallStaged, 0, len(srcFiles))
	for _, sf := range srcFiles {
		content, rerr := os.ReadFile(sf)
		if rerr != nil {
			ruleEmitJSONErr(fmt.Sprintf("Cannot read %s: %v", sf, rerr))
			osExit(1)
		}
		parsed := parseRuleHeaders(string(content), sf)
		if len(parsed) == 0 {
			ruleEmitJSONErr(fmt.Sprintf("Parse error in %s: no valid rule found", sf))
			osExit(2)
		}
		dest := filepath.Join(targetDir, filepath.Base(sf))
		if _, derr := os.Stat(dest); derr == nil && !force {
			ruleEmitJSONErr(fmt.Sprintf("%s already exists — pass --force to overwrite", dest))
			osExit(1)
		}
		plan = append(plan, ruleInstallStaged{dest: dest, content: string(content), rules: len(parsed)})
	}
	return plan
}

func newRuleUninstallCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "uninstall <file.rules> ...",
		Short: "Remove .rules file(s) from the project rules dir",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return ruleRunUninstall(args, jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func ruleRunUninstall(args []string, jsonOut bool) error {
	targetDir := findRulesDir(mustCwd())
	if targetDir == "" {
		targetDir = initDefaultRulesDir
	}
	targets := ruleUninstallTargets(args, targetDir)
	for _, dest := range targets {
		if err := os.Remove(dest); err != nil {
			ruleEmitJSONErr(err.Error())
			osExit(2)
		}
	}
	if jsonOut {
		b, _ := json.Marshal(map[string]any{
			"ok": true, "removed": len(targets), "dir": targetDir, "files": args,
		})
		fmt.Println(string(b))
	} else {
		fmt.Fprintf(os.Stdout, "Removed %d rule file(s) from %s: %s\n",
			len(targets), targetDir, strings.Join(args, ", "))
	}
	return nil
}

func ruleUninstallTargets(args []string, targetDir string) []string {
	targets := make([]string, 0, len(args))
	for _, name := range args {
		if filepath.Base(name) != name || !strings.HasSuffix(name, ".rules") {
			ruleEmitJSONErr(fmt.Sprintf("Invalid name %q — pass a bare *.rules filename", name))
			osExit(1)
		}
		dest := filepath.Join(targetDir, name)
		if _, err := os.Stat(dest); err != nil {
			ruleEmitJSONErr(fmt.Sprintf("Not found: %s", dest))
			osExit(1)
		}
		targets = append(targets, dest)
	}
	return targets
}

func ruleLoadFileBacked() []db.Rule { return rulesync.LoadFileBacked() }

func ruleReconcileScopeDirs() []string { return rulesync.DefaultScopeDirs() }

func ruleFileBackedDBIDs(database *db.DB) ([]string, error) {
	return rulesync.FileBackedIDs(database)
}

func ruleFileBackedDBIDsInScope(database *db.DB, scopeDirs []string) ([]string, error) {
	return rulesync.FileBackedIDsInScope(database, scopeDirs)
}

func ruleReconcile(database *db.DB, fileRules []db.Rule, scopeDirs []string) (int, []string, error) {
	res, err := rulesync.ReconcileRules(database, fileRules, scopeDirs)
	if err != nil {
		return 0, nil, err
	}
	return res.Upserted, res.Pruned, nil
}

func ruleEmitJSONErr(msg string) {
	b, _ := json.Marshal(map[string]any{"ok": false, "error": msg})
	fmt.Fprintln(os.Stderr, string(b))
}

func mustCwd() string {
	cwd, err := os.Getwd()
	if err != nil {
		return "."
	}
	return cwd
}
