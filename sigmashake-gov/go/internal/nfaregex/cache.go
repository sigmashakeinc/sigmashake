package nfaregex

import (
	"hash/maphash"
	"sync"
	"unsafe"
)

const cachePatternBufLen = maxPatternLen

type cacheEntry struct {
	patternHash uint64
	patternBuf  [cachePatternBufLen]byte
	patternLen  uint16
	cp          *CompiledPattern
	used        bool
}

var cacheSeed = maphash.MakeSeed()

func hashPattern(pattern string) uint64 {
	return maphash.String(cacheSeed, pattern)
}

type Cache struct {
	mu       sync.Mutex
	slots    [maxCacheSize]cacheEntry
	count    int
	own      failSecureCounter
	fs       *failSecureCounter
	overlong CompiledPattern
}

func New() *Cache {
	c := &Cache{}
	c.fs = &c.own
	c.overlong.fs = c.fs
	return c
}

func (c *Cache) GetOrCompile(pattern string) *CompiledPattern {
	if len(pattern) > maxPatternLen {
		return &c.overlong
	}
	h := hashPattern(pattern)

	c.mu.Lock()
	defer c.mu.Unlock()

	for i := range c.slots {
		e := &c.slots[i]
		if e.used && e.patternHash == h &&
			int(e.patternLen) == len(pattern) &&
			string(e.patternBuf[:e.patternLen]) == pattern {
			return e.cp
		}
	}

	var slot *cacheEntry
	if c.count < maxCacheSize {
		slot = &c.slots[c.count]
		c.count++
	} else {
		slot = &c.slots[0]
	}

	slot.patternHash = h
	slot.used = true
	storeLen := len(pattern)
	if storeLen > cachePatternBufLen {
		storeLen = cachePatternBufLen
	}
	copy(slot.patternBuf[:storeLen], pattern[:storeLen])
	slot.patternLen = uint16(storeLen)

	cp := &CompiledPattern{fs: c.fs}
	_ = compile(pattern, &cp.re)
	slot.cp = cp
	return cp
}

func (c *Cache) FailSecureCount() uint64 {
	return c.fs.load()
}

func (c *Cache) ResetForTest() {
	c.mu.Lock()
	for i := range c.slots {
		c.slots[i].used = false
	}
	c.count = 0
	c.mu.Unlock()
	c.fs.reset()
}

var defaultCache = sync.OnceValue(newPackageCache)

func newPackageCache() *Cache {
	c := &Cache{}
	c.fs = &packageFailSecure
	c.overlong.fs = c.fs
	return c
}

func Match(pattern, input string) bool {
	return defaultCache().GetOrCompile(pattern).Matches(input)
}

func MatchBytes(pattern string, input []byte) bool {
	return defaultCache().GetOrCompile(pattern).MatchBytes(input)
}

func ResetForTest() {
	defaultCache().ResetForTest()
}

func stringBytes(s string) []byte {
	if len(s) == 0 {
		return nil
	}
	return unsafe.Slice(unsafe.StringData(s), len(s))
}
