package rules

import (
	"fmt"
	"strings"
)

type condExprParser struct {
	source string
	file   string
	line   int
	pos    int
	depth  int
	budget *strictParseBudget
	v2     *v2Ctx
}

type v2Ctx struct {
	scope  dataScope
	col0   int
	ruleID string
}

func parseConditionExpression(conditionText, file string, line int) ([]ConditionGroup, error) {
	return parseConditionExpressionWithBudget(conditionText, file, line, nil)
}

func parseConditionExpressionWithBudget(conditionText, file string, line int, budget *strictParseBudget) ([]ConditionGroup, error) {
	p := &condExprParser{source: conditionText, file: file, line: line, budget: budget}
	return p.parseAll()
}

func (p *condExprParser) parseAll() ([]ConditionGroup, error) {
	groups, err := p.parseOrExpression()
	if err != nil {
		return nil, err
	}
	p.skipWhitespace()
	if p.peek() == '#' {
		p.pos = len(p.source)
	}
	p.skipWhitespace()
	if p.pos < len(p.source) {
		return nil, p.fail(fmt.Sprintf("Unexpected trailing input: %q", p.source[p.pos:]))
	}
	out := make([]ConditionGroup, 0, len(groups))
	for _, conds := range groups {
		out = append(out, ConditionGroup{Conditions: conds})
	}
	return out, nil
}

func (p *condExprParser) parseOrExpression() ([][]Condition, error) {
	groups, err := p.parseAndExpression()
	if err != nil {
		return nil, err
	}
	for {
		p.skipWhitespace()
		if !p.consumeKeyword("OR") {
			break
		}
		right, err := p.parseAndExpression()
		if err != nil {
			return nil, err
		}
		if err := p.budget.reserve(len(right), 0, p.file, p.line); err != nil {
			return nil, err
		}
		groups = append(groups, right...)
	}
	return groups, nil
}

func (p *condExprParser) parseAndExpression() ([][]Condition, error) {
	groups, err := p.parsePrimaryExpression()
	if err != nil {
		return nil, err
	}
	for {
		p.skipWhitespace()
		if !p.consumeKeyword("AND") {
			break
		}
		right, err := p.parsePrimaryExpression()
		if err != nil {
			return nil, err
		}
		groups, err = p.crossProductConds(groups, right)
		if err != nil {
			return nil, err
		}
	}
	return groups, nil
}

func (p *condExprParser) parsePrimaryExpression() ([][]Condition, error) {
	p.skipWhitespace()
	if p.peek() == '(' {
		if p.depth >= p.depthLimit() {
			return nil, p.tooDeep()
		}
		p.pos++
		p.depth++
		groups, err := p.parseOrExpression()
		if err != nil {
			return nil, err
		}
		p.depth--
		p.skipWhitespace()
		if p.peek() != ')' {
			return nil, p.fail("Unclosed \"(\" in condition expression")
		}
		p.pos++
		return groups, nil
	}
	atom, err := p.parseConditionAtom()
	if err != nil {
		return nil, err
	}
	if err := p.budget.reserve(1, 1, p.file, p.line); err != nil {
		return nil, err
	}
	return [][]Condition{{atom}}, nil
}

func (p *condExprParser) parseConditionAtom() (Condition, error) {
	field, negate, err := p.parseAtomHead()
	if err != nil {
		return Condition{}, err
	}
	p.skipWhitespace()
	operatorToken, err := p.readOperator()
	if err != nil {
		return Condition{}, err
	}
	if isDataOperator(operatorToken) {
		return p.parseDataTail(field, negate, operatorToken)
	}
	return p.parseValueTail(field, negate, operatorToken)
}

func (p *condExprParser) parseAtomHead() (string, bool, error) {
	p.skipWhitespace()
	prefixNot := p.consumeKeyword("NOT")
	if prefixNot {
		p.skipWhitespace()
	}

	field, err := p.parseConditionAtomField()
	if err != nil {
		return "", false, err
	}

	p.skipWhitespace()
	suffixNot := p.consumeKeyword("NOT")
	if prefixNot && suffixNot {
		return "", false, p.fail(fmt.Sprintf("Invalid condition: duplicate NOT for field %q", field))
	}
	return field, prefixNot || suffixNot, nil
}

func (p *condExprParser) parseValueTail(field string, negate bool, operatorToken string) (Condition, error) {
	operator, tag, err := p.canonicalOperator(operatorToken)
	if err != nil {
		return Condition{}, err
	}

	value, err := p.parseConditionAtomValue()
	if err != nil {
		return Condition{}, err
	}

	return Condition{
		Field:    field,
		Operator: operator,
		OpTag:    tag,
		Value:    value,
		Negate:   negate,
	}, nil
}

func (p *condExprParser) parseConditionAtomField() (string, error) {
	field, err := p.readIdentifier()
	if err != nil {
		return "", err
	}
	if !isField(field) {
		return "", p.fail(fmt.Sprintf("Invalid field: %q", field))
	}
	return field, nil
}

func (p *condExprParser) canonicalOperator(operatorToken string) (string, int, error) {
	operator := operatorToken
	if operator == "MATCHES" {
		operator = "REGEX"
	}
	tag, ok := operatorTag(operator)
	if !ok {
		return "", 0, p.fail(fmt.Sprintf("Invalid operator: %q", operatorToken))
	}
	return operator, tag, nil
}

func (p *condExprParser) parseConditionAtomValue() (string, error) {
	p.skipWhitespace()
	value, err := p.readQuotedValue()
	if err != nil {
		return "", err
	}
	p.skipWhitespace()
	if p.peek() == '#' {
		p.pos = len(p.source)
	}
	return value, nil
}

