package nfaregex

import (
	"bytes"
	mathbits "math/bits"
	"sync"
)

type workSet struct {
	current    bits
	next       bits
	stateEpoch [maxStates]uint16
	epoch      uint16
}

var workSetPool = sync.Pool{New: func() any { return new(workSet) }}

func acquireWorkSet(nw int) *workSet {
	ws := workSetPool.Get().(*workSet)
	ws.prepare(nw)
	return ws
}

func releaseWorkSet(ws *workSet) {
	workSetPool.Put(ws)
}

func (ws *workSet) prepare(nw int) {
	for w := 0; w < nw; w++ {
		ws.current.words[w] = 0
		ws.next.words[w] = 0
	}
	ws.bumpEpoch()
}

type bits struct {
	words [(maxStates + 63) / 64]uint64
}

func (b *bits) clear() {
	for i := range b.words {
		b.words[i] = 0
	}
}

func (b *bits) set(i uint16) {
	b.words[i>>6] |= 1 << (uint(i) & 63)
}

func (b *bits) next(from uint16) (uint16, bool) {
	w := int(from >> 6)
	if w >= len(b.words) {
		return 0, false
	}
	word := b.words[w] &^ ((1 << (uint(from) & 63)) - 1)
	for {
		if word != 0 {
			return uint16(w*64 + mathbits.TrailingZeros64(word)), true
		}
		w++
		if w >= len(b.words) {
			return 0, false
		}
		word = b.words[w]
	}
}

func matchAt(re *compiledRegex, text []byte, start int) bool {
	var ws workSet
	ws.epoch = 1

	addState(re, re.startState, &ws.current, text, start, &ws.stateEpoch, ws.epoch)

	for pos := start; pos < len(text); pos++ {
		ch := text[pos]
		ws.next.clear()
		ws.bumpEpoch()
		hasAny := false
		for si, ok := ws.current.next(0); ok; si, ok = ws.current.next(si + 1) {
			hasAny = true
			st := &re.states[si]
			if st.op == opMatch {
				return true
			}
			accepts := takesByte(st, ch)
			if st.op == opCharClass {
				accepts = matchCharClass(re, st, ch)
			}
			if accepts {
				addState(re, st.out1, &ws.next, text, pos+1, &ws.stateEpoch, ws.epoch)
			}
		}
		if !hasAny {
			return false
		}
		ws.current = ws.next
	}
	return ws.hasMatch(re)
}

func takesByte(st *state, ch byte) bool {
	switch st.op {
	case opLiteral:
		return ch == st.c
	case opAny:
		return ch != '\n'
	case opAnyByte:
		return true
	}
	return false
}

func (ws *workSet) hasMatch(re *compiledRegex) bool {
	for si, ok := ws.current.next(0); ok; si, ok = ws.current.next(si + 1) {
		if re.states[si].op == opMatch {
			return true
		}
	}
	return false
}

func (ws *workSet) stepWords(re *compiledRegex, nw int, text []byte, pos int) bool {
	ch := text[pos]
	for w := 0; w < nw; w++ {
		ws.next.words[w] = 0
	}
	ws.bumpEpoch()
	for w := 0; w < nw; w++ {
		for word := ws.current.words[w]; word != 0; word &= word - 1 {
			st := &re.states[w*64+mathbits.TrailingZeros64(word)]
			if st.op == opMatch {
				return true
			}
			accepts := takesByte(st, ch)
			if st.op == opCharClass {
				accepts = matchCharClass(re, st, ch)
			}
			if accepts {
				addState(re, st.out1, &ws.next, text, pos+1, &ws.stateEpoch, ws.epoch)
			}
		}
	}
	return false
}

func (ws *workSet) hasMatchWords(re *compiledRegex, nw int) bool {
	for w := 0; w < nw; w++ {
		for word := ws.current.words[w]; word != 0; word &= word - 1 {
			si := w*64 + mathbits.TrailingZeros64(word)
			if re.states[si].op == opMatch {
				return true
			}
		}
	}
	return false
}

func searchUnanchored(re *compiledRegex, text []byte) bool {
	pos := firstSearchPos(re, text)
	if pos < 0 {
		return false
	}
	nw := (len(re.states) + 63) / 64
	ws := acquireWorkSet(nw)
	found := searchFrom(re, text, ws, nw, pos)
	releaseWorkSet(ws)
	return found
}

func firstSearchPos(re *compiledRegex, text []byte) int {
	if re.skipStart {
		return nextFirstByte(re, text, 0)
	}
	return 0
}

