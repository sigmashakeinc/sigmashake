//go:build linux

package cli

import (
	"os"
	"strconv"
	"strings"
	"time"
)

func claudeStateProcStart(now time.Time) (time.Time, bool) {
	stat, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return time.Time{}, false
	}
	upRaw, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return time.Time{}, false
	}
	return procStartFrom(string(stat), string(upRaw), now)
}

func procStartFrom(stat, uptime string, now time.Time) (time.Time, bool) {
	i := strings.LastIndexByte(stat, ')')
	if i < 0 {
		return time.Time{}, false
	}
	f := strings.Fields(stat[i+1:])
	if len(f) < 20 {
		return time.Time{}, false
	}
	ticks, err := strconv.ParseUint(f[19], 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	up := strings.Fields(uptime)
	if len(up) < 1 {
		return time.Time{}, false
	}
	upSec, err := strconv.ParseFloat(up[0], 64)
	if err != nil || upSec < 0 {
		return time.Time{}, false
	}
	ageSec := upSec - float64(ticks)/100
	if ageSec < 0 {
		return time.Time{}, false
	}
	return now.Add(-time.Duration(ageSec * float64(time.Second))), true
}
