//go:build linux || darwin

package safefs

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const safeDirFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC

func safeClassify(dfd int, name, op, rel string, err error) error {
	if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) {
		var st unix.Stat_t
		if unix.Fstatat(dfd, name, &st, unix.AT_SYMLINK_NOFOLLOW) == nil &&
			uint32(st.Mode)&unix.S_IFMT == unix.S_IFLNK {
			return PathErr(op, rel, ErrSymlink)
		}
	}
	return PathErr(op, rel, err)
}

func safeOpenRoot(op, root, rel string) (int, error) {
	clean := filepath.Clean(root)
	fd, err := unix.Open(clean, safeDirFlags, 0)
	if err != nil {
		return -1, safeClassify(unix.AT_FDCWD, clean, op, rel, err)
	}
	return fd, nil
}

func safeOpenDir(op, root, rel string, parts []string) (int, error) {
	fd, _, err := safeOpenDirOwner(op, root, rel, parts)
	return fd, err
}

func safeOpenDirOwner(op, root, rel string, parts []string) (int, rootOwner, error) {
	fd, err := safeOpenRoot(op, root, rel)
	if err != nil {
		return -1, rootOwner{}, err
	}
	var owner rootOwner
	if effectiveUID() == 0 {
		var st syscall.Stat_t
		if err = syscall.Fstat(fd, &st); err != nil {
			_ = unix.Close(fd)
			return -1, rootOwner{}, PathErr(op, rel, err)
		}
		owner = rootOwnerOfStat(&st)
	}
	for _, part := range parts {
		next, openErr := unix.Openat(fd, part, safeDirFlags, 0)
		if openErr != nil {
			openErr = safeClassify(fd, part, op, rel, openErr)
			_ = unix.Close(fd)
			return -1, rootOwner{}, openErr
		}
		_ = unix.Close(fd)
		fd = next
	}
	return fd, owner, nil
}

func safeOpenParent(op, root, rel string) (int, string, error) {
	dfd, name, _, err := safeOpenParentOwner(op, root, rel)
	return dfd, name, err
}

func safeOpenParentOwner(op, root, rel string) (int, string, rootOwner, error) {
	parent, name, err := safeSplitLeaf(op, rel)
	if err != nil {
		return -1, "", rootOwner{}, err
	}
	dfd, owner, err := safeOpenDirOwner(op, root, rel, parent)
	if err != nil {
		return -1, "", rootOwner{}, err
	}
	return dfd, name, owner, nil
}

func ReadUnderRoot(root, rel string, max int64) ([]byte, error) {
	dfd, name, owner, err := safeOpenParentOwner("read", root, rel)
	if err != nil {
		return nil, err
	}
	defer unix.Close(dfd)
	fd, err := unix.Openat(dfd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, safeClassify(dfd, name, "read", rel, err)
	}
	f := os.NewFile(uintptr(fd), rel)
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, safeNotRegularErr("read", rel, fi.IsDir())
	}
	if owner.foreign(fi) {
		return nil, PathErr("read", rel, ErrForeignOwner)
	}
	if max > 0 && fi.Size() > max {
		return nil, PathErr("read", rel, ErrTooLarge)
	}
	return safeReadAll(f, rel, max)
}

func safeModeOf(st *unix.Stat_t) fs.FileMode {
	m := fs.FileMode(uint32(st.Mode) & 0o777)
	switch uint32(st.Mode) & unix.S_IFMT {
	case unix.S_IFDIR:
		m |= fs.ModeDir
	case unix.S_IFLNK:
		m |= fs.ModeSymlink
	case unix.S_IFIFO:
		m |= fs.ModeNamedPipe
	case unix.S_IFSOCK:
		m |= fs.ModeSocket
	case unix.S_IFCHR:
		m |= fs.ModeDevice | fs.ModeCharDevice
	case unix.S_IFBLK:
		m |= fs.ModeDevice
	}
	if uint32(st.Mode)&unix.S_ISUID != 0 {
		m |= fs.ModeSetuid
	}
	if uint32(st.Mode)&unix.S_ISGID != 0 {
		m |= fs.ModeSetgid
	}
	if uint32(st.Mode)&unix.S_ISVTX != 0 {
		m |= fs.ModeSticky
	}
	return m
}

func StatUnderRoot(root, rel string) (fs.FileInfo, error) {
	parts, err := safeSplitRel("stat", rel)
	if err != nil {
		return nil, err
	}
	var st unix.Stat_t
	if len(parts) == 0 {
		fd, openErr := safeOpenRoot("stat", root, rel)
		if openErr != nil {
			return nil, openErr
		}
		defer unix.Close(fd)
		if err = unix.Fstat(fd, &st); err != nil {
			return nil, PathErr("stat", rel, err)
		}
		return &safeFileInfo{name: filepath.Base(root), size: st.Size, mode: safeModeOf(&st), mtime: time.Unix(int64(st.Mtim.Sec), int64(st.Mtim.Nsec))}, nil
	}
	dfd, err := safeOpenDir("stat", root, rel, parts[:len(parts)-1])
	if err != nil {
		return nil, err
	}
	defer unix.Close(dfd)
	name := parts[len(parts)-1]
	if err = unix.Fstatat(dfd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return nil, PathErr("stat", rel, err)
	}
	return &safeFileInfo{name: name, size: st.Size, mode: safeModeOf(&st), mtime: time.Unix(int64(st.Mtim.Sec), int64(st.Mtim.Nsec))}, nil
}