func (p *condExprParser) crossProductConds(left, right [][]Condition) ([][]Condition, error) {
	if p.budget != nil {
		leftConditions, leftOK := strictRawConditionCount(left)
		rightConditions, rightOK := strictRawConditionCount(right)
		groups, conditions, shapeOK := strictProductShape(
			len(left), leftConditions, len(right), rightConditions,
		)
		if !leftOK || !rightOK || !shapeOK {
			return nil, &ParseLimitError{
				File: p.file,
				Line: p.line,
				Msg:  "strict condition expansion exceeds its allocation budget",
			}
		}
		if err := p.budget.reserve(groups, conditions, p.file, p.line); err != nil {
			return nil, err
		}
	}
	product := make([][]Condition, 0, len(left)*len(right))
	for _, a := range left {
		for _, b := range right {
			merged := make([]Condition, 0, len(a)+len(b))
			merged = append(merged, a...)
			merged = append(merged, b...)
			product = append(product, merged)
		}
	}
	return product, nil
}

func (p *condExprParser) readIdentifier() (string, error) {
	start := p.pos
	for p.pos < len(p.source) {
		if !isIdentByte(p.source[p.pos]) {
			break
		}
		p.pos++
	}
	if p.pos == start {
		return "", p.fail(fmt.Sprintf(
			"Invalid condition: %q. Expected: field [NOT] operator \"value\"",
			strings.TrimSpace(p.source)))
	}
	return p.source[start:p.pos], nil
}

func isIdentByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
		(c >= '0' && c <= '9') || c == '_' || c == '.'
}

func (p *condExprParser) readOperator() (string, error) {
	if op, ok := p.consumeDataOperator(); ok {
		return op, nil
	}
	operators := []string{
		"LINE_CONTAINS",
		"LINE_REGEX",
		"LENGTH_GT",
		"LENGTH_LT",
		"TOKENS_GT",
		"TOKENS_LT",
		"THREAT_MATCH_ASK",
		"THREAT_MATCH",
		"OWNED_EGRESS_PIPE_SHELL",
		"OWNED_EGRESS",
		"STARTS_WITH",
		"ENDS_WITH",
		"CONTAINS",
		"MATCHES",
		"REGEX",
		"EQUALS",
		"WORD",
		"GLOB",
	}
	for _, op := range operators {
		if p.consumeKeyword(op) {
			return op, nil
		}
	}
	return "", p.fail(fmt.Sprintf(
		"Invalid condition: %q. Expected: field [NOT] operator \"value\"",
		strings.TrimSpace(p.source)))
}

func (p *condExprParser) readQuotedValue() (string, error) {
	if p.peek() != '"' {
		return "", p.fail(fmt.Sprintf(
			"Invalid condition: %q. Expected: field [NOT] operator \"value\"",
			strings.TrimSpace(p.source)))
	}
	p.pos++
	start := p.pos

	for p.pos < len(p.source) {
		if p.source[p.pos] != '"' {
			p.pos++
			continue
		}
		if p.isEscapedQuote(p.pos) {
			p.pos++
			continue
		}

		remainder := strings.TrimLeft(p.source[p.pos+1:], " \t\n\r\v\f")
		if remainder == "" ||
			strings.HasPrefix(remainder, "#") ||
			strings.HasPrefix(remainder, ")") ||
			startsWithBooleanKeyword(remainder) {
			value := p.source[start:p.pos]
			p.pos++
			return unescapeValue(value), nil
		}
		p.pos++
	}

	return "", p.fail(fmt.Sprintf(
		"Invalid condition: %q. Expected: field [NOT] operator \"value\"",
		strings.TrimSpace(p.source)))
}

func startsWithBooleanKeyword(s string) bool {
	for _, kw := range []string{"AND", "OR"} {
		if strings.HasPrefix(s, kw) {
			if len(s) == len(kw) {
				return true
			}
			if isSpace(s[len(kw)]) {
				return true
			}
		}
	}
	return false
}

func (p *condExprParser) consumeKeyword(keyword string) bool {
	if !strings.HasPrefix(p.source[p.pos:], keyword) {
		return false
	}
	nextIdx := p.pos + len(keyword)
	if nextIdx < len(p.source) {
		next := p.source[nextIdx]
		if !(isSpace(next) || next == '(' || next == ')' || next == '#') {
			return false
		}
	}
	p.pos += len(keyword)
	return true
}

func (p *condExprParser) skipWhitespace() {
	for p.pos < len(p.source) && isSpace(p.source[p.pos]) {
		p.pos++
	}
}

func (p *condExprParser) peek() byte {
	if p.pos >= len(p.source) {
		return 0
	}
	return p.source[p.pos]
}

func (p *condExprParser) isEscapedQuote(index int) bool {
	backslashes := 0
	cursor := index - 1
	for cursor >= 0 && p.source[cursor] == '\\' {
		backslashes++
		cursor--
	}
	return backslashes%2 == 1
}

func (p *condExprParser) fail(msg string) error {
	return p.failCode(CodeSyntax, msg, "")
}

func (p *condExprParser) failCode(code, msg, hint string) error {
	if p.v2 == nil {
		return newParseError(p.file, p.line, msg)
	}
	return ruleErr(p.file, p.line, p.v2.col0+p.pos+1, p.v2.ruleID, code, msg, hint)
}

func (p *condExprParser) depthLimit() int {
	if p.v2 != nil {
		return MaxV2NestingDepth
	}
	return MaxConditionNestingDepth
}

func (p *condExprParser) tooDeep() error {
	return p.failCode(CodeNestingTooDeep, fmt.Sprintf(
		"Condition expression nested too deeply (max %d levels of parentheses)", p.depthLimit()),
		"flatten the condition, or split the rule")
}
