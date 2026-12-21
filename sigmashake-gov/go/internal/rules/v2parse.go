package rules

import (
	"fmt"
	"strings"
)

func headerVersion(content string) int {
	for content != "" {
		line, rest, _ := strings.Cut(content, "\n")
		line = strings.TrimSpace(line)
		content = rest
		if line == "" {
			continue
		}
		if v, ok := matchVersion(line); ok {
			return v
		}
		return 0
	}
	return 0
}

func parseRulesAny(content, sourceFile string, strict bool) ([]ParsedRule, error) {
	if headerVersion(content) != 2 {
		return parseRulesText(content, sourceFile, strict)
	}
	rules, err := parseRulesV2(content, sourceFile, strict)
	if err != nil {
		return nil, AsRuleError(err)
	}
	return rules, nil
}

type v2File struct {
	lines     []string
	file      string
	strict    bool
	scope     dataScope
	budget    *strictParseBudget
	rules     []ParsedRule
	dataBytes int
	ruleBytes int
}

func parseRulesV2(content, sourceFile string, strict bool) ([]ParsedRule, error) {
	f := &v2File{
		lines: splitLines(content), file: sourceFile, strict: strict,
		scope: dataScope{}, budget: &strictParseBudget{},
	}
	i := 0
	for i < len(f.lines) {
		line := strings.TrimSpace(f.lines[i])
		i++
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		var err error
		if i, err = f.topLevel(line, i); err != nil {
			return nil, err
		}
	}
	return f.rules, nil
}

func (f *v2File) topLevel(line string, lineNo int) (int, error) {
	if kind, rest, ok := dataKeyword(line); ok {
		return f.dataBlock(kind, rest, lineNo)
	}
	id, ok := matchRuleOpen(line)
	if !ok {
		return lineNo, ruleErr(f.file, lineNo, f.indent(lineNo)+1, "", CodeExpectedRule,
			fmt.Sprintf("Expected \"rule <id> {\" or a data block, got: %q", line),
			"start a rule with: rule my_rule_id {; start data with set, domains, prefixes or map")
	}
	return f.rule(id, lineNo)
}

func (f *v2File) indent(lineNo int) int {
	raw := f.lines[lineNo-1]
	return len(raw) - len(strings.TrimLeft(raw, " \t"))
}

func (f *v2File) dataBlock(kind, rest string, lineNo int) (int, error) {
	if len(f.scope) >= MaxDataBlocksPerFile {
		return lineNo, ruleErr(f.file, lineNo, f.indent(lineNo)+1, "", CodeDataTooMany,
			fmt.Sprintf("more than %d data blocks in one file", MaxDataBlocksPerFile),
			"merge blocks, or split the file")
	}
	d, next, err := parseDataBlock(f.lines, lineNo, kind, rest, f.file, f.scope)
	if err != nil {
		return next, err
	}
	if f.dataBytes += dataBytes(d); f.dataBytes > MaxFileDataBytes {
		return lineNo, ruleErr(f.file, lineNo, f.indent(lineNo)+1, "", CodeDataTooLarge,
			fmt.Sprintf("the data blocks of this file hold more than %d bytes of entries", MaxFileDataBytes),
			"remove entries, or keep the long list outside the rules file")
	}
	f.scope[d.Name] = d
	return next, nil
}

type v2Branch struct {
	ref         BranchRef
	groups      []ConditionGroup
	pending     []ConditionGroup
	havePending bool
	isElse      bool
	haveDec     bool
	haveMsg     bool
	havePrompt  bool
	haveSub     bool
}

type v2Rule struct {
	f        *v2File
	rule     ParsedRule
	branches []*v2Branch
	cur      *v2Branch
	ended    bool
	closed   bool
}

