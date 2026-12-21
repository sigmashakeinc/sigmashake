//go:build unix

package safefs

import (
	"io/fs"
	"os"
	"syscall"
)

var effectiveUID = os.Geteuid

var chownFn = func(f *os.File, uid, gid int) error {
	return f.Chown(uid, gid)
}

type rootOwner struct {
	active   bool
	known    bool
	uid, gid uint32
}

func rootOwnerOfStat(st *syscall.Stat_t) rootOwner {
	if effectiveUID() != 0 {
		return rootOwner{}
	}
	return rootOwner{active: true, known: true, uid: st.Uid, gid: st.Gid}
}

func rootOwnerOfInfo(fi fs.FileInfo) rootOwner {
	if effectiveUID() != 0 {
		return rootOwner{}
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return rootOwner{active: true}
	}
	return rootOwnerOfStat(st)
}

func (o rootOwner) foreign(fi fs.FileInfo) bool {
	if !o.active || !fi.Mode().IsRegular() {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return true
	}
	return o.foreignUID(st.Uid)
}

func (o rootOwner) foreignUID(uid uint32) bool {
	if !o.active {
		return false
	}
	return !o.known || uid != o.uid
}

func (o rootOwner) chown(f *os.File) error {
	if !o.active {
		return nil
	}
	if !o.known {
		return ErrForeignOwner
	}
	return chownFn(f, int(o.uid), int(o.gid))
}

func safePortableRootOwner(op, rel string, r *os.Root) (rootOwner, error) {
	if effectiveUID() != 0 {
		return rootOwner{}, nil
	}
	fi, err := r.Stat(".")
	if err != nil {
		return rootOwner{}, PathErr(op, rel, underlyingErr(err))
	}
	return rootOwnerOfInfo(fi), nil
}