func searchFrom(re *compiledRegex, text []byte, ws *workSet, nw int, pos int) bool {
	addState(re, re.startState, &ws.current, text, pos, &ws.stateEpoch, ws.epoch)

	for pos < len(text) {
		if ws.stepWords(re, nw, text, pos) {
			return true
		}
		if re.skipStart && ws.next.emptyUpTo(nw) {
			if pos = nextFirstByte(re, text, pos+1); pos < 0 {
				return false
			}
			ws.bumpEpoch()
		} else {
			pos++
		}
		addState(re, re.startState, &ws.next, text, pos, &ws.stateEpoch, ws.epoch)

		copy(ws.current.words[:nw], ws.next.words[:nw])
	}
	return ws.hasMatchWords(re, nw)
}

func (ws *workSet) bumpEpoch() {
	ws.epoch++
	if ws.epoch == 0 {
		ws.resetEpochs()
	}
}

func (ws *workSet) resetEpochs() {
	ws.epoch = 1
	for i := range ws.stateEpoch {
		ws.stateEpoch[i] = 0
	}
}

func (b *bits) emptyUpTo(nw int) bool {
	for w := 0; w < nw; w++ {
		if b.words[w] != 0 {
			return false
		}
	}
	return true
}

func nextFirstByte(re *compiledRegex, text []byte, from int) int {
	if from >= len(text) {
		return -1
	}
	if re.firstByte >= 0 {
		i := bytes.IndexByte(text[from:], byte(re.firstByte))
		if i < 0 {
			return -1
		}
		return from + i
	}
	for i := from; i < len(text); i++ {
		if re.firstBytes[text[i]] {
			return i
		}
	}
	return -1
}

func computeStartSkip(re *compiledRegex) {
	re.skipStart = false
	re.firstBytes = [256]bool{}
	re.firstByte = -1

	if !re.collectFirstBytes() {
		return
	}

	count := 0
	for b, ok := range re.firstBytes {
		if ok {
			count++
			re.firstByte = b
		}
	}
	if count != 1 {
		re.firstByte = -1
	}
	re.skipStart = true
}

func (re *compiledRegex) collectFirstBytes() bool {
	var seen [maxStates]bool
	stack := []uint16{re.startState}
	for len(stack) > 0 {
		si := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if int(si) >= len(re.states) || seen[si] {
			continue
		}
		seen[si] = true
		var ok bool
		if stack, ok = re.startSkipStep(&re.states[si], stack); !ok {
			re.firstBytes = [256]bool{}
			return false
		}
	}
	return true
}

func (re *compiledRegex) startSkipStep(st *state, stack []uint16) ([]uint16, bool) {
	switch st.op {
	case opJmp, opAnchorStart, opAnchorEnd, opWordBoundary:
		return append(stack, st.out1), true
	case opSplit:
		return append(stack, st.out1, st.out2), true
	case opLookaheadPos, opLookaheadNeg:
		return append(stack, st.out2), true
	}
	return stack, re.markFirstBytes(st)
}

func (re *compiledRegex) markFirstBytes(st *state) bool {
	switch st.op {
	case opLiteral:
		re.firstBytes[st.c] = true
	case opAny:
		for b := 0; b < 256; b++ {
			re.firstBytes[b] = b != '\n' || re.firstBytes[b]
		}
	case opAnyByte:
		for b := 0; b < 256; b++ {
			re.firstBytes[b] = true
		}
	case opCharClass:
		for b := 0; b < 256; b++ {
			if matchCharClass(re, st, uint8(b)) {
				re.firstBytes[b] = true
			}
		}
	default:
		return false
	}
	return true
}

func addState(re *compiledRegex, stateIdx uint16, set *bits, text []byte, pos int, stateEpoch *[maxStates]uint16, epoch uint16) {
	if int(stateIdx) >= len(re.states) {
		return
	}
	if stateEpoch[stateIdx] == epoch {
		return
	}
	stateEpoch[stateIdx] = epoch

	st := &re.states[stateIdx]
	switch st.op {
	case opJmp:
		addState(re, st.out1, set, text, pos, stateEpoch, epoch)
	case opSplit:
		addState(re, st.out1, set, text, pos, stateEpoch, epoch)
		addState(re, st.out2, set, text, pos, stateEpoch, epoch)
	case opAnchorStart:
		if pos == 0 {
			addState(re, st.out1, set, text, pos, stateEpoch, epoch)
		}
	case opAnchorEnd:
		if pos == len(text) {
			addState(re, st.out1, set, text, pos, stateEpoch, epoch)
		}
	case opWordBoundary, opLookaheadPos, opLookaheadNeg:
		addAssertState(re, st, set, text, pos, stateEpoch, epoch)
	default:
		set.set(stateIdx)
	}
}

