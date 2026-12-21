//go:build linux

package server

import (
	"os"
	"strconv"
	"strings"
	"time"
)

const wsrunClockTicks = 100

func wsrunReadProcStart(pid int) (wsrunProcStart, bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return wsrunProcStart{}, false
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return wsrunProcStart{}, false
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 20 {
		return wsrunProcStart{}, false
	}
	ticks, err := strconv.ParseInt(f[19], 10, 64)
	if err != nil {
		return wsrunProcStart{}, false
	}
	btime, ok := wsrunReadBootTime()
	if !ok {
		return wsrunProcStart{}, false
	}
	boot, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return wsrunProcStart{
		Token: strings.TrimSpace(string(boot)) + ":" + strconv.FormatInt(ticks, 10),
		At:    time.Unix(btime, 0).Add(time.Duration(ticks) * time.Second / wsrunClockTicks),
	}, true
}

func wsrunReadBootTime() (int64, bool) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, found := strings.CutPrefix(line, "btime "); found {
			n, perr := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			return n, perr == nil
		}
	}
	return 0, false
}