func (f *v2File) rule(id string, lineNo int) (int, error) {
	r := &v2Rule{f: f, rule: ParsedRule{
		ID: id, Priority: 50, Severity: "warning", Decision: "log", Target: "any",
		Enabled: true, SourceFile: f.file, StartLine: lineNo,
	}}
	r.cur = &v2Branch{ref: BranchRef{N: 1}}
	r.branches = []*v2Branch{r.cur}
	i := lineNo
	for i < len(f.lines) && !r.closed {
		i++
		if err := r.bodyLine(strings.TrimSpace(f.lines[i-1]), &i); err != nil {
			return i, r.located(err)
		}
	}
	if !r.closed {
		return i, r.located(ruleErr(f.file, i, 0, id, CodeUnterminatedRule,
			fmt.Sprintf("Unterminated rule %q (missing closing })", id), "add } after the last line of the rule"))
	}
	r.rule.EndLine = i
	if err := r.finish(i); err != nil {
		return i, r.located(err)
	}
	f.rules = append(f.rules, r.rule)
	return i, nil
}

func (r *v2Rule) located(err error) error {
	re := AsRuleError(err)
	if re.RuleID == "" {
		re.RuleID = r.rule.ID
	}
	if re.File == "" {
		re.File = r.f.file
	}
	return re
}

func (r *v2Rule) bodyLine(line string, i *int) error {
	lineNo := *i
	switch {
	case line == "}":
		r.closed = true
		return nil
	case line == "" || strings.HasPrefix(line, "#"):
		return nil
	case r.ended:
		return r.err(lineNo, CodeAfterEnd, "nothing can follow END except }",
			"move this line above END, or into a new rule")
	}
	if rest, ok := matchElse(line); ok {
		return r.elseLine(line, rest, lineNo)
	}
	if line == "END" {
		return r.end(lineNo)
	}
	if kw, expr, ok := matchConditionKeyword(line); ok {
		return r.condition(kw, expr, lineNo, r.f.indent(lineNo)+len(line)-len(expr))
	}
	if err := r.flush(lineNo); err != nil {
		return err
	}
	return r.directive(line, i)
}

func (r *v2Rule) err(lineNo int, code, msg, hint string) error {
	col := 0
	if lineNo > 0 && lineNo <= len(r.f.lines) {
		col = r.f.indent(lineNo) + 1
	}
	return ruleErr(r.f.file, lineNo, col, r.rule.ID, code, msg, hint)
}

func (r *v2Rule) flush(lineNo int) error {
	b := r.cur
	if !b.havePending {
		return nil
	}
	if err := r.f.budget.reserve(len(b.pending), 0, r.f.file, lineNo); err != nil {
		return err
	}
	b.groups = append(b.groups, b.pending...)
	b.pending, b.havePending = nil, false
	return nil
}

func (r *v2Rule) condition(kw, expr string, lineNo, col0 int) error {
	groups, err := r.expr(expr, lineNo, col0)
	if err != nil {
		return err
	}
	switch kw {
	case "IF":
		return r.ifCondition(groups, lineNo)
	case "OR":
		return r.orCondition(groups, lineNo)
	}
	return r.andCondition(groups, lineNo)
}

func (r *v2Rule) ifCondition(groups []ConditionGroup, lineNo int) error {
	b := r.cur
	if b.ref.N > 1 {
		return r.err(lineNo, CodeIfInLaterBranch, "IF inside a later branch",
			"start the next branch with ELSE IF <condition>")
	}
	if err := r.flush(lineNo); err != nil {
		return err
	}
	b.pending, b.havePending = groups, true
	if b.ref.Line == 0 {
		b.ref.Line = lineNo
	}
	return nil
}

func (r *v2Rule) orCondition(groups []ConditionGroup, lineNo int) error {
	b := r.cur
	if !b.havePending {
		return r.err(lineNo, CodeSyntax, "OR condition must follow an IF condition", "")
	}
	if err := r.f.budget.reserve(len(groups), 0, r.f.file, lineNo); err != nil {
		return err
	}
	b.pending = append(b.pending, groups...)
	return nil
}

func (r *v2Rule) andCondition(groups []ConditionGroup, lineNo int) error {
	b := r.cur
	if !b.havePending {
		return r.err(lineNo, CodeSyntax, "AND condition must follow an IF condition", "")
	}
	var err error
	b.pending, err = crossProductStrict(b.pending, groups, r.f.budget, r.f.file, lineNo)
	return err
}

func (r *v2Rule) expr(expr string, lineNo, col0 int) ([]ConditionGroup, error) {
	p := &condExprParser{
		source: expr, file: r.f.file, line: lineNo, budget: r.f.budget,
		v2: &v2Ctx{scope: r.f.scope, col0: col0, ruleID: r.rule.ID},
	}
	return p.parseAll()
}

