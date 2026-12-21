package rules

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

func operatorTag(op string) (int, bool) {
	switch op {
	case "CONTAINS":
		return 0, true
	case "GLOB":
		return 1, true
	case "REGEX":
		return 2, true
	case "STARTS_WITH":
		return 3, true
	case "ENDS_WITH":
		return 4, true
	case "EQUALS":
		return 5, true
	case "WORD":
		return 6, true
	}
	return operatorTagLine(op)
}

func operatorTagLine(op string) (int, bool) {
	switch op {
	case "LINE_CONTAINS":
		return 7, true
	case "LINE_REGEX":
		return 8, true
	case "LENGTH_GT":
		return 9, true
	case "LENGTH_LT":
		return 10, true
	case "TOKENS_GT":
		return 11, true
	case "TOKENS_LT":
		return 12, true
	case "THREAT_MATCH":
		return 13, true
	case "THREAT_MATCH_ASK":
		return 14, true
	}
	return ownedOperatorTag(op)
}

func isBuiltinField(s string) bool {
	switch s {
	case "command", "path", "content", "tool":
		return true
	}
	return false
}

func isValidSeverity(s string) bool {
	switch s {
	case "error", "warning", "info":
		return true
	}
	return false
}

func isValidTarget(s string) bool {
	switch s {
	case "execution", "read", "write", "edit", "search", "agent", "network", "any":
		return true
	}
	return false
}

func decisionName(dsl string) (string, bool) {
	switch dsl {
	case "DENY":
		return "block", true
	case "ALLOW":
		return "allow", true
	case "LOG":
		return "log", true
	case "SHADOW":
		return "shadow", true
	case "ASK":
		return "ask", true
	case "FORCE":
		return "force", true
	}
	return "", false
}

const MaxConditionNestingDepth = 64

func isField(s string) bool {
	if isBuiltinField(s) {
		return true
	}
	return strings.HasPrefix(s, "input.") && len(s) > len("input.")
}

type Condition struct {
	Field    string   `json:"field"`
	Operator string   `json:"operator"`
	OpTag    int      `json:"opTag"`
	Value    string   `json:"value"`
	Negate   bool     `json:"negate"`
	Data     *DataRef `json:"data,omitempty"`
}

type ConditionGroup struct {
	Conditions []Condition `json:"conditions"`
	Branch     *BranchRef  `json:"branch,omitempty"`
}

type ParsedRule struct {
	ID       string
	Priority int
	Severity string
	Decision string
	Target   string
	Groups   []ConditionGroup
	Message  string

	Prompt     string
	Substitute string
	Context    string
	Run        string
	Webhook    string
	Category   string
	Tags       []string

	Ambient bool

	Enabled bool

	SourceFile string

	StartLine int
	EndLine   int

	Branches []BranchRef
}

type ParseError struct {
	File string
	Line int
	Msg  string
}

func (e *ParseError) Error() string {
	file := e.File
	if file == "" {
		file = "<input>"
	}
	line := "?"
	if e.Line > 0 {
		line = strconv.Itoa(e.Line)
	}
	return fmt.Sprintf("%s:%s: %s", file, line, e.Msg)
}

func newParseError(file string, line int, msg string) *ParseError {
	return &ParseError{File: file, Line: line, Msg: msg}
}

func ParseRulesText(content, sourceFile string) ([]ParsedRule, error) {
	return parseRulesAny(content, sourceFile, false)
}

func ParseRulesTextStrict(content, sourceFile string) ([]ParsedRule, error) {
	return parseRulesAny(content, sourceFile, true)
}

type rulesTextParser struct {
	lines      []string
	i          int
	sourceFile string
	strict     bool
	budget     *strictParseBudget
}

type ruleBuilder struct {
	rule   ParsedRule
	groups []ConditionGroup
	have   bool
}

type directiveFn func(p *rulesTextParser, rule *ParsedRule, line string) (bool, error)

func parseRulesText(content, sourceFile string, strict bool) ([]ParsedRule, error) {
	p := &rulesTextParser{
		lines:      splitLines(content),
		sourceFile: sourceFile,
		strict:     strict,
	}
	if strict {
		p.budget = &strictParseBudget{}
	}
	if err := p.skipVersion(); err != nil {
		return nil, err
	}

	var rules []ParsedRule

	for p.i < len(p.lines) {
		line := strings.TrimSpace(p.lines[p.i])
		p.i++

		if isSkippableLine(line) {
			continue
		}

		rule, err := p.parseRuleBlock(line)
		if err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}

	return rules, nil
}

func isSkippableLine(line string) bool {
	return line == "" || strings.HasPrefix(line, "#")
}

