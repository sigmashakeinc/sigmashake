package cli

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/spf13/cobra"
)

type distilledRule struct {
	ID         string `json:"id"`
	Decision   string `json:"decision"`
	Capability string `json:"capability"`
	Field      string `json:"field"`
	Op         string `json:"op"`
	Value      string `json:"value"`
	Severity   string `json:"severity"`
	Priority   int    `json:"priority"`
	Category   string `json:"category"`
	Message    string `json:"message"`
	Directive  string `json:"directive"`
	Proven     bool   `json:"proven"`
	Origin     string `json:"origin"`
}

type distillResult struct {
	Source    string          `json:"source"`
	Rules     []distilledRule `json:"rules"`
	Unmatched []string        `json:"unmatched"`
	OutPath   string          `json:"outPath,omitempty"`
	Written   bool            `json:"written"`
}

func newDistillCmd() *cobra.Command {
	var (
		out      string
		write    bool
		decision string
		useLLM   bool
		jsonOut  bool
	)
	cmd := &cobra.Command{
		Use:   "distill <file>",
		Short: "Convert a memory / CLAUDE.md file into token-free .rules (move standing instructions out of context)",
		Long: `Reads a memory file (frontmatter *.md memory format / CLAUDE.md / a plain
preferences file), extracts standing behavioral directives, and emits validated
.rules for the ones it can map — so those instructions are enforced at runtime
(token-free) instead of riding in every request's context window.

The deterministic core needs no LLM. Pass --llm to additionally ask YOUR model
(BYOK: requires ANTHROPIC_API_KEY) to propose rules for directives the templates
miss; every LLM proposal passes the same flat-regex + parse + synthetic-positive
safety gate before it is kept. The runtime engine never calls a model.

Rules are written for you to review and place; distill never activates
enforcement on its own. A directive is only reported "safe to remove from
context" once its rule is proven to fire on a synthetic positive.

  ssg distill ~/.claude/CLAUDE.md
  ssg distill memory.md --out .sigmashake/rules/distilled.rules --write
  ssg distill prefs.md --llm        # BYOK enrichment (your ANTHROPIC_API_KEY)`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return runDistill(args[0], out, write, decision, useLLM, jsonOut)
		},
	}
	f := cmd.Flags()
	f.StringVar(&out, "out", "", "Output .rules path (default: <input-dir>/distilled.rules)")
	f.BoolVar(&write, "write", false, "Write the .rules file (default: preview only)")
	f.StringVar(&decision, "decision", "ask", "Default decision for emitted rules: ask | deny | log")
	f.BoolVar(&useLLM, "llm", false, "BYOK LLM enrichment for directives the templates miss (needs ANTHROPIC_API_KEY)")
	f.BoolVar(&jsonOut, "json", false, "Machine-readable JSON output")
	return cmd
}

func runDistill(path, out string, write bool, decision string, useLLM, jsonOut bool) error {
	if err := distillCheckDecision(decision); err != nil {
		return err
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("distill: read %s: %w", path, err)
	}

	directives := distillExtractDirectives(string(data))
	result := distillResult{Source: path}

	usedIDs := map[string]bool{}
	distillClassifyAll(&result, directives, decision, usedIDs)

	if useLLM {
		enriched, remaining, lerr := distillLLMEnrich(result.Unmatched, decision, usedIDs)
		if lerr != nil {
			return fmt.Errorf("distill --llm: %w", lerr)
		}
		result.Rules = append(result.Rules, enriched...)
		result.Unmatched = remaining
	}

	distillKeepProven(&result, path)

	outPath := out
	if outPath == "" {
		dir := filepath.Dir(path)
		outPath = filepath.Join(dir, "distilled.rules")
	}
	result.OutPath = outPath

	content := distillRenderFile(result.Rules, path)
	if write && len(result.Rules) > 0 {
		if err := distillWriteRules(outPath, content); err != nil {
			return err
		}
		result.Written = true
	}

	if jsonOut {
		return distillPrintJSON(result)
	}
	distillPrintHuman(result, content, write)
	return nil
}

