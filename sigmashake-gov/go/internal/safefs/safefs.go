package safefs

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

var ErrSymlink = errors.New("path contains a symbolic link")

var ErrPathChanged = errors.New("workspace path changed during access")

var ErrNotRegular = errors.New("workspace file is not a regular file")

var ErrTooLarge = errors.New("file is larger than the size cap")

var ErrBadPath = errors.New("path is not a relative path below the root")

var ErrHardLink = errors.New("file has more than one hard link")

var ErrForeignOwner = errors.New("file owner differs from the workspace owner")

const TempMarker = ".tmp-"

const DefaultMode fs.FileMode = 0o644

func PathErr(op, rel string, err error) error {
	return &fs.PathError{Op: op, Path: rel, Err: err}
}

func safeNotRegularErr(op, rel string, isDir bool) error {
	if isDir {
		return PathErr(op, rel, syscall.EISDIR)
	}
	return PathErr(op, rel, ErrNotRegular)
}

func safeSplitRel(op, rel string) ([]string, error) {
	if strings.IndexByte(rel, 0) >= 0 {
		return nil, PathErr(op, rel, ErrBadPath)
	}
	clean := filepath.Clean(rel)
	if clean == "." {
		return nil, nil
	}
	if !filepath.IsLocal(clean) {
		return nil, PathErr(op, rel, ErrBadPath)
	}
	return strings.Split(clean, string(os.PathSeparator)), nil
}

func safeSplitLeaf(op, rel string) ([]string, string, error) {
	parts, err := safeSplitRel(op, rel)
	if err != nil {
		return nil, "", err
	}
	if len(parts) == 0 {
		return nil, "", PathErr(op, rel, ErrBadPath)
	}
	return parts[:len(parts)-1], parts[len(parts)-1], nil
}

func safeTempName(name, tag string) string {
	return fmt.Sprintf(".%s%s%s", name, TempMarker, tag)
}

func safeReadAll(f *os.File, rel string, max int64) ([]byte, error) {
	if max <= 0 {
		return io.ReadAll(f)
	}
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, PathErr("read", rel, ErrTooLarge)
	}
	return data, nil
}

type safeFileInfo struct {
	name  string
	size  int64
	mode  fs.FileMode
	mtime time.Time
}

func (i *safeFileInfo) Name() string       { return i.name }
func (i *safeFileInfo) Size() int64        { return i.size }
func (i *safeFileInfo) Mode() fs.FileMode  { return i.mode }
func (i *safeFileInfo) ModTime() time.Time { return i.mtime }
func (i *safeFileInfo) IsDir() bool        { return i.mode.IsDir() }
func (i *safeFileInfo) Sys() any           { return nil }

func IsLink(m fs.FileMode) bool {
	return m&(fs.ModeSymlink|fs.ModeIrregular) != 0
}

var portableHook = func(op, stage string) {}

func safePortableWalk(op, root string, parentParts []string, rel string) (*os.Root, error) {
	r, err := safePortableOpenRoot(op, root, rel)
	if err != nil {
		return nil, err
	}
	if err = safePortableParentsOK(op, r, parentParts, rel); err != nil {
		_ = r.Close()
		return nil, err
	}
	return r, nil
}

func safePortableParentsOK(op string, r *os.Root, parentParts []string, rel string) error {
	cur := ""
	for _, part := range parentParts {
		cur = filepath.Join(cur, part)
		fi, err := r.Lstat(cur)
		if err != nil {
			return PathErr(op, rel, underlyingErr(err))
		}
		if IsLink(fi.Mode()) {
			return PathErr(op, rel, ErrSymlink)
		}
		if !fi.IsDir() {
			return PathErr(op, rel, syscall.ENOTDIR)
		}
	}
	return nil
}

func underlyingErr(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	return rootEscapeErr(err)
}

const rootEscapeText = "path escapes from parent"

func rootEscapeErr(err error) error {
	if err != nil && !errors.Is(err, ErrPathChanged) && strings.Contains(err.Error(), rootEscapeText) {
		return fmt.Errorf("%w: %w", ErrPathChanged, err)
	}
	return err
}

func safePortableLeaf(op, rel string, r *os.Root, leaf string, def fs.FileMode) (fs.FileMode, bool, error) {
	fi, err := r.Lstat(leaf)
	if err != nil {
		if os.IsNotExist(err) {
			return def, false, nil
		}
		return 0, false, PathErr(op, rel, underlyingErr(err))
	}
	if IsLink(fi.Mode()) {
		return 0, false, PathErr(op, rel, ErrSymlink)
	}
	if !fi.Mode().IsRegular() {
		return 0, false, safeNotRegularErr(op, rel, fi.IsDir())
	}
	return fi.Mode().Perm(), true, nil
}

