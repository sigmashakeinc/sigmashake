package nfaregex

import "bytes"

const (
	maxExactSet  = 16
	maxMustSet   = 16
	maxLitLen    = 32
	maxReqSets   = 2
	minLitWeight = 3
)

type elem struct{ a, b byte }

type litSeq []elem

type litInfo struct {
	exactOK bool
	exact   []litSeq
	must    [][]litSeq
}

func litByte(c byte) litInfo {
	return litInfo{exactOK: true, exact: []litSeq{{elem{c, c}}}}
}

func litClassInfo(ranges []charRange, negate bool) litInfo {
	if negate {
		return litInfo{}
	}
	members, n, ok := classMembers(ranges)
	if !ok {
		return litInfo{}
	}
	switch n {
	case 1:
		return litByte(members[0])
	case 2:
		return litInfo{exactOK: true, exact: []litSeq{{elem{members[0], members[1]}}}}
	}
	return litInfo{}
}

func classMembers(ranges []charRange) (members [2]byte, n int, ok bool) {
	for _, r := range ranges {
		if r.hi < r.lo {
			continue
		}
		for c := int(r.lo); c <= int(r.hi); c++ {
			if containsByte(members[:n], byte(c)) {
				continue
			}
			if n == 2 {
				return members, n, false
			}
			members[n] = byte(c)
			n++
		}
	}
	return members, n, true
}

func containsByte(list []byte, c byte) bool {
	for _, m := range list {
		if m == c {
			return true
		}
	}
	return false
}

func (x litInfo) candidates() [][]litSeq {
	if !x.exactOK {
		return x.must
	}
	out := make([][]litSeq, 0, len(x.must)+3)
	out = append(out, x.must...)
	return addSetCands(out, x.exact)
}

func elemWithin(x, y elem) bool {
	return (x.a == y.a || x.a == y.b) && (x.b == y.a || x.b == y.b)
}

