//go:build linux

package cli

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func serveChildPIDs() []int {
	files, err := filepath.Glob("/proc/self/task/*/children")
	if err != nil {
		return nil
	}
	var pids []int
	for _, f := range files {
		data, rerr := os.ReadFile(f)
		if rerr != nil {
			continue
		}
		for _, field := range strings.Fields(string(data)) {
			if pid, perr := strconv.Atoi(field); perr == nil && pid > 1 {
				pids = append(pids, pid)
			}
		}
	}
	return pids
}
