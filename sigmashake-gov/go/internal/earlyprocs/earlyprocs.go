package earlyprocs

import (
	"runtime"
	"runtime/debug"
)

func setGCPercent(in int32) int32 { return int32(debug.SetGCPercent(int(in))) }

func setMemoryLimit(in int64) int64 { return debug.SetMemoryLimit(in) }

const initProcs = 4

const initMemLimit = 256 << 20

const noMemLimit = 1<<63 - 1

type gcState struct {
	memLimit   int64
	percent    int32
	limitMoved bool
}

var gc = pauseGC()

func pauseGC() gcState {
	st := gcState{percent: setGCPercent(-1)}
	st.memLimit = setMemoryLimit(-1)
	if st.memLimit > initMemLimit {
		setMemoryLimit(initMemLimit)
		st.limitMoved = true
	}
	return st
}

func restoreGC(st gcState) {
	if st.limitMoved {
		setMemoryLimit(st.memLimit)
	}
	setGCPercent(st.percent)
}

var saved, afterInit = lower()

func lower() (int, int) {
	n := runtime.GOMAXPROCS(0)
	if n <= initProcs {
		return 0, n
	}
	runtime.GOMAXPROCS(initProcs)
	return n, runtime.GOMAXPROCS(0)
}

func Restore(envSet bool) {
	restoreGC(gc)
	if saved == 0 {
		return
	}
	if envSet {
		runtime.GOMAXPROCS(saved)
		return
	}
	runtime.SetDefaultGOMAXPROCS()
}

func Lowered() bool { return saved != 0 }