func seqImplies(b, a litSeq) bool {
	for o := 0; o+len(a) <= len(b); o++ {
		ok := true
		for i := range a {
			if !elemWithin(b[o+i], a[i]) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func setImplies(a, b []litSeq) bool {
	for _, x := range a {
		found := false
		for _, y := range b {
			if seqImplies(x, y) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func reduceSet(s []litSeq) []litSeq {
	if len(s) < 2 {
		return s
	}
	var out []litSeq
	for i, b := range s {
		redundant := false
		for j, a := range s {
			if i == j || !seqImplies(b, a) {
				continue
			}
			if seqImplies(a, b) && j > i {
				continue
			}
			redundant = true
			break
		}
		if !redundant {
			out = append(out, b)
		}
	}
	return out
}

func commonAffix(s []litSeq, prefix bool) litSeq {
	shortest := len(s[0])
	for _, x := range s {
		if len(x) < shortest {
			shortest = len(x)
		}
	}
	n := 0
	for ; n < shortest; n++ {
		for _, x := range s[1:] {
			var p, q elem
			if prefix {
				p, q = s[0][n], x[n]
			} else {
				p, q = s[0][len(s[0])-1-n], x[len(x)-1-n]
			}
			if p != q {
				return affixSlice(s[0], n, prefix)
			}
		}
	}
	return affixSlice(s[0], n, prefix)
}

func affixSlice(x litSeq, n int, prefix bool) litSeq {
	if prefix {
		return x[:n]
	}
	return x[len(x)-n:]
}

func addSetCands(dst [][]litSeq, s []litSeq) [][]litSeq {
	if len(s) == 0 {
		return dst
	}
	for _, x := range s {
		if len(x) == 0 {
			return dst
		}
	}
	r := reduceSet(s)
	if setUsable(r) {
		dst = append(dst, r)
	}
	if len(r) > 1 {
		for _, prefix := range []bool{true, false} {
			if a := commonAffix(r, prefix); len(a) > 0 {
				dst = append(dst, []litSeq{a})
			}
		}
	}
	return dst
}

func litOpt(x litInfo) litInfo {
	if !x.exactOK || len(x.exact) >= maxExactSet {
		return litInfo{}
	}
	ex := make([]litSeq, 0, len(x.exact)+1)
	ex = append(ex, x.exact...)
	ex = append(ex, litSeq{})
	return litInfo{exactOK: true, exact: ex}
}

func litPlus(x litInfo) litInfo {
	return litInfo{must: x.candidates()}
}

func litAlt(a, b litInfo) litInfo {
	var out litInfo
	if a.exactOK && b.exactOK {
		if u, ok := unionSets(a.exact, b.exact); ok {
			out.exactOK = true
			out.exact = u
		}
	}
	ba, okA := bestSet(a.candidates())
	bb, okB := bestSet(b.candidates())
	if okA && okB {
		if u, ok := unionSetsMust(ba, bb); ok {
			out.must = [][]litSeq{u}
		}
	}
	return out
}

func seqEqual(a, b litSeq) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func setHas(s []litSeq, x litSeq) bool {
	for _, y := range s {
		if seqEqual(x, y) {
			return true
		}
	}
	return false
}

func unionSets(a, b []litSeq) ([]litSeq, bool) {
	out := make([]litSeq, 0, len(a)+len(b))
	out = append(out, a...)
	for _, x := range b {
		if !setHas(out, x) {
			out = append(out, x)
		}
	}
	return out, len(out) <= maxExactSet
}

func unionSetsMust(a, b []litSeq) ([]litSeq, bool) {
	u, _ := unionSets(a, b)
	return u, len(u) <= maxMustSet
}

func setUsable(s []litSeq) bool {
	if len(s) == 0 || len(s) > maxMustSet {
		return false
	}
	for _, x := range s {
		if len(x) == 0 {
			return false
		}
	}
	return true
}

func seqWeight(s litSeq) int {
	w := 0
	for _, e := range s {
		if e.a == e.b {
			w += 2
		} else {
			w++
		}
	}
	return w
}

func setScore(s []litSeq) int {
	minW := -1
	for _, x := range s {
		if w := seqWeight(x); minW < 0 || w < minW {
			minW = w
		}
	}
	return minW * 16 / len(s)
}

func bestSet(sets [][]litSeq) ([]litSeq, bool) {
	var best []litSeq
	bestScore := -1
	for _, s := range sets {
		if !setUsable(s) {
			continue
		}
		if sc := setScore(s); sc > bestScore {
			best, bestScore = s, sc
		}
	}
	return best, bestScore >= 0
}

func cross(a, b []litSeq) []litSeq {
	if len(a)*len(b) > maxExactSet {
		return nil
	}
	out := make([]litSeq, 0, len(a)*len(b))
	for _, x := range a {
		for _, y := range b {
			if len(x)+len(y) > maxLitLen {
				return nil
			}
			s := make(litSeq, 0, len(x)+len(y))
			s = append(s, x...)
			s = append(s, y...)
			out = append(out, s)
		}
	}
	return out
}

type catBuilder struct {
	run   []litSeq
	cands [][]litSeq
	exact bool
	init  bool
}

func (b *catBuilder) start() {
	if b.init {
		return
	}
	b.init = true
	b.run = []litSeq{{}}
	b.exact = true
}

func (b *catBuilder) flush() {
	b.cands = addSetCands(b.cands, b.run)
}

func (b *catBuilder) add(x litInfo) {
	b.start()
	if x.exactOK {
		if n := cross(b.run, x.exact); n != nil {
			b.run = n
			return
		}
		b.flush()
		b.exact = false
		b.run = x.exact
		return
	}
	b.flush()
	b.exact = false
	b.run = []litSeq{{}}
	b.cands = append(b.cands, x.must...)
}

func (b *catBuilder) done() litInfo {
	b.start()
	if b.exact {
		return litInfo{exactOK: true, exact: b.run}
	}
	b.flush()
	return litInfo{must: topSets(b.cands)}
}

func containsSet(list [][]litSeq, s []litSeq) bool {
	for _, l := range list {
		if len(l) != len(s) {
			continue
		}
		same := true
		for _, x := range s {
			if !setHas(l, x) {
				same = false
				break
			}
		}
		if same {
			return true
		}
	}
	return false
}

func topSets(sets [][]litSeq) [][]litSeq {
	var out [][]litSeq
	used := make([]bool, len(sets))
	for len(out) < maxReqSets {
		bi := bestUnusedSet(sets, used, out)
		if bi < 0 {
			break
		}
		used[bi] = true
		pick := sets[bi]
		if !impliedByAny(out, pick) {
			out = append(out, pick)
		}
	}
	return out
}

func bestUnusedSet(sets [][]litSeq, used []bool, out [][]litSeq) int {
	bi, bs := -1, -1
	for i, s := range sets {
		if used[i] || !setUsable(s) || containsSet(out, s) {
			continue
		}
		if sc := setScore(s); sc > bs {
			bi, bs = i, sc
		}
	}
	return bi
}

func impliedByAny(out [][]litSeq, pick []litSeq) bool {
	for _, c := range out {
		if setImplies(c, pick) {
			return true
		}
	}
	return false
}

type litMatcher struct {
	elems     []elem
	fixed     []byte
	anchor    []byte
	anchorOff int
	rare      int
}

var byteRank = func() (r [256]uint8) {
	common := "etaoinsrhdlcumfpgwybvk"
	for i := range r {
		r[i] = 200
	}
	for i := 0; i < len(common); i++ {
		r[common[i]] = uint8(i)
		r[common[i]-'a'+'A'] = uint8(i + 10)
	}
	for _, c := range " /-._\n=" {
		r[c] = 0
	}
	return r
}()

func newLitMatcher(s litSeq) litMatcher {
	m := litMatcher{elems: append([]elem(nil), s...)}
	if allFixedSeq(s) {
		m.fixed = make([]byte, len(s))
		for i, e := range s {
			m.fixed[i] = e.a
		}
		return m
	}
	bestOff, bestLen := longestFixedRun(s)
	if bestLen >= 2 {
		m.anchorOff = bestOff
		m.anchor = make([]byte, bestLen)
		for i := 0; i < bestLen; i++ {
			m.anchor[i] = s[bestOff+i].a
		}
		return m
	}
	m.rare = rarestPosition(s)
	return m
}

func allFixedSeq(s litSeq) bool {
	for _, e := range s {
		if e.a != e.b {
			return false
		}
	}
	return true
}

func longestFixedRun(s litSeq) (bestOff, bestLen int) {
	for i := 0; i < len(s); {
		if s[i].a != s[i].b {
			i++
			continue
		}
		j := i
		for j < len(s) && s[j].a == s[j].b {
			j++
		}
		if j-i > bestLen {
			bestOff, bestLen = i, j-i
		}
		i = j
	}
	return bestOff, bestLen
}

func rarestPosition(s litSeq) int {
	rare := 0
	worst := -1
	for i, e := range s {
		rk := int(byteRank[e.a])
		if r2 := int(byteRank[e.b]); r2 < rk {
			rk = r2
		}
		if rk > worst {
			worst = rk
			rare = i
		}
	}
	return rare
}

func (m *litMatcher) verifyAt(text []byte, s int) bool {
	if s < 0 || s+len(m.elems) > len(text) {
		return false
	}
	for i, e := range m.elems {
		c := text[s+i]
		if c != e.a && c != e.b {
			return false
		}
	}
	return true
}

func idxFrom(text []byte, c byte, from int) int {
	if from >= len(text) {
		return len(text)
	}
	i := bytes.IndexByte(text[from:], c)
	if i < 0 {
		return len(text)
	}
	return from + i
}

func (m *litMatcher) found(text []byte) bool {
	if len(text) < len(m.elems) {
		return false
	}
	if m.fixed != nil {
		return bytes.Contains(text, m.fixed)
	}
	if m.anchor != nil {
		return m.foundAnchor(text)
	}
	return m.foundRare(text)
}

func (m *litMatcher) foundAnchor(text []byte) bool {
	from := 0
	for {
		i := bytes.Index(text[from:], m.anchor)
		if i < 0 {
			return false
		}
		if m.verifyAt(text, from+i-m.anchorOff) {
			return true
		}
		from += i + 1
	}
}

func (m *litMatcher) foundRare(text []byte) bool {
	n := len(m.elems)
	e := m.elems[m.rare]
	hi := len(text) - (n - m.rare)
	pa := idxFrom(text, e.a, m.rare)
	pb := pa
	if e.b != e.a {
		pb = idxFrom(text, e.b, m.rare)
	}
	for {
		p := pa
		if pb < p {
			p = pb
		}
		if p > hi {
			return false
		}
		if m.verifyAt(text, p-m.rare) {
			return true
		}
		pa, pb = nextRareHits(text, e, p, pa, pb)
	}
}

func nextRareHits(text []byte, e elem, p, pa, pb int) (int, int) {
	if p == pa {
		pa = idxFrom(text, e.a, p+1)
	}
	if e.b != e.a && p == pb {
		pb = idxFrom(text, e.b, p+1)
	}
	if e.b == e.a {
		pb = pa
	}
	return pa, pb
}

type litSet []litMatcher

func (s litSet) found(text []byte) bool {
	for i := range s {
		if s[i].found(text) {
			return true
		}
	}
	return false
}

func buildReq(x litInfo) []litSet {
	var out []litSet
	for _, s := range topSets(x.candidates()) {
		if minSetWeight(s) < minLitWeight {
			continue
		}
		ls := make(litSet, 0, len(s))
		for _, q := range s {
			ls = append(ls, newLitMatcher(q))
		}
		out = append(out, ls)
	}
	return out
}

func minSetWeight(s []litSeq) int {
	minW := -1
	for _, x := range s {
		if w := seqWeight(x); minW < 0 || w < minW {
			minW = w
		}
	}
	return minW
}

func reqPresent(req []litSet, text []byte) bool {
	for _, s := range req {
		if !s.found(text) {
			return false
		}
	}
	return true
}

func (c *CompiledPattern) RequiredLiterals() [][]string {
	if len(c.re.req) == 0 {
		return nil
	}
	out := make([][]string, 0, len(c.re.req))
	for _, s := range c.re.req {
		set := make([]string, 0, len(s))
		for _, m := range s {
			b := make([]byte, 0, len(m.elems))
			for _, e := range m.elems {
				if e.a == e.b {
					b = append(b, e.a)
				} else {
					b = append(b, '[', e.a, e.b, ']')
				}
			}
			set = append(set, string(b))
		}
		out = append(out, set)
	}
	return out
}
