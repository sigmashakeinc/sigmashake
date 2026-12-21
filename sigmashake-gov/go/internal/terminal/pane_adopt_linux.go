//go:build linux

package terminal

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

var paneProcRoot = "/proc"

var paneProcTable = paneReadProcTable

var paneBusctlRun = func(ctx context.Context, path string, argv []string) error {
	if testing.Testing() {
		return errors.New("busctl is not run under go test")
	}
	cmd := exec.CommandContext(ctx, path, argv...)
	winhide.Hide(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 200 {
			msg = msg[:200]
		}
		if msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
	}
	return err
}

const (
	paneAdoptCallTimeout = 2 * time.Second
	paneAdoptMaxPids     = 4096
	paneAdoptMaxFailures = 3
	paneAdoptAttempts    = 2
)

func paneParseStat(text string) (paneProc, bool) {
	i := strings.LastIndexByte(text, ')')
	if i < 0 {
		return paneProc{}, false
	}
	f := strings.Fields(text[i+1:])
	if len(f) < 4 || len(f[0]) != 1 {
		return paneProc{}, false
	}
	ppid, err1 := strconv.Atoi(f[1])
	sid, err2 := strconv.Atoi(f[3])
	if err1 != nil || err2 != nil {
		return paneProc{}, false
	}
	return paneProc{ppid: ppid, sid: sid, state: f[0][0]}, true
}

func paneReadProcTable() (map[int]paneProc, error) {
	entries, err := os.ReadDir(paneProcRoot)
	if err != nil {
		return nil, err
	}
	table := make(map[int]paneProc, len(entries))
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(paneProcRoot, e.Name(), "stat"))
		if err != nil {
			continue
		}
		if p, ok := paneParseStat(string(raw)); ok {
			table[pid] = p
		}
	}
	return table, nil
}

func paneMemoryHighScale() (uint32, bool) {
	v, ok := strings.CutPrefix(paneMemoryHigh, "MemoryHigh=")
	if !ok || !strings.HasSuffix(v, "%") {
		return 0, false
	}
	pct, err := strconv.Atoi(strings.TrimSuffix(v, "%"))
	if err != nil || pct < 0 || pct > 100 {
		return 0, false
	}
	return uint32((uint64(pct*100)*math.MaxUint32 + 5000) / 10000), true
}

func paneAdoptCallArgv(unit, owner string, pids []int) []string {
	var props [][]string
	pidProp := []string{"PIDs", "au", strconv.Itoa(len(pids))}
	for _, p := range pids {
		pidProp = append(pidProp, strconv.Itoa(p))
	}
	props = append(props, pidProp,
		[]string{"Slice", "s", paneSlice},
		[]string{"CollectMode", "s", "inactive-or-failed"})
	if w, ok := strings.CutPrefix(paneCPUWeight, "CPUWeight="); ok {
		props = append(props, []string{"CPUWeight", "t", w})
	}
	if s, ok := paneMemoryHighScale(); ok {
		props = append(props, []string{"MemoryHighScale", "u", strconv.FormatUint(uint64(s), 10)})
	}
	if v, ok := strings.CutPrefix(paneTimeoutStop, "TimeoutStopSec="); ok {
		if d, err := time.ParseDuration(v); err == nil {
			props = append(props, []string{"TimeoutStopUSec", "t", strconv.FormatInt(d.Microseconds(), 10)})
		}
	}
	if owner != "" {
		props = append(props,
			[]string{"PartOf", "as", "1", owner},
			[]string{"BindsTo", "as", "1", owner})
	}
	argv := []string{
		"--user", "call", "org.freedesktop.systemd1", "/org/freedesktop/systemd1",
		"org.freedesktop.systemd1.Manager", "StartTransientUnit", "ssa(sv)a(sa(sv))",
		unit, "fail", strconv.Itoa(len(props)),
	}
	for _, p := range props {
		argv = append(argv, p...)
	}
	return append(argv, "0")
}

func paneCgroupKey(text string) string {
	var parts []string
	for _, segs := range paneCgroupPaths(text) {
		parts = append(parts, strings.Join(segs, "/"))
	}
	return strings.Join(parts, "|")
}

func paneInCgroup(pid int, key string) bool {
	raw, err := paneReadPidCgroup(pid)
	if err != nil {
		return false
	}
	return paneCgroupKey(string(raw)) == key
}

func paneAdoptPids(shell int, table map[int]paneProc, self int, key string) ([]int, bool) {
	if !paneAdoptShellOK(shell, table, self, key) {
		return nil, false
	}
	pids := []int{shell}
	for _, pid := range paneTreePids(shell, paneParentMap(table))[1:] {
		if !paneAdoptMovable(pid, table, self, key) {
			continue
		}
		if pids = append(pids, pid); len(pids) >= paneAdoptMaxPids {
			break
		}
	}
	return pids, true
}

func paneAdoptShellOK(shell int, table map[int]paneProc, self int, key string) bool {
	sp, ok := table[shell]
	return ok && shell > 1 && shell != self && sp.ppid == self && sp.sid == shell && sp.state != 'Z' && paneInCgroup(shell, key)
}

func paneAdoptMovable(pid int, table map[int]paneProc, self int, key string) bool {
	return pid != self && table[pid].state != 'Z' && paneInCgroup(pid, key)
}

type paneAdoptResult int

const (
	paneAdoptMoved paneAdoptResult = iota
	paneAdoptSkipped
	paneAdoptFailed
)

func paneAdoptScopeActive(unit string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), paneStopTimeout)
	defer cancel()
	return paneStopRun(ctx, []string{"--user", "is-active", "--quiet", unit}) == nil
}

func paneAdoptShellInScope(pid int, unit string) bool {
	raw, err := paneReadPidCgroup(pid)
	return err == nil && paneScopeFrom(string(raw)) == unit
}

