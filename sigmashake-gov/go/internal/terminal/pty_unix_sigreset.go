//go:build !windows

package terminal

import (
	"os"
	"os/signal"
	"sync"
	"syscall"
)

var paneResetSignals = []os.Signal{syscall.SIGINT, syscall.SIGHUP}

var (
	paneSigMu    sync.Mutex
	paneSigDrop  chan os.Signal
	paneSigMoved []os.Signal
)

func recordPaneSigMoved(sig os.Signal) {
	for _, m := range paneSigMoved {
		if m == sig {
			return
		}
	}
	paneSigMoved = append(paneSigMoved, sig)
}

func resetIgnoredPaneSignals() {
	paneSigMu.Lock()
	defer paneSigMu.Unlock()
	for _, sig := range paneResetSignals {
		if !signal.Ignored(sig) {
			continue
		}
		if paneSigDrop == nil {
			paneSigDrop = make(chan os.Signal, 1)
			go func(ch <-chan os.Signal) {
				for range ch {
				}
			}(paneSigDrop)
		}
		signal.Notify(paneSigDrop, sig)
		recordPaneSigMoved(sig)
	}
}

func HoldPaneSignalsForExec() (release func()) {
	paneSigMu.Lock()
	for _, sig := range paneSigMoved {
		signal.Ignore(sig)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			for _, sig := range paneSigMoved {
				signal.Notify(paneSigDrop, sig)
			}
			paneSigMu.Unlock()
		})
	}
}
