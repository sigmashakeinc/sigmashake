//go:build !windows

package lifecycle

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

var (
	goos          = runtime.GOOS
	readProcFile  = os.ReadFile
	findProcess   = os.FindProcess
	signalProcess = func(p *os.Process) error { return p.Signal(syscall.Signal(0)) }
	runPS         = func(args ...string) ([]byte, error) {
		cmd := exec.Command("ps", args...)
		winhide.Hide(cmd)
		return cmd.Output()
	}
)

type processStatusKind int

const (
	processUnknownKind processStatusKind = iota
	processAliveKind
	processDeadKind
)

func processStatus(pid int) processStatusKind {
	if pid <= 0 {
		return processDeadKind
	}
	p, err := findProcess(pid)
	if err != nil {
		return processDeadKind
	}
	err = signalProcess(p)
	if err == nil {
		return aliveUnlessZombie(pid)
	}
	if errors.Is(err, os.ErrProcessDone) || errors.Is(err, syscall.ESRCH) {
		return processDeadKind
	}
	if errors.Is(err, syscall.EPERM) {
		return aliveUnlessZombie(pid)
	}
	return processUnknownKind
}

func aliveUnlessZombie(pid int) processStatusKind {
	if goos == "linux" && procStateIsGone(pid) {
		return processDeadKind
	}
	return processAliveKind
}

func procStateIsGone(pid int) bool {
	data, err := readProcFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	text := string(data)
	closeParen := strings.LastIndex(text, ")")
	if closeParen < 0 {
		return false
	}
	fields := strings.Fields(text[closeParen+1:])
	if len(fields) == 0 {
		return false
	}
	switch fields[0] {
	case "Z", "X", "x":
		return true
	}
	return false
}

func processStartToken(pid int) (string, bool) {
	if goos == "linux" {
		data, err := readProcFile("/proc/" + strconv.Itoa(pid) + "/stat")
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
	out, err := runPS("-p", strconv.Itoa(pid), "-o", "lstart=")
	if err != nil {
		return "", false
	}
	token := strings.TrimSpace(string(out))
	return token, token != ""
}

func processExecutablePath(pid int) (string, bool) {
	if goos == "linux" {
		if p, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe"); err == nil && p != "" {
			return p, true
		}
		return "", false
	}
	out, err := runPS("-p", strconv.Itoa(pid), "-o", "comm=")
	if err != nil {
		return "", false
	}
	s := strings.TrimSpace(string(out))
	return s, s != ""
}
