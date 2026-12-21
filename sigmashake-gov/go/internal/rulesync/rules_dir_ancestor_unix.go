//go:build unix

package rulesync

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

var (
	ancestorStat = os.Stat
	ancestorUID  = func() uint32 { return uint32(os.Getuid()) }
)

func ancestorRefusalOS(candidate, stop string) string {
	real, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return fmt.Sprintf("ancestor %s cannot be resolved: %v", candidate, err)
	}
	inHome := stop != "" && underDirMode(real, stop, foldsCase)
	for _, a := range ancestorsOf(real) {
		if reason := ancestorDirRefusal(a); reason != "" {
			return reason
		}
		if inHome && sameDirKey(a, stop) {
			break
		}
	}
	return ""
}

func ancestorDirRefusal(p string) string {
	fi, err := ancestorStat(p)
	if err != nil {
		return fmt.Sprintf("ancestor %s cannot be read: %v", p, err)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Sprintf("ancestor %s has no owner information on this OS", p)
	}
	if self := ancestorUID(); st.Uid != self && st.Uid != 0 {
		return fmt.Sprintf("ancestor %s is owned by uid %d, not by the current user (uid %d) or root", p, st.Uid, self)
	}
	perm := fi.Mode().Perm()
	if fi.Mode()&os.ModeSticky != 0 {
		return ""
	}
	if perm&worldWriteBit != 0 {
		return fmt.Sprintf("ancestor %s is writable by every user and is not sticky (mode %04o)", p, perm)
	}
	if perm&groupWriteBit != 0 && !userPrivateGroup(st.Gid) {
		return fmt.Sprintf("ancestor %s is writable by group %d, which is not the private group of the current user (mode %04o)", p, st.Gid, perm)
	}
	return ""
}
