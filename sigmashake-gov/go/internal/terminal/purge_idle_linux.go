//go:build linux

package terminal

import (
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const purgeCgroupRoot = "/sys/fs/cgroup"

func platformPurgeOnlyShell(s *Session) bool {
	return purgeOnlyShellAt("/proc", purgeCgroupRoot, s.ptyPid())
}

func purgeOnlyShellAt(procRoot, cgRoot string, shell int) bool {
	if shell <= 0 {
		return false
	}
	raw, err := os.ReadFile(procPathAt(procRoot, shell, "cgroup"))
	if err != nil {
		return false
	}
	dir, ok := purgeScopeDir(string(raw))
	if !ok {
		return false
	}
	scope := filepath.Join(cgRoot, dir)
	procs, err := os.ReadFile(filepath.Join(scope, "cgroup.procs"))
	if err != nil {
		return false
	}
	pids := strings.Fields(string(procs))
	return len(pids) == 1 && pids[0] == strconv.Itoa(shell) && purgeChildCgroupsEmpty(scope)
}

const purgeMaxChildCgroups = 512

func purgeChildCgroupsEmpty(scope string) bool {
	seen := 0
	empty := true
	err := filepath.WalkDir(scope, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case !d.IsDir() || path == scope:
			return nil
		}
		if seen++; seen > purgeMaxChildCgroups {
			return fs.SkipAll
		}
		procs, rerr := os.ReadFile(filepath.Join(path, "cgroup.procs"))
		if rerr != nil {
			return rerr
		}
		if len(strings.Fields(string(procs))) > 0 {
			empty = false
			return fs.SkipAll
		}
		return nil
	})
	return err == nil && empty && seen <= purgeMaxChildCgroups
}

func platformPurgeShellCPU(s *Session) (uint64, bool) {
	return purgeShellCPUAt("/proc", s.ptyPid())
}

func purgeShellCPUAt(procRoot string, shell int) (uint64, bool) {
	if shell <= 0 {
		return 0, false
	}
	raw, err := os.ReadFile(procPathAt(procRoot, shell, "stat"))
	if err != nil {
		return 0, false
	}
	return parseStatCPU(string(raw))
}

func parseStatCPU(stat string) (uint64, bool) {
	i := strings.LastIndexByte(stat, ')')
	if i < 0 {
		return 0, false
	}
	fields := strings.Fields(stat[i+1:])
	if len(fields) < 13 {
		return 0, false
	}
	utime, err1 := strconv.ParseUint(fields[11], 10, 64)
	stime, err2 := strconv.ParseUint(fields[12], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, false
	}
	return utime + stime, true
}

func purgeScopeDir(text string) (dir string, ok bool) {
	for _, line := range strings.Split(text, "\n") {
		path, v2 := strings.CutPrefix(line, "0::")
		if !v2 {
			continue
		}
		if scope := paneScopeFrom(line); scope == "" || scope == paneSelfScope() {
			continue
		}
		segs := strings.Split(strings.Trim(path, "/"), "/")
		for _, seg := range segs {
			if seg == "" || seg == "." || seg == ".." {
				return "", false
			}
		}
		return filepath.Join(segs...), true
	}
	return "", false
}

func platformPurgeShellKids(s *Session) ([]string, bool) {
	return purgeShellKidsAt("/proc", s.ptyPid())
}

func purgeShellKidsAt(root string, shell int) ([]string, bool) {
	if shell <= 0 {
		return nil, false
	}
	pids, ok := readProcChildrenFileAt(root, shell)
	if !ok {
		return nil, false
	}
	comms := make([]string, 0, len(pids))
	for _, pid := range pids {
		comm := readProcCommAt(root, pid)
		if comm == "" {
			comm = "?"
		}
		comms = append(comms, comm)
	}
	return comms, true
}
