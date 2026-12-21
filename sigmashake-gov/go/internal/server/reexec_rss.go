//go:build !windows

package server

import (
	"fmt"
	"os"
	"runtime/debug"
	"runtime/metrics"
	"strconv"
	"strings"
	"time"
)

var reexecFreeOSMemoryFn = debug.FreeOSMemory

var reexecRSSAnonMBFn = readRSSAnonMB

var reexecHeapReleasedMBFn = func() int64 {
	smp := []metrics.Sample{{Name: "/memory/classes/heap/released:bytes"}}
	metrics.Read(smp)
	if smp[0].Value.Kind() != metrics.KindUint64 {
		return 0
	}
	return int64(smp[0].Value.Uint64() >> 20)
}

func readRSSAnonMB() (int64, bool) {
	raw, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0, false
	}
	return parseRSSAnonMB(string(raw))
}

func parseRSSAnonMB(status string) (int64, bool) {
	for _, line := range strings.Split(status, "\n") {
		rest, ok := strings.CutPrefix(line, "RssAnon:")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		if len(f) == 0 {
			return 0, false
		}
		kb, err := strconv.ParseInt(f[0], 10, 64)
		if err != nil || kb < 0 {
			return 0, false
		}
		return kb >> 10, true
	}
	return 0, false
}

func shrinkForReexec() string {
	a0, ok0 := reexecRSSAnonMBFn()
	h0 := reexecHeapReleasedMBFn()
	t0 := time.Now()
	reexecFreeOSMemoryFn()
	e := time.Since(t0)
	a1, ok1 := reexecRSSAnonMBFn()
	h1 := reexecHeapReleasedMBFn()
	rss := "rss n/a"
	if ok0 && ok1 {
		rss = fmt.Sprintf("rss anon %d -> %d MB", a0, a1)
	}
	return fmt.Sprintf("[serve] reexec: %s (heap idle-released %d -> %d MB), free-os-memory %d ms\n", rss, h0, h1, e.Milliseconds())
}
