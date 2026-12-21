package daemon

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const (
	SwapMarkerSuffix = ".swap"

	ShutdownReplyTimeout = 8 * time.Second

	handoffLockSuffix = ".handoff.lock"
	handoffTempSuffix = ".next"

	handoffMutexMaxAge     = 60 * time.Second
	handoffMutexLiveMaxAge = 10 * time.Minute
)

var (
	cmdReplyTimeout   = 2 * time.Second
	handoffCedeWindow = 15 * time.Second
	handoffDrainGrace = 100 * time.Millisecond
	handoffLeaseWait  = 2 * time.Second
	handoffPoll       = 5 * time.Millisecond
	handoffLatePoll   = time.Second
	swapMarkerRefresh = time.Second
	handoffSetupHook  = func() {}
)

const (
	ExitHandoffBusy          = 75
	ExitHandoffKept          = 76
	ExitHandoffAborted       = 77
	ExitHandoffNoPredecessor = ExitHandoffKept
)

var (
	ErrHandoffBusy          = errors.New("another daemon handoff is already in progress")
	ErrHandoffKept          = errors.New("handoff refused: the new image is less healthy than the running daemon")
	ErrHandoffAborted       = errors.New("handoff aborted: the new image could not take over; the running daemon keeps serving")
	errPredecessorStopping  = errors.New("the previous daemon is stopping")
	ErrHandoffNoPredecessor = errors.New("no daemon of this namespace to take over from")
	errNoPredecessor        = ErrHandoffNoPredecessor
)

func HandoffSupported() bool { return runtime.GOOS != "windows" }

func handoffAbort(abort bool, err error) error {
	if !abort {
		return err
	}
	return fmt.Errorf("%w: %w", ErrHandoffAborted, err)
}

func handoffTempPath(sock string) string { return sock + handoffTempSuffix }

func acquireHandoffMutex(sock string) (release func(), ok bool) {
	path := sock + handoffLockSuffix
	me := strconv.Itoa(os.Getpid())
	for attempt := 0; attempt < 2; attempt++ {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = fmt.Fprintf(f, "%s\n", me)
			_ = f.Close()
			return func() {
				if raw, _ := os.ReadFile(path); strings.TrimSpace(string(raw)) == me {
					_ = os.Remove(path)
				}
			}, true
		}
		if !handoffMutexStale(path) || !removeStaleLock(path) {
			return nil, false
		}
	}
	return nil, false
}

func removeStaleLock(path string) bool {
	guard := path + ".takeover"
	g, err := os.OpenFile(guard, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		if fi, statErr := os.Stat(guard); statErr == nil && time.Since(fi.ModTime()) > handoffMutexMaxAge {
			_ = os.Remove(guard)
		}
		return false
	}
	_ = g.Close()
	defer os.Remove(guard) //nolint:errcheck -- best effort
	if _, err := os.Stat(path); err != nil {
		return true
	}
	if !handoffMutexStale(path) {
		return false
	}
	_ = os.Remove(path)
	return true
}

var handoffMutexStale = func(path string) bool {
	fi, err := os.Stat(path)
	if err != nil {
		return true
	}
	age := time.Since(fi.ModTime())
	raw, _ := os.ReadFile(path)
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		return age > 2*time.Second
	}
	return !procSignalable(pid) || age > handoffMutexLiveMaxAge
}

func writeSwapMarker(sock string) func() {
	path := sock + SwapMarkerSuffix
	_ = os.WriteFile(path, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(swapMarkerRefresh)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case now := <-tick.C:
				_ = os.Chtimes(path, now, now)
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(stop)
			<-done
			_ = os.Remove(path)
		})
	}
}

func replaceOwnerRecord(lockPath string, record daemonOwnershipRecord) error {
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	tmp := filepath.Join(lockPath, daemonOwnerFilename+".next."+record.Nonce)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(raw, '\n'))
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp, filepath.Join(lockPath, daemonOwnerFilename))
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return syncOwnershipDirectory(lockPath)
}

func (d *Daemon) takeOver(bindPath string) error {
	if err := d.refuseWorseSuccessor(); err != nil {
		return err
	}
	defer writeSwapMarker(d.socketPath)()

	lockPath := daemonOwnershipPath(d.socketPath)
	oldRecord, readErr := readOwnershipRecord(lockPath)
	oldPID, _ := os.ReadFile(d.pidPath)

	cooperative, legacy, err := d.takeOverAskCede(oldRecord, readErr)
	if err != nil {
		return err
	}
	if cooperative {
		return d.takeOverCooperative(bindPath, lockPath, oldRecord, oldPID)
	}
	if !legacy && ownerAbsent(oldRecord, readErr) {
		return errNoPredecessor
	}
	return d.takeOverLegacy(bindPath, oldRecord, readErr, legacy)
}

