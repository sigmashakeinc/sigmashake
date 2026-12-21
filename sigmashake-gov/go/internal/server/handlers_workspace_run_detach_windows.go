//go:build windows

package server

import (
	"os/exec"
	"strconv"
	"syscall"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const (
	wsrunCreateNewProcessGroup = 0x00000200
	wsrunDetachedProcess       = 0x00000008
)

func wsrunDetach(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= wsrunCreateNewProcessGroup | wsrunDetachedProcess
	cmd.SysProcAttr.HideWindow = true
}

func wsrunKillProcessGroup(cmd *exec.Cmd, sig syscall.Signal) {
	_ = sig
	if cmd == nil || cmd.Process == nil {
		return
	}
	killCmd := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
	winhide.Hide(killCmd)
	if err := killCmd.Run(); err != nil {
		_ = cmd.Process.Kill()
	}
}

func wsrunPidAlive(pid int) bool { return false }

func wsrunKillPidGroup(pid int, sig syscall.Signal) {}
