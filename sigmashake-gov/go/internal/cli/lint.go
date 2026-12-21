package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/goengine"
	"github.com/sigmashakeinc/ssg-go/internal/nfaregex"
	"github.com/sigmashakeinc/ssg-go/internal/rulechain"
	dslrules "github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
	"github.com/spf13/cobra"
)

func newLintCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "lint [path...]",
		Short: "Validate .rules file syntax — exits 1 on any parse error",
		Long: `Scan .rules and .rules.staged files and report parse errors and native-compatibility warnings.
Directories are scanned recursively; bare "ssg lint" targets the project rules dir.
An explicit path that holds no rule file exits 1.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runLint(cmd.OutOrStdout(), cmd.ErrOrStderr(), args, jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

var lintExit = os.Exit

type lintResult struct {
	File        string                 `json:"file"`
	Rules       int                    `json:"rules"`
	Errors      []string               `json:"errors,omitempty"`
	Warnings    []string               `json:"warnings,omitempty"`
	NonNative   int                    `json:"non_native_rules,omitempty"`
	Diagnostics []rulesync.InvalidRule `json:"diagnostics,omitempty"`
}

func runLint(out, errw io.Writer, paths []string, jsonOut bool) error {
	explicit := len(paths) > 0
	if !explicit {
		paths = lintDefaultPaths()
	}

	files, err := lintCollectFiles(paths)
	if err != nil {
		return err
	}

	if len(files) == 0 {
		return lintNoFiles(out, errw, paths, explicit, jsonOut)
	}

	tot := lintRunFiles(files)
	results := tot.results
	errorCount := tot.errorCount
	warnCount := tot.warnCount
	nonNativeRules := tot.nonNativeRules
	totalRules := tot.totalRules

	if jsonOut {
		printLintJSON(out, results, errorCount, warnCount, totalRules, nonNativeRules, "")
		if errorCount > 0 {
			lintExit(1)
		}
		return nil
	}

	lintPrintHuman(out, errw, results)

	if errorCount > 0 {
		fmt.Fprintf(errw, "\n%d/%d file(s) with errors\n", errorCount, len(files))
		lintExit(1)
	}

	lintPrintSummary(out, len(files), warnCount, totalRules, nonNativeRules)
	return nil
}

func lintNoFiles(out, errw io.Writer, paths []string, explicit, jsonOut bool) error {
	msg := fmt.Sprintf("No .rules files found in %s", strings.Join(paths, ", "))
	if !explicit {
		if jsonOut {
			printLintJSON(out, nil, 0, 0, 0, 0, msg)
			return nil
		}
		fmt.Fprintln(out, msg)
		fmt.Fprintln(out, "Run: ssg init")
		return nil
	}
	msg += " (lint reads *.rules and *.rules.staged files). Nothing was checked."
	if jsonOut {
		printLintJSON(out, nil, 1, 0, 0, 0, msg)
	} else {
		fmt.Fprintln(errw, msg)
	}
	lintExit(1)
	return nil
}

func lintPrintSummary(out io.Writer, fileCount, warnCount, totalRules, nonNativeRules int) {
	nativeCompatible := totalRules - nonNativeRules
	if nativeCompatible < 0 {
		nativeCompatible = 0
	}
	nativePct := 0
	if totalRules > 0 {
		nativePct = nativeCompatible * 100 / totalRules
	}
	nativeStr := fmt.Sprintf("%d/%d rule(s) native-compatible (%d%%)", nativeCompatible, totalRules, nativePct)
	if warnCount > 0 {
		fmt.Fprintf(out, "\n%d file(s) valid, 0 errors, %d warning(s) — %s\n", fileCount, warnCount, nativeStr)
	} else {
		fmt.Fprintf(out, "\n%d file(s) valid, 0 errors — %s\n", fileCount, nativeStr)
	}
}

type lintTotals struct {
	results        []lintResult
	errorCount     int
	warnCount      int
	nonNativeRules int
	totalRules     int
}

func lintDefaultPaths() []string {
	cwd, _ := os.Getwd()
	candidate := filepath.Join(cwd, ".sigmashake", "rules")
	if _, err := os.Stat(candidate); err == nil {
		return []string{candidate}
	}
	return []string{cwd}
}

const lintStagedSuffix = ".rules.staged"

func isLintRuleFile(name string) bool {
	return strings.HasSuffix(name, ".rules") || strings.HasSuffix(name, lintStagedSuffix)
}

func lintCollectFiles(paths []string) ([]string, error) {
	var files []string
	for _, p := range paths {
		fi, err := os.Stat(p)
		if err != nil {
			return nil, fmt.Errorf("lint: %w", err)
		}
		if fi.IsDir() {
			_ = filepath.WalkDir(p, func(path string, d fs.DirEntry, werr error) error {
				if werr != nil || d.IsDir() {
					return nil
				}
				if isLintRuleFile(d.Name()) {
					files = append(files, path)
				}
				return nil
			})
		} else if isLintRuleFile(p) {
			files = append(files, p)
		}
	}
	return files, nil
}

func lintRunFiles(files []string) lintTotals {
	var t lintTotals
	for _, f := range files {
		res := lintFile(f)
		t.totalRules += res.Rules
		if len(res.Errors) > 0 {
			t.errorCount++
		}
		t.warnCount += len(res.Warnings)
		t.nonNativeRules += res.NonNative
		t.results = append(t.results, res)
	}
	return t
}

func lintPrintHuman(out, errw io.Writer, results []lintResult) {
	for _, r := range results {
		if len(r.Errors) > 0 {
			printLintFileErrors(errw, r)
		} else {
			fmt.Fprintf(out, "  ✓ %s: %d rule(s)\n", r.File, r.Rules)
			for _, w := range r.Warnings {
				fmt.Fprintf(out, "    ⚠ %s\n", w)
			}
		}
	}
}

func lintFile(path string) lintResult {
	res := lintResult{File: path}
	data, err := os.ReadFile(path)
	if err != nil {
		res.Errors = []string{fmt.Sprintf("%s: read error: %v", path, err)}
		res.Diagnostics = []rulesync.InvalidRule{lintDiag(path, 0, "", lintCodeRead, "error",
			fmt.Sprintf("read error: %v", err), "check that the file exists and that you can read it")}
		return res
	}
	src := string(data)

	ruleCount, nonNative, errs, warns, diags := structuralLintDiag(src, path)
	res.Rules = ruleCount
	res.NonNative = nonNative
	res.Errors = errs
	res.Warnings = warns
	res.Diagnostics = diags
	ignoredWarns, ignoredDiags := lintIgnoredAllow(path, data)
	res.Warnings = append(res.Warnings, ignoredWarns...)
	res.Diagnostics = append(res.Diagnostics, ignoredDiags...)
	return res
}

const lintMaxNativeOrGroups = 16

func structuralLint(src, path string) (ruleCount, nonNativeRules int, errors, warnings []string) {
	ruleCount, nonNativeRules, errors, warnings, _ = structuralLintDiag(src, path)
	return ruleCount, nonNativeRules, errors, warnings
}

func printLintFileErrors(errw io.Writer, r lintResult) {
	for _, e := range r.Errors {
		fmt.Fprintf(errw, "  ✗ %s\n", e)
	}
	for _, d := range r.Diagnostics {
		if d.Severity == "error" {
			fmt.Fprintf(errw, "    %s\n", lintDiagDetail(d))
		}
	}
}

func lintDiagDetail(d rulesync.InvalidRule) string {
	s := "[" + d.Code + "]"
	if d.RuleID != "" {
		s += fmt.Sprintf(" rule %q", d.RuleID)
	}
	switch {
	case d.Line > 0 && d.Col > 0:
		s += fmt.Sprintf(" at %d:%d", d.Line, d.Col)
	case d.Line > 0:
		s += fmt.Sprintf(" at line %d", d.Line)
	}
	if d.Hint != "" {
		s += ". Hint: " + d.Hint
	}
	return s
}

func lintDiagOf(re *dslrules.RuleError) rulesync.InvalidRule {
	d := rulesync.InvalidRules([]*dslrules.RuleError{re}, nil)[0]
	d.Severity = "error"
	return d
}

func lintDiag(path string, line int, ruleID, code, severity, msg, hint string) rulesync.InvalidRule {
	return rulesync.InvalidRule{
		File: path, Line: line, RuleID: ruleID, Code: code,
		Message: msg, Hint: hint, Severity: severity,
	}
}

func lintMissingPart(rule, src string, hasMessage, hasCondition, hasDecision bool) (code, msg, hint string) {
	switch {
	case !hasMessage:
		return lintCodeMissingMessage, fmt.Sprintf("rule %q: missing MESSAGE", rule), `add a line: MESSAGE "what the rule does"`
	case !hasCondition && !strings.Contains(src, "AMBIENT"):
		return lintCodeMissingCondition, fmt.Sprintf("rule %q: missing IF / AMBIENT", rule), "add an IF condition line"
	case !hasDecision && !strings.Contains(src, "AMBIENT"):
		return lintCodeMissingDecision, fmt.Sprintf("rule %q: missing DECISION (DENY/ALLOW/LOG/etc.)", rule), "add a decision line, for example: DENY execution"
	}
	return "", "", ""
}

func appendLintDiag(diags []rulesync.InvalidRule, skip bool, d rulesync.InvalidRule) []rulesync.InvalidRule {
	if skip {
		return diags
	}
	return append(diags, d)
}

const (
	lintCodeMissingMessage   = "LINT_MISSING_MESSAGE"
	lintCodeMissingCondition = "LINT_MISSING_CONDITION"
	lintCodeMissingDecision  = "LINT_MISSING_DECISION"
	lintCodeUnclosedRule     = "LINT_UNCLOSED_RULE"
	lintCodeBraces           = "LINT_UNBALANCED_BRACES"
	lintCodeRegex            = "LINT_REGEX_REJECTED"
	lintCodeRegexWarn        = "LINT_REGEX_WARNING"
	lintCodeGroupCap         = "LINT_GROUP_CAP"
	lintCodeNonNative        = "LINT_NON_NATIVE"
	lintCodeRead             = "LINT_READ_ERROR"
)

func structuralLintDiag(src, path string) (ruleCount, nonNativeRules int, errors, warnings []string, diags []rulesync.InvalidRule) {
	l := &lintRun{src: src, path: path}
	realRules, failedRules := l.parse()
	l.writeChecks(realRules)
	s := &lintScan{
		l:             l,
		groups:        nonAmbientGroups(realRules),
		failed:        failedRules,
		rulesWithWarn: map[string]struct{}{},
	}
	s.scan()
	s.finish()
	return s.ruleCount, len(s.rulesWithWarn), l.errors, l.warnings, l.diags
}

func ruleRegexFindings(r dslrules.ParsedRule, path string) (errs, warns []string) {
	warnedAlt := map[[2]string]struct{}{}
	warnedClass := map[string]struct{}{}
	for _, g := range r.Groups {
		for _, cond := range g.Conditions {
			e, w := regexCondFinding(r.ID, cond, path, warnedAlt)
			if e != "" {
				errs = append(errs, e)
			}
			if w != "" {
				warns = append(warns, w)
			}
			if e == "" {
				warns = append(warns, classEscapeFindings(r.ID, cond, warnedClass)...)
			}
		}
	}
	return errs, warns
}

func classEscapeFindings(ruleID string, cond dslrules.Condition, warned map[string]struct{}) []string {
	if cond.OpTag != goengine.OpRegex && cond.OpTag != goengine.OpLineRegex {
		return nil
	}
	if _, dup := warned[cond.Value]; dup {
		return nil
	}
	warned[cond.Value] = struct{}{}
	return classEscapeWarnings(ruleID, cond.Value)
}

func regexCondFinding(ruleID string, cond dslrules.Condition, path string, warnedAlt map[[2]string]struct{}) (errText, warnText string) {
	if cond.OpTag != goengine.OpRegex && cond.OpTag != goengine.OpLineRegex {
		return "", ""
	}
	if problem := nfaregex.Problem(cond.Value); problem != "" {
		return fmt.Sprintf(
			"%s: rule %q: field %q pattern %q rejected by the native regex engine: %s (the rule fails secure: a block, ask or force rule always fires on this condition, an allow, log or shadow rule never fires)",
			path, ruleID, cond.Field, truncateLintText(cond.Value, 160), problem), ""
	}
	if !quantifiedAlternationGroup(cond.Value) {
		return "", ""
	}
	key := [2]string{cond.Field, cond.Value}
	if _, dup := warnedAlt[key]; dup {
		return "", ""
	}
	warnedAlt[key] = struct{}{}
	return "", fmt.Sprintf(
		"rule %q: field %q pattern %q puts a quantifier (+ * {) on a group that contains an alternation — the flat form (a|b)+ is rejected and matches ALL input; this nested form compiles today, but rewrite it without the quantifier",
		ruleID, cond.Field, cond.Value)
}

func appendCondText(b *strings.Builder, line, upper string) {
	isIf := strings.HasPrefix(upper, "IF ")
	if !isIf && !strings.HasPrefix(upper, "OR ") && !strings.HasPrefix(upper, "AND ") {
		return
	}
	if b.Len() > 0 {
		b.WriteByte(' ')
	}
	if isIf {
		b.WriteString(strings.TrimSpace(line[3:]))
		return
	}
	b.WriteString(line)
}

func overCapGroupWarning(rule string, groupCount, chunks int, condText string) string {
	origin := "OR-groups"
	if hasParenOutsideQuotes(condText) {
		origin = "OR-groups (a parenthesised OR distributes into them)"
	}
	return fmt.Sprintf(
		"rule %q: %d %s exceeds the native per-rule cap of %d — the engine auto-splits it into %d rules (still fully enforced); condition: %s",
		rule, groupCount, origin, lintMaxNativeOrGroups, chunks, truncateLintText(condText, 160))
}

func quantifiedAlternationGroup(pattern string) bool {
	var stack []bool
	inClass := false
	for i := 0; i < len(pattern); i++ {
		c := pattern[i]
		switch {
		case c == '\\':
			i++
		case inClass:
			inClass = c != ']'
		case c == '[':
			inClass = true
			i += classOpenSkip(pattern, i)
		case c == '(':
			stack = append(stack, false)
		case c == '|':
			for k := range stack {
				stack[k] = true
			}
		case c == ')':
			var hit bool
			stack, hit = closesQuantifiedAlt(stack, pattern, i)
			if hit {
				return true
			}
		}
	}
	return false
}

func classOpenSkip(p string, open int) int {
	n := 0
	if byteAt(p, open+1, '^') {
		n++
	}
	if byteAt(p, open+1+n, ']') {
		n++
	}
	return n
}

func byteAt(p string, i int, b byte) bool {
	return i < len(p) && p[i] == b
}

func closesQuantifiedAlt(stack []bool, p string, i int) ([]bool, bool) {
	if len(stack) == 0 {
		return stack, false
	}
	hasAlt := stack[len(stack)-1]
	stack = stack[:len(stack)-1]
	return stack, hasAlt && i+1 < len(p) && strings.IndexByte("+*{", p[i+1]) >= 0
}

func hasParenOutsideQuotes(s string) bool {
	inQuotes := false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\':
			i++
		case c == '"':
			inQuotes = !inQuotes
		case c == '(' && !inQuotes:
			return true
		}
	}
	return false
}

func truncateLintText(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit]) + "..."
}

func parseRulesForLint(src, path string) (parsed []dslrules.ParsedRule, errs []*dslrules.RuleError, failed map[string]struct{}) {
	failed = map[string]struct{}{}
	v2 := rulechain.IsVersionTwo(src)
	parsed, errs, whole := dslrules.ParseLenient(src, path, v2)
	for _, re := range errs {
		markLintFailed(failed, re.RuleID)
	}
	if !whole || v2 {
		return parsed, errs, failed
	}
	parsed, errs = reparseLintBlocks(src, path, parsed, errs, failed)
	return parsed, errs, failed
}

func markLintFailed(failed map[string]struct{}, id string) {
	if id != "" {
		failed[id] = struct{}{}
	}
}

func lintRuleStarts(lines []string) []int {
	var starts []int
	for i, raw := range lines {
		t := strings.TrimSpace(raw)
		if (strings.HasPrefix(t, "rule ") || strings.HasPrefix(t, "rule\t")) && strings.HasSuffix(t, "{") {
			starts = append(starts, i)
		}
	}
	return starts
}

func lintRuleIDOf(line string) string {
	if parts := strings.Fields(strings.TrimSpace(line)); len(parts) >= 2 {
		return parts[1]
	}
	return ""
}

func newLintBlockError(berr error, id string, seen map[string]struct{}) *dslrules.RuleError {
	re := dslrules.AsRuleError(berr)
	text := rulechain.ErrorText(re)
	if _, dup := seen[text]; dup {
		return nil
	}
	seen[text] = struct{}{}
	if re.RuleID == "" {
		re.RuleID = id
	}
	return re
}

func reparseLintBlocks(src, path string, parsed []dslrules.ParsedRule, errs []*dslrules.RuleError, failed map[string]struct{}) ([]dslrules.ParsedRule, []*dslrules.RuleError) {
	seen := map[string]struct{}{}
	for _, re := range errs {
		seen[rulechain.ErrorText(re)] = struct{}{}
	}
	lines := strings.Split(src, "\n")
	starts := lintRuleStarts(lines)
	for k, start := range starts {
		end := len(lines)
		if k+1 < len(starts) {
			end = starts[k+1]
		}
		block := strings.Repeat("\n", start) + strings.Join(lines[start:end], "\n")
		rs, berr := dslrules.ParseRulesText(block, path)
		if berr == nil {
			parsed = append(parsed, rs...)
			continue
		}
		id := lintRuleIDOf(lines[start])
		markLintFailed(failed, id)
		if re := newLintBlockError(berr, id, seen); re != nil {
			errs = append(errs, re)
		}
	}
	return parsed, errs
}

func splitTopLevelOr(s string) []string {
	var parts []string
	start := 0
	inQuotes := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '"' {
			if i == 0 || s[i-1] != '\\' {
				inQuotes = !inQuotes
			}
			continue
		}
		if !inQuotes && i+4 <= len(s) && s[i:i+4] == " OR " {
			parts = append(parts, s[start:i])
			start = i + 4
			i += 3
		}
	}
	parts = append(parts, s[start:])
	return parts
}

func countConditions(s string) int {
	count := 1
	inQuotes := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '"' {
			if i == 0 || s[i-1] != '\\' {
				inQuotes = !inQuotes
			}
			continue
		}
		if !inQuotes && i+5 <= len(s) && s[i:i+5] == " AND " {
			count++
			i += 4
		}
	}
	return count
}

func matchesAny(s string, prefixes ...string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) || s == strings.TrimRight(p, " ") {
			return true
		}
	}
	return false
}

func printLintJSON(out io.Writer, results []lintResult, errCount, warnCount, totalRules, nonNativeRules int, note string) {
	nativeCompatible := totalRules - nonNativeRules
	if nativeCompatible < 0 {
		nativeCompatible = 0
	}
	type jsonOut struct {
		Ok               bool                   `json:"ok"`
		Files            int                    `json:"files"`
		TotalRules       int                    `json:"total_rules"`
		Errors           int                    `json:"errors"`
		Warnings         int                    `json:"warnings"`
		NonNativeRules   int                    `json:"non_native_rules"`
		NativeCompatible int                    `json:"native_compatible"`
		Note             string                 `json:"note,omitempty"`
		Results          []lintResult           `json:"results"`
		Diagnostics      []rulesync.InvalidRule `json:"diagnostics"`
	}
	allDiags := make([]rulesync.InvalidRule, 0, len(results))
	for _, r := range results {
		allDiags = append(allDiags, r.Diagnostics...)
	}
	payload := jsonOut{
		Diagnostics:      allDiags,
		Ok:               errCount == 0,
		Files:            len(results),
		TotalRules:       totalRules,
		Errors:           errCount,
		Warnings:         warnCount,
		NonNativeRules:   nonNativeRules,
		NativeCompatible: nativeCompatible,
		Note:             note,
		Results:          results,
	}
	b, _ := json.MarshalIndent(payload, "", "  ")
	fmt.Fprintln(out, string(b))
}

func defaultRulesDir() string {
	dir, _ := resolveRulesDir()
	return dir
}

func resolveRulesDir() (dir string, global bool) {
	dir, global = walkRulesDir()
	if guarded := rulesync.GuardTestRulesDir(dir); guarded != dir {
		return guarded, false
	}
	return dir, global
}

func walkRulesDir() (dir string, global bool) {
	if td := os.Getenv("SIGMASHAKE_TEST_DIR"); td != "" {
		return filepath.Join(td, ".sigmashake", "rules"), false
	}
	globalDir := config.Path("rules")
	cwd, _ := os.Getwd()
	dir = cwd
	for i := 0; i < 50; i++ {
		candidate := filepath.Join(dir, ".sigmashake", "rules")
		if fi, err := os.Stat(candidate); err == nil && fi.IsDir() {
			return candidate, isUserGlobalRulesDir(candidate, globalDir)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return globalDir, true
}

func isUserGlobalRulesDir(candidate, dataRules string) bool {
	globals := []string{dataRules}
	if home := config.Home(); home != "" {
		globals = append(globals, filepath.Join(home, ".sigmashake", "rules"))
	}
	cfi, cerr := os.Stat(candidate)
	for _, g := range globals {
		if filepath.Clean(candidate) == filepath.Clean(g) {
			return true
		}
		if gfi, gerr := os.Stat(g); cerr == nil && gerr == nil && os.SameFile(cfi, gfi) {
			return true
		}
	}
	return false
}