func distillCheckDecision(decision string) error {
	switch decision {
	case "ask", "deny", "log":
		return nil
	}
	return fmt.Errorf("distill: unknown --decision %q (use ask | deny | log)", decision)
}

func distillClassifyAll(result *distillResult, directives []string, decision string, usedIDs map[string]bool) {
	for _, d := range directives {
		r, ok := distillClassify(d, decision, usedIDs)
		if !ok {
			result.Unmatched = append(result.Unmatched, d)
			continue
		}
		result.Rules = append(result.Rules, *r)
	}
}

func distillKeepProven(result *distillResult, path string) {
	kept := result.Rules[:0]
	for _, r := range result.Rules {
		single := distillRenderFile([]distilledRule{r}, path)
		if _, perr := rules.ParseRulesText(single, "<distill>"); perr != nil {
			result.Unmatched = append(result.Unmatched, r.Directive)
			continue
		}
		if !distillProveSynthetic(r) {
			result.Unmatched = append(result.Unmatched, r.Directive)
			continue
		}
		r.Proven = true
		kept = append(kept, r)
	}
	result.Rules = kept
}

func distillWriteRules(outPath, content string) error {
	if mkErr := os.MkdirAll(filepath.Dir(outPath), 0o755); mkErr != nil {
		return fmt.Errorf("distill: %w", mkErr)
	}
	if wErr := atomicWrite(outPath, content); wErr != nil {
		return fmt.Errorf("distill: write %s: %w", outPath, wErr)
	}
	return nil
}

func distillExtractDirectives(src string) []string {
	var out []string
	seen := map[string]bool{}
	var st distillScanState
	sc := bufio.NewScanner(strings.NewReader(src))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		raw := sc.Text()
		line := strings.TrimSpace(raw)
		if st.skipLine(line, lineNo) {
			continue
		}
		text := distillStripListMarker(line)
		if text == "" || seen[text] {
			continue
		}
		if distillLooksLikeDirective(text) {
			seen[text] = true
			out = append(out, text)
		}
	}
	return out
}

type distillScanState struct {
	inFrontmatter bool
	inCodeFence   bool
}

func (st *distillScanState) skipLine(line string, lineNo int) bool {
	if line == "---" {
		if lineNo == 1 {
			st.inFrontmatter = true
			return true
		}
		if st.inFrontmatter {
			st.inFrontmatter = false
			return true
		}
	}
	if st.inFrontmatter {
		return true
	}
	if strings.HasPrefix(line, "```") {
		st.inCodeFence = !st.inCodeFence
		return true
	}
	return st.inCodeFence || line == "" || strings.HasPrefix(line, "#")
}

func distillStripListMarker(line string) string {
	text := line
	for _, p := range []string{"- ", "* ", "+ "} {
		if strings.HasPrefix(text, p) {
			text = strings.TrimSpace(text[len(p):])
			break
		}
	}
	return strings.TrimSpace(strings.ReplaceAll(text, "**", ""))
}

var distillImperatives = []string{
	"never ", "always ", "don't ", "do not ", "avoid ", "ask before ",
	"require ", "must ", "must not ", "block ", "forbid ", "no ",
	"prefer ", "use ", "disallow ", "deny ",
}

func distillLooksLikeDirective(text string) bool {
	low := strings.ToLower(text)
	for _, k := range distillImperatives {
		if strings.HasPrefix(low, k) {
			return true
		}
	}
	for _, k := range []string{" is blocked", " are blocked", " is forbidden", " not allowed", " is banned", " are banned"} {
		if strings.Contains(low, k) {
			return true
		}
	}
	return false
}