func addAssertState(re *compiledRegex, st *state, set *bits, text []byte, pos int, stateEpoch *[maxStates]uint16, epoch uint16) {
	if st.op == opWordBoundary {
		if zeroWidthHolds(opWordBoundary, text, pos) {
			addState(re, st.out1, set, text, pos, stateEpoch, epoch)
		}
		return
	}
	if runSubNFA(re, st.out1, text, pos) == (st.op == opLookaheadPos) {
		addState(re, st.out2, set, text, pos, stateEpoch, epoch)
	}
}

func zeroWidthHolds(op opcode, text []byte, pos int) bool {
	switch op {
	case opAnchorStart:
		return pos == 0
	case opAnchorEnd:
		return pos == len(text)
	}
	beforeWord := pos > 0 && isWordChar(text[pos-1])
	afterWord := pos < len(text) && isWordChar(text[pos])
	return beforeWord != afterWord
}

func runSubNFA(re *compiledRegex, startState uint16, text []byte, startPos int) bool {
	nw := (len(re.states) + 63) / 64
	ws := acquireWorkSet(nw)
	found := subFrom(re, startState, text, startPos, ws, nw)
	releaseWorkSet(ws)
	return found
}

func subFrom(re *compiledRegex, startState uint16, text []byte, startPos int, ws *workSet, nw int) bool {
	addSubState(re, startState, &ws.current, text, startPos, &ws.stateEpoch, ws.epoch)

	for pos := startPos; pos < len(text); pos++ {
		ch := text[pos]
		for w := 0; w < nw; w++ {
			ws.next.words[w] = 0
		}
		ws.bumpEpoch()
		matched, hasAny := subStep(re, ws, text, pos, ch, nw)
		if matched {
			return true
		}
		if !hasAny {
			return false
		}
		copy(ws.current.words[:nw], ws.next.words[:nw])
	}
	return ws.hasMatchWords(re, nw)
}

func subStep(re *compiledRegex, ws *workSet, text []byte, pos int, ch uint8, nw int) (matched, hasAny bool) {
	for w := 0; w < nw; w++ {
		for word := ws.current.words[w]; word != 0; word &= word - 1 {
			hasAny = true
			st := &re.states[w*64+mathbits.TrailingZeros64(word)]
			if st.op == opMatch {
				return true, hasAny
			}
			if subAccepts(re, st, ch) {
				addSubState(re, st.out1, &ws.next, text, pos+1, &ws.stateEpoch, ws.epoch)
			}
		}
	}
	return false, hasAny
}

func subAccepts(re *compiledRegex, st *state, ch uint8) bool {
	if st.op == opCharClass {
		return matchCharClass(re, st, ch)
	}
	return takesByte(st, ch)
}

func addSubState(re *compiledRegex, stateIdx uint16, set *bits, text []byte, pos int, stateEpoch *[maxStates]uint16, epoch uint16) {
	if int(stateIdx) >= len(re.states) {
		return
	}
	if stateEpoch[stateIdx] == epoch {
		return
	}
	stateEpoch[stateIdx] = epoch

	st := &re.states[stateIdx]
	switch st.op {
	case opJmp:
		addSubState(re, st.out1, set, text, pos, stateEpoch, epoch)
	case opSplit:
		addSubState(re, st.out1, set, text, pos, stateEpoch, epoch)
		addSubState(re, st.out2, set, text, pos, stateEpoch, epoch)
	case opAnchorStart, opAnchorEnd, opWordBoundary:
		if zeroWidthHolds(st.op, text, pos) {
			addSubState(re, st.out1, set, text, pos, stateEpoch, epoch)
		}
	default:
		set.set(stateIdx)
	}
}

func isWordChar(ch uint8) bool {
	return (ch >= 'a' && ch <= 'z') ||
		(ch >= 'A' && ch <= 'Z') ||
		(ch >= '0' && ch <= '9') ||
		ch == '_'
}

func matchCharClass(re *compiledRegex, st *state, ch uint8) bool {
	classIdx := st.c
	if int(classIdx) >= len(re.classStart) {
		return false
	}
	start := re.classStart[classIdx]
	length := re.classLen[classIdx]
	for _, r := range re.classRange[start : start+uint16(length)] {
		if ch >= r.lo && ch <= r.hi {
			return !st.classNegate
		}
	}
	return st.classNegate
}
