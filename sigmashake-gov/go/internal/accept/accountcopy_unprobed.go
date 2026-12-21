package accept

import (
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const unprobedKeyPrefix = "acctcopy-unprobed:"

type claudePidLister interface {
	ClaudePids() []int
}

var _ claudePidLister = (*terminal.Session)(nil)

type unprobedEntry struct {
	pid int
	key string
}

func claudePidsOf(t Target) []int {
	l, ok := t.(claudePidLister)
	if !ok {
		return nil
	}
	pids := slices.Clone(l.ClaudePids())
	slices.Sort(pids)
	return pids
}

func osPidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	defer p.Release()
	err = p.Signal(syscall.Signal(0))
	return err == nil || errors.Is(err, syscall.EPERM)
}

func (e *Engine) unprobedKey(t Target, id string) string {
	pids := claudePidsOf(t)
	e.mu.Lock()
	defer e.mu.Unlock()
	if key, pid := e.heldKeyLocked(id); key != "" && (slices.Contains(pids, pid) || e.pidAlive(pid)) {
		return key
	}
	mem, has := e.unprobed[id]
	if len(pids) == 0 || (has && (slices.Contains(pids, mem.pid) || e.pidAlive(mem.pid))) {
		return mem.key
	}
	mem = unprobedEntry{pid: pids[0], key: unprobedKeyPrefix + id + ":" + strconv.Itoa(pids[0])}
	if e.unprobed == nil {
		e.unprobed = map[string]unprobedEntry{}
	}
	e.unprobed[id] = mem
	return mem.key
}

func keyClaudePid(key string) int {
	if rest, ok := strings.CutPrefix(key, unprobedKeyPrefix); ok {
		pid, err := strconv.Atoi(rest[strings.LastIndex(rest, ":")+1:])
		if err != nil || pid <= 0 {
			return 0
		}
		return pid
	}
	f := strings.Split(key, "|")
	if len(f) < 4 {
		return 0
	}
	pid, err := strconv.Atoi(f[len(f)-2])
	if err != nil || pid <= 0 {
		return 0
	}
	return pid
}

func (e *Engine) heldKeyLocked(id string) (string, int) {
	for _, key := range []string{e.acctRepeats[id].key, e.acted[id].key} {
		if pid := keyClaudePid(key); pid > 0 {
			return key, pid
		}
	}
	return "", 0
}

func (e *Engine) dropUnprobed(id string) {
	e.mu.Lock()
	delete(e.unprobed, id)
	e.mu.Unlock()
}

func (e *Engine) viewOf(t Target) terminal.AcceptView {
	return e.keyView(t, t.AcceptView())
}

func (e *Engine) keyView(t Target, v terminal.AcceptView) terminal.AcceptView {
	if !probeEmpty(v) {
		e.dropUnprobed(v.ID)
		return v
	}
	v.StateKey = e.unprobedKey(t, v.ID)
	return v
}

func probeEmpty(v terminal.AcceptView) bool {
	return v.IsClaude && !v.Dormant && v.StateKey == "" && v.ClaudeState == "" && v.ClaudeSessionID == ""
}
