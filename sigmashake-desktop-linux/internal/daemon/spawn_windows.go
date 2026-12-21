//go:build windows

package daemon

import (
	"fmt"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	jobHandle     windows.Handle
	jobHandleOnce sync.Once
	jobHandleErr  error
)

const (
	jobObjectLimitKillOnJobClose = 0x2000
)

func getOrCreateJobObject() (windows.Handle, error) {
	jobHandleOnce.Do(func() {
		h, err := windows.CreateJobObject(nil, nil)
		if err != nil {
			jobHandleErr = fmt.Errorf("CreateJobObject failed: %w", err)
			return
		}
		var buf [144]byte
		*(*uint32)(unsafe.Pointer(&buf[16])) = jobObjectLimitKillOnJobClose
		if _, err := windows.SetInformationJobObject(
			h,
			windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&buf[0])),
			uint32(len(buf)),
		); err != nil {
			jobHandleErr = fmt.Errorf("SetInformationJobObject failed: %w", err)
			_ = windows.CloseHandle(h)
			return
		}
		jobHandle = h
	})
	return jobHandle, jobHandleErr
}

func superviseChild(pid int) bool {
	h, err := getOrCreateJobObject()
	if err != nil || h == windows.InvalidHandle {
		logLine(fmt.Sprintf("Job Object unavailable (%v) — child PID=%d will not be auto-killed on desktop crash", err, pid))
		return false
	}
	const desiredAccess = 0x0101
	hProc, err := windows.OpenProcess(desiredAccess, false, uint32(pid))
	if err != nil {
		logLine(fmt.Sprintf("OpenProcess(PID=%d) failed: %v", pid, err))
		return false
	}
	defer windows.CloseHandle(hProc)
	if err := windows.AssignProcessToJobObject(h, hProc); err != nil {
		logLine(fmt.Sprintf("AssignProcessToJobObject(PID=%d) failed: %v", pid, err))
		return false
	}
	return true
}

func setSysProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP,
	}
}

func terminateChild(cmd *exec.Cmd) { _ = cmd.Process.Kill() }

func killChild(cmd *exec.Cmd) { _ = cmd.Process.Kill() }

func setSysProcAttrKept(cmd *exec.Cmd) { setSysProcAttr(cmd) }
