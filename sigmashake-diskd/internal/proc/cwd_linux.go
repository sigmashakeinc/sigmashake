//go:build linux

package proc

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func CwdUnder(root string) (bool, error) {
	return cwdUnderProc("/proc", root)
}

func cwdUnderProc(procDir, root string) (bool, error) {
	s, err := snapshotProc(procDir)
	if err != nil {
		return false, err
	}
	return s.Under(root), nil
}

func takeSnapshot() (*Snapshot, error) {
	return snapshotProc("/proc")
}

var takeOpenDeadline = 60 * time.Second

var takeOpenRun = func() (*Snapshot, error) { return snapshotProcWith("/proc", true) }

func takeOpenSnapshot() (*Snapshot, error) {
	type result struct {
		s   *Snapshot
		err error
	}
	done := make(chan result, 1)
	run := takeOpenRun
	go func() {
		s, err := run()
		done <- result{s, err}
	}()
	timer := time.NewTimer(takeOpenDeadline)
	defer timer.Stop()
	select {
	case r := <-done:
		return r.s, r.err
	case <-timer.C:
		return nil, fmt.Errorf("proc: the read of /proc did not end in %s (a process may be stuck in D state)", takeOpenDeadline)
	}
}

func snapshotProc(procDir string) (*Snapshot, error) {
	return snapshotProcWith(procDir, false)
}

func skippable(err error) bool {
	return errors.Is(err, fs.ErrPermission) || errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH)
}

func snapshotProcWith(procDir string, deep bool) (*Snapshot, error) {
	entries, err := os.ReadDir(procDir)
	if err != nil {
		return nil, fmt.Errorf("proc: read %s: %w", procDir, err)
	}
	var paths []string
	skipped := 0
	for _, e := range entries {
		if _, err := strconv.ParseUint(e.Name(), 10, 64); err != nil {
			continue
		}
		got, err := pidPaths(filepath.Join(procDir, e.Name()), deep)
		switch {
		case err != nil:
			return nil, fmt.Errorf("proc: pid %s: %w", e.Name(), err)
		case got == nil:
			skipped++
		default:
			paths = append(paths, got...)
		}
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("proc: no pid could be read (%d skipped)", skipped)
	}
	return NewSnapshot(paths), nil
}

func pidPaths(pidDir string, deep bool) ([]string, error) {
	cwd, err := os.Readlink(filepath.Join(pidDir, "cwd"))
	if skippable(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read cwd: %w", err)
	}
	out := []string{cwd}
	if !deep {
		return out, nil
	}
	open, err := openPaths(pidDir)
	if err != nil {
		return nil, fmt.Errorf("read open files: %w", err)
	}
	out = append(out, open...)
	return append(out, mapsPaths(filepath.Join(pidDir, "maps"))...), nil
}

func openPaths(pidDir string) ([]string, error) {
	var out []string
	exe, err := os.Readlink(filepath.Join(pidDir, "exe"))
	if err == nil {
		out = append(out, exe)
	} else if !skippable(err) {
		return nil, err
	}
	fds, err := fdTargets(filepath.Join(pidDir, "fd"))
	return append(out, fds...), err
}

func fdTargets(fdDir string) ([]string, error) {
	f, err := os.Open(fdDir)
	if err != nil {
		if skippable(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	names, err := f.Readdirnames(-1)
	if err != nil && !skippable(err) {
		return nil, err
	}
	var out []string
	for _, n := range names {
		t, err := os.Readlink(filepath.Join(fdDir, n))
		switch {
		case err == nil && filepath.IsAbs(t):
			out = append(out, t)
		case err != nil && !skippable(err):
			return nil, err
		}
	}
	return out, nil
}

func mapsPaths(file string) []string {
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	seen := map[string]bool{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		if p := mapsPath(sc.Text()); p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

func mapsPath(line string) string {
	rest := line
	for range 5 {
		rest = strings.TrimLeft(rest, " \t")
		i := strings.IndexAny(rest, " \t")
		if i < 0 {
			return ""
		}
		rest = rest[i:]
	}
	rest = strings.TrimLeft(rest, " \t")
	if !filepath.IsAbs(rest) {
		return ""
	}
	return rest
}
