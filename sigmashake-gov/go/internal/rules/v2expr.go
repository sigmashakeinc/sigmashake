package rules

import "fmt"

func dataOperatorTag(op string) (int, bool) {
	switch op {
	case OpNameIn:
		return 17, true
	case OpNameHostIn:
		return 18, true
	case OpNameUnder:
		return 19, true
	case OpNameMap:
		return 20, true
	}
	return 0, false
}

func isDataOperator(op string) bool {
	_, ok := dataOperatorTag(op)
	return ok
}

func dataKindFor(op string) string {
	switch op {
	case OpNameIn:
		return DataKindSet
	case OpNameHostIn:
		return DataKindDomains
	case OpNameUnder:
		return DataKindPrefixes
	}
	return DataKindMap
}

func (p *condExprParser) consumeDataOperator() (string, bool) {
	if p.v2 == nil {
		return "", false
	}
	for _, op := range [...]string{OpNameHostIn, OpNameIn, OpNameUnder, OpNameMap} {
		if p.consumeKeyword(op) {
			return op, true
		}
	}
	return "", false
}

func (p *condExprParser) parseDataTail(field string, negate bool, op string) (Condition, error) {
	decl, err := p.readDataName(op)
	if err != nil {
		return Condition{}, err
	}
	if op == OpNameMap {
		return p.parseMapTail(field, negate, decl)
	}
	tag, _ := dataOperatorTag(op)
	p.skipWhitespace()
	if p.peek() == '#' {
		p.pos = len(p.source)
	}
	return Condition{Field: field, Operator: op, OpTag: tag, Value: "@" + decl.Name, Negate: negate, Data: decl}, nil
}

func (p *condExprParser) parseMapTail(field string, negate bool, decl *DataRef) (Condition, error) {
	p.skipWhitespace()
	inner, err := p.readOperator()
	if err != nil {
		return Condition{}, err
	}
	if _, owned := ownedOperatorTag(inner); isDataOperator(inner) || owned {
		return Condition{}, p.failCode(CodeMapOperatorInvalid,
			fmt.Sprintf("MAP cannot be followed by %s", inner),
			"use a content operator such as EQUALS, STARTS_WITH, CONTAINS or REGEX")
	}
	c, err := p.parseValueTail(field, negate, inner)
	if err != nil {
		return Condition{}, err
	}
	d := *decl
	d.Op = c.Operator
	tag, _ := dataOperatorTag(OpNameMap)
	c.Operator, c.OpTag, c.Data = OpNameMap, tag, &d
	return c, nil
}

func (p *condExprParser) readDataName(op string) (*DataRef, error) {
	p.skipWhitespace()
	if p.peek() != '@' {
		return nil, p.failCode(CodeSyntax, fmt.Sprintf("%s needs a data name that starts with @", op),
			fmt.Sprintf("write: field %s @name", op))
	}
	p.pos++
	start := p.pos
	for p.pos < len(p.source) && isDataNameChar(p.source[p.pos]) {
		p.pos++
	}
	name := p.source[start:p.pos]
	if p.pos < len(p.source) && !isDataNameEnd(p.source[p.pos]) {
		return nil, p.failCode(CodeDataBadName, fmt.Sprintf("invalid data name after @: %q", p.source[start:]),
			"a name has lowercase letters, digits and _ only, and starts with a letter")
	}
	decl, ok := p.v2.scope[name]
	if !ok {
		return nil, p.failCode(CodeDataUnknownName, fmt.Sprintf("unknown data name @%s", name),
			fmt.Sprintf("declare it above the rule, for example: %s %s { \"entry\" }", dataKindFor(op), nameOrExample(name)))
	}
	if want := dataKindFor(op); decl.Kind != want {
		return nil, p.failCode(CodeDataKindMismatch,
			fmt.Sprintf("%s needs a %s block, but @%s is a %s block", op, want, name, decl.Kind),
			fmt.Sprintf("declare %s as: %s %s { ... }", name, want, name))
	}
	return decl, nil
}

func nameOrExample(name string) string {
	if name == "" {
		return "my_data"
	}
	return name
}

func isDataNameChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_'
}

func isDataNameEnd(c byte) bool {
	return isSpace(c) || c == ')' || c == '#'
}
