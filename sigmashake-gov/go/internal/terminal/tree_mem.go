package terminal

import (
	"sort"
	"sync"
	"time"
)

type procRow struct {
	pid  int
	ppid int
	rss  uint64
	swap uint64
}

type procTable struct {
	rows map[int]procRow
	kids map[int][]int
}

type treeReading struct {
	mem   HibernateMem
	procs int
	ok    bool
}

func newProcTable(rows []procRow) *procTable {
	t := &procTable{
		rows: make(map[int]procRow, len(rows)),
		kids: make(map[int][]int, len(rows)),
	}
	for _, r := range rows {
		t.rows[r.pid] = r
	}
	for pid, r := range t.rows {
		if r.ppid != pid {
			t.kids[r.ppid] = append(t.kids[r.ppid], pid)
		}
	}
	for _, kids := range t.kids {
		sort.Ints(kids)
	}
	return t
}

func walkTree(root int, children func(pid int) []int, visit func(pid int)) {
	type queued struct{ pid, depth int }
	queue := []queued{{pid: root}}
	seen := map[int]bool{root: true}
	for visited := 0; len(queue) > 0 && visited < liveAgentMaxNodes; visited++ {
		cur := queue[0]
		queue = queue[1:]
		visit(cur.pid)
		if cur.depth >= liveAgentMaxDepth {
			continue
		}
		for _, kid := range children(cur.pid) {
			if !seen[kid] {
				seen[kid] = true
				queue = append(queue, queued{pid: kid, depth: cur.depth + 1})
			}
		}
	}
}

func (t *procTable) members(root int) []int {
	if _, ok := t.rows[root]; !ok {
		return nil
	}
	var out []int
	walkTree(root, func(pid int) []int { return t.kids[pid] }, func(pid int) { out = append(out, pid) })
	return out
}

func (t *procTable) sum(root int) (mem HibernateMem, procs int, ok bool) {
	pids := t.members(root)
	if len(pids) == 0 {
		return mem, 0, false
	}
	for _, pid := range pids {
		r := t.rows[pid]
		mem.RSSBytes += r.rss
		mem.SwapBytes += r.swap
	}
	return mem, len(pids), true
}

func (t *procTable) sumTrees(roots []int) map[int]treeReading {
	out := make(map[int]treeReading, len(roots))
	for _, root := range roots {
		mem, procs, ok := t.sum(root)
		out[root] = treeReading{mem: mem, procs: procs, ok: ok}
	}
	return out
}

func linkIsStale(created func(pid int) (uint64, bool), parent, child int) bool {
	cc, cok := created(child)
	pc, pok := created(parent)
	return cok && pok && cc < pc
}

func freshChildren(children func(pid int) []int, created func(pid int) (uint64, bool)) func(pid int) []int {
	return func(pid int) []int {
		kids := children(pid)
		out := make([]int, 0, len(kids))
		for _, kid := range kids {
			if !linkIsStale(created, pid, kid) {
				out = append(out, kid)
			}
		}
		return out
	}
}

const procTableCacheTTL = time.Second

type procTableCache struct {
	mu   sync.Mutex
	at   time.Time
	tab  *procTable
	read func() *procTable
	now  func() time.Time
}

func newProcTableCache(read func() *procTable) *procTableCache {
	return &procTableCache{read: read, now: time.Now}
}

func (c *procTableCache) get() *procTable {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tab != nil {
		if age := c.now().Sub(c.at); age >= 0 && age < procTableCacheTTL {
			return c.tab
		}
	}
	c.tab = c.read()
	c.at = c.now()
	return c.tab
}

func (c *procTableCache) sumTrees(roots []int) map[int]treeReading {
	return c.get().sumTrees(roots)
}