func (p *rulesTextParser) skipVersion() error {
	for p.i < len(p.lines) {
		line := strings.TrimSpace(p.lines[p.i])
		if line == "" {
			p.i++
			continue
		}
		if v, ok := matchVersion(line); ok {
			if v != 1 {
				return newParseError(p.sourceFile, p.i+1,
					fmt.Sprintf("Unsupported DSL version %d. Supported: 1, 2", v))
			}
			p.i++
		}
		break
	}
	return nil
}

func (p *rulesTextParser) parseRuleBlock(line string) (ParsedRule, error) {
	id, ok := matchRuleOpen(line)
	if !ok {
		return ParsedRule{}, newParseError(p.sourceFile, p.i,
			fmt.Sprintf("Expected \"rule <id> {\", got: %q", line))
	}

	b := &ruleBuilder{rule: ParsedRule{
		ID:         id,
		Priority:   50,
		Severity:   "warning",
		Decision:   "log",
		Target:     "any",
		Enabled:    true,
		SourceFile: p.sourceFile,
		StartLine:  p.i,
	}}

	closed, err := p.parseRuleBody(b)
	if err != nil {
		return ParsedRule{}, err
	}

	if err := p.flushGroups(b); err != nil {
		return ParsedRule{}, err
	}
	if p.strict && !closed {
		return ParsedRule{}, newParseError(p.sourceFile, p.i,
			fmt.Sprintf("Unterminated rule %q (missing closing })", b.rule.ID))
	}
	if !closed {
		b.rule.EndLine = p.i
	}

	if err := p.validateRule(&b.rule); err != nil {
		return ParsedRule{}, err
	}
	return b.rule, nil
}

func (p *rulesTextParser) parseRuleBody(b *ruleBuilder) (bool, error) {
	for p.i < len(p.lines) {
		bodyLine := strings.TrimSpace(p.lines[p.i])
		p.i++

		if bodyLine == "}" {
			b.rule.EndLine = p.i
			return true, nil
		}
		if isSkippableLine(bodyLine) {
			continue
		}

		if kw, expr, ok := matchConditionKeyword(bodyLine); ok {
			if err := p.applyCondition(b, kw, expr); err != nil {
				return false, err
			}
			continue
		}

		if err := p.flushGroups(b); err != nil {
			return false, err
		}
		if err := p.applyDirective(&b.rule, bodyLine); err != nil {
			return false, err
		}
	}
	return false, nil
}

func (p *rulesTextParser) flushGroups(b *ruleBuilder) error {
	if !b.have {
		return nil
	}
	if err := p.budget.reserve(len(b.groups), 0, p.sourceFile, p.i); err != nil {
		return err
	}
	b.rule.Groups = append(b.rule.Groups, b.groups...)
	b.groups = nil
	b.have = false
	return nil
}

func (p *rulesTextParser) parseExpr(expr string) ([]ConditionGroup, error) {
	if p.strict {
		return parseConditionExpressionWithBudget(expr, p.sourceFile, p.i, p.budget)
	}
	return parseConditionExpression(expr, p.sourceFile, p.i)
}

func (p *rulesTextParser) applyCondition(b *ruleBuilder, kw, expr string) error {
	parsedGroups, err := p.parseExpr(expr)
	if err != nil {
		return err
	}
	switch kw {
	case "IF":
		return p.applyIf(b, parsedGroups)
	case "OR":
		return p.applyOr(b, parsedGroups)
	default:
		return p.applyAnd(b, parsedGroups)
	}
}

func (p *rulesTextParser) applyIf(b *ruleBuilder, parsedGroups []ConditionGroup) error {
	if b.have {
		if err := p.budget.reserve(len(b.groups), 0, p.sourceFile, p.i); err != nil {
			return err
		}
		b.rule.Groups = append(b.rule.Groups, b.groups...)
	}
	b.groups = parsedGroups
	b.have = true
	return nil
}

func (p *rulesTextParser) applyOr(b *ruleBuilder, parsedGroups []ConditionGroup) error {
	if !b.have {
		return newParseError(p.sourceFile, p.i,
			"OR condition must follow an IF condition")
	}
	if err := p.budget.reserve(len(parsedGroups), 0, p.sourceFile, p.i); err != nil {
		return err
	}
	b.groups = append(b.groups, parsedGroups...)
	return nil
}

func (p *rulesTextParser) applyAnd(b *ruleBuilder, parsedGroups []ConditionGroup) error {
	if !b.have {
		return newParseError(p.sourceFile, p.i,
			"AND condition must follow an IF condition")
	}
	if !p.strict {
		b.groups = crossProduct(b.groups, parsedGroups)
		return nil
	}
	groups, err := crossProductStrict(b.groups, parsedGroups, p.budget, p.sourceFile, p.i)
	b.groups = groups
	return err
}

