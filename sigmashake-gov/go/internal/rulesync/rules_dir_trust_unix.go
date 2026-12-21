//go:build unix

package rulesync

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
)

const (
	worldWriteBit os.FileMode = 0o002
	groupWriteBit os.FileMode = 0o020
)

var (
	processGid      = func() uint32 { return uint32(os.Getgid()) }
	currentUsername = func() (string, error) {
		u, err := user.Current()
		if err != nil {
			return "", err
		}
		return u.Username, nil
	}
	groupName = func(gid uint32) (string, error) {
		g, err := user.LookupGroupId(strconv.FormatUint(uint64(gid), 10))
		if err != nil {
			return "", err
		}
		return g.Name, nil
	}
)

func userPrivateGroup(gid uint32) bool {
	if gid == 0 || gid != processGid() {
		return false
	}
	name, err := groupName(gid)
	if err != nil || name == "" {
		return false
	}
	self, err := currentUsername()
	return err == nil && self != "" && name == self
}

func candidateTrustedOS(candidate string) bool {
	return refusalReason(candidate) == ""
}

func refusalReason(candidate string) string {
	uid := uint32(os.Getuid())
	for _, p := range []string{candidate, filepath.Dir(candidate)} {
		fi, err := os.Stat(p)
		if err != nil {
			return fmt.Sprintf("%s cannot be read: %v", p, err)
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok {
			return fmt.Sprintf("%s has no owner information on this OS", p)
		}
		if st.Uid != uid {
			return fmt.Sprintf("%s is owned by uid %d, not by the current user (uid %d)", p, st.Uid, uid)
		}
		perm := fi.Mode().Perm()
		if perm&worldWriteBit != 0 {
			return fmt.Sprintf("%s is writable by every user (mode %04o)", p, perm)
		}
		if perm&groupWriteBit != 0 && !userPrivateGroup(st.Gid) {
			return fmt.Sprintf("%s is writable by group %d, which is not the private group of the current user (mode %04o)", p, st.Gid, perm)
		}
	}
	return ""
}

func sharedWritableDir(dir string) bool {
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() {
		return false
	}
	m := fi.Mode()
	return m&os.ModeSticky != 0 && m.Perm()&0o002 != 0
}
