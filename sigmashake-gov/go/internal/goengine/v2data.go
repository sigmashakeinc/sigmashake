package goengine

import (
	"crypto/sha256"
	"encoding/binary"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/ownedegress"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
)

const (
	OpIn     = 17
	OpHostIn = 18
	OpUnder  = 19
	OpMap    = 20
)

func dataOpNameToInt(name string) uint8 {
	switch name {
	case rules.OpNameIn:
		return OpIn
	case rules.OpNameHostIn:
		return OpHostIn
	case rules.OpNameUnder:
		return OpUnder
	case rules.OpNameMap:
		return OpMap
	}
	return ownedOpNameToInt(name)
}

type compiledData struct {
	entries map[string]struct{}
	pairs   map[string]string
}

type dataInterner map[[sha256.Size]byte]*compiledData

func (in dataInterner) compile(d *rules.DataRef) *compiledData {
	key := dataKey(d)
	if c, ok := in[key]; ok {
		return c
	}
	c := &compiledData{}
	if d.Kind == rules.DataKindMap {
		c.pairs = make(map[string]string, len(d.Pairs))
		for _, p := range d.Pairs {
			c.pairs[p.K] = p.V
		}
	} else {
		c.entries = make(map[string]struct{}, len(d.Entries))
		for _, e := range d.Entries {
			c.entries[e] = struct{}{}
		}
	}
	in[key] = c
	return c
}

func dataKey(d *rules.DataRef) [sha256.Size]byte {
	h := sha256.New()
	put := func(s string) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(s)))
		h.Write(n[:])
		h.Write([]byte(s))
	}
	put(d.Kind)
	for _, e := range d.Entries {
		put(e)
	}
	put("|")
	for _, p := range d.Pairs {
		put(p.K)
		put(p.V)
	}
	var out [sha256.Size]byte
	h.Sum(out[:0])
	return out
}

func matchIndexCondition(c *IndexCondition, fieldVal string, cache RegexCache) (MatchResult, uint64) {
	if c.Data == nil {
		return MatchCondition(c.Operator, fieldVal, c.Value, c.Negate, cache)
	}
	return matchDataCondition(c, fieldVal, cache)
}

func matchDataCondition(c *IndexCondition, fieldVal string, cache RegexCache) (MatchResult, uint64) {
	if c.Operator == OpMap {
		return MatchCondition(c.Inner, c.Data.pairs[fieldVal], c.Value, c.Negate, cache)
	}
	var hit bool
	switch c.Operator {
	case OpIn:
		_, hit = c.Data.entries[fieldVal]
	case OpHostIn:
		var unreadable bool
		if hit, unreadable = c.Data.hostIn(fieldVal); unreadable {
			return MatchFalse, 1
		}
	case OpUnder:
		hit = c.Data.under(fieldVal)
	}
	return boolResult(hit != c.Negate), 0
}

func (d *compiledData) under(p string) bool {
	if p == "" {
		return false
	}
	p = rules.CleanPathPrefix(p)
	for {
		if _, ok := d.entries[p]; ok {
			return true
		}
		i := strings.LastIndexByte(p, '/')
		if i <= 0 {
			return false
		}
		p = p[:i]
	}
}

func (d *compiledData) domainMatch(host string) bool {
	for {
		if _, ok := d.entries[host]; ok {
			return true
		}
		i := strings.IndexByte(host, '.')
		if i < 0 {
			return false
		}
		host = host[i+1:]
	}
}

func (d *compiledData) hostIn(s string) (hit, unreadable bool) {
	found, allIn := false, true
	var qp quoteParity
	for from := 0; from < len(s); {
		k := strings.Index(s[from:], "://")
		if k < 0 {
			break
		}
		k += from
		host, end, ok := urlHostAt(s, k, &qp)
		if !ok {
			return false, true
		}
		found = true
		allIn = allIn && d.domainMatch(host)
		from = end
	}
	return found && allIn, false
}

func urlHostAt(s string, k int, qp *quoteParity) (host string, end int, ok bool) {
	j := k
	for j > 0 && isSchemeByte(s[j-1]) {
		j--
	}
	if j == k || !isASCIILetter(s[j]) {
		return "", 0, false
	}
	a := k + 3
	e := a
	for e < len(s) && isAuthorityByte(s[e]) {
		e++
	}
	if !authorityEndOK(s, j, e, qp) {
		return "", 0, false
	}
	host, ok = hostOfAuthority(s[a:e])
	return host, e, ok
}

func hostOfAuthority(auth string) (string, bool) {
	if i := strings.IndexByte(auth, ':'); i >= 0 {
		if !ownedegress.IsPort(auth[i+1:]) {
			return "", false
		}
		auth = auth[:i]
	}
	host := strings.TrimSuffix(strings.ToLower(auth), ".")
	return host, ownedegress.ValidHost(host) && !ownedegress.NumericLastLabel(host)
}

func authorityEndOK(s string, j, e int, qp *quoteParity) bool {
	if e >= len(s) {
		return !qp.inside(s, j, '"') && !qp.inside(s, j, '\'')
	}
	switch c := s[e]; c {
	case '/', '?', '#', ' ', '\t', '\n', '\r', ')', ';', '|', '&', '<', '>':
		return true
	case '"', '\'':
		return qp.inside(s, j, c) && quoteBoundary(s, e+1)
	}
	return false
}

type quoteParity struct{ pos, dq, sq int }

func (qp *quoteParity) inside(s string, j int, q byte) bool {
	for ; qp.pos < j; qp.pos++ {
		switch s[qp.pos] {
		case '"':
			qp.dq++
		case '\'':
			qp.sq++
		}
	}
	if q == '"' {
		return qp.dq%2 == 1
	}
	return qp.sq%2 == 1
}

func quoteBoundary(s string, i int) bool {
	if i >= len(s) {
		return true
	}
	switch s[i] {
	case ' ', '\t', '\n', '\r', ';', '|', '&', ')', '<', '>':
		return true
	}
	return false
}

func isSchemeByte(c byte) bool {
	return isASCIILetter(c) || (c >= '0' && c <= '9') || c == '+' || c == '-' || c == '.'
}

func isASCIILetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isAuthorityByte(c byte) bool {
	return isASCIILetter(c) || (c >= '0' && c <= '9') || c == '.' || c == '-' || c == ':'
}
