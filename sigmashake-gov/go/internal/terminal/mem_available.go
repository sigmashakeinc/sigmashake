package terminal

import (
	"strconv"
	"strings"
	"sync"
	"time"
)

const memReadCacheTTL = 2 * time.Second

type memCache struct {
	mu  sync.Mutex
	at  time.Time
	val uint64
	ok  bool
}

func (c *memCache) get(now time.Time, read func() (uint64, bool)) (uint64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.at.IsZero() && now.Sub(c.at) >= 0 && now.Sub(c.at) < memReadCacheTTL {
		return c.val, c.ok
	}
	c.val, c.ok = read()
	c.at = now
	return c.val, c.ok
}

var vmStatPageKinds = []string{"Pages free", "Pages inactive", "Pages speculative", "Pages purgeable"}

func parseVMStat(out string) (uint64, bool) {
	pageSize, ok := vmStatPageSize(out)
	if !ok {
		return 0, false
	}
	want := make(map[string]bool, len(vmStatPageKinds))
	for _, k := range vmStatPageKinds {
		want[k] = true
	}
	var pages uint64
	sawFree := false
	for _, line := range strings.Split(out, "\n") {
		name, val, found := strings.Cut(line, ":")
		name = strings.TrimSpace(name)
		if !found || !want[name] {
			continue
		}
		n, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(val), "."), 10, 64)
		if err != nil {
			return 0, false
		}
		if name == "Pages free" {
			sawFree = true
		}
		pages += n
	}
	if !sawFree || pages > (1<<62)/pageSize {
		return 0, false
	}
	return pages * pageSize, true
}

func vmStatPageSize(out string) (uint64, bool) {
	first, _, _ := strings.Cut(out, "\n")
	_, rest, found := strings.Cut(first, "page size of ")
	if !found {
		return 0, false
	}
	digits, _, _ := strings.Cut(rest, " ")
	n, err := strconv.ParseUint(digits, 10, 64)
	return n, err == nil && n > 0
}
