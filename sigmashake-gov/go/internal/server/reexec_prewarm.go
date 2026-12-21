package server

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const envReexecPrewarmNS = "SSG_REEXEC_PREWARM_NS"

var reexecPrewarmTimeout = 2 * time.Second

var reexecPrewarmFn = prewarmExecutable

const prewarmBufSize = 1 << 20

var reexecPrewarmPeek int64

func init() { reexecPrewarmPeek = readClearEnvNS(envReexecPrewarmNS) }

func prewarmExecutable(path string, timeout time.Duration) (int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, fmt.Errorf("open: %w", err)
	}
	if rc, err := f.SyscallConn(); err == nil {
		_ = rc.Control(func(fd uintptr) { adviseWillNeed(fd) })
	}

	type result struct {
		n   int64
		err error
	}
	done := make(chan result, 1)
	var mu sync.Mutex
	var abandoned bool
	go func() {
		buf := make([]byte, prewarmBufSize)
		var total int64
		for {
			mu.Lock()
			stop := abandoned
			mu.Unlock()
			if stop {
				done <- result{total, io.ErrClosedPipe}
				return
			}
			n, err := f.Read(buf)
			total += int64(n)
			if err == io.EOF {
				done <- result{total, nil}
				return
			}
			if err != nil {
				done <- result{total, err}
				return
			}
		}
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case r := <-done:
		_ = f.Close()
		return r.n, r.err
	case <-timer.C:
		mu.Lock()
		abandoned = true
		mu.Unlock()
		_ = f.Close()
		return 0, fmt.Errorf("timeout after %v", timeout)
	}
}

func prewarmReexecTarget(binaryPath string) time.Duration {
	start := time.Now()
	n, err := reexecPrewarmFn(binaryPath, reexecPrewarmTimeout)
	d := time.Since(start)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[serve] reexec: prewarm of %s skipped after %v (%d bytes): %v\n", binaryPath, d.Round(time.Millisecond), n, err)
	}
	return d
}

func withPrewarmSegment(line string, prewarmNS int64) string {
	if prewarmNS <= 0 {
		return line
	}
	seg := "prewarm=" + strconv.FormatFloat(float64(time.Duration(prewarmNS).Microseconds())/1000, 'f', 1, 64) + "ms"
	if line == "" {
		return seg
	}
	return seg + " " + strings.TrimLeft(line, " ")
}
