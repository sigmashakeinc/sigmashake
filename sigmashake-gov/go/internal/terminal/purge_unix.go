//go:build !windows

package terminal

import (
	"os"
	"syscall"
	"time"
)

const purgeKillGrace = 5 * time.Second

var (
	purgeSignal      = func(pid int, sig syscall.Signal) error { return syscall.Kill(pid, sig) }
	purgeAlive       = killAlive
	purgeStillClaude = func(pid int) bool {
		if sigtermReader == nil {
			return false
		}
		cl, ok := sigtermReader().cmdline(pid)
		return ok && claudeCmdlineIsClaude(cl)
	}
)

func platformPurgeClaudePids(s *Session) []int {
	if sigtermReader == nil {
		return nil
	}
	shell := s.ptyPid()
	if shell <= 0 {
		return nil
	}
	r := sigtermReader()
	var pids []int
	for _, pid := range r.findClaudes(shell) {
		if pid > 1 && pid != os.Getpid() && verifyClaudeSigtermIdentity(r, pid, shell, s.ID) {
			pids = append(pids, pid)
		}
	}
	return pids
}

func purgeSignalPids(h *Hub, snap *purgeSnapshot) {
	var sent []int
	for _, pid := range snap.claudePids {
		if purgeSignal(pid, syscall.SIGTERM) == nil {
			sent = append(sent, pid)
		}
	}
	if len(sent) == 0 {
		return
	}
	h.goBackground(func() {
		purgeSleep(purgeKillGrace)
		for _, pid := range sent {
			if purgeAlive(pid) && purgeStillClaude(pid) {
				_ = purgeSignal(pid, syscall.SIGKILL)
			}
		}
	})
}
