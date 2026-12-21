package classes

import (
	"os"
	"path/filepath"
	"strconv"
)

const wtHostReadsPidStart = true

func wtPidStartTime(pid int) (uint64, bool) { return wtPidStartFrom("/proc", pid) }

func wtPidStartFrom(procDir string, pid int) (uint64, bool) {
	data, err := os.ReadFile(filepath.Join(procDir, strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, false
	}
	return wtParseStatStart(string(data))
}
