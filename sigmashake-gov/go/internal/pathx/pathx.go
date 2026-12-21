package pathx

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

var ErrUnresolvable = errors.New("path cannot be resolved")

func ResolveExistingPrefix(p string) (string, error) {
	if p == "" {
		return "", fmt.Errorf("%w: empty path", ErrUnresolvable)
	}
	cur := filepath.Clean(p)
	rest := ""
	for {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			return filepath.Join(resolved, rest), nil
		}
		if !isMissing(err) {
			return "", fmt.Errorf("%w: %v", ErrUnresolvable, err)
		}
		if err := missingName(cur); err != nil {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", fmt.Errorf("%w: no ancestor of %q exists", ErrUnresolvable, p)
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

func isMissing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

func missingName(cur string) error {
	_, err := os.Lstat(cur)
	switch {
	case err == nil:
		return fmt.Errorf("%w: %q is a link that points to nothing", ErrUnresolvable, cur)
	case isMissing(err):
		return nil
	default:
		return fmt.Errorf("%w: %v", ErrUnresolvable, err)
	}
}
