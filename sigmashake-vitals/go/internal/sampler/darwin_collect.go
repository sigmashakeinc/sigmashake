package sampler

import (
	"context"
	"errors"
	"runtime"
	"time"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel/pscache"
)

const (
	mib = 1024 * 1024

	vmStatTimeout = 2 * time.Second
)

var darwinReadDeadline = 2500 * time.Millisecond

const cpuStaleAfter = 2 * time.Second

type psRes struct {
	rows []pscache.Row
	err  error
}

func (b *darwinBackend) notePSResult(now time.Time, r psRes) {
	var st *pscache.ErrStale
	switch {
	case r.err == nil:
		b.cpuAt = now
	case errors.As(r.err, &st) && len(r.rows) > 0:
		b.cpuAt = now.Add(-st.Age)
	}
}

type darwinSource interface {
	memSize() ([]byte, error)
	loadavg() ([]byte, error)
	swapUsage() ([]byte, error)
	vmStat(ctx context.Context) ([]byte, error)
	psRows() ([]pscache.Row, error)
	ncpu() int
}

type darwinBackend struct {
	src darwinSource

	totalBytes uint64

	ram  vmodel.Mem
	swap vmodel.Mem

	load     [3]float64
	haveLoad bool

	cpuPct float64
	cpuAt  time.Time

	psPending chan psRes

	swapIn, swapOut float64
	swapKnown       bool
}

func newDarwinBackend(src darwinSource) *darwinBackend {
	return &darwinBackend{src: src}
}

type vmRes struct {
	vm vmStat
	ok bool
}

func (b *darwinBackend) fill(s *Sampler, now time.Time, h *vmodel.Host) {
	ncpu := b.src.ncpu()
	if ncpu <= 0 {
		ncpu = runtime.NumCPU()
	}

	h.CPU.PerCore = []float64{}

	ps, vr := b.readConcurrently(now)

	h.CPU.TotalPct = b.sampleCPU(ncpu, ps.rows, ps.err)
	b.markCPUStale(now, &h.CPU)

	b.sampleMemory(s, now, vr.vm, vr.ok)
	h.Mem = b.ram
	h.Mem.SwapTotalMB = b.swap.SwapTotalMB
	h.Mem.SwapUsedMB = b.swap.SwapUsedMB
	h.Mem.SwapUsedPct = b.swap.SwapUsedPct
	h.Mem.SwapInPPS, h.Mem.SwapOutPPS, h.Mem.SwapRateKnown = b.swapIn, b.swapOut, b.swapKnown

	b.fillLoad(h)
}

func (b *darwinBackend) startPS() {
	if b.psPending != nil {
		return
	}
	ch := make(chan psRes, 1)
	b.psPending = ch
	go func() {
		rows, err := b.src.psRows()
		ch <- psRes{rows, err}
	}()
}

func (b *darwinBackend) readConcurrently(now time.Time) (ps psRes, vr vmRes) {
	ctx, cancel := context.WithTimeout(context.Background(), darwinReadDeadline)
	defer cancel()
	b.startPS()
	vmCh := make(chan vmRes, 1)
	go func() {
		vm, ok := b.readVMStat(ctx)
		vmCh <- vmRes{vm, ok}
	}()
	for gotPS, gotVM := false, false; !gotPS || !gotVM; {
		select {
		case ps = <-b.psPending:
			gotPS = true
			b.psPending = nil
			b.notePSResult(now, ps)
		case vr = <-vmCh:
			gotVM = true
		case <-ctx.Done():
			if !gotPS {
				ps = psRes{err: ctx.Err()}
			}
			return ps, vr
		}
	}
	return ps, vr
}

func (b *darwinBackend) markCPUStale(now time.Time, c *vmodel.CPU) {
	if b.cpuAt.IsZero() {
		c.Stale = true
		return
	}
	if age := now.Sub(b.cpuAt); age > cpuStaleAfter {
		c.Stale = true
		c.AgeS = age.Seconds()
	}
}

func (b *darwinBackend) fillLoad(h *vmodel.Host) {
	if raw, err := b.src.loadavg(); err == nil {
		if l1, l5, l15, ok := decodeLoadavg(raw); ok {
			b.load, b.haveLoad = [3]float64{l1, l5, l15}, true
		}
	}
	if b.haveLoad {
		h.Load1, h.Load5, h.Load15 = b.load[0], b.load[1], b.load[2]
	}
}

func (b *darwinBackend) sampleCPU(ncpu int, rows []pscache.Row, err error) float64 {
	if err != nil && len(rows) == 0 {
		return b.cpuPct
	}
	var sum float64
	for _, r := range rows {
		sum += r.CPUPct
	}
	b.cpuPct = clampPct(sum / float64(ncpu))
	return b.cpuPct
}

func clampPct(v float64) float64 {
	if v != v || v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func (b *darwinBackend) sampleMemory(s *Sampler, now time.Time, vm vmStat, vmOK bool) {
	b.swapIn, b.swapOut, b.swapKnown = 0, 0, false

	if b.totalBytes == 0 {
		b.totalBytes = b.readTotalBytes()
	}

	if vmOK && b.totalBytes > 0 {
		b.ram = ramFromVMStat(b.totalBytes, vm)
	}
	if vmOK && vm.haveSwap {
		b.swapIn, b.swapOut, b.swapKnown = s.observeSwap(vm.swapIns, vm.swapOuts, now)
	} else {
		s.prevSwapValid = false
	}

	if raw, err := b.src.swapUsage(); err == nil {
		if u, ok := decodeSwapUsage(raw); ok {
			b.swap = swapFromUsage(u)
		}
	}
}

func (b *darwinBackend) readTotalBytes() uint64 {
	raw, err := b.src.memSize()
	if err != nil {
		return 0
	}
	v, ok := decodeMemSize(raw)
	if !ok {
		return 0
	}
	return v
}

func (b *darwinBackend) readVMStat(parent context.Context) (vmStat, bool) {
	ctx, cancel := context.WithTimeout(parent, vmStatTimeout)
	defer cancel()
	out, err := b.src.vmStat(ctx)
	if err != nil {
		return vmStat{}, false
	}
	return parseVMStat(out)
}

func ramFromVMStat(totalBytes uint64, vm vmStat) vmodel.Mem {
	avail := vm.availBytes()
	if avail > totalBytes {
		avail = totalBytes
	}
	m := vmodel.Mem{
		TotalMB: int64(totalBytes / mib),
		AvailMB: int64(avail / mib),
	}
	m.UsedMB = m.TotalMB - m.AvailMB
	if m.UsedMB < 0 {
		m.UsedMB = 0
	}
	if m.TotalMB > 0 {
		m.UsedPct = float64(m.UsedMB) / float64(m.TotalMB) * 100
	}
	return m
}

func swapFromUsage(u swapUsage) vmodel.Mem {
	m := vmodel.Mem{
		SwapTotalMB: int64(u.total / mib),
		SwapUsedMB:  int64(u.used / mib),
	}
	if m.SwapTotalMB > 0 {
		m.SwapUsedPct = float64(m.SwapUsedMB) / float64(m.SwapTotalMB) * 100
	}
	return m
}
