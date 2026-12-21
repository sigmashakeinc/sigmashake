//go:build linux

package procancestry

import (
	"os"
	"strconv"
)

type hostSource struct{}

func (hostSource) Lookup(pid int) (int, string, bool) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, "", false
	}
	return parseProcStat(string(data))
}
