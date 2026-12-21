package sampler

import (
	"time"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel"
)

type windowsSource interface {
	systemTimes() (sysTimes, bool)
	memoryStatus() (memoryStatusEx, bool)
}

type windowsBackend struct {
	src windowsSource

	prev     sysTimes
	havePrev bool
	cpuPct   float64

	mem vmodel.Mem
}

func newWindowsBackend(src windowsSource) *windowsBackend {
	return &windowsBackend{src: src}
}

func (b *windowsBackend) fill(_ *Sampler, _ time.Time, h *vmodel.Host) {
	h.CPU.PerCore = []float64{}

	if cur, ok := b.src.systemTimes(); ok {
		if b.havePrev {
			if pct, ok := cpuPctFromTimes(b.prev, cur); ok {
				b.cpuPct = pct
			}
		}
		b.prev, b.havePrev = cur, true
	}
	h.CPU.TotalPct = b.cpuPct

	if ms, ok := b.src.memoryStatus(); ok {
		if m := memFromStatus(ms); m.TotalMB > 0 {
			b.mem = m
		}
	}
	h.Mem = b.mem
}
