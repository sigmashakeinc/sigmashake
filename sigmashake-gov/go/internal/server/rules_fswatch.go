package server

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/rulewatch"
)

const rulesFSWatchDebounce = 250 * time.Millisecond

type rulesWatchBackend interface {
	Start(onEvent func())
	Stop()
}

var (
	rulesFSWatchNew          = func(dir string) (rulesWatchBackend, error) { return rulewatch.New(dir) }
	rulesFSWatchPollInterval = rulewatch.DefaultPollInterval
)

type rulesFSWatcher struct {
	w rulesWatchBackend

	mu    sync.Mutex
	timer *time.Timer
}

func rulesFSWatchAutoStartAllowed() bool {
	if os.Getenv("SSG_TEST_ALLOW_RULES_FSWATCH") == "1" {
		return true
	}
	return !testing.Testing()
}

func (r *Router) startRulesFSWatch() {
	dir := r.rulesDir()
	if dir == "" {
		return
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return
	}

	w, err := rulesFSWatchNew(dir)
	if errors.Is(err, rulewatch.ErrUnsupported) {
		w, err = rulewatch.NewMtimePoller([]string{dir}, rulesFSWatchPollInterval), nil
	}
	if err != nil {
		fmt.Fprintf(os.Stderr,
			"server: rules filesystem watch on %s: %v (external .rules edits will not live-push to the dashboard until restart)\n",
			dir, err)
		return
	}

	fsw := &rulesFSWatcher{w: w}
	r.rulesFSWatcherMu.Lock()
	r.rulesFSWatcher = fsw
	r.rulesFSWatcherMu.Unlock()

	w.Start(func() {
		fsw.mu.Lock()
		defer fsw.mu.Unlock()
		if fsw.timer != nil {
			fsw.timer.Stop()
		}
		fsw.timer = time.AfterFunc(rulesFSWatchDebounce, func() {
			r.hub.Broadcast("rules-changed", nil)
		})
	})
}

func (r *Router) stopRulesFSWatch() {
	r.rulesFSWatcherMu.Lock()
	fsw := r.rulesFSWatcher
	r.rulesFSWatcherMu.Unlock()
	if fsw == nil {
		return
	}
	fsw.w.Stop()
	fsw.mu.Lock()
	if fsw.timer != nil {
		fsw.timer.Stop()
	}
	fsw.mu.Unlock()
}
