package terminal

import (
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
)

const paneAdoptEnv = "SSG_PANE_ADOPT_EXISTING"

func paneAdoptEnabled() bool {
	if !paneIsolationEnabled() {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv(paneAdoptEnv))) {
	case "0", "off", "false":
		return false
	}
	return true
}

type paneAdoptee interface {
	Pid() int
	paneNeedsAdopt() bool
	paneAdoptDone(unit string)
	paneReaped() <-chan struct{}
}

type paneAdoptShell struct {
	pid int
	pty paneAdoptee
}

var paneAdoptBackend func(shells []paneAdoptShell) int

var paneAdoptTrimWG sync.WaitGroup

func (h *Hub) paneAdoptCandidates() []paneAdoptShell {
	h.mu.RLock()
	sessions := make([]*Session, 0, len(h.sessions))
	for _, s := range h.sessions {
		sessions = append(sessions, s)
	}
	h.mu.RUnlock()

	var out []paneAdoptShell
	for _, s := range sessions {
		s.mu.Lock()
		pty := s.pty
		s.mu.Unlock()
		a, ok := pty.(paneAdoptee)
		if !ok {
			continue
		}
		if pid := a.Pid(); pid > 0 && a.paneNeedsAdopt() {
			out = append(out, paneAdoptShell{pid: pid, pty: a})
		}
	}
	return out
}

func (h *Hub) AdoptExistingPanes() int {
	if !paneAdoptEnabled() || paneStopping.Load() || paneAdoptBackend == nil {
		return 0
	}
	shells := h.paneAdoptCandidates()
	if len(shells) == 0 {
		return 0
	}
	return paneAdoptBackend(shells)
}

var paneAdoptStart = func(h *Hub) {
	if testing.Testing() {
		return
	}
	go h.AdoptExistingPanes()
}

func paneTreePids(root int, parent map[int]int) []int {
	return paneTreePidsIf(root, parent, nil)
}

func paneTreePidsIf(root int, parent map[int]int, keep func(parent, child int) bool) []int {
	if root <= 1 {
		return nil
	}
	children := make(map[int][]int, len(parent))
	for pid, ppid := range parent {
		if pid > 1 && pid != ppid {
			children[ppid] = append(children[ppid], pid)
		}
	}
	seen := map[int]bool{root: true}
	out := []int{root}
	for i := 0; i < len(out); i++ {
		kids := children[out[i]]
		sort.Ints(kids)
		for _, k := range kids {
			if !seen[k] && (keep == nil || keep(out[i], k)) {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	return out
}

func paneTreePidsVerified(root int, parent map[int]int, created func(pid int) (uint64, bool)) []int {
	return paneTreePidsIf(root, parent, func(par, child int) bool {
		pt, ok1 := created(par)
		ct, ok2 := created(child)
		return ok1 && ok2 && ct >= pt
	})
}

type paneAdoptMarks struct {
	m  sync.Map
	wg *sync.WaitGroup
}

func (s *paneAdoptMarks) mark(key any, gone <-chan struct{}) {
	s.m.Store(key, struct{}{})
	if gone == nil {
		return
	}
	wg := s.wg
	if wg == nil {
		wg = &paneAdoptTrimWG
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-gone
		s.m.Delete(key)
	}()
}

func (s *paneAdoptMarks) done(key any) bool {
	_, ok := s.m.Load(key)
	return ok
}

func paneAdoptSameProcess(cached uint64, cachedOK bool, now uint64, nowOK bool) bool {
	return cachedOK && nowOK && cached == now
}

func paneAdoptJobPolicy(policy paneJobPolicy) paneJobPolicy {
	policy.LimitFlags &^= jobLimitKillOnJobClose
	return policy
}

func paneAdoptReaped(ch <-chan struct{}) bool {
	if ch == nil {
		return false
	}
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

var paneAdoptSelfPid = os.Getpid
