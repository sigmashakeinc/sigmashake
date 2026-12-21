//go:build darwin

package procancestry

import (
	"fmt"

	"golang.org/x/sys/unix"
)

type hostSource struct{}

func (hostSource) Lookup(pid int) (int, string, bool) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(kp.Proc.P_pid) != pid {
		return 0, "", false
	}
	tv := kp.Proc.P_starttime
	if tv.Sec == 0 && tv.Usec == 0 {
		return 0, "", false
	}
	return int(kp.Eproc.Ppid), fmt.Sprintf("%d.%06d", int64(tv.Sec), int64(tv.Usec)), true
}
