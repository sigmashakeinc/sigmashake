//go:build !windows

package daemon

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

func processBirthToken(pid int) (string, bool) {
	if runtime.GOOS == "linux" {
		data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil {
			return "", false
		}
		text := string(data)
		closeParen := strings.LastIndex(text, ")")
		if closeParen < 0 {
			return "", false
		}
		fields := strings.Fields(text[closeParen+1:])
		if len(fields) <= 19 {
			return "", false
		}
		if _, err := strconv.ParseUint(fields[19], 10, 64); err != nil {
			return "", false
		}
		return fields[19], true
	}
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "lstart=").Output()
	if err != nil {
		return "", false
	}
	token := strings.TrimSpace(string(out))
	return token, token != ""
}

var processPIDStatus = func(pid int) processLiveness {
	if pid <= 0 {
		return processDead
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return processDead
	}
	return classifySignalError(process.Signal(syscall.Signal(0)))
}

func processIsZombie(pid int) bool {
	if pid <= 0 {
		return false
	}
	if runtime.GOOS == "linux" {
		data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil {
			return false
		}
		text := string(data)
		closeParen := strings.LastIndex(text, ")")
		if closeParen < 0 {
			return false
		}
		fields := strings.Fields(text[closeParen+1:])
		return len(fields) > 0 && fields[0] == "Z"
	}
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "state=").Output()
	if err != nil {
		return false
	}
	return strings.HasPrefix(strings.TrimSpace(string(out)), "Z")
}

func classifySignalError(err error) processLiveness {
	if err == nil {
		return processAlive
	}
	if errors.Is(err, syscall.ESRCH) || errors.Is(err, os.ErrProcessDone) {
		return processDead
	}
	return processUnknown
}
