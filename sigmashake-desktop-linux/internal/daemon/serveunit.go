package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const serveUnitName = "sigmashake-ssg-serve.service"

var (
	serveUnitProtected = serveUnitProtectedImpl

	pidfdOpenSeam = pidfdOpen

	pidfdCloseSeam = pidfdClose

	signalPidSeam = func(_, pidfd int) error {
		return pidfdSendSignal(pidfd, syscall.SIGINT)
	}
)

func serveUnitProtectedImpl(pid int) (protected bool, why string) {
	if goos != "linux" || pid <= 0 {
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
