//go:build windows

package procgroup

import (
	"fmt"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

type Job struct {
	h windows.Handle
}

var ntResumeProcess = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtResumeProcess")

func NewJob(cmd *exec.Cmd) *Job {
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return &Job{}
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(h, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		_ = windows.CloseHandle(h)
		return &Job{}
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED
	return &Job{h: h}
}

func (j *Job) Attach(cmd *exec.Cmd) error {
	if j == nil || j.h == 0 || cmd.Process == nil {
		return nil
	}
	const access = windows.PROCESS_SET_QUOTA | windows.PROCESS_TERMINATE | windows.PROCESS_SUSPEND_RESUME
	p, err := windows.OpenProcess(access, false, uint32(cmd.Process.Pid))
	if err != nil {
		_ = cmd.Process.Kill()
		return fmt.Errorf("procgroup: open the suspended child: %w", err)
	}
	defer windows.CloseHandle(p)
	assignErr := windows.AssignProcessToJobObject(j.h, p)
	if status, _, _ := ntResumeProcess.Call(uintptr(p)); int32(status) < 0 {
		_ = cmd.Process.Kill()
		return fmt.Errorf("procgroup: resume the child: NTSTATUS 0x%x", uint32(status))
	}
	if assignErr != nil {
		return fmt.Errorf("procgroup: put the child in the job: %w", assignErr)
	}
	return nil
}

func (j *Job) Close() {
	if j == nil || j.h == 0 {
		return
	}
	_ = windows.CloseHandle(j.h)
	j.h = 0
}