func distillClassify(directive, defaultDecision string, usedIDs map[string]bool) (*distilledRule, bool) {
	low := strings.ToLower(directive)
	operand := distillExtractOperand(directive)
	if operand == "" {
		return nil, false
	}

	capability, field := distillCapabilityField(low, operand)

	decision := distillPickDecision(low, defaultDecision)

	op, value := distillOpAndValue(field, operand)

	id := distillUniqueID(directive, decision, usedIDs)
	sev := "warning"
	if decision == "deny" {
		sev = "error"
	} else if decision == "log" {
		sev = "info"
	}
	prio := 70
	if decision == "deny" {
		prio = 90
	}

	return &distilledRule{
		ID:         id,
		Decision:   decision,
		Capability: capability,
		Field:      field,
		Op:         op,
		Value:      value,
		Severity:   sev,
		Priority:   prio,
		Category:   "agent-hygiene",
		Message:    distillMessage(directive, decision),
		Directive:  directive,
		Origin:     "template",
	}, true
}

func distillPickDecision(low, defaultDecision string) string {
	decision := defaultDecision
	switch {
	case strings.HasPrefix(low, "ask before"):
		decision = "ask"
	case strings.Contains(low, "never") || strings.HasPrefix(low, "block ") ||
		strings.Contains(low, "forbid") || strings.HasPrefix(low, "deny ") ||
		strings.Contains(low, "disallow"):
		if defaultDecision == "deny" {
			decision = "deny"
		} else {
			decision = "ask"
		}
	case strings.HasPrefix(low, "prefer ") || strings.HasPrefix(low, "use "):
		decision = "log"
	}
	return decision
}

func distillOpAndValue(field, operand string) (op, value string) {
	op = "CONTAINS"
	value = operand
	if field == "path" {
		op = "GLOB"
		if !strings.Contains(value, "*") {
			value = "**/" + strings.TrimPrefix(value, "/")
		}
	}
	return op, value
}

func distillExtractOperand(directive string) string {
	if m := regexp.MustCompile("`([^`]+)`").FindStringSubmatch(directive); m != nil {
		return strings.TrimSpace(m[1])
	}
	if m := regexp.MustCompile(`"([^"]+)"|'([^']+)'`).FindStringSubmatch(directive); m != nil {
		if m[1] != "" {
			return strings.TrimSpace(m[1])
		}
		return strings.TrimSpace(m[2])
	}
	if t := distillPathOperand(directive); t != "" {
		return t
	}
	return distillVerbOperand(directive)
}

func distillPathOperand(directive string) string {
	for _, tok := range strings.Fields(directive) {
		t := strings.Trim(tok, ".,;:()")
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, ".") && len(t) > 1 && !strings.Contains(t, " ") {
			return t
		}
		if strings.Contains(t, "/") && !strings.Contains(t, "://") {
			return t
		}
	}
	return ""
}

func distillVerbOperand(directive string) string {
	verbs := map[string]bool{"run": true, "execute": true, "exec": true, "invoke": true, "call": true, "spawn": true, "running": true}
	fields := strings.Fields(directive)
	for i, w := range fields {
		lw := strings.ToLower(strings.Trim(w, ".,;:"))
		if verbs[lw] && i+1 < len(fields) {
			cand := strings.Trim(fields[i+1], ".,;:`\"'")
			if cand != "" && !distillFiller(cand) {
				return cand
			}
		}
	}
	return ""
}

func distillFiller(w string) bool {
	switch strings.ToLower(w) {
	case "the", "a", "an", "any", "all", "to", "in", "on", "with", "from", "your", "my", "this", "that", "it":
		return true
	}
	return false
}

func distillCapabilityField(low, operand string) (capability, field string) {
	switch {
	case strings.Contains(low, "read") && distillPathLike(operand):
		return "read", "path"
	case distillContainsAny(low, "write", "edit", "overwrite", "commit") && distillPathLike(operand):
		return "write", "path"
	case distillContainsAny(low, "fetch", "curl", "network", "http", "url"):
		return "network", "command"
	case distillContainsAny(low, "spawn", "subagent", "agent"):
		return "agent", "command"
	case distillPathLike(operand) && distillContainsAny(low, "delete", "remove"):
		return "write", "path"
	default:
		return "execute", "command"
	}
}