func (p *rulesTextParser) applyDirective(rule *ParsedRule, line string) error {
	for _, h := range [...]directiveFn{
		(*rulesTextParser).directiveEnabled,
		(*rulesTextParser).directiveAmbient,
		(*rulesTextParser).directivePriority,
		(*rulesTextParser).directiveSeverity,
		(*rulesTextParser).directiveDecision,
		(*rulesTextParser).directiveQuoted,
		(*rulesTextParser).directiveCategory,
		(*rulesTextParser).directiveTags,
		(*rulesTextParser).directiveException,
	} {
		if handled, err := h(p, rule, line); handled {
			return err
		}
	}
	return newParseError(p.sourceFile, p.i,
		fmt.Sprintf("Unknown syntax: %q", line))
}

func (p *rulesTextParser) directiveEnabled(rule *ParsedRule, line string) (bool, error) {
	v, ok := matchEnabled(line)
	if !ok {
		return false, nil
	}
	rule.Enabled = v
	return true, nil
}

func (p *rulesTextParser) directiveAmbient(rule *ParsedRule, line string) (bool, error) {
	if line != "AMBIENT" {
		return false, nil
	}
	rule.Ambient = true
	return true, nil
}

func (p *rulesTextParser) directivePriority(rule *ParsedRule, line string) (bool, error) {
	n, ok := matchPriority(line)
	if !ok {
		return false, nil
	}
	rule.Priority = n
	return true, nil
}

func (p *rulesTextParser) directiveSeverity(rule *ParsedRule, line string) (bool, error) {
	sev, ok := matchKeyValueLower(line, "severity")
	if !ok {
		return false, nil
	}
	if !isValidSeverity(sev) {
		return true, newParseError(p.sourceFile, p.i,
			fmt.Sprintf("Invalid severity: %q", sev))
	}
	rule.Severity = sev
	return true, nil
}

func (p *rulesTextParser) directiveDecision(rule *ParsedRule, line string) (bool, error) {
	dec, tgt, ok := matchDecision(line)
	if !ok {
		return false, nil
	}
	if !isValidTarget(tgt) {
		return true, newParseError(p.sourceFile, p.i,
			fmt.Sprintf("Invalid target: %q", tgt))
	}
	rule.Decision, _ = decisionName(dec)
	rule.Target = tgt
	return true, nil
}

func quotedDirectiveField(rule *ParsedRule, kw string) *string {
	switch kw {
	case "MESSAGE":
		return &rule.Message
	case "PROMPT":
		return &rule.Prompt
	case "SUBSTITUTE":
		return &rule.Substitute
	case "RUN":
		return &rule.Run
	case "WEBHOOK":
		return &rule.Webhook
	}
	return &rule.Context
}

func quotedDirectiveRejectsEmpty(kw string) bool {
	switch kw {
	case "RUN", "WEBHOOK", "CONTEXT":
		return true
	}
	return false
}

func (p *rulesTextParser) directiveQuoted(rule *ParsedRule, line string) (bool, error) {
	for _, kw := range [...]string{"MESSAGE", "PROMPT", "SUBSTITUTE", "RUN", "WEBHOOK", "CONTEXT"} {
		v, ok := matchQuotedDirective(line, kw)
		if !ok {
			continue
		}
		val := unescapeValue(v)
		if val == "" && quotedDirectiveRejectsEmpty(kw) {
			return true, newParseError(p.sourceFile, p.i,
				fmt.Sprintf("Rule %q has empty %s value", rule.ID, kw))
		}
		*quotedDirectiveField(rule, kw) = val
		return true, nil
	}
	return false, nil
}

func (p *rulesTextParser) directiveCategory(rule *ParsedRule, line string) (bool, error) {
	cat, ok := matchCategory(line)
	if !ok {
		return false, nil
	}
	if p.strict && !isStrictRuleCategory(cat) {
		return true, newParseError(p.sourceFile, p.i,
			fmt.Sprintf("Rule %q has invalid CATEGORY %q", rule.ID, cat))
	}
	rule.Category = cat
	return true, nil
}

func (p *rulesTextParser) directiveTags(rule *ParsedRule, line string) (bool, error) {
	tags, ok := matchTags(line)
	if !ok {
		return false, nil
	}
	for _, tag := range tags {
		if !tagValid(tag) {
			return true, newParseError(p.sourceFile, p.i,
				fmt.Sprintf("Rule %q has invalid TAG %q — use letters, digits, and . _ : - only", rule.ID, tag))
		}
	}
	if len(tags) > 0 {
		rule.Tags = tags
	}
	return true, nil
}

