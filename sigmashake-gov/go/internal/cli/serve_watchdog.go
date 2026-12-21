package cli

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/daemon"
)

const (
	serveDaemonWatchdogPollInterval = 5 * time.Second

	serveDaemonWatchdogMaxAttempts = 5

	serveDaemonWatchdogBaseBackoff = 10 * time.Second
	serveDaemonWatchdogMaxBackoff  = 2 * time.Minute
)

type serveDaemonWatchdogEpisode struct {
	attempts int
}

type serveDaemonWatchdogOutcome struct {
	gaveUp   bool
	backoff  time.Duration
	attempts int
}

func (e *serveDaemonWatchdogEpisode) reset() { e.attempts = 0 }

func (e *serveDaemonWatchdogEpisode) recordFailure() serveDaemonWatchdogOutcome {
	e.attempts++
	if e.attempts >= serveDaemonWatchdogMaxAttempts {
		return serveDaemonWatchdogOutcome{gaveUp: true, attempts: e.attempts}
	}
	backoff := serveDaemonWatchdogBaseBackoff << uint(e.attempts-1)
	if backoff <= 0 || backoff > serveDaemonWatchdogMaxBackoff {
		backoff = serveDaemonWatchdogMaxBackoff
	}
	return serveDaemonWatchdogOutcome{backoff: backoff, attempts: e.attempts}
}

var serveDaemonEnsureMu sync.Mutex

func serveEnsureDaemonSerialized() error {
	serveDaemonEnsureMu.Lock()
	defer serveDaemonEnsureMu.Unlock()
	return serveEnsureDaemon()
}

type serveDaemonWatchdog struct {
	mu           sync.Mutex
	episode      serveDaemonWatchdogEpisode
	gaveUp       bool
	nextEligible time.Time

	interval time.Duration

	stopCh   chan struct{}
	stopOnce sync.Once
}

func serveStartDaemonWatchdog() func() {
	if os.Getenv("SSG_SERVE_DAEMON_WATCHDOG") == "0" {
		return func() {}
	}
	w := &serveDaemonWatchdog{
		stopCh:   make(chan struct{}),
		interval: serveDaemonWatchdogPollInterval,
	}
	go w.run()
	return w.stop
}

func (w *serveDaemonWatchdog) stop() {
	w.stopOnce.Do(func() { close(w.stopCh) })
}

func (w *serveDaemonWatchdog) run() {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-w.stopCh:
			return
		case <-ticker.C:
			w.tick()
		}
	}
}

func (w *serveDaemonWatchdog) tick() {
	if serveDaemonAlive() {
		w.recordAlive()
		return
	}

	w.mu.Lock()
	blocked := w.gaveUp || time.Now().Before(w.nextEligible)
	w.mu.Unlock()
	if blocked {
		return
	}

	fmt.Fprintln(os.Stderr, "[serve] watchdog: paired daemon did not answer its liveness probe; attempting recovery")
	if err := serveEnsureDaemonSerialized(); err != nil {
		fmt.Fprintf(os.Stderr, "[serve] watchdog: recovery attempt failed: %v\n", err)
	}
	w.recordAttemptResult(serveDaemonAlive())
}

func (w *serveDaemonWatchdog) recordAlive() {
	w.mu.Lock()
	hadEpisode := w.episode.attempts != 0 || w.gaveUp
	w.episode.reset()
	w.gaveUp = false
	w.nextEligible = time.Time{}
	w.mu.Unlock()
	if hadEpisode {
		fmt.Fprintln(os.Stderr, "[serve] watchdog: paired daemon is alive again; recovery episode cleared")
		clearDaemonSpawnStatus()
	}
}

func (w *serveDaemonWatchdog) recordAttemptResult(recovered bool) {
	if recovered {
		w.recordAlive()
		fmt.Fprintln(os.Stderr, "[serve] watchdog: daemon recovered")
		return
	}

	w.mu.Lock()
	outcome := w.episode.recordFailure()
	if outcome.gaveUp {
		w.gaveUp = true
	} else {
		w.nextEligible = time.Now().Add(outcome.backoff)
	}
	w.mu.Unlock()

	if outcome.gaveUp {
		if rec, ok := readDaemonSpawnStatus(); ok && rec.NotOurs {
			fmt.Fprintf(os.Stderr,
				"[serve] watchdog: gave up after %d recovery attempts — ssg serve started no daemon, because the daemon socket "+
					"is not shown to be the daemon of this user. Find the process that listens on the socket, "+
					"then run `ssg daemon --status` (log: %s).\n",
				outcome.attempts, config.DaemonLogPath())
		} else {
			fmt.Fprintf(os.Stderr,
				"[serve] watchdog: gave up after %d recovery attempts — the daemon is not coming up on its own. "+
					"Governance is currently OFF. Check the daemon log (%s), then run `ssg daemon` manually, or restart `ssg serve`.\n",
				outcome.attempts, config.DaemonLogPath())
		}
		writeDaemonWatchdogGaveUp(outcome.attempts)
		return
	}
	fmt.Fprintf(os.Stderr, "[serve] watchdog: recovery attempt %d/%d did not bring the daemon up; retrying in %s\n",
		outcome.attempts, serveDaemonWatchdogMaxAttempts, outcome.backoff)
}

func serveReclaimStaleDaemonOwnership(socketPath string) (reclaimed bool, blocked error) {
	cleared, err := daemon.ClearStaleOwnership(socketPath)
	if err != nil {
		return false, err
	}
	return cleared, nil
}

func serveOwnershipWedgeError(err error) error {
	msg := err.Error()
	base := fmt.Sprintf("daemon auto-start refused: %v", err)
	switch {
	case strings.Contains(msg, "(unknown)"):
		return fmt.Errorf("%s\n"+
			"This usually means a prior `ssg daemon` exited uncleanly (crash, SIGKILL, OOM) and "+
			"the operating system has since reused its process id, so ssg can no longer verify it "+
			"is dead — it deliberately refuses to guess rather than risk two daemons owning the "+
			"same endpoint. If you have confirmed no `ssg daemon` process for this workspace is "+
			"actually running (`ps aux | grep 'ssg daemon'`), the lock directory named above can be "+
			"removed manually, after which `ssg daemon` will start normally.", base)
	case strings.Contains(msg, "ssg daemon --stop"):
		return fmt.Errorf("%s", base)
	default:
		return fmt.Errorf("%s\n"+
			"A daemon for this workspace may genuinely still be running. Check with "+
			"`ssg daemon --status` or `ps aux | grep 'ssg daemon'`, and if one is found, stop it "+
			"cleanly with `ssg daemon --stop` before retrying.", base)
	}
}

func writeDaemonWatchdogGaveUp(attempts int) {
	rec, _ := readDaemonSpawnStatus()
	rec.AttemptedAt = time.Now().UTC().Format(time.RFC3339)
	rec.LogPath = config.DaemonLogPath()
	rec.WatchdogGaveUp = true
	rec.WatchdogAttempts = attempts
	writeDaemonSpawnStatus(rec)
}
