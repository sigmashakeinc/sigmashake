package proc

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
)

var ErrUnsupported = errors.New("proc: working directories of processes are not available on this OS")

const deletedSuffix = " (deleted)"

func foldCase() bool { return runtime.GOOS == "windows" || runtime.GOOS == "darwin" }

func Roots(root string) []string {
	clean := filepath.Clean(root)
	out := []string{clean}
	if resolved, err := filepath.EvalSymlinks(clean); err == nil && resolved != clean {
		out = append(out, filepath.Clean(resolved))
	}
	return out
}

func norm(p string, fold bool) string {
	p = filepath.Clean(p)
	if fold {
		p = strings.ToLower(p)
	}
	return p
}

func parseLsofCwd(out []byte) []string {
	var paths []string
	for _, line := range bytes.Split(out, []byte{'\n'}) {
		line = bytes.TrimRight(line, "\r")
		if len(line) < 2 || line[0] != 'n' {
			continue
		}
		paths = append(paths, string(line[1:]))
	}
	return paths
}

func parseLsofOpen(out []byte) []string {
	var paths []string
	keep := false
	for len(out) > 0 {
		var line []byte
		line, out = nextLsofLine(out)
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			keep = false
		case 'f':
			keep = lsofKeepFD(line[1:])
		case 'n':
			if keep && line[1] == '/' {
				paths = append(paths, string(line[1:]))
			}
		}
	}
	return paths
}

func nextLsofLine(out []byte) (line, rest []byte) {
	line = out
	if i := bytes.IndexByte(out, '\n'); i >= 0 {
		line, rest = out[:i], out[i+1:]
	}
	return bytes.TrimRight(line, "\r"), rest
}

func lsofKeepFD(fd []byte) bool {
	return string(fd) == "cwd" || string(fd) == "txt" || (fd[0] >= '0' && fd[0] <= '9')
}

func lsofCwdArgs() []string {
	return []string{"-a", "-d", "cwd", "-Fn"}
}

func lsofOpenArgs(uid int) []string {
	args := []string{"-n", "-P", "-w", "-F", "pfn"}
	if uid != 0 {
		args = append(args, "-u", strconv.Itoa(uid))
	}
	return args
}

type exitCoder interface{ ExitCode() int }

func lsofComplete(err error) bool {
	if err == nil {
		return true
	}
	var ec exitCoder
	return errors.As(err, &ec) && ec.ExitCode() == 1
}

func snapshotLsof(run func() ([]byte, error)) (*Snapshot, error) {
	return snapshotLsofWith(run, parseLsofCwd)
}

func snapshotLsofOpen(run func() ([]byte, error)) (*Snapshot, error) {
	return snapshotLsofWith(run, parseLsofOpen)
}

func snapshotLsofWith(run func() ([]byte, error), parse func([]byte) []string) (*Snapshot, error) {
	out, err := run()
	if !lsofComplete(err) {
		return nil, fmt.Errorf("proc: lsof failed: %w", err)
	}
	paths := parse(out)
	if len(paths) == 0 {
		return nil, errors.New("proc: lsof listed no path")
	}
	return newSnapshot(paths, foldCase()), nil
}

func cwdUnderLsof(root string, run func() ([]byte, error)) (bool, error) {
	s, err := snapshotLsof(run)
	if err != nil {
		return false, err
	}
	return s.Under(root), nil
}

type Snapshot struct {
	fold bool
	cwds []string
}

func NewSnapshot(cwds []string) *Snapshot { return newSnapshot(cwds, foldCase()) }

func newSnapshot(cwds []string, fold bool) *Snapshot {
	s := &Snapshot{fold: fold, cwds: make([]string, 0, len(cwds))}
	for _, p := range cwds {
		s.cwds = append(s.cwds, norm(p, fold))
		if t, ok := strings.CutSuffix(p, deletedSuffix); ok {
			s.cwds = append(s.cwds, norm(t, fold))
		}
	}
	sort.Strings(s.cwds)
	s.cwds = slices.Compact(s.cwds)
	return s
}

func Take() (*Snapshot, error) { return takeSnapshot() }

func TakeOpen() (*Snapshot, error) { return takeOpenSnapshot() }

func (s *Snapshot) Under(root string) bool {
	for _, r := range Roots(root) {
		r = norm(r, s.fold)
		if i := sort.SearchStrings(s.cwds, r); i < len(s.cwds) && s.cwds[i] == r {
			return true
		}
		prefix := r
		if !strings.HasSuffix(prefix, string(filepath.Separator)) {
			prefix += string(filepath.Separator)
		}
		if i := sort.SearchStrings(s.cwds, prefix); i < len(s.cwds) && strings.HasPrefix(s.cwds[i], prefix) {
			return true
		}
	}
	return false
}