func (d *Daemon) takeOverLegacy(bindPath string, oldRecord daemonOwnershipRecord, readErr error, legacy bool) error {
	stopping := legacy || readErr != nil || oldRecord.PID == os.Getpid() || !procSignalable(oldRecord.PID)
	lease, err := acquireOwnershipWithin(d.socketPath, handoffLeaseWait)
	if err != nil {
		return takeOverFailure(stopping, err)
	}
	d.owner = lease
	if err := d.publishEndpoint(bindPath); err != nil {
		return takeOverFailure(stopping, err)
	}
	return nil
}

func ownerAbsent(record daemonOwnershipRecord, readErr error) bool {
	if readErr != nil || !procSignalable(record.PID) {
		return true
	}
	return ownershipRecordIdentityStatus(record) == daemonPIDStale
}

func (d *Daemon) predecessorAbsent() bool {
	if d.socketAlreadyLive() {
		return false
	}
	record, err := readOwnershipRecord(daemonOwnershipPath(d.socketPath))
	return ownerAbsent(record, err)
}

func (d *Daemon) exitNoPredecessor() {
	fmt.Fprintf(os.Stderr, "daemon: no daemon of this namespace on %s to take over from; exiting (the next hook starts one)\n", d.socketPath)
	config.ReleaseHeldStartupLock()
}

func (d *Daemon) takeOverAskCede(oldRecord daemonOwnershipRecord, readErr error) (cooperative, legacy bool, err error) {
	if d.socketAlreadyLive() {
		if readErr != nil {
			return false, false, fmt.Errorf("a daemon may own %s (it answers, or the dial does not show that no daemon runs) but its ownership record is unreadable (%v); it cannot be asked to cede, so the endpoint is not taken over", d.socketPath, readErr)
		}
		if cooperative, err = d.requestCede(oldRecord.Nonce); err != nil {
			return cooperative, false, err
		}
		legacy = !cooperative
	}
	return cooperative, legacy, nil
}

func (d *Daemon) takeOverCooperative(bindPath, lockPath string, oldRecord daemonOwnershipRecord, oldPID []byte) error {
	record, err := newOwnershipRecord()
	if err != nil {
		return err
	}
	if err := replaceOwnerRecord(lockPath, record); err != nil {
		return fmt.Errorf("move ownership: %w", err)
	}
	d.owner = &daemonOwnershipLease{path: lockPath, record: record}
	if err := d.publishEndpoint(bindPath); err != nil {
		_ = replaceOwnerRecord(lockPath, oldRecord)
		d.restorePIDRecord(oldPID)
		d.owner = nil
		return err
	}
	return nil
}

func takeOverFailure(stopping bool, err error) error {
	if !stopping {
		return err
	}
	return fmt.Errorf("%w: %w", errPredecessorStopping, err)
}

func (d *Daemon) refuseWorseSuccessor() error {
	reply, err := d.sendCmd(map[string]string{"__cmd": "metrics"})
	runningBuild := cmdReply{CommitUnix: reply.CommitUnix}
	if err != nil {
		if s, ok := d.sidecarBuild(); ok {
			runningBuild.CommitUnix = s.CommitUnix
		}
	}
	if refuse := d.refuseOlderSuccessor(runningBuild); refuse != nil {
		return refuse
	}
	running := reply.RulesEnabled
	if err != nil {
		if !d.socketAlreadyLive() {
			return nil
		}
		running = 0
	} else if reply.Degraded {
		return nil
	}
	reason := handoffWorseCheck(d, running)
	if reason == "" {
		return nil
	}
	fmt.Fprintf(os.Stderr, "daemon: handoff refused: %s; running daemon is healthy and keeps serving\n", reason)
	return fmt.Errorf("%w: %s", ErrHandoffKept, reason)
}

var handoffWorseCheck = (*Daemon).worseThanRunning

func (d *Daemon) worseThanRunning(runningRules int64) string {
	if degraded, why := d.degraded.Get(); degraded {
		return "the new image loaded its rules degraded (" + why + ")"
	}
	if d.reloadRetryPending.Load() {
		return "the new image's rule load failed and is still retrying"
	}
	if runningRules > 0 && d.rulesEnabled.Load() == 0 {
		return fmt.Sprintf("the new image has no enabled rules and the running daemon has %d", runningRules)
	}
	return ""
}

func acquireOwnershipWithin(sock string, wait time.Duration) (*daemonOwnershipLease, error) {
	deadline := time.Now().Add(wait)
	for {
		lease, err := acquireDaemonOwnership(sock)
		if err == nil {
			return lease, nil
		}
		if !time.Now().Before(deadline) {
			return nil, fmt.Errorf("endpoint ownership unavailable: %w", err)
		}
		time.Sleep(handoffPoll)
	}
}

func (d *Daemon) publishEndpoint(bindPath string) error {
	if err := d.writePidFile(); err != nil {
		return fmt.Errorf("mandatory PID publication: %w", err)
	}
	if err := os.Rename(bindPath, d.socketPath); err != nil {
		return fmt.Errorf("publish socket: %w", err)
	}
	d.sockInfo, _ = os.Stat(d.socketPath)
	return nil
}

