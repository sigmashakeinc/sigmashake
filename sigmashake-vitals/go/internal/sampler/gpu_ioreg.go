package sampler

import (
	"bytes"
	"context"
	"regexp"
	"strconv"
	"time"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel"
)

const gpuSourceIOReg = "ioreg"

var (
	ioregHeadRe  = regexp.MustCompile(`^\s*\+-o\s+(\S+)`)
	ioregModelRe = regexp.MustCompile(`"model"\s*=\s*"([^"]*)"`)
	ioregClassRe = regexp.MustCompile(`"IOClass"\s*=\s*"([^"]*)"`)
	ioregStatsRe = regexp.MustCompile(`"PerformanceStatistics"\s*=\s*\{(.*)\}`)
	ioregPairRe  = regexp.MustCompile(`"([^"]+)"=(\d+)`)
)

func parseIOReg(data []byte, sampledAt time.Time) (set vmodel.GPUSet, memKnown bool) {
	set = vmodel.GPUSet{Source: gpuSourceIOReg, SampledAt: sampledAt}
	memKnown = true
	for _, b := range splitIOReg(data) {
		g, known, ok := parseIOBlock(b, len(set.GPUs))
		if !ok {
			continue
		}
		memKnown = memKnown && known
		set.GPUs = append(set.GPUs, g)
	}
	return set, memKnown
}

func splitIOReg(data []byte) [][]byte {
	var blocks [][]byte
	var cur []byte
	for _, line := range bytes.Split(data, []byte("\n")) {
		if ioregHeadRe.Match(line) {
			if cur != nil {
				blocks = append(blocks, cur)
			}
			cur = nil
		}
		if cur == nil && !ioregHeadRe.Match(line) {
			continue
		}
		cur = append(cur, line...)
		cur = append(cur, '\n')
	}
	if cur != nil {
		blocks = append(blocks, cur)
	}
	return blocks
}

func ioregStats(b []byte) (map[string]float64, bool) {
	m := ioregStatsRe.FindSubmatch(b)
	if m == nil {
		return nil, false
	}
	stats := map[string]float64{}
	for _, p := range ioregPairRe.FindAllSubmatch(m[1], -1) {
		if v, err := strconv.ParseFloat(string(p[2]), 64); err == nil {
			stats[string(p[1])] = v
		}
	}
	return stats, true
}

func ioregName(b []byte) string {
	if m := ioregModelRe.FindSubmatch(b); m != nil {
		return string(m[1])
	}
	if m := ioregClassRe.FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return string(ioregHeadRe.FindSubmatch(b)[1])
}

func parseIOBlock(b []byte, index int) (g vmodel.GPU, known, ok bool) {
	stats, found := ioregStats(b)
	if !found {
		return g, false, false
	}
	util, found := stats["Device Utilization %"]
	if !found {
		return g, false, false
	}
	g = vmodel.GPU{Index: index, UtilPct: util, Name: ioregName(b)}
	mem, known := stats["In use system memory"]
	if known {
		g.MemUsedMB = int64(mem) / (1 << 20)
	}
	return g, known, true
}

func memKnownProbe(unknown *bool, inner func(context.Context, time.Time) (vmodel.GPUSet, bool, error)) gpuProbeFunc {
	return func(ctx context.Context, at time.Time) (vmodel.GPUSet, error) {
		set, known, err := inner(ctx, at)
		if err == nil {
			*unknown = !known
		}
		return set, err
	}
}