func matchElse(line string) (string, bool) {
	if line == "ELSE" {
		return "", true
	}
	if strings.HasPrefix(line, "ELSE") && isSpace(line[len("ELSE")]) {
		return strings.TrimSpace(line[len("ELSE"):]), true
	}
	return "", false
}

func (r *v2Rule) elseLine(line, rest string, lineNo int) error {
	isElse := rest == ""
	var groups []ConditionGroup
	if !isElse {
		kw, expr, ok := matchConditionKeyword(rest)
		if !ok || kw != "IF" {
			return r.err(lineNo, CodeSyntax, fmt.Sprintf("Unknown syntax after ELSE: %q", rest),
				"write ELSE IF <condition>, or ELSE alone")
		}
		col0 := r.f.indent(lineNo) + len(line) - len(expr)
		var err error
		if groups, err = r.expr(expr, lineNo, col0); err != nil {
			return err
		}
	}
	return r.openBranch(lineNo, isElse, groups)
}

func (r *v2Rule) openBranch(lineNo int, isElse bool, groups []ConditionGroup) error {
	cur := r.cur
	switch {
	case cur.isElse:
		return r.err(lineNo, CodeBranchAfterElse, "a branch after ELSE",
			"ELSE is the last branch; put ELSE IF branches above it")
	case len(cur.groups) == 0 && !cur.havePending:
		return r.err(lineNo, CodeElseWithoutIf, "ELSE without a condition above it",
			"write IF <condition> first")
	case len(r.branches) >= MaxBranchesPerRule:
		return r.err(lineNo, CodeBranchTooMany,
			fmt.Sprintf("a rule has more than %d branches", MaxBranchesPerRule),
			"use a map for a long table, or split the rule")
	}
	if err := r.flush(lineNo); err != nil {
		return err
	}
	nb := &v2Branch{ref: BranchRef{N: len(r.branches) + 1, Line: lineNo}, isElse: isElse}
	nb.pending, nb.havePending = groups, !isElse
	r.branches = append(r.branches, nb)
	r.cur = nb
	return nil
}

func (r *v2Rule) end(lineNo int) error {
	if len(r.cur.groups) == 0 && !r.cur.havePending && !r.cur.isElse {
		return r.err(lineNo, CodeElseWithoutIf, "END without an IF above it", "write IF <condition> first")
	}
	r.ended = true
	return r.flush(lineNo)
}

func (r *v2Rule) directive(line string, i *int) error {
	lineNo := *i
	if f := strings.Fields(line); len(f) > 0 {
		if _, isDec := decisionName(f[0]); isDec {
			return r.decisionLine(f, lineNo)
		}
	}
	for _, key := range [...]string{"MESSAGE", "PROMPT", "SUBSTITUTE"} {
		if v, ok := matchQuotedDirective(line, key); ok {
			return r.setText(key, unescapeValue(v), lineNo)
		}
	}
	ok, err := r.header(line, i)
	if err != nil {
		return err
	}
	if !ok {
		return r.err(lineNo, CodeSyntax, fmt.Sprintf("Unknown syntax: %q", line),
			"check the spelling of the keyword; see RULE_SYNTAX.md for the version 2 grammar")
	}
	return nil
}

func (r *v2Rule) dupDirective(lineNo int, name string) error {
	return r.err(lineNo, CodeDuplicateDirective,
		fmt.Sprintf("%s appears twice in branch %d", name, r.cur.ref.N),
		"keep one in each branch; a branch ends at ELSE IF, ELSE or END")
}

func (r *v2Rule) decisionLine(f []string, lineNo int) error {
	b := r.cur
	tgt := "any"
	if len(f) > 2 {
		return r.err(lineNo, CodeSyntax, fmt.Sprintf("Unknown syntax: %q", strings.Join(f, " ")),
			"a decision line is: DECISION [target]")
	}
	if len(f) == 2 {
		tgt = f[1]
	}
	if !isValidTarget(tgt) {
		return r.err(lineNo, CodeSyntax, fmt.Sprintf("Invalid target: %q", tgt),
			"use execution, read, write, edit, search, agent, network or any")
	}
	if b.haveDec {
		return r.dupDirective(lineNo, "a decision line")
	}
	b.ref.Decision, _ = decisionName(f[0])
	b.ref.Target, b.haveDec = tgt, true
	return nil
}

