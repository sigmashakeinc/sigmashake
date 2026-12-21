package daemon

import (
	"fmt"
	"net"
	"os"
	"time"
)

var daemonPIDStatusFn = func(d *Daemon) daemonPIDStatus { return d.pidFileDaemonStatus() }

func (d *Daemon) settleUnreachableEndpoint(status daemonPIDStatus) (adopted bool, err error) {
	pid := 0
	if record, readErr := readDaemonPIDRecord(d.pidPath); readErr == nil {
		pid = record.PID
	}
	if status != daemonPIDLive {
		return false, fmt.Errorf(
			"daemon: the PID record %s does not identify a stale daemon (pid %d, status unknown) and endpoint %s is not reachable; "+
				"refusing to take over. If no ssg daemon runs for this workspace, remove %s and retry",
			d.pidPath, pid, d.socketPath, d.pidPath)
	}
	deadline := time.Now().Add(daemonSocketGraceWindow)
	for {
		if d.socketAccepts() {
			fmt.Fprintf(os.Stderr, "daemon: already running (pid %d) and answering on %s; exiting\n", pid, d.socketPath)
			return true, nil
		}
		if !time.Now().Before(deadline) {
			return false, fmt.Errorf(
				"daemon: workspace daemon pid %d is alive (identity verified from %s) but its endpoint %s is not reachable; "+
					"refusing to take over a live owner's endpoint. `ssg daemon --stop` cannot reach it: terminate pid %d, then retry",
				pid, d.pidPath, d.socketPath, pid)
		}
		time.Sleep(daemonSocketGracePoll)
	}
}

var endpointHealInterval = 5 * time.Second

const endpointHealSuffix = ".heal"

func (d *Daemon) watchEndpoint() {
	if !HandoffSupported() {
		return
	}
	ticker := time.NewTicker(endpointHealInterval)
	defer ticker.Stop()
	for range ticker.C {
		if d.stopOnce.Load() {
			return
		}
		d.healEndpointOnce()
	}
}

func (d *Daemon) healEndpointOnce() bool {
	_, sockErr := os.Lstat(d.socketPath)
	_, pidErr := os.Lstat(d.pidPath)
	sockGone, pidGone := os.IsNotExist(sockErr), os.IsNotExist(pidErr)
	if !sockGone && !pidGone {
		return false
	}
	d.healMu.Lock()
	defer d.healMu.Unlock()
	if !d.healMayPublishLocked(pidGone) {
		return false
	}
	healed := false
	if pidGone {
		if !d.healPidFileLocked() {
			return false
		}
		healed = true
	}
	if sockGone && d.republishSocketLocked() {
		healed = true
	}
	return healed
}

func (d *Daemon) healMayPublishLocked(pidGone bool) bool {
	if d.stopOnce.Load() || d.ceding.Load() {
		return false
	}
	if d.owner == nil || !d.owner.verify() {
		return false
	}
	if !pidGone {
		record, err := readDaemonPIDRecord(d.pidPath)
		if err != nil || record.PID != os.Getpid() || record.Nonce != d.owner.record.Nonce {
			return false
		}
	}
	return true
}

func (d *Daemon) healPidFileLocked() bool {
	if err := d.writePidFile(); err != nil {
		fmt.Fprintf(os.Stderr, "daemon: PID file %s was removed and could not be restored: %v\n", d.pidPath, err)
		return false
	}
	fmt.Fprintf(os.Stderr, "daemon: PID file %s was removed by another process; restored\n", d.pidPath)
	return true
}

func (d *Daemon) republishSocketLocked() bool {
	tmp := d.socketPath + endpointHealSuffix
	_ = os.Remove(tmp)
	ln, err := net.Listen("unix", tmp)
	if err != nil {
		fmt.Fprintf(os.Stderr, "daemon: socket %s was removed and could not be restored: %v\n", d.socketPath, err)
		return false
	}
	if ul, ok := ln.(*net.UnixListener); ok {
		ul.SetUnlinkOnClose(false)
	}
	_ = os.Chmod(tmp, 0o600)
	linkErr := os.Link(tmp, d.socketPath)
	_ = os.Remove(tmp)
	if linkErr != nil {
		_ = ln.Close()
		if !os.IsExist(linkErr) {
			fmt.Fprintf(os.Stderr, "daemon: socket %s was removed and could not be restored: %v\n", d.socketPath, linkErr)
		}
		return false
	}
	d.sockInfoMu.Lock()
	d.sockInfo, _ = os.Stat(d.socketPath)
	d.sockInfoMu.Unlock()
	d.healLns = append(d.healLns, ln)
	go d.serve(ln)
	fmt.Fprintf(os.Stderr, "daemon: socket %s was removed by another process; re-published\n", d.socketPath)
	return true
}