func ReadPortable(root, rel string, max int64) ([]byte, error) {
	parent, name, err := safeSplitLeaf("read", rel)
	if err != nil {
		return nil, err
	}
	r, err := safePortableWalk("read", root, parent, rel)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	owner, err := safePortableRootOwner("read", rel, r)
	if err != nil {
		return nil, err
	}
	f, err := safePortableOpenRegular(r, rel, filepath.Join(filepath.Join(parent...), name), owner)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if err = safePortableParentsOK("read", r, parent, rel); err != nil {
		return nil, err
	}
	return safeReadAll(f, rel, max)
}

func safePortableOpenRegular(r *os.Root, rel, leaf string, owner rootOwner) (*os.File, error) {
	_, exists, err := safePortableLeaf("read", rel, r, leaf, 0)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, PathErr("read", rel, fs.ErrNotExist)
	}
	portableHook("read", "use")
	f, err := r.OpenFile(leaf, os.O_RDONLY|openNonblock, 0)
	if err != nil {
		return nil, PathErr("read", rel, underlyingErr(err))
	}
	if err = safePortableCheckOpened(r, rel, leaf, f, owner); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func safePortableCheckOpened(r *os.Root, rel, leaf string, f *os.File, owner rootOwner) error {
	opened, err := f.Stat()
	if err != nil {
		return err
	}
	if !opened.Mode().IsRegular() {
		return safeNotRegularErr("read", rel, opened.IsDir())
	}
	if owner.foreign(opened) {
		return PathErr("read", rel, ErrForeignOwner)
	}
	now, lstatErr := r.Lstat(leaf)
	if lstatErr != nil || !os.SameFile(opened, now) {
		return PathErr("read", rel, ErrPathChanged)
	}
	return nil
}

type safeNamedInfo struct {
	fs.FileInfo
	name string
}

func (i safeNamedInfo) Name() string { return i.name }

func StatPortable(root, rel string) (fs.FileInfo, error) {
	parts, err := safeSplitRel("stat", rel)
	if err != nil {
		return nil, err
	}
	if len(parts) == 0 {
		return safePortableStatRoot(root, rel)
	}
	r, err := safePortableWalk("stat", root, parts[:len(parts)-1], rel)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	portableHook("stat", "use")
	fi, err := r.Lstat(filepath.Join(parts...))
	if err != nil {
		return nil, PathErr("stat", rel, underlyingErr(err))
	}
	return fi, nil
}

func safePortableStatRoot(root, rel string) (fs.FileInfo, error) {
	r, err := safePortableOpenRoot("stat", root, rel)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	fi, err := r.Stat(".")
	if err != nil {
		return nil, PathErr("stat", rel, underlyingErr(err))
	}
	return safeNamedInfo{fi, filepath.Base(filepath.Clean(root))}, nil
}

func WritePortable(root, rel string, data []byte, mode fs.FileMode) (err error) {
	parent, name, err := safeSplitLeaf("write", rel)
	if err != nil {
		return err
	}
	r, err := safePortableWalk("write", root, parent, rel)
	if err != nil {
		return err
	}
	defer r.Close()
	dir := filepath.Join(parent...)
	leaf := filepath.Join(dir, name)
	perm, _, err := safePortableLeaf("write", rel, r, leaf, mode.Perm())
	if err != nil {
		return err
	}
	owner, err := safePortableRootOwner("write", rel, r)
	if err != nil {
		return err
	}
	portableHook("write", "use")
	tmpName, err := safePortableTemp(r, dir, name, perm, data, owner)
	defer func() {
		if err != nil && tmpName != "" {
			_ = r.Remove(tmpName)
		}
	}()
	if err != nil {
		return err
	}
	portableHook("write", "commit")
	return safePortableCommit(r, rel, parent, leaf, tmpName, perm)
}

func safePortableCommit(r *os.Root, rel string, parent []string, leaf, tmpName string, perm fs.FileMode) error {
	if err := safePortableParentsOK("write", r, parent, rel); err != nil {
		return err
	}
	if _, _, err := safePortableLeaf("write", rel, r, leaf, perm); err != nil {
		return err
	}
	if err := r.Rename(tmpName, leaf); err != nil {
		var le *os.LinkError
		if errors.As(err, &le) {
			err = le.Err
		}
		return PathErr("write", rel, rootEscapeErr(err))
	}
	return nil
}

func safePortableTemp(r *os.Root, dir, name string, perm fs.FileMode, data []byte, owner rootOwner) (string, error) {
	for range 16 {
		var raw [6]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return "", err
		}
		tmp := filepath.Join(dir, safeTempName(name, hex.EncodeToString(raw[:])))
		f, err := r.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			return tmp, safePortableFill(f, perm, data, owner)
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", underlyingErr(err)
		}
	}
	return "", os.ErrExist
}

