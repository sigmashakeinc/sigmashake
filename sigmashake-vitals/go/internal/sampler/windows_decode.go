package sampler

import "github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel"

type sysTimes struct {
	idle, kernel, user uint64
}

func filetimeToUint64(high, low uint32) uint64 {
	return uint64(high)<<32 | uint64(low)
}

func cpuPctFromTimes(prev, cur sysTimes) (pct float64, ok bool) {
	prevTotal := prev.kernel + prev.user
	curTotal := cur.kernel + cur.user
	if curTotal <= prevTotal || cur.idle < prev.idle {
		return 0, false
	}
	total := curTotal - prevTotal
	idle := cur.idle - prev.idle
	if idle > total {
		idle = total
	}
	return float64(total-idle) / float64(total) * 100, true
}

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

func memFromStatus(ms memoryStatusEx) vmodel.Mem {
	var m vmodel.Mem
	if ms.TotalPhys == 0 {
		return m
	}
	avail := ms.AvailPhys
	if avail > ms.TotalPhys {
		avail = ms.TotalPhys
	}
	m.TotalMB = int64(ms.TotalPhys / mib)
	m.AvailMB = int64(avail / mib)
	m.UsedMB = int64((ms.TotalPhys - avail) / mib)
	m.UsedPct = float64(ms.TotalPhys-avail) / float64(ms.TotalPhys) * 100

	if ms.TotalPageFile > ms.TotalPhys {
		swapTotal := ms.TotalPageFile - ms.TotalPhys
		var swapUsed uint64
		availPF := ms.AvailPageFile
		if availPF > ms.TotalPageFile {
			availPF = ms.TotalPageFile
		}
		commitUsed := ms.TotalPageFile - availPF
		physUsed := ms.TotalPhys - avail
		if commitUsed > physUsed {
			swapUsed = commitUsed - physUsed
		}
		if swapUsed > swapTotal {
			swapUsed = swapTotal
		}
		m.SwapTotalMB = int64(swapTotal / mib)
		m.SwapUsedMB = int64(swapUsed / mib)
		if swapTotal > 0 {
			m.SwapUsedPct = float64(swapUsed) / float64(swapTotal) * 100
		}
	}
	return m
}
