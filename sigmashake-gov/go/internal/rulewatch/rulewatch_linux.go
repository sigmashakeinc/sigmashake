//go:build linux

package rulewatch

import (
	"sync"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

const watchMask = unix.IN_CREATE | unix.IN_CLOSE_WRITE | unix.IN_MOVED_TO |
	unix.IN_MOVED_FROM | unix.IN_DELETE | unix.IN_MODIFY | unix.IN_ATTRIB

type Watcher struct {
	fd    int
	stopR int
	stopW int

	stopOnce sync.Once
	doneCh   chan struct{}
	started  atomic.Bool
}

func New(dir string) (*Watcher, error) {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, err
	}
	if _, err := unix.InotifyAddWatch(fd, dir, watchMask); err != nil {
		_ = unix.Close(fd)
		return nil, err
	}

	var pipeFDs [2]int
	if err := unix.Pipe2(pipeFDs[:], unix.O_CLOEXEC|unix.O_NONBLOCK); err != nil {
		_ = unix.Close(fd)
		return nil, err
	}

	return &Watcher{
		fd:     fd,
		stopR:  pipeFDs[0],
		stopW:  pipeFDs[1],
		doneCh: make(chan struct{}),
	}, nil
}

func (w *Watcher) Start(onEvent func()) {
	w.started.Store(true)
	go w.loop(onEvent)
}

func (w *Watcher) loop(onEvent func()) {
	defer func() {
		_ = unix.Close(w.fd)
		_ = unix.Close(w.stopR)
		_ = unix.Close(w.stopW)
		close(w.doneCh)
	}()

	pfds := []unix.PollFd{
		{Fd: int32(w.fd), Events: unix.POLLIN},
		{Fd: int32(w.stopR), Events: unix.POLLIN},
	}
	buf := make([]byte, 4096)
	for {
		pfds[0].Revents = 0
		pfds[1].Revents = 0
		_, err := unix.Poll(pfds, -1)
		if err != nil {
			if err == unix.EINTR {
				continue
			}
			return
		}
		if pfds[1].Revents&unix.POLLIN != 0 {
			return
		}
		if pfds[0].Revents&unix.POLLIN != 0 {
			n, rerr := unix.Read(w.fd, buf)
			if rerr == nil && n >= unix.SizeofInotifyEvent {
				onEvent()
			}
		}
	}
}

func (w *Watcher) Stop() {
	w.stopOnce.Do(func() {
		_, _ = unix.Write(w.stopW, []byte{0})
		if !w.started.Load() {
			_ = unix.Close(w.fd)
			_ = unix.Close(w.stopR)
			_ = unix.Close(w.stopW)
		}
	})
	if w.started.Load() {
		<-w.doneCh
	}
}
