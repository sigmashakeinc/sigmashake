package goengine

import "strings"

const (
	progSeps       = ";&|({\n`"
	progWordDelims = " \t\r\n;&|(){`<>"
	maxProgDepth   = 64
)

type progCtx struct {
	s      string
	built  bool
	wstart []int32
	asg    []int32
	bad    []bool
	memo   []int8
}

func (p *progCtx) start(i int) bool {
	j := skipBlanksBack(p.s, openingQuoteBefore(p.s, i))
	if j < 0 || strings.IndexByte(progSeps, p.s[j]) >= 0 {
		return true
	}
	return p.chain(j, 0)
}

func (p *progCtx) chain(j, depth int) bool {
	p.build()
	if m := p.memo[j]; m != 0 {
		return m == 1
	}
	if depth >= maxProgDepth {
		return false
	}
	r := p.chainStep(j, depth)
	p.memo[j] = 2
	if r {
		p.memo[j] = 1
	}
	return r
}

func (p *progCtx) chainStep(j, depth int) bool {
	if p.asg[j] < 0 {
		return false
	}
	q := skipBlanksBack(p.s, int(p.wstart[j])-1)
	switch {
	case q < 0:
		return true
	case strings.IndexByte(progSeps, p.s[q]) >= 0:
		return p.realSep(q, depth)
	}
	return p.chain(q, depth+1)
}

func (p *progCtx) realSep(q, depth int) bool {
	if p.bad[q] {
		return false
	}
	return p.s[q] != '{' || p.braceWord(q, depth)
}

func (p *progCtx) braceWord(q, depth int) bool {
	s := p.s
	if (q > 0 && !isBlank(s[q-1])) || q+1 >= len(s) || !isBlank(s[q+1]) {
		return false
	}
	j := skipBlanksBack(s, q-1)
	if j < 0 || strings.IndexByte(progSeps, s[j]) >= 0 {
		return true
	}
	return p.chain(j, depth+1)
}

func isBlank(b byte) bool { return b == ' ' || b == '\t' }

func (p *progCtx) build() {
	if p.built {
		return
	}
	p.built = true
	n := len(p.s)
	p.wstart = make([]int32, n)
	p.asg = make([]int32, n)
	p.memo = make([]int8, n)
	p.bad = make([]bool, n)
	p.buildWords()
	p.buildTrust()
}

func (p *progCtx) buildWords() {
	s := p.s
	ws, eq := 0, -1
	valid := false
	for k := 0; k < len(s); k++ {
		if strings.IndexByte(progWordDelims, s[k]) >= 0 {
			p.wstart[k], p.asg[k] = int32(k), -1
			ws, eq, valid = k+1, -1, false
			continue
		}
		p.wstart[k] = int32(ws)
		if eq < 0 && s[k] == '=' {
			eq = k
			valid = k > ws && isShellName(s[ws:k])
		}
		p.asg[k] = -1
		if valid {
			p.asg[k] = int32(eq)
		}
	}
}

func (p *progCtx) buildTrust() {
	var q byte
	esc, murky := false, false
	for k := 0; k < len(p.s); k++ {
		if esc {
			p.bad[k], esc = true, false
			continue
		}
		p.bad[k] = q != 0 || murky
		q, esc, murky = trustStep(p.s, k, q, murky)
	}
}

func trustStep(s string, k int, q byte, murky bool) (byte, bool, bool) {
	switch q {
	case '\'':
		if s[k] == '\'' {
			q = 0
		}
		return q, false, murky
	case '"':
		return trustDouble(s, k, murky)
	}
	return trustPlain(s, k, murky)
}

func trustDouble(s string, k int, murky bool) (byte, bool, bool) {
	switch c := s[k]; {
	case c == '"':
		return 0, false, murky
	case c == '\\':
		return '"', true, murky
	case c == '`' || strings.HasPrefix(s[k:], "$(") || strings.HasPrefix(s[k:], "${"):
		return '"', false, true
	}
	return '"', false, murky
}

func trustPlain(s string, k int, murky bool) (byte, bool, bool) {
	switch c := s[k]; {
	case c == '\\':
		return 0, true, murky
	case c == '\'' || c == '"':
		return c, false, murky
	case c == '#' || strings.HasPrefix(s[k:], "$'") || strings.HasPrefix(s[k:], "<<"):
		return 0, false, true
	}
	return 0, false, murky
}
