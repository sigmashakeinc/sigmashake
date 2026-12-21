package sampler

import (
	"encoding/binary"
	"strconv"
	"strings"
)

func padSysctl(b []byte, size int) ([]byte, bool) {
	if len(b) < size-1 {
		return nil, false
	}
	if len(b) >= size {
		return b[:size], true
	}
	out := make([]byte, size)
	copy(out, b)
	return out, true
}

func decodeMemSize(raw []byte) (uint64, bool) {
	b, ok := padSysctl(raw, 8)
	if !ok {
		return 0, false
	}
	v := binary.LittleEndian.Uint64(b)
	return v, v > 0
}

func decodeLoadavg(raw []byte) (l1, l5, l15 float64, ok bool) {
	b, ok := padSysctl(raw, 24)
	if !ok {
		return 0, 0, 0, false
	}
	fscale := binary.LittleEndian.Uint64(b[16:24])
	if fscale == 0 || fscale > 1<<31 {
		return 0, 0, 0, false
	}
	f := float64(fscale)
	l1 = float64(binary.LittleEndian.Uint32(b[0:4])) / f
	l5 = float64(binary.LittleEndian.Uint32(b[4:8])) / f
	l15 = float64(binary.LittleEndian.Uint32(b[8:12])) / f
	return l1, l5, l15, true
}

type swapUsage struct {
	total, avail, used uint64
}

func decodeSwapUsage(raw []byte) (swapUsage, bool) {
	b, ok := padSysctl(raw, 32)
	if !ok {
		return swapUsage{}, false
	}
	u := swapUsage{
		total: binary.LittleEndian.Uint64(b[0:8]),
		avail: binary.LittleEndian.Uint64(b[8:16]),
		used:  binary.LittleEndian.Uint64(b[16:24]),
	}
	if u.used > u.total {
		return swapUsage{}, false
	}
	return u, true
}

type vmStat struct {
	pageSize    uint64
	free        uint64
	inactive    uint64
	speculative uint64
	swapIns     uint64
	swapOuts    uint64
	haveSwap    bool
}

func parseVMStat(data []byte) (vmStat, bool) {
	var v vmStat
	counters := make(map[string]uint64)
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "Mach Virtual Memory Statistics") {
			v.pageSize = parsePageSize(line)
			continue
		}
		if key, n, ok := parseVMStatCounter(line); ok {
			counters[key] = n
		}
	}
	var gotFree, gotInactive, gotIn, gotOut bool
	v.free, gotFree = counters["Pages free"]
	v.inactive, gotInactive = counters["Pages inactive"]
	v.speculative = counters["Pages speculative"]
	v.swapIns, gotIn = counters["Swapins"]
	v.swapOuts, gotOut = counters["Swapouts"]
	v.haveSwap = gotIn && gotOut
	if v.pageSize == 0 || !gotFree || !gotInactive {
		return vmStat{}, false
	}
	return v, true
}

func parseVMStatCounter(line string) (key string, n uint64, ok bool) {
	i := strings.IndexByte(line, ':')
	if i < 0 {
		return "", 0, false
	}
	key = strings.Trim(strings.TrimSpace(line[:i]), `"`)
	val := strings.TrimSuffix(strings.TrimSpace(line[i+1:]), ".")
	n, err := strconv.ParseUint(val, 10, 64)
	if err != nil {
		return "", 0, false
	}
	return key, n, true
}

func parsePageSize(line string) uint64 {
	const marker = "page size of "
	i := strings.Index(line, marker)
	if i < 0 {
		return 0
	}
	rest := line[i+len(marker):]
	j := strings.IndexByte(rest, ' ')
	if j < 0 {
		return 0
	}
	n, err := strconv.ParseUint(rest[:j], 10, 64)
	if err != nil || n == 0 || n > 1<<24 {
		return 0
	}
	return n
}

func (v vmStat) availBytes() uint64 {
	return (v.free + v.inactive + v.speculative) * v.pageSize
}
