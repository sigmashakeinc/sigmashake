package devkit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

var errLocked = errors.New("devkit: another ssg devkit run is active")

func LockPath(root string) string { return filepath.Join(root, "devkit.lock") }

func (k *kit) lock() (func(), error) {
	if err := os.MkdirAll(k.o.Root, 0o700); err != nil {
		return nil, err
	}
	p := LockPath(k.o.Root)
	f, release, err := lockFile(p)
	if errors.Is(err, errLocked) {
		return nil, fmt.Errorf("%w; lock file: %s", errLocked, p)
	}
	if err != nil {
		return nil, err
	}
	_ = f.Truncate(0)
	_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())
	return release, nil
}

type foreignFileError struct{ path string }

func (e *foreignFileError) Error() string {
	return fmt.Sprintf("devkit: %s exists and the devkit did not install it", e.path)
}

func (e *foreignFileError) nextStep() string {
	return "move or delete " + quoteArg(e.path) + ", then run: ssg devkit install"
}

func (k *kit) guardWrite(path string) error {
	if _, err := os.Lstat(path); err != nil {
		return nil
	}
	if listed(append(k.loadState().Files, k.wrote...), path) {
		return nil
	}
	return &foreignFileError{path: path}
}

func listed(files []string, path string) bool {
	for _, f := range files {
		if filepath.Clean(f) == filepath.Clean(path) {
			return true
		}
	}
	return false
}

func (k *kit) markWrote(path string) { k.wrote = mergeFiles(k.wrote, []string{path}) }

func mergeFiles(list, add []string) []string {
	seen := make(map[string]bool, len(list))
	for _, f := range list {
		seen[f] = true
	}
	for _, f := range add {
		if !seen[f] {
			seen[f] = true
			list = append(list, f)
		}
	}
	return list
}
