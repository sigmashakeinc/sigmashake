package server

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

const hostDiskStatTimeoutDefault = time.Second

var hostDiskStatTimeout = hostDiskStatTimeoutDefault

var errHostDiskHung = errors.New("statfs did not return")

type hostDiskStatResult struct {
	st  pulseVolStat
	err error
}

type hostDiskCall struct {
	done    chan struct{}
	res     hostDiskStatResult
	waiters atomic.Int32
}

var hostDiskInflight struct {
	mu    sync.Mutex
	paths map[string]*hostDiskCall
}

func hostDiskStatBegin(path string) (call *hostDiskCall, leader bool) {
	hostDiskInflight.mu.Lock()
	defer hostDiskInflight.mu.Unlock()
	if c, busy := hostDiskInflight.paths[path]; busy {
		c.waiters.Add(1)
		return c, false
	}
	if hostDiskInflight.paths == nil {
		hostDiskInflight.paths = map[string]*hostDiskCall{}
	}
	call = &hostDiskCall{done: make(chan struct{})}
	hostDiskInflight.paths[path] = call
	return call, true
}

func hostDiskStatEnd(path string, call *hostDiskCall, res hostDiskStatResult) {
	hostDiskInflight.mu.Lock()
	if hostDiskInflight.paths[path] == call {
		delete(hostDiskInflight.paths, path)
	}
	hostDiskInflight.mu.Unlock()
	call.res = res
	close(call.done)
}

func hostDiskStatOne(path string, stat func(string) (pulseVolStat, error), timeout time.Duration) (pulseVolStat, error) {
	call, leader := hostDiskStatBegin(path)
	if leader {
		go func() {
			st, err := stat(path)
			hostDiskStatEnd(path, call, hostDiskStatResult{st, err})
		}()
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-call.done:
		return call.res.st, call.res.err
	case <-timer.C:
		return pulseVolStat{}, errHostDiskHung
	}
}

func hostDiskStatAll(paths []string, stat func(string) (pulseVolStat, error), timeout time.Duration) []hostDiskStatResult {
	out := make([]hostDiskStatResult, len(paths))
	var wg sync.WaitGroup
	wg.Add(len(paths))
	for i, p := range paths {
		go func(i int, p string) {
			defer wg.Done()
			st, err := hostDiskStatOne(p, stat, timeout)
			out[i] = hostDiskStatResult{st, err}
		}(i, p)
	}
	wg.Wait()
	return out
}
