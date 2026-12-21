package nfaregex

func compile(pattern string, out *compiledRegex) error {
	out.valid = false
	out.unsafePat = false
	out.anchored = false
	out.startState = 0
	out.states = out.states[:0]
	out.classRange = out.classRange[:0]
	out.classStart = out.classStart[:0]
	out.classLen = out.classLen[:0]
	out.skipStart = false
	out.firstBytes = [256]bool{}
	out.firstByte = -1
	out.req = nil

	if isUnsafePattern(pattern) {
		out.unsafePat = true
		return ErrPatternTooComplex
	}

	c := compiler{pattern: pattern, pos: 0, re: out}
	frag, err := c.compileRegex()
	if err != nil {
		return err
	}

	if c.pos != len(pattern) {
		return ErrInvalidPattern
	}

	matchIdx, err := c.emit(state{op: opMatch})
	if err != nil {
		return err
	}
	out.states[frag.end].out1 = matchIdx
	out.startState = frag.start

	s := frag.start
	for int(s) < len(out.states) && out.states[s].op == opJmp {
		s = out.states[s].out1
	}
	out.anchored = int(s) < len(out.states) && out.states[s].op == opAnchorStart
	computeStartSkip(out)
	out.req = buildReq(frag.lit)

	out.valid = true
	return nil
}

type fragment struct {
	start, end uint16
	lit        litInfo
}

type compiler struct {
	pattern string
	pos     int
	re      *compiledRegex
	dotAll  bool
}

func (c *compiler) emit(st state) (uint16, error) {
	if len(c.re.states) >= maxStates {
		return 0, ErrPatternTooComplex
	}
	idx := uint16(len(c.re.states))
	c.re.states = append(c.re.states, st)
	return idx, nil
}

func (c *compiler) peek() (uint8, bool) {
	if c.pos >= len(c.pattern) {
		return 0, false
	}
	return c.pattern[c.pos], true
}

func (c *compiler) advance() (uint8, bool) {
	if c.pos >= len(c.pattern) {
		return 0, false
	}
	ch := c.pattern[c.pos]
	c.pos++
	return ch, true
}

func (c *compiler) compileRegex() (fragment, error) {
	branch, err := c.compileBranch()
	if err != nil {
		return fragment{}, err
	}
	for {
		ch, ok := c.peek()
		if !ok || ch != '|' {
			break
		}
		c.advance()
		right, err := c.compileBranch()
		if err != nil {
			return fragment{}, err
		}
		splitIdx, err := c.emit(state{op: opSplit, out1: branch.start, out2: right.start})
		if err != nil {
			return fragment{}, err
		}
		joinIdx, err := c.emit(state{op: opJmp, out1: 0})
		if err != nil {
			return fragment{}, err
		}
		c.re.states[branch.end].out1 = joinIdx
		c.re.states[right.end].out1 = joinIdx
		lit := litAlt(branch.lit, right.lit)
		branch = fragment{start: splitIdx, end: joinIdx, lit: lit}
	}
	return branch, nil
}

func (c *compiler) compileBranch() (fragment, error) {
	anchor, err := c.emit(state{op: opJmp, out1: 0})
	if err != nil {
		return fragment{}, err
	}
	lastEnd := anchor
	var cb catBuilder
	for {
		ch, ok := c.peek()
		if !ok || ch == '|' || ch == ')' {
			break
		}
		atom, err := c.compileAtom()
		if err != nil {
			return fragment{}, err
		}
		c.re.states[lastEnd].out1 = atom.start
		lastEnd = atom.end
		cb.add(atom.lit)
	}
	return fragment{start: anchor, end: lastEnd, lit: cb.done()}, nil
}

func (c *compiler) compileAtom() (fragment, error) {
	pieceStartPos := c.pos
	piece, err := c.compilePiece()
	if err != nil {
		return fragment{}, err
	}
	pieceEndPos := c.pos

	q, ok := c.peek()
	if !ok {
		return piece, nil
	}
	switch q {
	case '*':
		return c.compileAtomStar(piece)
	case '+':
		return c.compileAtomPlus(piece)
	case '?':
		return c.compileAtomOptional(piece)
	case '{':
		return c.compileCountedRepetition(piece, pieceStartPos, pieceEndPos)
	default:
		return piece, nil
	}
}

func (c *compiler) compileAtomStar(piece fragment) (fragment, error) {
	c.advance()
	return c.emitStarLoop(piece)
}

