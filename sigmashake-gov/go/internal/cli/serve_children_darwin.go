//go:build darwin

package cli

import (
	"os"

	"golang.org/x/sys/unix"
)

func serveChildPIDs() []int {
	all, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil
	}
	procs := make([]procParent, len(all))
	for i := range all {
		procs[i] = procParent{pid: int(all[i].Proc.P_pid), ppid: int(all[i].Eproc.Ppid)}
	}
	return childPIDsOf(procs, os.Getpid())
}
