//go:build windows

package terminal

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procIsProcessInJob = windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob")

var setInformationJobObject = windows.SetInformationJobObject

func newKillOnCloseJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, fmt.Errorf("pty_windows: CreateJobObject: %w", err)
	}

	policy := paneJobPolicyFor(paneIsolationEnabled())
	if policy.LimitFlags&jobLimitPriorityClass != 0 {
		err := setJobLimits(job, policy)
		if err == nil {
			applyJobCPURate(job, policy)
			return job, nil
		}
		paneIsolationLogOnce("win-priority-class",
			"windows: job priority class limit refused, panes keep normal priority: %v", err)
		policy = policy.withoutPriorityClass()
	}
	if err := setJobLimits(job, policy); err != nil {
		_ = windows.CloseHandle(job)
		return 0, fmt.Errorf("pty_windows: SetInformationJobObject(KILL_ON_JOB_CLOSE): %w", err)
	}
	applyJobCPURate(job, policy)
	return job, nil
}

func jobLimitInfo(policy paneJobPolicy) windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION {
	return windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			LimitFlags:    policy.LimitFlags,
			PriorityClass: policy.PriorityClass,
		},
	}
}

func setJobLimits(job windows.Handle, policy paneJobPolicy) error {
	info := jobLimitInfo(policy)
	_, err := setInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	)
	return err
}

func applyJobCPURate(job windows.Handle, policy paneJobPolicy) {
	if policy.CPURate.ControlFlags == 0 {
		return
	}
	rate := policy.CPURate
	if _, err := setInformationJobObject(
		job,
		windows.JobObjectCpuRateControlInformation,
		uintptr(unsafe.Pointer(&rate)),
		uint32(unsafe.Sizeof(rate)),
	); err != nil {
		paneIsolationLogOnce("win-cpu-rate",
			"windows: job CPU rate control refused, panes keep an unweighted CPU share: %v", err)
	}
}

func isProcessInJob(process, job windows.Handle) (bool, error) {
	var result uint32
	ret, _, callErr := procIsProcessInJob.Call(uintptr(process), uintptr(job), uintptr(unsafe.Pointer(&result)))
	if ret == 0 {
		return false, fmt.Errorf("pty_windows: IsProcessInJob: %w", callErr)
	}
	return result != 0, nil
}
