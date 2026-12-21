package goengine

import (
	"sync"
	"sync/atomic"
)

type Regex interface {
	Matches(haystack string) bool
	IsFailSecure() bool
}

type RegexCache interface {
	GetOrCompile(pattern string) Regex

	FailSecureCount() uint64

	ResetForTest()
}

var (
	globalCacheMu sync.RWMutex
	globalCache   RegexCache
)

var defaultRegexCache = sync.OnceValue(NewRegexCache)

func SetRegexCache(c RegexCache) {
	globalCacheMu.Lock()
	globalCache = c
	globalCacheMu.Unlock()
}

func peekCache() RegexCache {
	globalCacheMu.RLock()
	c := globalCache
	globalCacheMu.RUnlock()
	return c
}

func getCache() RegexCache {
	if c := peekCache(); c != nil {
		return c
	}
	return defaultRegexCache()
}

type stubRegexCache struct {
	count atomic.Uint64
}

func (s *stubRegexCache) GetOrCompile(_ string) Regex {
	s.count.Add(1)
	return failSecureRegex{}
}

func (s *stubRegexCache) FailSecureCount() uint64 {
	return s.count.Load()
}

func (s *stubRegexCache) ResetForTest() {
	s.count.Store(0)
}

type failSecureRegex struct{}

func (failSecureRegex) Matches(_ string) bool { return true }
func (failSecureRegex) IsFailSecure() bool    { return true }
