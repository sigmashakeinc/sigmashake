package nfaregex

import (
	"errors"
	"sync"
)

type regexShape interface {
	Matches(string) bool
	IsFailSecure() bool
}

type cacheShape interface {
	FailSecureCount() uint64
	ResetForTest()
}

var (
	_ regexShape = (*CompiledPattern)(nil)
	_ cacheShape = (*Cache)(nil)
)

const (
	maxPatternLen = 500
	maxStates     = 2048
	maxThreads    = 2048
	maxCacheSize  = 256
	maxClasses    = 128
	maxRanges     = 512
)

var (
	ErrPatternTooComplex = errors.New("nfaregex: pattern too complex")
	ErrInvalidPattern    = errors.New("nfaregex: invalid pattern")
	ErrTooManyClasses    = errors.New("nfaregex: too many character classes")
	ErrTooManyRanges     = errors.New("nfaregex: too many character ranges")
)

var packageFailSecure failSecureCounter

type failSecureCounter struct {
	mu sync.Mutex
	n  uint64
}

func (f *failSecureCounter) tick() {
	f.mu.Lock()
	if f.n != ^uint64(0) {
		f.n++
	}
	f.mu.Unlock()
}

func (f *failSecureCounter) load() uint64 {
	f.mu.Lock()
	v := f.n
	f.mu.Unlock()
	return v
}

func (f *failSecureCounter) reset() {
	f.mu.Lock()
	f.n = 0
	f.mu.Unlock()
}

func FailSecureCount() uint64 {
	return packageFailSecure.load()
}

type opcode uint8

const (
	opLiteral opcode = iota
	opAny
	opCharClass
	opSplit
	opJmp
	opMatch
	opAnchorStart
	opAnchorEnd
	opWordBoundary
	opLookaheadPos
	opLookaheadNeg
	opAnyByte
)

type state struct {
	op          opcode
	c           uint8
	out1        uint16
	out2        uint16
	classNegate bool
}

type charRange struct{ lo, hi uint8 }

type compiledRegex struct {
	states     []state
	classRange []charRange
	classStart []uint16
	classLen   []uint8
	startState uint16
	anchored   bool
	valid      bool
	unsafePat  bool
	skipStart  bool
	firstBytes [256]bool
	firstByte  int
	req        []litSet
}

type CompiledPattern struct {
	re compiledRegex
	fs *failSecureCounter
}

func (c *CompiledPattern) IsFailSecure() bool {
	return c.re.unsafePat || !c.re.valid
}

func (c *CompiledPattern) Matches(input string) bool {
	return c.matches(stringBytes(input))
}

func (c *CompiledPattern) MatchBytes(input []byte) bool {
	return c.matches(input)
}

func (c *CompiledPattern) tickFailSecure() {
	if c.fs != nil {
		c.fs.tick()
	} else {
		packageFailSecure.tick()
	}
}

func (c *CompiledPattern) MayMatch(input string) bool {
	re := &c.re
	if re.unsafePat || !re.valid || len(re.req) == 0 {
		return true
	}
	return reqPresent(re.req, stringBytes(input))
}

func (c *CompiledPattern) MatchesFull(input string) bool {
	return c.matchesWith(stringBytes(input), false)
}

func (c *CompiledPattern) matches(text []byte) bool {
	return c.matchesWith(text, true)
}

func (c *CompiledPattern) matchesWith(text []byte, prefilter bool) bool {
	re := &c.re
	if re.unsafePat {
		c.tickFailSecure()
		return true
	}
	if !re.valid {
		c.tickFailSecure()
		return true
	}
	if prefilter && len(re.req) > 0 && !reqPresent(re.req, text) {
		return false
	}
	if re.anchored {
		return matchAt(re, text, 0)
	}
	return searchUnanchored(re, text)
}