func (d *Daemon) restorePIDRecord(raw []byte) {
	if len(raw) == 0 {
		return
	}
	tmp := d.pidPath + ".restore"
	if os.WriteFile(tmp, raw, 0o600) != nil {
		return
	}
	if daemonAtomicReplacePIDFile(tmp, d.pidPath) != nil {
		_ = os.Remove(tmp)
	}
}

func (d *Daemon) requestCede(nonce string) (cooperative bool, err error) {
	reply, err := d.sendCmdWithin(map[string]string{"__cmd": "handoff", "nonce": nonce}, ShutdownReplyTimeout)
	if err != nil {
		return false, fmt.Errorf("handoff request: %w", err)
	}
	if !reply.OK {
		return false, errors.New("running daemon refused the handoff")
	}
	if reply.Handoff {
		return true, nil
	}
	reply, err = d.sendCmdWithin(map[string]string{"__cmd": "shutdown", "nonce": nonce}, ShutdownReplyTimeout)
	if err != nil || !reply.OK || !reply.Stopping {
		return false, errors.New("running daemon refused the shutdown")
	}
	return false, nil
}

type cmdReply struct {
	OK           bool  `json:"ok"`
	Degraded     bool  `json:"degraded"`
	Handoff      bool  `json:"handoff"`
	Stopping     bool  `json:"stopping"`
	RulesEnabled int64 `json:"rules_enabled"`
	CommitUnix   int64 `json:"commit_unix"`
}

func (d *Daemon) sendCmd(req map[string]string) (cmdReply, error) {
	return d.sendCmdWithin(req, cmdReplyTimeout)
}

func (d *Daemon) sendCmdWithin(req map[string]string, wait time.Duration) (cmdReply, error) {
	conn, err := config.DialDaemon(d.socketPath, time.Second)
	if err != nil {
		return cmdReply{}, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(wait))
	raw, _ := json.Marshal(req)
	if _, err := conn.Write(append(raw, '\n')); err != nil {
		return cmdReply{}, err
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return cmdReply{}, err
	}
	var reply cmdReply
	if err := json.Unmarshal(line, &reply); err != nil {
		return cmdReply{}, err
	}
	return reply, nil
}

func (d *Daemon) handleHandoff(conn net.Conn, req *reqIn) {
	record, err := readDaemonPIDRecord(d.pidPath)
	if err != nil || d.owner == nil || !d.owner.verify() || !HandoffSupported() ||
		req.Nonce == "" || req.Nonce != d.owner.record.Nonce ||
		record.PID != os.Getpid() || record.Nonce != d.owner.record.Nonce {
		d.respondJSON(conn, map[string]any{"ok": false, "error": "unauthenticated handoff"})
		return
	}
	d.respondJSON(conn, map[string]any{"ok": true, "handoff": true, "pid": os.Getpid()})
	handoffAccepted.Add(1)
	if d.ceding.CompareAndSwap(false, true) {
		watchCedeRunning.Add(1)
		go d.watchCede(d.owner)
	}
}

var watchCedeRunning sync.WaitGroup

var handoffAccepted atomic.Int64

func (d *Daemon) watchCede(owner *daemonOwnershipLease) {
	defer watchCedeRunning.Done()
	defer d.ceding.Store(false)
	deadline := time.Now().Add(handoffCedeWindow)
	for !d.stopOnce.Load() {
		if d.socketReplaced() {
			time.Sleep(handoffDrainGrace)
			fmt.Fprintln(os.Stderr, "daemon: endpoint ceded to a successor; draining and exiting")
			d.onSignal()
			return
		}
		if time.Now().Before(deadline) {
			time.Sleep(handoffPoll)
			continue
		}
		d.restoreAbandonedOwner(owner)
		time.Sleep(handoffLatePoll)
	}
}

func (d *Daemon) restoreAbandonedOwner(owner *daemonOwnershipLease) {
	if owner == nil {
		return
	}
	cur, err := readOwnershipRecord(owner.path)
	if err != nil || cur == owner.record || cur.PID == os.Getpid() || procSignalable(cur.PID) {
		return
	}
	if replaceOwnerRecord(owner.path, owner.record) == nil {
		_ = d.writePidFile()
		fmt.Fprintln(os.Stderr, "daemon: a handoff successor died; ownership restored")
	}
}

func (d *Daemon) socketReplaced() bool {
	d.sockInfoMu.Lock()
	bound := d.sockInfo
	d.sockInfoMu.Unlock()
	if bound == nil {
		return false
	}
	fi, err := os.Stat(d.socketPath)
	return err == nil && !os.SameFile(bound, fi)
}

func (d *Daemon) awaitShutdown() {
	if !d.stopOnce.Load() {
		return
	}
	deadline := time.Now().Add(3 * time.Second)
	for !d.shutdownDone.Load() && time.Now().Before(deadline) {
		time.Sleep(handoffPoll)
	}
}