func safeLeafPerm(dfd int, name, rel string, def fs.FileMode) (fs.FileMode, error) {
	var st unix.Stat_t
	if err := unix.Fstatat(dfd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return def, nil
		}
		return 0, PathErr("write", rel, err)
	}
	switch kind := uint32(st.Mode) & unix.S_IFMT; kind {
	case unix.S_IFREG:
		return fs.FileMode(uint32(st.Mode) & 0o777), nil
	case unix.S_IFLNK:
		return 0, PathErr("write", rel, ErrSymlink)
	default:
		return 0, safeNotRegularErr("write", rel, kind == unix.S_IFDIR)
	}
}

func safeCreateTemp(dfd int, name string) (int, string, error) {
	for range 16 {
		var raw [6]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return -1, "", err
		}
		tmp := safeTempName(name, hex.EncodeToString(raw[:]))
		fd, err := unix.Openat(dfd, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
		if err == nil {
			return fd, tmp, nil
		}
		if !errors.Is(err, unix.EEXIST) {
			return -1, "", err
		}
	}
	return -1, "", os.ErrExist
}

func safeFillTemp(fd int, tmpName string, perm fs.FileMode, data []byte, owner rootOwner) error {
	f := os.NewFile(uintptr(fd), tmpName)
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := owner.chown(f); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Chmod(perm); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func WriteUnderRoot(root, rel string, data []byte, mode fs.FileMode) error {
	dfd, name, owner, err := safeOpenParentOwner("write", root, rel)
	if err != nil {
		return err
	}
	defer unix.Close(dfd)
	def := mode.Perm()
	if def == 0 {
		def = DefaultMode
	}
	perm, err := safeLeafPerm(dfd, name, rel, def)
	if err != nil {
		return err
	}
	fd, tmp, err := safeCreateTemp(dfd, name)
	if err != nil {
		return PathErr("write", rel, err)
	}
	if err = safeFillTemp(fd, tmp, perm, data, owner); err != nil {
		_ = unix.Unlinkat(dfd, tmp, 0)
		return PathErr("write", rel, err)
	}
	if _, err = safeLeafPerm(dfd, name, rel, perm); err != nil {
		_ = unix.Unlinkat(dfd, tmp, 0)
		return err
	}
	if err = unix.Renameat(dfd, tmp, dfd, name); err != nil {
		_ = unix.Unlinkat(dfd, tmp, 0)
		return PathErr("write", rel, err)
	}
	return nil
}

func ChtimesUnderRoot(root, rel string, atime, mtime time.Time) error {
	dfd, name, owner, err := safeOpenParentOwner("chtimes", root, rel)
	if err != nil {
		return err
	}
	defer unix.Close(dfd)
	ts := []unix.Timespec{unix.NsecToTimespec(atime.UnixNano()), unix.NsecToTimespec(mtime.UnixNano())}
	fd, err := unix.Openat(dfd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return safeClassify(dfd, name, "chtimes", rel, err)
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if err = unix.Fstat(fd, &st); err != nil {
		return PathErr("chtimes", rel, err)
	}
	isReg := uint32(st.Mode)&unix.S_IFMT == unix.S_IFREG
	if isReg && st.Nlink > 1 {
		return PathErr("chtimes", rel, ErrHardLink)
	}
	if isReg && owner.foreignUID(st.Uid) {
		return PathErr("chtimes", rel, ErrForeignOwner)
	}
	if err = safeSetTimes(fd, ts); err != nil {
		return PathErr("chtimes", rel, err)
	}
	return nil
}

func DirUnderRoot(root, rel string) (string, error) {
	parts, err := safeSplitRel("dir", rel)
	if err != nil {
		return "", err
	}
	fd, err := safeOpenDir("dir", root, rel, parts)
	if err != nil {
		return "", err
	}
	_ = unix.Close(fd)
	return filepath.Join(filepath.Clean(root), filepath.Join(parts...)), nil
}

func RemoveUnderRoot(root, rel string) error {
	dfd, name, err := safeOpenParent("remove", root, rel)
	if err != nil {
		return err
	}
	defer unix.Close(dfd)
	if err = unix.Unlinkat(dfd, name, 0); err != nil {
		if errors.Is(err, unix.EPERM) || errors.Is(err, unix.EISDIR) {
			return PathErr("remove", rel, syscall.EISDIR)
		}
		return PathErr("remove", rel, err)
	}
	return nil
}
