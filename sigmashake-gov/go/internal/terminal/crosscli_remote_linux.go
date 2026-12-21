//go:build linux

package terminal

import (
	"errors"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

func detectRemoteLauncher(s *Session) bool {
	shell := s.ptyPid()
	if shell <= 0 {
		return false
	}
	return linuxRemoteLauncherAt("/proc", shell)
}

func linuxRemoteLauncherAt(root string, shell int) bool {
	var (
		once   sync.Once
		ppids  map[int][]int
		scanOK bool
	)
	children := func(pid int) ([]int, bool) {
		if kids, ok := readProcChildrenFileAt(root, pid); ok {
			return kids, true
		}
		once.Do(func() { ppids, scanOK = scanProcPPIDsStrictAt(root) })
		if !scanOK {
			return nil, false
		}
		return ppids[pid], true
	}
	comm := func(pid int) (string, bool) {
		data, err := os.ReadFile(procPathAt(root, pid, "comm"))
		if err != nil {
			return "", procEnded(err)
		}
		return strings.TrimSuffix(string(data), "\n"), true
	}
	argvOf := func(pid int) ([]string, bool) {
		data, err := readCapped(procPathAt(root, pid, "cmdline"))
		if err != nil {
			return nil, procEnded(err)
		}
		if len(data) == 0 {
			return nil, false
		}
		return strings.Split(strings.TrimRight(string(data), "\x00"), "\x00"), true
	}
	return nixRemoteLauncherUnder(shell, children, comm, argvOf)
}

func procEnded(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH)
}

func scanProcPPIDsStrictAt(root string) (map[int][]int, bool) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, false
	}
	out := make(map[int][]int)
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		data, err := os.ReadFile(procPathAt(root, pid, "stat"))
		if err != nil {
			continue
		}
		if ppid, ok := parseStatPPID(string(data)); ok {
			out[ppid] = append(out[ppid], pid)
		}
	}
	return out, true
}
