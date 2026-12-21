package nfaregex

import "sync"

const compileCacheMax = 4096

type compileResult struct {
	cp  *CompiledPattern
	err error
}

type compileCache struct {
	mu sync.RWMutex
	m  map[string]compileResult
}

var sharedCompiles = sync.OnceValue(newCompileCache)

func newCompileCache() *compileCache {
	return &compileCache{m: make(map[string]compileResult, 256)}
}

func (c *compileCache) get(pattern string) (compileResult, bool) {
	c.mu.RLock()
	r, ok := c.m[pattern]
	c.mu.RUnlock()
	return r, ok
}

func (c *compileCache) put(pattern string, r compileResult) compileResult {
	c.mu.Lock()
	defer c.mu.Unlock()
	if prev, ok := c.m[pattern]; ok {
		return prev
	}
	if len(c.m) >= compileCacheMax {
		for k := range c.m {
			delete(c.m, k)
			break
		}
	}
	c.m[pattern] = r
	return r
}

func compileUncached(pattern string) (*CompiledPattern, error) {
	cp := &CompiledPattern{fs: &packageFailSecure}
	err := compile(pattern, &cp.re)
	return cp, err
}

func Compile(pattern string) (*CompiledPattern, error) {
	if len(pattern) > maxPatternLen {
		return compileUncached(pattern)
	}
	cache := sharedCompiles()
	if r, ok := cache.get(pattern); ok {
		return r.cp, r.err
	}
	cp, err := compileUncached(pattern)
	r := cache.put(pattern, compileResult{cp: cp, err: err})
	return r.cp, r.err
}