func distillContainsAny(s string, keywords ...string) bool {
	for _, k := range keywords {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

func distillPathLike(s string) bool {
	return strings.HasPrefix(s, ".") || strings.Contains(s, "/") || strings.Contains(s, "*") ||
		strings.HasSuffix(s, ".env") || strings.Contains(s, ".rules")
}

func distillMessage(directive, decision string) string {
	verb := "Confirm before this action"
	switch decision {
	case "deny":
		verb = "Blocked by a distilled guardrail"
	case "log":
		verb = "Noting this action (distilled guardrail)"
	}
	clean := strings.ReplaceAll(directive, `"`, "'")
	if len(clean) > 180 {
		clean = clean[:180] + "…"
	}
	return fmt.Sprintf("%s. Distilled from your memory directive: \"%s\". Adjust or remove this rule in your .rules file if it is too broad.", verb, clean)
}

func distillRenderRule(r distilledRule) string {
	var b strings.Builder
	fmt.Fprintf(&b, "rule %s {\n", r.ID)
	b.WriteString("  enabled true\n")
	fmt.Fprintf(&b, "  priority %d\n", r.Priority)
	fmt.Fprintf(&b, "  severity %s\n", r.Severity)
	fmt.Fprintf(&b, "  CATEGORY %s\n", r.Category)
	fmt.Fprintf(&b, "  %s %s\n", strings.ToUpper(r.Decision), r.Capability)
	fmt.Fprintf(&b, "  IF %s %s %s\n", r.Field, r.Op, distillQuote(r.Value))
	fmt.Fprintf(&b, "  MESSAGE %s\n", distillQuote(r.Message))
	if strings.EqualFold(r.Decision, "ask") {
		fmt.Fprintf(&b, "  PROMPT %s\n", distillQuote(distillPrompt(r)))
	}
	b.WriteString("}\n")
	return b.String()
}

func distillPrompt(r distilledRule) string {
	return fmt.Sprintf("Allow this %s action? It matched your distilled guardrail %q. Approve if intended; reject if not.", r.Capability, r.ID)
}

func distillRenderFile(rules []distilledRule, source string) string {
	var b strings.Builder
	for i, r := range rules {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(distillRenderRule(r))
	}
	return b.String()
}

func distillQuote(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}

func distillUniqueID(directive, decision string, used map[string]bool) string {
	base := "distilled-" + decision + "-" + distillSlug(directive)
	id := base
	for i := 2; used[id]; i++ {
		id = fmt.Sprintf("%s-%d", base, i)
	}
	used[id] = true
	return id
}

var distillSlugStrip = lazyRe(`[^a-z0-9]+`)

func distillSlug(s string) string {
	s = strings.ToLower(s)
	s = distillSlugStrip().ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	parts := strings.Split(s, "-")
	if len(parts) > 6 {
		parts = parts[:6]
	}
	out := strings.Join(parts, "-")
	if out == "" {
		out = "rule"
	}
	return out
}

func distillProveSynthetic(r distilledRule) bool {
	if !distillFlatValue(r.Op, r.Value) {
		return false
	}
	probe := distillSyntheticInput(r)
	if probe == "" {
		return false
	}
	return distillOpMatches(r.Op, r.Value, probe)
}

func distillSyntheticInput(r distilledRule) string {
	switch r.Op {
	case "GLOB":
		s := strings.ReplaceAll(r.Value, "**/", "project/")
		s = strings.ReplaceAll(s, "**", "x")
		s = strings.ReplaceAll(s, "*", "x")
		return s
	case "STARTS_WITH":
		return r.Value + "-tail"
	case "ENDS_WITH":
		return "head-" + r.Value
	case "EQUALS":
		return r.Value
	case "WORD":
		return "before " + r.Value + " after"
	default:
		return "prefix " + r.Value + " suffix"
	}
}

func distillOpMatches(op, value, input string) bool {
	switch op {
	case "CONTAINS", "LINE_CONTAINS":
		return strings.Contains(input, value)
	case "EQUALS":
		return input == value
	case "STARTS_WITH":
		return strings.HasPrefix(input, value)
	case "ENDS_WITH":
		return strings.HasSuffix(input, value)
	case "WORD":
		return regexp.MustCompile(`(^|\W)` + regexp.QuoteMeta(value) + `(\W|$)`).MatchString(input)
	case "GLOB":
		return distillGlobMatch(value, input)
	case "REGEX", "LINE_REGEX":
		re, err := regexp.Compile(value)
		return err == nil && re.MatchString(input)
	}
	return false
}

func distillGlobMatch(pattern, input string) bool {
	re := regexp.QuoteMeta(pattern)
	re = strings.ReplaceAll(re, `\*\*/`, `(.*/)?`)
	re = strings.ReplaceAll(re, `\*\*`, `.*`)
	re = strings.ReplaceAll(re, `\*`, `[^/]*`)
	compiled, err := regexp.Compile("^" + re + "$")
	return err == nil && compiled.MatchString(input)
}

func distillFlatValue(op, value string) bool {
	if op != "REGEX" && op != "LINE_REGEX" {
		return true
	}
	if _, err := regexp.Compile(value); err != nil {
		return false
	}
	return !regexp.MustCompile(`\([^)]*\|[^)]*\)[*+]`).MatchString(value)
}

func distillLLMEnrich(unmatched []string, defaultDecision string, usedIDs map[string]bool) (added []distilledRule, remaining []string, err error) {
	key := strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY"))
	if key == "" {
		return nil, unmatched, fmt.Errorf("--llm needs your ANTHROPIC_API_KEY (BYOK); none set in the environment")
	}
	if len(unmatched) == 0 {
		return nil, nil, nil
	}
	suggestions, lerr := distillLLMSuggestOperands(key, unmatched)
	if lerr != nil {
		return nil, unmatched, lerr
	}
	stillUnmatched := []string{}
	for _, d := range unmatched {
		operand := suggestions[d]
		if operand == "" {
			stillUnmatched = append(stillUnmatched, d)
			continue
		}
		rewritten := d + " `" + operand + "`"
		r, ok := distillClassify(rewritten, defaultDecision, usedIDs)
		if !ok {
			stillUnmatched = append(stillUnmatched, d)
			continue
		}
		r.Origin = "llm"
		r.Directive = d
		added = append(added, *r)
	}
	return added, stillUnmatched, nil
}

func distillPrintHuman(res distillResult, content string, wrote bool) {
	out := os.Stdout
	fmt.Fprintf(out, "\nssg distill — %s\n", res.Source)
	fmt.Fprintf(out, "  %d directive(s) → rules, %d left in context\n\n", len(res.Rules), len(res.Unmatched))

	if len(res.Rules) > 0 {
		fmt.Fprintln(out, "Enforceable now (proven to fire — safe to remove from context):")
		savedChars := 0
		for _, r := range res.Rules {
			fmt.Fprintf(out, "  ✓ %s  [%s %s]\n", r.ID, strings.ToUpper(r.Decision), r.Capability)
			fmt.Fprintf(out, "      from: %s\n", r.Directive)
			savedChars += len(r.Directive) + 1
		}
		fmt.Fprintf(out, "\n  ~%d tokens/request saved once you trim these from context (≈chars/4, estimate).\n", savedChars/4)
	}

	if len(res.Unmatched) > 0 {
		fmt.Fprintln(out, "\nLeft in context (no safe rule — keep these as instructions):")
		for _, d := range res.Unmatched {
			fmt.Fprintf(out, "  • %s\n", d)
		}
		fmt.Fprintln(out, "  (try --llm for BYOK enrichment of these)")
	}

	fmt.Fprintln(out)
	if wrote && res.Written {
		fmt.Fprintf(out, "Wrote %d rule(s) → %s\n", len(res.Rules), res.OutPath)
		fmt.Fprintln(out, "Review them, then move into .sigmashake/rules/ to enforce. Nothing is active yet.")
	} else if len(res.Rules) > 0 {
		fmt.Fprintln(out, "Preview only — re-run with --write to save:")
		fmt.Fprintf(out, "  ssg distill %s --write\n", res.Source)
		fmt.Fprintln(out, "\n--- distilled.rules ---")
		fmt.Fprint(out, content)
	} else {
		fmt.Fprintln(out, "No directives could be safely distilled — nothing written.")
	}
}