func paneAdoptOne(sh paneAdoptShell, busctl, owner, key string, table map[int]paneProc) paneAdoptResult {
	if paneAdoptReaped(sh.pty.paneReaped()) {
		return paneAdoptSkipped
	}
	self := paneAdoptSelfPid()
	var lastErr error
	for attempt := 0; attempt < paneAdoptAttempts; attempt++ {
		if attempt > 0 {
			var ok bool
			if table, ok = paneAdoptRescan(); !ok {
				return paneAdoptFailed
			}
		}
		pids, ok := paneAdoptPids(sh.pid, table, self, key)
		if !ok {
			return paneAdoptSkipped
		}
		unit := paneUnitName() + ".scope"
		var timedOut bool
		timedOut, lastErr = paneAdoptCall(busctl, owner, unit, pids)
		if res, done := paneAdoptSettle(sh, unit, lastErr, timedOut); done {
			return res
		}
	}
	paneIsolationLogOnce("adopt-call", "adopt of existing panes: StartTransientUnit failed (%v): the pane stays as it is", lastErr)
	return paneAdoptFailed
}

func paneAdoptRescan() (map[int]paneProc, bool) {
	table, err := paneProcTable()
	if err != nil {
		paneIsolationLogOnce("adopt-proc-table", "adopt of existing panes: the process table is not readable (%v): the panes stay as they are", err)
		return nil, false
	}
	return table, true
}

func paneAdoptCall(busctl, owner, unit string, pids []int) (timedOut bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), paneAdoptCallTimeout)
	defer cancel()
	err = paneBusctlRun(ctx, busctl, paneAdoptCallArgv(unit, owner, pids))
	timedOut = err != nil && (ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded))
	return timedOut, err
}

func paneAdoptSettle(sh paneAdoptShell, unit string, err error, timedOut bool) (res paneAdoptResult, done bool) {
	if err == nil {
		paneAdoptDoneOne(sh, unit, true)
		return paneAdoptMoved, true
	}
	if !timedOut {
		return paneAdoptFailed, false
	}
	if paneAdoptScopeActive(unit) && paneAdoptShellInScope(sh.pid, unit) {
		paneAdoptDoneOne(sh, unit, true)
		return paneAdoptMoved, true
	}
	paneAdoptDoneOne(sh, unit, false)
	return paneAdoptFailed, false
}

func paneAdoptDoneOne(sh paneAdoptShell, unit string, told bool) {
	paneKnownScopes.add(unit)
	if told {
		sh.pty.paneAdoptDone(unit)
	}
	if paneStopping.Load() {
		paneStopStraggler(unit)
	}
	if ch := sh.pty.paneReaped(); ch != nil {
		paneAdoptTrimWG.Add(1)
		go func() {
			defer paneAdoptTrimWG.Done()
			<-ch
			paneTrimScope(unit)
		}()
	}
}

func paneAdoptPreflight() (busctl, key string, ok bool) {
	raw, err := paneReadCgroup()
	if err != nil {
		paneIsolationLogOnce("adopt-no-cgroup", "adopt of existing panes: /proc/self/cgroup is not readable (%v): the panes stay as they are", err)
		return "", "", false
	}
	if paneScopeFrom(string(raw)) != "" {
		paneIsolationLogOnce("adopt-in-pane", "adopt of existing panes: this relay runs inside a pane scope: the panes stay as they are")
		return "", "", false
	}
	if key = paneCgroupKey(string(raw)); key == "" {
		paneIsolationLogOnce("adopt-no-cgroup", "adopt of existing panes: the cgroup of this process is unknown: the panes stay as they are")
		return "", "", false
	}
	if busctl, err = paneLookPath("busctl"); err != nil {
		paneIsolationLogOnce("adopt-no-busctl", "adopt of existing panes: busctl not found (%v): the panes stay as they are", err)
		return "", "", false
	}
	if !paneEnvHasUserBus(os.Environ()) {
		paneIsolationLogOnce("adopt-no-bus", "adopt of existing panes: no user bus (XDG_RUNTIME_DIR, DBUS_SESSION_BUS_ADDRESS): the panes stay as they are")
		return "", "", false
	}
	return busctl, key, true
}

type paneAdoptTally struct{ moved, skipped, failed, inARow int }

func (t *paneAdoptTally) add(r paneAdoptResult) {
	switch r {
	case paneAdoptMoved:
		t.moved, t.inARow = t.moved+1, 0
	case paneAdoptSkipped:
		t.skipped++
	default:
		t.failed, t.inARow = t.failed+1, t.inARow+1
	}
}

func paneAdoptLinux(shells []paneAdoptShell) int {
	busctl, key, ok := paneAdoptPreflight()
	if !ok {
		return 0
	}
	owner := paneOwnerUnit()
	table, err := paneProcTable()
	if err != nil {
		paneIsolationLogOnce("adopt-proc-table", "adopt of existing panes: the process table is not readable (%v): the panes stay as they are", err)
		return 0
	}
	var t paneAdoptTally
	for _, sh := range shells {
		if paneStopping.Load() {
			break
		}
		t.add(paneAdoptOne(sh, busctl, owner, key, table))
		if t.inARow >= paneAdoptMaxFailures {
			paneIsolationLogOnce("adopt-stop", "adopt of existing panes: %d panes in a row failed: the adopt stops", t.inARow)
			break
		}
	}
	if t.moved+t.failed > 0 {
		paneIsolationLogOnce("adopt-summary", "adopted %d of %d existing panes into their own scopes (%d skipped, %d failed)", t.moved, len(shells), t.skipped, t.failed)
	}
	return t.moved
}

func init() { paneAdoptBackend = paneAdoptLinux }