func safePortableFill(f *os.File, perm fs.FileMode, data []byte, owner rootOwner) error {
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

func ChtimesPortable(root, rel string, atime, mtime time.Time) error {
	parent, name, err := safeSplitLeaf("chtimes", rel)
	if err != nil {
		return err
	}
	r, err := safePortableWalk("chtimes", root, parent, rel)
	if err != nil {
		return err
	}
	defer r.Close()
	owner, err := safePortableRootOwner("chtimes", rel, r)
	if err != nil {
		return err
	}
	leaf := filepath.Join(filepath.Join(parent...), name)
	fi, err := safePortableChtimesProbe(r, rel, leaf, owner)
	if err != nil {
		return err
	}
	setErr := chtimesFn(r, leaf, atime, mtime)
	now, lstatErr := r.Lstat(leaf)
	if lstatErr != nil || IsLink(now.Mode()) || !os.SameFile(fi, now) {
		return PathErr("chtimes", rel, ErrPathChanged)
	}
	if setErr != nil {
		return PathErr("chtimes", rel, underlyingErr(setErr))
	}
	return nil
}

func safePortableChtimesProbe(r *os.Root, rel, leaf string, owner rootOwner) (fs.FileInfo, error) {
	fi, err := r.Lstat(leaf)
	if err != nil {
		return nil, PathErr("chtimes", rel, underlyingErr(err))
	}
	if IsLink(fi.Mode()) {
		return nil, PathErr("chtimes", rel, ErrSymlink)
	}
	if !fi.Mode().IsRegular() {
		return fi, nil
	}
	portableHook("chtimes", "use")
	f, err := r.OpenFile(leaf, os.O_RDONLY|openNonblock, 0)
	if err != nil {
		return nil, PathErr("chtimes", rel, underlyingErr(err))
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, PathErr("chtimes", rel, underlyingErr(err))
	}
	if !os.SameFile(fi, opened) {
		return nil, PathErr("chtimes", rel, ErrPathChanged)
	}
	if err = safePortableChtimesRefuse(f, opened, rel, owner); err != nil {
		return nil, err
	}
	return opened, nil
}

func safePortableChtimesRefuse(f *os.File, opened fs.FileInfo, rel string, owner rootOwner) error {
	n, known, err := handleLinkCount(f)
	if err != nil {
		return PathErr("chtimes", rel, underlyingErr(err))
	}
	if known && n > 1 {
		return PathErr("chtimes", rel, ErrHardLink)
	}
	if owner.foreign(opened) {
		return PathErr("chtimes", rel, ErrForeignOwner)
	}
	return nil
}

var chtimesFn = func(r *os.Root, name string, atime, mtime time.Time) error {
	return r.Chtimes(name, atime, mtime)
}

func safePortableOpenRoot(op, root, rel string) (*os.Root, error) {
	clean := filepath.Clean(root)
	rootInfo, err := os.Lstat(clean)
	if err != nil {
		return nil, PathErr(op, rel, underlyingErr(err))
	}
	if IsLink(rootInfo.Mode()) {
		return nil, PathErr(op, rel, ErrSymlink)
	}
	r, err := os.OpenRoot(clean)
	if err != nil {
		return nil, PathErr(op, rel, underlyingErr(err))
	}
	opened, err := r.Stat(".")
	if err == nil {
		var now fs.FileInfo
		if now, err = os.Lstat(clean); err == nil && (IsLink(now.Mode()) || !os.SameFile(opened, now)) {
			err = ErrPathChanged
		}
	}
	if err != nil {
		_ = r.Close()
		return nil, PathErr(op, rel, underlyingErr(err))
	}
	return r, nil
}

func DirPortable(root, rel string) (string, error) {
	parts, err := safeSplitRel("dir", rel)
	if err != nil {
		return "", err
	}
	r, err := safePortableWalk("dir", root, parts, rel)
	if err != nil {
		return "", err
	}
	_ = r.Close()
	return filepath.Join(filepath.Clean(root), filepath.Join(parts...)), nil
}

func RemovePortable(root, rel string) error {
	parent, name, err := safeSplitLeaf("remove", rel)
	if err != nil {
		return err
	}
	r, err := safePortableWalk("remove", root, parent, rel)
	if err != nil {
		return err
	}
	defer r.Close()
	leaf := filepath.Join(filepath.Join(parent...), name)
	fi, err := r.Lstat(leaf)
	if err != nil {
		return PathErr("remove", rel, underlyingErr(err))
	}
	if fi.IsDir() {
		return PathErr("remove", rel, syscall.EISDIR)
	}
	if err = safePortableParentsOK("remove", r, parent, rel); err != nil {
		return err
	}
	portableHook("remove", "use")
	if err = r.Remove(leaf); err != nil {
		return PathErr("remove", rel, underlyingErr(err))
	}
	return nil
}
