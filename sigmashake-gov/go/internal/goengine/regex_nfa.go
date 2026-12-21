package goengine

import (
	"sync"
	"sync/atomic"

	"github.com/sigmashakeinc/ssg-go/internal/nfaregex"
)

const (
	frontMaxEntries = 2048
	frontMaxPattern = 512
)

type nfaCache struct {
	c      *nfaregex.Cache
	front  sync.Map
	frontN atomic.Int64
}

func NewRegexCache() RegexCache {
	return &nfaCache{c: nfaregex.New()}
}

func (n *nfaCache) GetOrCompile(pattern string) Regex {
	if v, ok := n.front.Load(pattern); ok {
		return v.(*nfaregex.CompiledPattern)
	}
	p := n.c.GetOrCompile(pattern)
	if len(pattern) <= frontMaxPattern {
		if n.frontN.Add(1) > frontMaxEntries {
			n.front.Clear()
			n.frontN.Store(1)
		}
		n.front.Store(pattern, p)
	}
	return p
}

func (n *nfaCache) FailSecureCount() uint64 { return n.c.FailSecureCount() }

func (n *nfaCache) ResetForTest() {
	n.front.Clear()
	n.frontN.Store(0)
	n.c.ResetForTest()
}
