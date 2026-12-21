//go:build linux

package daemon

import (
	"runtime"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

func pidfdOpen(pid int) (int, error) {
	fd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		return -1, err
	}
	return fd, nil
}

func pidfdSendSignal(pidfd int, sig syscall.Signal) error {
	return unix.PidfdSendSignal(pidfd, sig, nil, 0)
}

func pidfdClose(pidfd int) {
	if pidfd >= 0 {
		_ = syscall.Close(pidfd)
	}
}

func bindToParentLife(attr *syscall.SysProcAttr) {
	attr.Pdeathsig = syscall.SIGTERM
}

type ownerJob struct {
	start func() error
	done  chan error
}

var (
	ownerOnce sync.Once
	ownerJobs chan ownerJob
)

func startOnOwnerThread(start func() error) error {
	ownerOnce.Do(func() {
		ownerJobs = make(chan ownerJob)
		go ownerLoop(ownerJobs)
	})
	done := make(chan error, 1)
	ownerJobs <- ownerJob{start: start, done: done}
	return <-done
}

func ownerLoop(jobs <-chan ownerJob) {
	runtime.LockOSThread()
	for j := range jobs {
		j.done <- j.start()
	}
}