func (c *compiler) emitStarLoop(piece fragment) (fragment, error) {
	splitIdx, err := c.emit(state{op: opSplit, out1: piece.start, out2: 0})
	if err != nil {
		return fragment{}, err
	}
	outJmp, err := c.emit(state{op: opJmp, out1: splitIdx})
	if err != nil {
		return fragment{}, err
	}
	c.re.states[piece.end].out1 = outJmp
	out, err := c.emit(state{op: opJmp, out1: 0})
	if err != nil {
		return fragment{}, err
	}
	c.re.states[splitIdx].out2 = out
	return fragment{start: splitIdx, end: out}, nil
}

func (c *compiler) compileAtomPlus(piece fragment) (fragment, error) {
	c.advance()
	splitIdx, err := c.emit(state{op: opSplit, out1: piece.start, out2: 0})
	if err != nil {
		return fragment{}, err
	}
	c.re.states[piece.end].out1 = splitIdx
	out, err := c.emit(state{op: opJmp, out1: 0})
	if err != nil {
		return fragment{}, err
	}
	c.re.states[splitIdx].out2 = out
	return fragment{start: piece.start, end: out, lit: litPlus(piece.lit)}, nil
}

func (c *compiler) compileAtomOptional(piece fragment) (fragment, error) {
	c.advance()
	out, err := c.emit(state{op: opJmp, out1: 0})
	if err != nil {
		return fragment{}, err
	}
	splitIdx, err := c.emit(state{op: opSplit, out1: piece.start, out2: out})
	if err != nil {
		return fragment{}, err
	}
	c.re.states[piece.end].out1 = out
	return fragment{start: splitIdx, end: out, lit: litOpt(piece.lit)}, nil
}

type countedQuant struct {
	n         int
	m         int
	hasM      bool
	openEnded bool
}

func (c *compiler) readDigits() (n int, has bool) {
	for {
		d, ok := c.peek()
		if !ok || d < '0' || d > '9' {
			break
		}
		n = n*10 + int(d-'0')
		has = true
		c.advance()
	}
	return n, has
}

func (c *compiler) skipPastBrace() {
	for {
		ch, ok := c.advance()
		if !ok || ch == '}' {
			break
		}
	}
}

func (c *compiler) parseCountedQuant() (q countedQuant, ok bool) {
	n, hasDigits := c.readDigits()
	if !hasDigits {
		c.skipPastBrace()
		return countedQuant{}, false
	}
	q.n = n

	if ch, ok := c.peek(); ok && ch == ',' {
		c.advance()
		if m, gotM := c.readDigits(); gotM {
			q.m = m
			q.hasM = true
		} else {
			q.openEnded = true
		}
	}

	if ch, ok := c.peek(); !ok || ch != '}' {
		c.skipPastBrace()
		return countedQuant{}, false
	}
	c.advance()
	return q, true
}

func (q countedQuant) validate() error {
	if q.n > 20 {
		return ErrPatternTooComplex
	}
	if q.hasM {
		if q.m < q.n {
			return ErrInvalidPattern
		}
		if q.m > 20 {
			return ErrPatternTooComplex
		}
	}
	return nil
}

type repetition struct {
	q        countedQuant
	piece    fragment
	startPos int
	endPos   int
	afterPos int
}

func (c *compiler) compileCountedRepetition(piece fragment, pieceStartPos, pieceEndPos int) (fragment, error) {
	c.advance()

	q, ok := c.parseCountedQuant()
	if !ok {
		return piece, nil
	}
	afterQuantifierPos := c.pos

	if err := q.validate(); err != nil {
		return fragment{}, err
	}

	r := repetition{q: q, piece: piece, startPos: pieceStartPos, endPos: pieceEndPos, afterPos: afterQuantifierPos}
	return c.buildRepetition(&r)
}

func (c *compiler) reparse(r *repetition) (fragment, error) {
	c.pos = r.startPos
	frag, err := c.compilePiece()
	if err != nil {
		return fragment{}, err
	}
	c.pos = r.endPos
	return frag, nil
}

func (c *compiler) buildRepetition(r *repetition) (fragment, error) {
	q := r.q

	if q.isZeroExact() {
		return c.repBuildZero(r)
	}

	if q.n == 0 && q.openEnded {
		frag, err := c.emitStarLoop(r.piece)
		if err != nil {
			return fragment{}, err
		}
		c.pos = r.afterPos
		return frag, nil
	}

	lastEnd, err := c.repMandatoryChain(r)
	if err != nil {
		return fragment{}, err
	}

	if !q.openEnded && !q.hasM {
		c.pos = r.afterPos
		return fragment{start: r.piece.start, end: lastEnd, lit: litPlus(r.piece.lit)}, nil
	}

	if q.openEnded {
		return c.repBuildAtLeast(r, lastEnd)
	}

	return c.repBuildBounded(r, lastEnd)
}

