//go:build !windows

package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const (
	paneSlice        = "app-ssgpanes.slice"
	paneCPUWeight    = "CPUWeight=100"
	paneMemoryHigh   = "MemoryHigh=50%"
	paneTimeoutStop  = "TimeoutStopSec=20s"
	paneNiceLevel    = "5"
	paneDarwinNice   = "/usr/bin/nice"
	paneFastExit     = time.Second
	paneProbeTimeout = 2 * time.Second
)

type paneKind string

const (
	paneKindDirect paneKind = "direct"
	paneKindScope  paneKind = "scope"
	paneKindNice   paneKind = "nice"
)

var (
	paneGOOS       = runtime.GOOS
	paneLookPath   = exec.LookPath
	paneStat       = os.Stat
	paneReadCgroup = func() ([]byte, error) { return os.ReadFile("/proc/self/cgroup") }
	paneProbeRun   = func(ctx context.Context, path string, argv []string) error {
		cmd := exec.CommandContext(ctx, path, argv...)
		winhide.Hide(cmd)
		return cmd.Run()
	}
	paneScopeProbe = paneProbeScope
)

var paneProbeSeq atomic.Uint64

func paneProbeScope() bool {
	path, err := paneLookPath("systemd-run")
	if err != nil {
		return false
	}
	unit := fmt.Sprintf("ssg-pane-probe-%x-%d", time.Now().UnixNano(), paneProbeSeq.Add(1))
	argv := append(paneScopeArgv(unit, paneOwnerUnit()), "true")
	ctx, cancel := context.WithTimeout(context.Background(), paneProbeTimeout)
	defer cancel()
	return paneProbeRun(ctx, path, argv) == nil
}

var (
	paneUserManagerRE = lazyRe(`^user@[0-9]+\.service$`)
	paneOwnerRE       = lazyRe(`^[A-Za-z0-9:_.@-]+\.service$`)
)

func paneCgroupPaths(text string) [][]string {
	var paths [][]string
	for _, line := range strings.Split(text, "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), ":", 3)
		if len(parts) != 3 || !((parts[0] == "0" && parts[1] == "") || parts[1] == "name=systemd") {
			continue
		}
		paths = append(paths, strings.Split(strings.Trim(parts[2], "/"), "/"))
	}
	return paths
}

func paneOwnerUnit() string {
	raw, err := paneReadCgroup()
	if err != nil {
		return ""
	}
	return paneOwnerUnitFrom(string(raw))
}

func paneOwnScope() string {
	raw, err := paneReadCgroup()
	if err != nil {
		return ""
	}
	return paneScopeFrom(string(raw))
}

func init() { paneSelfScope = paneOwnScope }

func paneOwnerUnitFrom(text string) string {
	for _, segs := range paneCgroupPaths(text) {
		last := segs[len(segs)-1]
		if !paneOwnerRE().MatchString(last) || paneUserManagerRE().MatchString(last) {
			continue
		}
		for _, seg := range segs[:len(segs)-1] {
			if paneUserManagerRE().MatchString(seg) {
				return last
			}
		}
	}
	return ""
}

func paneScopeArgv(unit, owner string) []string {
	argv := []string{
		"--user", "--scope", "--quiet", "--collect",
		"--slice=" + paneSlice, "--unit=" + unit,
		"-p", paneCPUWeight, "-p", paneMemoryHigh, "-p", paneTimeoutStop,
	}
	if owner != "" {
		argv = append(argv, "-p", "PartOf="+owner, "-p", "BindsTo="+owner)
	}
	return append(argv, "--")
}

func paneScopeUnit(cmd *exec.Cmd, kind paneKind) string {
	if kind != paneKindScope || cmd == nil {
		return ""
	}
	for _, a := range cmd.Args {
		if name, ok := strings.CutPrefix(a, "--unit="); ok {
			return name + ".scope"
		}
	}
	return ""
}

