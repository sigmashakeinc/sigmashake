//go:build linux

package terminal

import (
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type hibernateProc struct {
	pid   int
	start string
}

func sessionTreeMem(s *Session) (HibernateMem, bool) {
	mem, _, ok := treeMemAt("/proc", s.ptyPid())
	return mem, ok
}

func snapshotSessionTree(s *Session) func() int {
	_, procs, ok := treeMemAt("/proc", s.ptyPid())
	if !ok {
		return func() int { return 0 }
	}
	return func() int {
		return reapProcsAt("/proc", procs, syscall.Kill, time.Sleep)
	}
}

func detectShellForeignJobs(s *Session) bool {
	return shellForeignJobAt("/proc", s.ptyPid())
}

func shellForeignJobAt(root string, shell int) bool {
	if shell <= 0 {
		return true
	}
	if _, _, ok := readStatusKB(root, shell); !ok {
		return true
	}
	children, comm := procTreeAccessorsAt(root)
	_, cpid := liveAgentPidFromTree(shell, children, comm, claudeCommOnly)
	if cpid == 0 {
		return true
	}
	parent := shellParentsTo(shell, cpid, children)
	if _, ok := parent[cpid]; !ok {
		return true
	}
	return shellPathHasForeignKid(shell, cpid, parent, children)
}

func shellParentsTo(shell, cpid int, children func(int) []int) map[int]int {
	parent := map[int]int{shell: 0}
	queue := []int{shell}
	for visited := 0; len(queue) > 0 && visited < liveAgentMaxNodes; visited++ {
		cur := queue[0]
		queue = queue[1:]
		if cur == cpid {
			break
		}
		for _, kid := range children(cur) {
			if _, seen := parent[kid]; !seen {
				parent[kid] = cur
				queue = append(queue, kid)
			}
		}
	}
	return parent
}

func shellPathHasForeignKid(shell, cpid int, parent map[int]int, children func(int) []int) bool {
	next := map[int]int{}
	for n := cpid; n != shell; n = parent[n] {
		next[parent[n]] = n
	}
	for anc, on := range next {
		for _, kid := range children(anc) {
			if kid != on {
				return true
			}
		}
	}
	return false
}

func treeMemAt(root string, shell int) (mem HibernateMem, procs []hibernateProc, ok bool) {
	children, _ := procTreeAccessorsAt(root)
	return treeMemWith(root, shell, children)
}

func treeMemWith(root string, shell int, children func(int) []int) (mem HibernateMem, procs []hibernateProc, ok bool) {
	if shell <= 0 {
		return mem, nil, false
	}
	if _, _, rok := readStatusKB(root, shell); !rok {
		return mem, nil, false
	}
	walkTree(shell, children, func(pid int) {
		if rss, swap, rok := readStatusKB(root, pid); rok {
			mem.RSSBytes += rss << 10
			mem.SwapBytes += swap << 10
		}
		if start, sok := readStartTime(root, pid); sok {
			procs = append(procs, hibernateProc{pid: pid, start: start})
		}
	})
	return mem, procs, true
}

const sampleWorkers = 8

func sampleTrees(roots []int) map[int]treeReading {
	children, _ := procTreeAccessorsAt("/proc")
	out := make(map[int]treeReading, len(roots))
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		sem = make(chan struct{}, sampleWorkers)
	)
	for _, root := range roots {
		wg.Add(1)
		sem <- struct{}{}
		go func(root int) {
			defer func() { <-sem; wg.Done() }()
			mem, procs, ok := treeMemWith("/proc", root, children)
			mu.Lock()
			out[root] = treeReading{mem: mem, procs: len(procs), ok: ok}
			mu.Unlock()
		}(root)
	}
	wg.Wait()
	return out
}

func readStatusKB(root string, pid int) (rssKB, swapKB uint64, ok bool) {
	data, err := readCapped(procPathAt(root, pid, "status"))
	if err != nil {
		return 0, 0, false
	}
	for _, line := range strings.Split(string(data), "\n") {
		switch {
		case strings.HasPrefix(line, "VmRSS:"):
			rssKB = parseKB(line[len("VmRSS:"):])
		case strings.HasPrefix(line, "VmSwap:"):
			swapKB = parseKB(line[len("VmSwap:"):])
		}
	}
	return rssKB, swapKB, true
}

func parseKB(rest string) uint64 {
	f := strings.Fields(rest)
	if len(f) == 0 {
		return 0
	}
	n, err := strconv.ParseUint(f[0], 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func readStartTime(root string, pid int) (string, bool) {
	data, err := os.ReadFile(procPathAt(root, pid, "stat"))
	if err != nil {
		return "", false
	}
	return parseStatStartTime(string(data))
}

func statIsZombie(stat string) bool {
	i := strings.LastIndexByte(stat, ')')
	if i < 0 || i+2 >= len(stat) {
		return false
	}
	f := strings.Fields(stat[i+2:])
	return len(f) > 0 && (f[0] == "Z" || f[0] == "X")
}

func reapProcsAt(root string, procs []hibernateProc, kill func(pid int, sig syscall.Signal) error, sleep func(time.Duration)) int {
	left := hibernateProcsAlive(root, procs)
	if len(left) == 0 {
		return 0
	}
	for _, p := range left {
		_ = kill(p.pid, syscall.SIGTERM)
	}
	sleep(hibernateReapGrace)
	for _, p := range hibernateProcsAlive(root, left) {
		_ = kill(p.pid, syscall.SIGKILL)
	}
	return len(left)
}

func hibernateProcsAlive(root string, procs []hibernateProc) []hibernateProc {
	var out []hibernateProc
	for _, p := range procs {
		if hibernateProcAlive(root, p) {
			out = append(out, p)
		}
	}
	return out
}

func hibernateProcAlive(root string, p hibernateProc) bool {
	if p.pid <= 1 || p.pid == os.Getpid() {
		return false
	}
	data, err := os.ReadFile(procPathAt(root, p.pid, "stat"))
	if err != nil || statIsZombie(string(data)) {
		return false
	}
	start, ok := parseStatStartTime(string(data))
	return ok && start == p.start
}