func (q countedQuant) isZeroExact() bool {
	return q.n == 0 && !q.openEnded && (!q.hasM || q.m == 0)
}

func (c *compiler) repMandatoryChain(r *repetition) (uint16, error) {
	lastEnd := r.piece.end
	for i := 1; i < r.q.n; i++ {
		copyFrag, err := c.reparse(r)
		if err != nil {
			return 0, err
		}
		c.re.states[lastEnd].out1 = copyFrag.start
		lastEnd = copyFrag.end
	}
	return lastEnd, nil
}

func (c *compiler) repBuildZero(r *repetition) (fragment, error) {
	out, err := c.emit(state{op: opJmp, out1: 0})
	if err != nil {
		return fragment{}, err
	}
	c.pos = r.afterPos
	return fragment{start: out, end: out}, nil
}

func (c *compiler) repBuildAtLeast(r *repetition, lastEnd uint16) (fragment, error) {
	starCopy, err := c.reparse(r)
	if err != nil {
		return fragment{}, err
	}
	out, err := c.emit(state{op: opJmp, out1: 0})
	if err != nil {
		return fragment{}, err
	}
	splitIdx, err := c.emit(state{op: opSplit, out1: starCopy.start, out2: out})
	if err != nil {
		return fragment{}, err
	}
	c.re.states[lastEnd].out1 = splitIdx
	c.re.states[starCopy.end].out1 = splitIdx
	c.pos = r.afterPos
	return fragment{start: r.piece.start, end: out, lit: litPlus(r.piece.lit)}, nil
}

func (c *compiler) repBuildBounded(r *repetition, lastEnd uint16) (fragment, error) {
	q := r.q
	finalOut, err := c.emit(state{op: opJmp, out1: 0})
	if err != nil {
		return fragment{}, err
	}

	if q.n == 0 {
		firstSplit, err := c.emit(state{op: opSplit, out1: r.piece.start, out2: finalOut})
		if err != nil {
			return fragment{}, err
		}
		pendingEnd, err := c.repOptionalCopies(r, r.piece.end, q.m-1, finalOut)
		if err != nil {
			return fragment{}, err
		}
		c.re.states[pendingEnd].out1 = finalOut
		c.pos = r.afterPos
		return fragment{start: firstSplit, end: finalOut}, nil
	}

	pendingEnd, err := c.repOptionalCopies(r, lastEnd, q.m-q.n, finalOut)
	if err != nil {
		return fragment{}, err
	}
	c.re.states[pendingEnd].out1 = finalOut
	c.pos = r.afterPos
	return fragment{start: r.piece.start, end: finalOut, lit: litPlus(r.piece.lit)}, nil
}

func (c *compiler) repOptionalCopies(r *repetition, pendingEnd uint16, count int, finalOut uint16) (uint16, error) {
	for j := 0; j < count; j++ {
		optCopy, err := c.reparse(r)
		if err != nil {
			return 0, err
		}
		splitJ, err := c.emit(state{op: opSplit, out1: optCopy.start, out2: finalOut})
		if err != nil {
			return 0, err
		}
		c.re.states[pendingEnd].out1 = splitJ
		pendingEnd = optCopy.end
	}
	return pendingEnd, nil
}

func (c *compiler) compilePiece() (fragment, error) {
	ch, ok := c.advance()
	if !ok {
		return fragment{}, ErrInvalidPattern
	}
	switch ch {
	case '.':
		op := opAny
		if c.dotAll {
			op = opAnyByte
		}
		s, err := c.emit(state{op: op, out1: 0})
		return fragment{start: s, end: s}, err
	case '^':
		s, err := c.emit(state{op: opAnchorStart, out1: 0})
		return fragment{start: s, end: s}, err
	case '$':
		s, err := c.emit(state{op: opAnchorEnd, out1: 0})
		return fragment{start: s, end: s}, err
	case '(':
		return c.compileGroup()
	case '[':
		return c.compileCharClass()
	case '\\':
		return c.compileEscape()
	default:
		s, err := c.emit(state{op: opLiteral, c: ch, out1: 0})
		return fragment{start: s, end: s, lit: litByte(ch)}, err
	}
}

func (c *compiler) compileGroup() (fragment, error) {
	if ch, ok := c.peek(); ok && ch == '?' {
		c.advance()
		return c.compileGroupModifier()
	}
	return c.compileGroupBody()
}