var paneReadPidCgroup = func(pid int) ([]byte, error) {
	return os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
}

var paneScopeRE = lazyRe(`^ssg-pane-[A-Za-z0-9_.-]+\.scope$`)

func paneScopeOfPid(pid int) string {
	if pid <= 0 {
		return ""
	}
	raw, err := paneReadPidCgroup(pid)
	if err != nil {
		return ""
	}
	return paneScopeFrom(string(raw))
}

func paneScopeFrom(text string) string {
	for _, segs := range paneCgroupPaths(text) {
		if len(segs) < 2 {
			continue
		}
		if last := segs[len(segs)-1]; segs[len(segs)-2] == paneSlice && paneScopeRE().MatchString(last) {
			return last
		}
	}
	return ""
}

type paneScopeState struct {
	mu     sync.Mutex
	probed bool
	ok     bool
}

var paneScopeCache paneScopeState

func (s *paneScopeState) available() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.probed {
		s.ok, s.probed = paneScopeProbe(), true
	}
	return s.ok
}

func (s *paneScopeState) reprobe() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ok, s.probed = paneScopeProbe(), true
	return s.ok
}

func (s *paneScopeState) reset() {
	s.mu.Lock()
	s.ok, s.probed = false, false
	s.mu.Unlock()
}

var paneWrapNow = func() bool { return !testing.Testing() && paneIsolationEnabled() }

var paneUnitSeq atomic.Uint64

func paneUnitName() string {
	return fmt.Sprintf("ssg-pane-%x-%d", time.Now().UnixNano(), paneUnitSeq.Add(1))
}

func paneEnvHasUserBus(env []string) bool {
	var xdg, dbus string
	for _, kv := range env {
		switch {
		case strings.HasPrefix(kv, "XDG_RUNTIME_DIR="):
			xdg = kv[len("XDG_RUNTIME_DIR="):]
		case strings.HasPrefix(kv, "DBUS_SESSION_BUS_ADDRESS="):
			dbus = kv[len("DBUS_SESSION_BUS_ADDRESS="):]
		}
	}
	return xdg != "" || dbus != ""
}

func panePrefix(goos string, env []string) ([]string, paneKind) {
	switch goos {
	case "darwin":
		if _, err := paneStat(paneDarwinNice); err != nil {
			paneIsolationLogOnce("darwin-no-nice", "%s is missing: panes start without a priority split", paneDarwinNice)
			return nil, paneKindDirect
		}
		return []string{paneDarwinNice, "-n", paneNiceLevel}, paneKindNice
	case "linux":
		if prefix, ok := paneScopePrefix(env); ok {
			return prefix, paneKindScope
		}
	}
	return paneNicePrefix()
}

func paneScopePrefix(env []string) ([]string, bool) {
	if !paneScopeCache.available() {
		paneIsolationLogOnce("no-scope", "no systemd user scope on this host: panes use nice")
		return nil, false
	}
	if !paneEnvHasUserBus(env) {
		paneIsolationLogOnce("no-bus", "the pane environment has no user bus (XDG_RUNTIME_DIR, DBUS_SESSION_BUS_ADDRESS): no scope")
		return nil, false
	}
	path, err := paneLookPath("systemd-run")
	if err != nil {
		paneIsolationLogOnce("no-systemd-run", "systemd-run not found (%v): panes use nice", err)
		return nil, false
	}
	return append([]string{path}, paneScopeArgv(paneUnitName(), paneOwnerUnit())...), true
}

func paneNicePrefix() ([]string, paneKind) {
	path, err := paneLookPath("nice")
	if err != nil {
		paneIsolationLogOnce("no-nice", "nice not found (%v): panes start without a priority split", err)
		return nil, paneKindDirect
	}
	return []string{path, "-n", paneNiceLevel}, paneKindNice
}

