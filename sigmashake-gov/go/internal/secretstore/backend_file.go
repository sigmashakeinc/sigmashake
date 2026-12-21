package secretstore

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const markerFile = "token-store.json"

const maxSecretBytes = 1 << 20

const posixModes = runtime.GOOS != "windows"

type fileStore struct {
	home   string
	chmod  func(string, os.FileMode) error
	rename func(string, string) error
}

func newFileStore(home string) *fileStore {
	return &fileStore{home: home, chmod: os.Chmod, rename: os.Rename}
}

func validateItem(it Item) error {
	if strings.TrimSpace(it.Service) == "" || strings.TrimSpace(it.Account) == "" {
		return errors.New("secretstore: item needs a service and an account")
	}
	a := it.Account
	if a == "." || a == ".." || a == markerFile || strings.ContainsAny(a, "/\\\x00") || filepath.Base(a) != a {
		return fmt.Errorf("secretstore: invalid account name %q", a)
	}
	return nil
}

func (f *fileStore) markerPath() string { return filepath.Join(f.home, markerFile) }

func (f *fileStore) itemPath(it Item) (string, error) {
	if err := validateItem(it); err != nil {
		return "", err
	}
	return filepath.Join(f.home, it.Account), nil
}

func insecure(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInsecureFile}, args...)...)
}

func (f *fileStore) readPath(p string) ([]byte, error) {
	fi, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, insecure("%s is not a regular file (symlink or special file refused)", p)
	}
	if posixModes && fi.Mode().Perm()&0o077 != 0 {
		if cerr := f.chmod(p, 0o600); cerr != nil {
			return nil, insecure("%s is readable by group or other and chmod 0600 failed: %v", p, cerr)
		}
		fi, err = os.Lstat(p)
		if err != nil {
			return nil, err
		}
		if !fi.Mode().IsRegular() || fi.Mode().Perm()&0o077 != 0 {
			return nil, insecure("%s is still readable by group or other after chmod", p)
		}
	}
	file, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(fi, opened) {
		return nil, insecure("%s changed while being opened", p)
	}
	data, err := io.ReadAll(io.LimitReader(file, maxSecretBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxSecretBytes {
		return nil, insecure("%s is larger than %d bytes", p, maxSecretBytes)
	}
	return data, nil
}

func (f *fileStore) writeNamed(name string, data []byte) (err error) {
	if err := os.MkdirAll(f.home, 0o700); err != nil {
		return err
	}
	dst := filepath.Join(f.home, name)
	if fi, lerr := os.Lstat(dst); lerr == nil {
		if !fi.Mode().IsRegular() {
			return insecure("%s is not a regular file (symlink or special file refused)", dst)
		}
	} else if !errors.Is(lerr, fs.ErrNotExist) {
		return lerr
	}
	tmp, err := os.CreateTemp(f.home, "."+name+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if posixModes {
		if err = f.chmod(tmpName, 0o600); err != nil {
			return err
		}
	}
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = f.rename(tmpName, dst); err != nil {
		return err
	}
	syncDir(f.home)
	return nil
}

func syncDir(dir string) {
	if !posixModes {
		return
	}
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}

func (f *fileStore) Get(it Item) ([]byte, error) {
	p, err := f.itemPath(it)
	if err != nil {
		return nil, err
	}
	return f.readPath(p)
}

func (f *fileStore) Put(it Item, v []byte) error {
	if _, err := f.itemPath(it); err != nil {
		return err
	}
	if len(v) == 0 {
		return errors.New("secretstore: empty secret")
	}
	return f.writeNamed(it.Account, v)
}

func (f *fileStore) Delete(it Item) error {
	p, err := f.itemPath(it)
	if err != nil {
		return err
	}
	fi, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return insecure("%s is not a regular file (symlink or special file refused)", p)
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (f *fileStore) Backend() string { return BackendFile }