func (c *compiler) compileGroupModifier() (fragment, error) {
	laType, ok := c.advance()
	if !ok {
		return fragment{}, ErrInvalidPattern
	}
	switch laType {
	case '=':
		return c.compileLookahead(true)
	case '!':
		return c.compileLookahead(false)
	case ':':
		return c.compileGroupBody()
	case 's':
		return c.compileDotAllGroup()
	default:
		return fragment{}, ErrInvalidPattern
	}
}

func (c *compiler) compileGroupBody() (fragment, error) {
	inner, err := c.compileRegex()
	if err != nil {
		return fragment{}, err
	}
	if !c.consumeCloseParen() {
		return fragment{}, ErrInvalidPattern
	}
	return inner, nil
}

func (c *compiler) consumeCloseParen() bool {
	cc, ok := c.advance()
	return ok && cc == ')'
}

func (c *compiler) compileDotAllGroup() (fragment, error) {
	if cc, ok := c.advance(); !ok || cc != ':' {
		return fragment{}, ErrInvalidPattern
	}
	prev := c.dotAll
	c.dotAll = true
	inner, err := c.compileRegex()
	c.dotAll = prev
	if err != nil {
		return fragment{}, err
	}
	if !c.consumeCloseParen() {
		return fragment{}, ErrInvalidPattern
	}
	return inner, nil
}

func (c *compiler) compileLookahead(positive bool) (fragment, error) {
	inner, err := c.compileRegex()
	if err != nil {
		return fragment{}, err
	}
	if cc, ok := c.advance(); !ok || cc != ')' {
		return fragment{}, ErrInvalidPattern
	}
	innerMatch, err := c.emit(state{op: opMatch})
	if err != nil {
		return fragment{}, err
	}
	c.re.states[inner.end].out1 = innerMatch

	out, err := c.emit(state{op: opJmp, out1: 0})
	if err != nil {
		return fragment{}, err
	}
	op := opLookaheadNeg
	if positive {
		op = opLookaheadPos
	}
	la, err := c.emit(state{op: op, out1: inner.start, out2: out})
	if err != nil {
		return fragment{}, err
	}
	return fragment{start: la, end: out}, nil
}

func (c *compiler) compileCharClass() (fragment, error) {
	if len(c.re.classStart) >= maxClasses {
		return fragment{}, ErrTooManyClasses
	}
	classIdx := uint8(len(c.re.classStart))
	rangeStart := uint16(len(c.re.classRange))

	negate := false
	if ch, ok := c.peek(); ok && (ch == '^' || ch == '!') {
		negate = true
		c.advance()
	}

	if err := c.readClassMembers(); err != nil {
		return fragment{}, err
	}

	rangeLen := uint16(len(c.re.classRange)) - rangeStart
	if rangeLen > maxClassRanges {
		return fragment{}, ErrTooManyRanges
	}
	c.re.classStart = append(c.re.classStart, rangeStart)
	c.re.classLen = append(c.re.classLen, uint8(rangeLen))

	s, err := c.emit(state{op: opCharClass, c: classIdx, out1: 0, classNegate: negate})
	if err != nil {
		return fragment{}, err
	}
	lit := litClassInfo(c.re.classRange[rangeStart:rangeStart+rangeLen], negate)
	return fragment{start: s, end: s, lit: lit}, nil
}

func (c *compiler) readClassMembers() error {
	first := true
	for c.pos < len(c.pattern) {
		ch := c.pattern[c.pos]
		if ch == ']' && !first {
			c.advance()
			return nil
		}
		first = false
		if err := c.readClassMember(); err != nil {
			return err
		}
	}
	return ErrInvalidPattern
}

func (c *compiler) readClassMember() error {
	lo, _ := c.advance()
	if lo == '\\' {
		if set, ok := c.peekClassShorthand(); ok {
			c.advance()
			return c.addClassRanges(set)
		}
		lo = c.parseClassEscape()
	}
	hi, err := c.readClassRangeEnd(lo)
	if err != nil {
		return err
	}
	return c.appendClassRange(lo, hi)
}

func (c *compiler) readClassRangeEnd(lo uint8) (uint8, error) {
	if !c.atClassRangeDash() {
		return lo, nil
	}
	c.advance()
	hi, ok := c.advance()
	if !ok {
		return 0, ErrInvalidPattern
	}
	if hi != '\\' {
		return hi, nil
	}
	if _, isSet := c.peekClassShorthand(); isSet {
		return 0, ErrInvalidPattern
	}
	return c.parseClassEscape(), nil
}

func (c *compiler) atClassRangeDash() bool {
	nx, ok := c.peek()
	return ok && nx == '-' && c.pos+1 < len(c.pattern) && c.pattern[c.pos+1] != ']'
}

