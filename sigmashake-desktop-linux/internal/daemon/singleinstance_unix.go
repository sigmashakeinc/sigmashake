//go:build !windows

package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
)

var singleInstanceLockFile *os.File

var singleInstanceMu sync.Mutex

func holdsSingleInstanceLock() bool {
	singleInstanceMu.Lock()
	defer singleInstanceMu.Unlock()
	return singleInstanceLockFile != nil
}

func AcquireSingleInstanceLock() bool {
	dir := SigmashakeHome()
	p := filepath.Join(dir, "desktop.lock")

	if err := os.MkdirAll(dir, 0o700); err != nil {
		logLine(fmt.Sprintf(
			"single-instance: could not create %s (%v) — proceeding as the sole instance rather than blocking launch",
			dir, err))
		return true
	}

	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		logLine(fmt.Sprintf(
			"single-instance: could not open %s (%v) — proceeding as the sole instance rather than blocking launch",
			p, err))
		return true
	}

	if flockErr := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); flockErr != nil {
		_ = f.Close()
		if flockErr == syscall.EWOULDBLOCK {
			return false
		}
		logLine(fmt.Sprintf(
			"single-instance: flock on %s failed (%v) — proceeding as the sole instance rather than blocking launch",
			p, flockErr))
		return true
	}

	singleInstanceMu.Lock()
	singleInstanceLockFile = f
	singleInstanceMu.Unlock()
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(strconv.Itoa(os.Getpid())), 0)
	return true
}

func ReleaseSingleInstanceLock() {
	singleInstanceMu.Lock()
	f := singleInstanceLockFile
	singleInstanceLockFile = nil
	singleInstanceMu.Unlock()
	if f == nil {
		return
	}
	stopFocusServer()
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	_ = f.Close()
}
