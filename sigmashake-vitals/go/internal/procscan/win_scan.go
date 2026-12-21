package procscan

import (
	"fmt"
	"time"
	"unicode/utf16"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel"
)

type winProc struct {
	pid, ppid int
	exe       string
	cpuTicks  uint64
	created   uint64
	rssBytes  uint64
}

type winSource interface {
	snapshot() ([]winProc, error)
}

type winState struct {
	cpuTicks uint64
	created  uint64
}

type winBackend struct {
	src  winSource
	ncpu int
	prev map[int]winState
}

func newWinBackend(src winSource, ncpu int) *winBackend {
	if ncpu < 1 {
		ncpu = 1
	}
	return &winBackend{src: src, ncpu: ncpu, prev: make(map[int]winState)}
}

func (b *winBackend) scan(_ time.Time, interval float64) ([]vmodel.Proc, error) {
	list, err := b.src.snapshot()
	if err != nil {
		return nil, fmt.Errorf("procscan: process snapshot: %w", err)
	}
	next := make(map[int]winState, len(list))
	procs := make([]vmodel.Proc, 0, len(list))
	for _, p := range list {
		pct, known := b.cpuPct(p, interval)
		next[p.pid] = winState{cpuTicks: p.cpuTicks, created: p.created}
		procs = append(procs, vmodel.Proc{
			PID:      p.pid,
			PPID:     p.ppid,
			Comm:     p.exe,
			CPUPct:   pct,
			CPUKnown: known,
			RSSMB:    int64(p.rssBytes / (1024 * 1024)),
		})
	}
	b.prev = next
	return procs, nil
}

func (b *winBackend) cpuPct(p winProc, interval float64) (float64, bool) {
	old, ok := b.prev[p.pid]
	if !ok || old.created != p.created {
		return 0, false
	}
	return cpuPctFromTicks(old.cpuTicks, p.cpuTicks, interval, b.ncpu)
}

const ticksPerSec = 1e7

func cpuPctFromTicks(prev, cur uint64, intervalSec float64, ncpu int) (float64, bool) {
	return cpuPctFromCounter(prev, cur, ticksPerSec, intervalSec, ncpu)
}

func utf16ToString(b []uint16) string {
	n := len(b)
	for i, c := range b {
		if c == 0 {
			n = i
			break
		}
	}
	return string(utf16.Decode(b[:n]))
}
