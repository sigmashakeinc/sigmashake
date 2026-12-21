package server

import (
	"fmt"
	"strings"
)

type hpFacts uint8

const (
	hpFactC hpFacts = 1 << iota
	hpFactR
	hpFactM
	hpFactE
	hpFactA
	hpFactS
)

var hpFactByName = map[string]hpFacts{
	"C": hpFactC, "R": hpFactR, "M": hpFactM, "E": hpFactE, "A": hpFactA, "S": hpFactS,
}

var hpFactOrder = []struct {
	name string
	bit  hpFacts
}{
	{"C", hpFactC}, {"R", hpFactR}, {"M", hpFactM}, {"E", hpFactE}, {"A", hpFactA}, {"S", hpFactS},
}

func (f hpFacts) String() string {
	var parts []string
	for _, o := range hpFactOrder {
		if f&o.bit != 0 {
			parts = append(parts, o.name)
		}
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ",")
}

type hpExpr struct {
	op   byte
	fact hpFacts
	l, r *hpExpr
}

func (e *hpExpr) eval(have hpFacts) bool {
	switch e.op {
	case 'F':
		return have&e.fact != 0
	case '&':
		return e.l.eval(have) && e.r.eval(have)
	case '|':
		return e.l.eval(have) || e.r.eval(have)
	}
	return false
}

func (e *hpExpr) vars() hpFacts {
	switch e.op {
	case 'F':
		return e.fact
	default:
		return e.l.vars() | e.r.vars()
	}
}

func (e *hpExpr) missing(have hpFacts) hpFacts { return e.vars() &^ have }

func hpParseExpr(src string) (*hpExpr, error) {
	spaced := strings.NewReplacer("(", " ( ", ")", " ) ").Replace(src)
	toks := strings.Fields(spaced)
	p := &hpExprParser{toks: toks}
	e, err := p.parseOr()
	if err != nil {
		return nil, err
	}
	if p.pos != len(p.toks) {
		return nil, fmt.Errorf("unexpected token %q in %q", p.toks[p.pos], src)
	}
	return e, nil
}

type hpExprParser struct {
	toks []string
	pos  int
}

func (p *hpExprParser) peek() string {
	if p.pos < len(p.toks) {
		return p.toks[p.pos]
	}
	return ""
}

func (p *hpExprParser) parseOr() (*hpExpr, error) {
	left, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.peek() == "OR" {
		p.pos++
		right, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		left = &hpExpr{op: '|', l: left, r: right}
	}
	return left, nil
}

func (p *hpExprParser) parseAnd() (*hpExpr, error) {
	left, err := p.parseAtom()
	if err != nil {
		return nil, err
	}
	for p.peek() == "AND" {
		p.pos++
		right, err := p.parseAtom()
		if err != nil {
			return nil, err
		}
		left = &hpExpr{op: '&', l: left, r: right}
	}
	return left, nil
}

func (p *hpExprParser) parseAtom() (*hpExpr, error) {
	tok := p.peek()
	switch tok {
	case "":
		return nil, fmt.Errorf("unexpected end of form")
	case "(":
		p.pos++
		e, err := p.parseOr()
		if err != nil {
			return nil, err
		}
		if p.peek() != ")" {
			return nil, fmt.Errorf("missing closing bracket")
		}
		p.pos++
		return e, nil
	}
	bit, ok := hpFactByName[tok]
	if !ok {
		return nil, fmt.Errorf("unknown fact %q", tok)
	}
	p.pos++
	return &hpExpr{op: 'F', fact: bit}, nil
}
