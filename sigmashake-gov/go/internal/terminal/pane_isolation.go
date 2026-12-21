package terminal

import (
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const paneIsolationEnv = "SSG_PANE_ISOLATION"

func paneIsolationEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(paneIsolationEnv))) {
	case "0", "off", "false":
		return false
	}
	return true
}

type paneScoper interface{ PaneScope() string }

const paneStopTimeout = 2 * time.Second

var (
	paneStopGOOS  = runtime.GOOS
	paneSelfScope = func() string { return "" }
	paneStopRun   = func(ctx context.Context, argv []string) error {
		if testing.Testing() {
			return nil
		}
		path, err := exec.LookPath("systemctl")
		if err != nil {
			return err
		}
		cmd := exec.CommandContext(ctx, path, argv...)
		winhide.Hide(cmd)
		return cmd.Run()
	}
)

var paneStateRun = func(ctx context.Context, argv []string) ([]byte, error) {
	if testing.Testing() {
		return nil, errors.New("pane state query: not under go test")
	}
	path, err := exec.LookPath("systemctl")
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, path, argv...)
	winhide.Hide(cmd)
	out, err := cmd.Output()
	if _, ok := paneExitCode(err); ok && len(out) > 0 {
		return out, nil
	}
	return out, err
}

type paneScopeSet struct {
	mu sync.Mutex
	m  map[string]struct{}
}

var paneKnownScopes paneScopeSet

func (s *paneScopeSet) add(unit string) {
	if unit == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]struct{}{}
	}
	s.m[unit] = struct{}{}
}

func (s *paneScopeSet) remove(units []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range units {
		delete(s.m, u)
	}
}

func (s *paneScopeSet) list() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.m))
	for u := range s.m {
		out = append(out, u)
	}
	return out
}

func (s *paneScopeSet) reset() {
	s.mu.Lock()
	s.m = nil
	s.mu.Unlock()
}

func (h *Hub) paneScopeUnits() []string {
	h.mu.RLock()
	sessions := make([]*Session, 0, len(h.sessions))
	for _, s := range h.sessions {
		sessions = append(sessions, s)
	}
	h.mu.RUnlock()

	self := paneSelfScope()
	seen := map[string]bool{}
	var units []string
	take := func(u string) {
		if u != "" && u != self && !seen[u] {
			seen[u] = true
			units = append(units, u)
		}
	}
	for _, s := range sessions {
		s.mu.Lock()
		pty := s.pty
		s.mu.Unlock()
		if sc, ok := pty.(paneScoper); ok {
			take(sc.PaneScope())
		}
	}
	for _, u := range paneKnownScopes.list() {
		take(u)
	}
	sort.Strings(units)
	return units
}

func (h *Hub) StopPaneScopes() {
	if paneStopGOOS != "linux" {
		return
	}
	paneStopping.Store(true)
	units := h.paneScopeUnits()
	if len(units) == 0 {
		return
	}
	paneStopUnits(units)
}

var paneStopping atomic.Bool

const paneStopUnitNotLoaded = 5

func paneExitCode(err error) (int, bool) {
	var ee interface{ ExitCode() int }
	if errors.As(err, &ee) {
		return ee.ExitCode(), true
	}
	return 0, false
}

func paneStopArgv(units []string) []string {
	return append([]string{"--user", "stop", "--no-block"}, units...)
}

func paneStopGone(err error) bool {
	if err == nil {
		return true
	}
	code, ok := paneExitCode(err)
	return ok && code == paneStopUnitNotLoaded
}

func paneStopEach(ctx context.Context, units []string) (failed []string, last error) {
	for _, u := range units {
		if err := paneStopRun(ctx, paneStopArgv([]string{u})); !paneStopGone(err) {
			failed, last = append(failed, u), err
		}
	}
	return failed, last
}

func paneStopRetry(ctx context.Context, units []string) (failed []string, last error) {
	if active, ok := paneActiveUnits(ctx, units); ok && len(active) < len(units) {
		if len(active) == 0 {
			return nil, nil
		}
		if err := paneStopRun(ctx, paneStopArgv(active)); err == nil {
			return nil, nil
		}
		units = active
	}
	return paneStopEach(ctx, units)
}

func paneStopUnits(units []string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), paneStopTimeout)
	defer cancel()
	err := paneStopRun(ctx, paneStopArgv(units))
	if err == nil {
		paneKnownScopes.remove(units)
		return true
	}
	failed := []string(nil)
	if len(units) > 1 {
		failed, err = paneStopRetry(ctx, units)
	} else if !paneStopGone(err) {
		failed = units
	}
	paneKnownScopes.remove(paneUnitsWithout(units, failed))
	if len(failed) == 0 {
		return true
	}
	exit := "none"
	if code, ok := paneExitCode(err); ok {
		exit = strconv.Itoa(code)
	}
	paneLogf("[terminal] pane isolation: systemctl --user stop failed (exit code %s: %v): %d of %d pane scopes may not have stopped", exit, err, len(failed), len(units))
	return false
}

func paneActiveFromStates(units []string, out []byte) ([]string, bool) {
	text := strings.TrimSpace(string(out))
	if text == "" {
		return nil, false
	}
	lines := strings.Split(text, "\n")
	if len(lines) != len(units) {
		return nil, false
	}
	active := make([]string, 0, len(units))
	for i, u := range units {
		switch strings.TrimSpace(lines[i]) {
		case "inactive", "failed":
		default:
			active = append(active, u)
		}
	}
	return active, true
}

func paneActiveUnits(ctx context.Context, units []string) ([]string, bool) {
	out, err := paneStateRun(ctx, append([]string{"--user", "is-active"}, units...))
	if err != nil {
		return nil, false
	}
	return paneActiveFromStates(units, out)
}

func paneUnitsWithout(all, skip []string) []string {
	out := make([]string, 0, len(all))
	for _, u := range all {
		if !slices.Contains(skip, u) {
			out = append(out, u)
		}
	}
	return out
}

func paneStopStraggler(unit string) {
	if unit == "" || unit == paneSelfScope() {
		return
	}
	paneStopUnits([]string{unit})
}

var (
	paneTrimWait = func() time.Duration {
		if testing.Testing() {
			return 0
		}
		return 2 * time.Second
	}()
	paneTrimPoll = 100 * time.Millisecond
)

func paneUnitInactive(unit string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), paneStopTimeout)
	defer cancel()
	code, ok := paneExitCode(paneStopRun(ctx, []string{"--user", "is-active", "--quiet", unit}))
	return ok && code == 3
}

func paneTrimScope(unit string) {
	if unit == "" {
		return
	}
	deadline := time.Now().Add(paneTrimWait)
	for {
		if paneUnitInactive(unit) {
			paneKnownScopes.remove([]string{unit})
			return
		}
		if !time.Now().Before(deadline) {
			return
		}
		time.Sleep(paneTrimPoll)
	}
}

var paneLogf = log.Printf

var paneLogSeen sync.Map

func paneIsolationLogOnce(key, format string, args ...any) {
	if _, seen := paneLogSeen.LoadOrStore(key, struct{}{}); seen {
		return
	}
	paneLogf("[terminal] pane isolation: "+format, args...)
}