func paneCommand(shell string, args, env []string, dir string, slave *os.File, wrap bool) (*exec.Cmd, paneKind) {
	name, argv, kind := shell, args, paneKindDirect
	if wrap && !strings.HasPrefix(shell, "-") {
		if prefix, k := panePrefix(paneGOOS, env); k != paneKindDirect {
			name, kind = prefix[0], k
			argv = append(append(append([]string(nil), prefix[1:]...), shell), args...)
			paneIsolationLogOnce("mode-"+string(k), "new panes start through %s", prefix[0])
		}
	}
	cmd := exec.Command(name, argv...)
	winhide.Hide(cmd)
	cmd.Env = env
	cmd.Dir = dir
	cmd.Stdin = slave
	cmd.Stdout = slave
	cmd.Stderr = slave
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
		Ctty:    3,
	}
	cmd.ExtraFiles = []*os.File{slave}
	return cmd, kind
}

func paneWrapStartFailed(kind paneKind, name string, err error) error {
	paneIsolationLogOnce("start-"+string(kind), "start through the %s wrapper failed for %s (%v): the pane starts direct", kind, name, err)
	if kind == paneKindScope && errors.Is(err, fs.ErrNotExist) {
		paneScopeCache.reprobe()
	}
	return fmt.Errorf("start through the %s wrapper (%s) failed: %w", kind, name, err)
}

func paneWrapEnabled() bool { return !paneStopping.Load() && paneWrapNow() }

func paneStartError(shell, dir string, serr, wrapFailed error) error {
	what := fmt.Sprintf("pty: start shell %q", shell)
	if dir != "" {
		what += fmt.Sprintf(" in %q", dir)
	}
	if wrapFailed != nil {
		return fmt.Errorf("%s: %w (the pane first failed: %v)", what, serr, wrapFailed)
	}
	return fmt.Errorf("%s: %w", what, serr)
}

func paneTrack(cmd *exec.Cmd, kind paneKind, started time.Time) (string, <-chan struct{}) {
	scope := paneScopeUnit(cmd, kind)
	paneKnownScopes.add(scope)
	if scope != "" && paneStopping.Load() {
		paneStopStraggler(scope)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		paneReap(cmd, kind, started)
		paneTrimScope(scope)
	}()
	return scope, done
}

func paneWatchAdopted(proc *os.Process, scope string) <-chan struct{} {
	if proc == nil {
		return nil
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = proc.Wait()
		paneTrimScope(scope)
	}()
	return done
}

func paneWrapName(cmd *exec.Cmd, kind paneKind) string {
	if unit := paneScopeUnit(cmd, kind); unit != "" {
		return unit
	}
	return cmd.Path
}

func paneScopesEnvValue() string {
	self := paneSelfScope()
	units := []string{}
	for _, u := range paneKnownScopes.list() {
		if u != self {
			units = append(units, u)
		}
	}
	sort.Strings(units)
	raw, err := json.Marshal(units)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

func adoptPaneScopes(raw string) int {
	if raw == "" {
		return 0
	}
	var units []string
	if err := json.Unmarshal([]byte(raw), &units); err != nil {
		log.Printf("[terminal/inherit] corrupt %s: %v - the pane scopes of the old image are not adopted", envTermInheritScopes, err)
		return 0
	}
	self := paneSelfScope()
	n := 0
	for _, u := range units {
		if u == self || !paneScopeRE().MatchString(u) {
			continue
		}
		paneKnownScopes.add(u)
		n++
	}
	return n
}

func paneReap(cmd *exec.Cmd, kind paneKind, started time.Time) {
	_ = cmd.Wait()
	if kind != paneKindScope || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 || time.Since(started) > paneFastExit {
		return
	}
	if !paneScopeCache.reprobe() {
		paneIsolationLogOnce("scope-lost", "systemd-run for %s exited %d within %v and the probe fails now: later panes use nice",
			paneScopeUnit(cmd, kind), cmd.ProcessState.ExitCode(), paneFastExit)
	}
}