func (p *rulesTextParser) directiveException(rule *ParsedRule, line string) (bool, error) {
	exceptionID, ok := matchExceptionOpen(line)
	if !ok {
		return false, nil
	}
	var ni int
	var err error
	if p.strict {
		ni, err = parseExceptionBlockStrict(p.lines, p.i, exceptionID, p.sourceFile, p.budget)
	} else {
		ni, err = skipExceptionBlock(p.lines, p.i, p.sourceFile)
	}
	if err != nil {
		return true, err
	}
	p.i = ni
	return true, nil
}

func (p *rulesTextParser) validateRule(rule *ParsedRule) error {
	if rule.Message == "" {
		return newParseError(p.sourceFile, p.i,
			fmt.Sprintf("Rule %q is missing MESSAGE", rule.ID))
	}
	if err := p.validateRuleConditions(rule); err != nil {
		return err
	}
	if rule.Decision == "ask" && rule.Prompt == "" {
		return newParseError(p.sourceFile, p.i,
			fmt.Sprintf("Rule %q with ASK decision must have PROMPT", rule.ID))
	}
	if rule.Decision == "force" && rule.Substitute == "" {
		return newParseError(p.sourceFile, p.i,
			fmt.Sprintf("Rule %q with FORCE decision must have SUBSTITUTE", rule.ID))
	}
	return nil
}

func (p *rulesTextParser) validateRuleConditions(rule *ParsedRule) error {
	if !rule.Ambient {
		if len(rule.Groups) == 0 {
			return newParseError(p.sourceFile, p.i,
				fmt.Sprintf("Rule %q has no conditions (IF/OR)", rule.ID))
		}
		return nil
	}
	if len(rule.Groups) > 0 {
		return newParseError(p.sourceFile, p.i,
			fmt.Sprintf("Ambient rule %q cannot have IF/OR conditions — ambient rules carry knowledge, they never gate a tool call", rule.ID))
	}
	if rule.Context == "" {
		return newParseError(p.sourceFile, p.i,
			fmt.Sprintf("Ambient rule %q must have a CONTEXT — that is the knowledge surfaced to the agent at session start", rule.ID))
	}
	return nil
}

func crossProduct(left, right []ConditionGroup) []ConditionGroup {
	product := make([]ConditionGroup, 0, len(left)*len(right))
	for _, a := range left {
		for _, b := range right {
			merged := make([]Condition, 0, len(a.Conditions)+len(b.Conditions))
			merged = append(merged, a.Conditions...)
			merged = append(merged, b.Conditions...)
			product = append(product, ConditionGroup{Conditions: merged})
		}
	}
	return product
}

func crossProductStrict(left, right []ConditionGroup, budget *strictParseBudget, file string, line int) ([]ConditionGroup, error) {
	leftConditions, leftOK := strictGroupConditionCount(left)
	rightConditions, rightOK := strictGroupConditionCount(right)
	groups, conditions, shapeOK := strictProductShape(
		len(left), leftConditions, len(right), rightConditions,
	)
	if !leftOK || !rightOK || !shapeOK {
		return nil, &ParseLimitError{
			File: file,
			Line: line,
			Msg:  "strict condition expansion exceeds its allocation budget",
		}
	}
	if err := budget.reserve(groups, conditions, file, line); err != nil {
		return nil, err
	}
	product := make([]ConditionGroup, 0, groups)
	for _, a := range left {
		for _, b := range right {
			merged := make([]Condition, 0, len(a.Conditions)+len(b.Conditions))
			merged = append(merged, a.Conditions...)
			merged = append(merged, b.Conditions...)
			product = append(product, ConditionGroup{Conditions: merged})
		}
	}
	return product, nil
}

func splitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Split(s, "\n")
}

func unescapeValue(s string) string {
	s = strings.ReplaceAll(s, `\"`, `"`)
	s = strings.ReplaceAll(s, `\\`, `\`)
	return s
}

func (r *ParsedRule) GroupsJSON() (string, error) {
	if len(r.Groups) == 0 {
		return "[]", nil
	}
	var sb strings.Builder
	enc := json.NewEncoder(&sb)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(dedupeData(r.Groups)); err != nil {
		return "", err
	}
	return strings.TrimRight(sb.String(), "\n"), nil
}

func MarshalStringArray(items []string) (string, error) {
	if len(items) == 0 {
		return "[]", nil
	}
	var sb strings.Builder
	enc := json.NewEncoder(&sb)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(items); err != nil {
		return "", err
	}
	return strings.TrimRight(sb.String(), "\n"), nil
}
