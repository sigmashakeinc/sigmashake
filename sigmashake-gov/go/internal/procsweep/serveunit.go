package procsweep

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const serveUnitName = "sigmashake-ssg-serve.service"

var (
	procRoot           = "/proc"
	serveUnitProtected = serveUnitProtectedImpl
)

func serveUnitProtectedImpl(pid int) (protected bool, why string) {
	if runtime.GOOS != "linux" {
		return false, ""
	}
	raw, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "cgroup"))
	if err != nil {
		if os.IsNotExist(err) {
			return false, "process is gone"
		}
		return true, fmt.Sprintf("cgroup unreadable (%v): fail safe", err)
	}
	if path, ok := cgroupHasUnit(string(raw), serveUnitName); ok {
		return true, "runs under " + serveUnitName + " (cgroup " + path + ")"
	}
	return false, ""
}

func cgroupHasUnit(cgroup, unit string) (string, bool) {
	for _, line := range strings.Split(cgroup, "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), ":", 3)
		if len(parts) != 3 {
			continue
		}
		for _, seg := range strings.Split(parts[2], "/") {
			if seg == unit {
				return parts[2], true
			}
		}
	}
	return "", false
}

var servePidRecord = servePidRecordImpl

func servePidRecordImpl() int {
	raw, err := os.ReadFile(config.ServePidPath())
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 1 {
		return 0
	}
	return pid
}
