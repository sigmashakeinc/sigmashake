//go:build darwin

package cli

import (
	"os"
	"time"

	"golang.org/x/sys/unix"
)

func claudeStateProcStart(time.Time) (time.Time, bool) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", os.Getpid())
	if err != nil {
		return time.Time{}, false
	}
	tv := kp.Proc.P_starttime
	return startFromUnix(int64(tv.Sec), int64(tv.Usec)*1000)
}
