//go:build !windows

package terminal

import (
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

type pidder interface {
	Pid() int
}

func (s *Session) ptyPid() int {
	s.mu.Lock()
	pty := s.pty
	s.mu.Unlock()
	if pty == nil {
		return 0
	}
	p, ok := pty.(pidder)
	if !ok {
		return 0
	}
	if pid := p.Pid(); pid > 0 {
		return pid
	}
	return 0
}

func procCwd(s *Session) string {
	s.mu.Lock()
	pty := s.pty
	s.mu.Unlock()
	if pty == nil {
		return ""
	}
	p, ok := pty.(pidder)
	if !ok {
		return ""
	}
	pid := p.Pid()
	if pid <= 0 {
		return ""
	}
	return pidCwd(pid)
}

func captureRestoreCommand(s *Session) string {
	up, shellPid, ok := captureShellPty(s)
	if !ok {
		return ""
	}

	var fgPgrp int32
	if err := ptyIoctlPtr(up.master, uintptr(tiocgpgrp), unsafe.Pointer(&fgPgrp)); err != nil || fgPgrp <= 0 {
		return ""
	}

	shellPgrp, err := unix.Getpgid(shellPid)
	if err == nil && int(fgPgrp) == shellPgrp {
		return ""
	}

	cmdline, err := os.ReadFile(procPath(int(fgPgrp), "cmdline"))
	if err != nil {
		return ""
	}
	parts := strings.SplitN(string(cmdline), "\x00", 2)
	if len(parts) == 0 || parts[0] == "" {
		return ""
	}
	return parts[0]
}

func captureShellPty(s *Session) (up *unixPty, shellPid int, ok bool) {
	s.mu.Lock()
	pty := s.pty
	s.mu.Unlock()
	if pty == nil {
		return nil, 0, false
	}
	p, ok := pty.(pidder)
	if !ok {
		return nil, 0, false
	}
	shellPid = p.Pid()
	if shellPid <= 0 {
		return nil, 0, false
	}
	up, ok = pty.(*unixPty)
	if !ok {
		return nil, 0, false
	}
	return up, shellPid, true
}

var shellNames = map[string]bool{
	"bash": true, "zsh": true, "sh": true, "dash": true, "fish": true, "ksh": true,
	"tcsh": true, "csh": true, "ash": true, "nu": true, "pwsh": true,
}

func shellInForeground(s *Session) (inForeground, known bool) {
	s.mu.Lock()
	pty := s.pty
	s.mu.Unlock()
	if pty == nil {
		return false, false
	}
	p, ok := pty.(pidder)
	if !ok {
		return false, false
	}
	shellPid := p.Pid()
	up, ok := pty.(*unixPty)
	if !ok || shellPid <= 0 {
		return false, false
	}
	var fgPgrp int32
	if err := ptyIoctlPtr(up.master, uintptr(tiocgpgrp), unsafe.Pointer(&fgPgrp)); err != nil || fgPgrp <= 0 {
		return false, false
	}
	shellPgrp, err := unix.Getpgid(shellPid)
	if err != nil {
		return false, false
	}
	if int(fgPgrp) != shellPgrp {
		return false, true
	}
	comm, err := os.ReadFile(procPath(shellPid, "comm"))
	if err != nil {
		return false, false
	}
	return shellNames[strings.TrimSpace(string(comm))], true
}

func procPath(pid int, name string) string {
	return procPathAt("/proc", pid, name)
}

func procPathAt(root string, pid int, name string) string {
	pidStr := itoa(pid)
	return root + "/" + pidStr + "/" + name
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	buf := [20]byte{}
	pos := len(buf)
	for n > 0 {
		pos--
		buf[pos] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[pos:])
}

const tiocgpgrp = 0x540f

func (s *Session) inferenceShellPid() int { return s.ptyPid() }
