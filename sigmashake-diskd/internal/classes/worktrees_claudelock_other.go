//go:build !linux

package classes

const wtHostReadsPidStart = false

func wtPidStartTime(int) (uint64, bool) { return 0, false }