func (r *v2Rule) setText(key, val string, lineNo int) error {
	b := r.cur
	var have *bool
	var dst *string
	switch key {
	case "MESSAGE":
		have, dst = &b.haveMsg, &b.ref.Message
	case "PROMPT":
		have, dst = &b.havePrompt, &b.ref.Prompt
	default:
		have, dst = &b.haveSub, &b.ref.Substitute
	}
	if *have {
		return r.dupDirective(lineNo, key)
	}
	*have, *dst = true, val
	return nil
}

func (r *v2Rule) header(line string, i *int) (bool, error) {
	word, _, _ := strings.Cut(line, " ")
	word, _, _ = strings.Cut(word, "\t")
	switch word {
	case "enabled", "AMBIENT", "priority":
		return r.flagHeader(word, line), nil
	case "severity":
		return r.severity(line, *i)
	case "RUN", "WEBHOOK", "CONTEXT":
		return r.quotedHeader(word, line, *i)
	case "CATEGORY", "TAGS":
		return r.listHeader(word, line, *i)
	case "EXCEPTION":
		return r.exception(line, i)
	}
	return false, nil
}

func (r *v2Rule) flagHeader(word, line string) bool {
	switch word {
	case "enabled":
		v, ok := matchEnabled(line)
		if ok {
			r.rule.Enabled = v
		}
		return ok
	case "AMBIENT":
		r.rule.Ambient = r.rule.Ambient || line == "AMBIENT"
		return line == "AMBIENT"
	}
	p, ok := matchPriority(line)
	if ok {
		r.rule.Priority = p
	}
	return ok
}

func (r *v2Rule) severity(line string, lineNo int) (bool, error) {
	sev, ok := matchKeyValueLower(line, "severity")
	if !ok {
		return false, nil
	}
	if !isValidSeverity(sev) {
		return false, r.err(lineNo, CodeSyntax, fmt.Sprintf("Invalid severity: %q", sev),
			"use error, warning or info")
	}
	r.rule.Severity = sev
	return true, nil
}

func (r *v2Rule) quotedHeader(key, line string, lineNo int) (bool, error) {
	v, ok := matchQuotedDirective(line, key)
	if !ok {
		return false, nil
	}
	val := unescapeValue(v)
	if val == "" {
		return false, r.err(lineNo, CodeSyntax, fmt.Sprintf("Rule %q has empty %s value", r.rule.ID, key), "give it a value")
	}
	switch key {
	case "RUN":
		r.rule.Run = val
	case "WEBHOOK":
		r.rule.Webhook = val
	default:
		r.rule.Context = val
	}
	return true, nil
}

func (r *v2Rule) listHeader(key, line string, lineNo int) (bool, error) {
	if key == "CATEGORY" {
		cat, ok := matchCategory(line)
		if !ok {
			return false, nil
		}
		if r.f.strict && !isStrictRuleCategory(cat) {
			return false, r.err(lineNo, CodeSyntax, fmt.Sprintf("Rule %q has invalid CATEGORY %q", r.rule.ID, cat),
				"use one of the categories that RULE_SYNTAX.md lists")
		}
		r.rule.Category = cat
		return true, nil
	}
	tags, ok := matchTags(line)
	if !ok {
		return false, nil
	}
	for _, tag := range tags {
		if !tagValid(tag) {
			return false, r.err(lineNo, CodeSyntax, fmt.Sprintf("Rule %q has invalid TAG %q", r.rule.ID, tag),
				"use letters, digits, and . _ : - only")
		}
	}
	if len(tags) > 0 {
		r.rule.Tags = tags
	}
	return true, nil
}

func (r *v2Rule) exception(line string, i *int) (bool, error) {
	id, ok := matchExceptionOpen(line)
	if !ok {
		return false, nil
	}
	var next int
	var err error
	if r.f.strict {
		next, err = parseExceptionBlockStrict(r.f.lines, *i, id, r.f.file, r.f.budget)
	} else {
		next, err = skipExceptionBlock(r.f.lines, *i, r.f.file)
	}
	*i = next
	return err == nil, err
}