func (c *compiler) appendClassRange(lo, hi uint8) error {
	if len(c.re.classRange) >= maxRanges {
		return ErrTooManyRanges
	}
	c.re.classRange = append(c.re.classRange, charRange{lo: lo, hi: hi})
	return nil
}

const maxClassRanges = 255

var (
	classSetSpace    = []charRange{{0x09, 0x0D}, {0x20, 0x20}}
	classSetNotSpace = []charRange{{0x00, 0x08}, {0x0E, 0x1F}, {0x21, 0xFF}}
	classSetWord     = []charRange{{'0', '9'}, {'A', 'Z'}, {'_', '_'}, {'a', 'z'}}
	classSetNotWord  = []charRange{{0x00, '0' - 1}, {'9' + 1, 'A' - 1}, {'Z' + 1, '_' - 1}, {'_' + 1, 'a' - 1}, {'z' + 1, 0xFF}}
	classSetDigit    = []charRange{{'0', '9'}}
	classSetNotDigit = []charRange{{0x00, '0' - 1}, {'9' + 1, 0xFF}}
)

func (c *compiler) peekClassShorthand() ([]charRange, bool) {
	ch, ok := c.peek()
	if !ok {
		return nil, false
	}
	switch ch {
	case 's':
		return classSetSpace, true
	case 'S':
		return classSetNotSpace, true
	case 'w':
		return classSetWord, true
	case 'W':
		return classSetNotWord, true
	case 'd':
		return classSetDigit, true
	case 'D':
		return classSetNotDigit, true
	}
	return nil, false
}

func (c *compiler) addClassRanges(set []charRange) error {
	if len(c.re.classRange)+len(set) > maxRanges {
		return ErrTooManyRanges
	}
	c.re.classRange = append(c.re.classRange, set...)
	return nil
}

func (c *compiler) parseClassEscape() uint8 {
	ch, ok := c.advance()
	if !ok {
		return '\\'
	}
	switch ch {
	case 'n':
		return '\n'
	case 'r':
		return '\r'
	case 't':
		return '\t'
	default:
		return ch
	}
}

func (c *compiler) compileEscape() (fragment, error) {
	ch, ok := c.advance()
	if !ok {
		return fragment{}, ErrInvalidPattern
	}
	if ranges, positive, ok := builtinEscapeClass(ch); ok {
		return c.emitBuiltinClass(positive, ranges)
	}
	if ch == 'b' {
		s, err := c.emit(state{op: opWordBoundary, out1: 0})
		return fragment{start: s, end: s}, err
	}
	lit := escapedLiteralByte(ch)
	s, err := c.emit(state{op: opLiteral, c: lit, out1: 0})
	return fragment{start: s, end: s, lit: litByte(lit)}, err
}

func builtinEscapeClass(ch uint8) (ranges []charRange, positive, ok bool) {
	switch ch {
	case 's':
		return whitespaceRanges, true, true
	case 'S':
		return whitespaceRanges, false, true
	case 'w':
		return wordRanges, true, true
	case 'W':
		return wordRanges, false, true
	case 'd':
		return digitRanges, true, true
	case 'D':
		return digitRanges, false, true
	}
	return nil, false, false
}

func escapedLiteralByte(ch uint8) uint8 {
	switch ch {
	case 'n':
		return '\n'
	case 'r':
		return '\r'
	case 't':
		return '\t'
	}
	return ch
}

var (
	whitespaceRanges = []charRange{
		{' ', ' '}, {'\t', '\t'}, {'\n', '\n'}, {'\r', '\r'}, {0x0C, 0x0C}, {0x0B, 0x0B},
	}
	wordRanges = []charRange{
		{'a', 'z'}, {'A', 'Z'}, {'0', '9'}, {'_', '_'},
	}
	digitRanges = []charRange{
		{'0', '9'},
	}
)

func (c *compiler) emitBuiltinClass(isPositive bool, ranges []charRange) (fragment, error) {
	if len(c.re.classStart) >= maxClasses {
		return fragment{}, ErrTooManyClasses
	}
	classIdx := uint8(len(c.re.classStart))
	rangeStart := uint16(len(c.re.classRange))
	for _, r := range ranges {
		if len(c.re.classRange) >= maxRanges {
			return fragment{}, ErrTooManyRanges
		}
		c.re.classRange = append(c.re.classRange, r)
	}
	c.re.classStart = append(c.re.classStart, rangeStart)
	c.re.classLen = append(c.re.classLen, uint8(len(ranges)))

	s, err := c.emit(state{op: opCharClass, c: classIdx, out1: 0, classNegate: !isPositive})
	if err != nil {
		return fragment{}, err
	}
	return fragment{start: s, end: s}, nil
}
