//go:build unix

package rulesync

import (
	"fmt"
	"os"
	"syscall"
)

var entryStat = os.Stat

func entryRefusalOS(path string) string {
	fi, err := entryStat(path)
	if err != nil {
		return ""
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Sprintf("%s has no owner information on this OS", path)
	}
	if self := uint32(os.Getuid()); st.Uid != self && st.Uid != 0 {
		return fmt.Sprintf("%s is owned by uid %d, not by the current user (uid %d) or root", path, st.Uid, self)
	}
	perm := fi.Mode().Perm()
	if perm&worldWriteBit != 0 {
		return fmt.Sprintf("%s is writable by every user (mode %04o)", path, perm)
	}
	if perm&groupWriteBit != 0 && !userPrivateGroup(st.Gid) {
		return fmt.Sprintf("%s is writable by group %d, which is not the private group of the current user (mode %04o)", path, st.Gid, perm)
	}
	return ""
}
