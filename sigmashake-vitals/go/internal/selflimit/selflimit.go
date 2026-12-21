package selflimit

import (
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
)

const (
	defaultMemMB       = 96
	floorMemMB         = 64
	defaultMaxProcsCap = 2
)

func Apply() {
	memBytes, procs := resolveLimits(
		os.Getenv("SIGMASHAKE_VITALS_MEM_MB"),
		os.Getenv("SIGMASHAKE_VITALS_MAXPROCS"),
		runtime.NumCPU(),
	)
	debug.SetMemoryLimit(memBytes)
	runtime.GOMAXPROCS(procs)
}

func resolveLimits(memEnv, procEnv string, numCPU int) (memBytes int64, procs int) {
	memMB := int64(defaultMemMB)
	if memEnv != "" {
		if v, err := strconv.ParseInt(memEnv, 10, 64); err == nil && v > 0 {
			memMB = v
		}
	}
	if memMB < floorMemMB {
		memMB = floorMemMB
	}
	memBytes = memMB * 1024 * 1024

	maxCap := defaultMaxProcsCap
	if numCPU < maxCap {
		maxCap = numCPU
	}
	if maxCap < 1 {
		maxCap = 1
	}
	procs = maxCap
	if procEnv != "" {
		if v, err := strconv.Atoi(procEnv); err == nil {
			procs = v
		}
	}
	if procs < 1 {
		procs = 1
	}

	return memBytes, procs
}
