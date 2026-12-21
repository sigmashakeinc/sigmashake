package forkattr

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

type CgroupStats struct {
	Path  string
	Count int
	PIDs  []int
	Comm  string
}

type Sample struct {
	Cgroups map[string]*CgroupStats
	Total   int
}

type Attributor struct {
	procRoot string
	prevPIDs map[int]struct{}
	started  bool

	unsupported bool
}

func New() *Attributor {
	a := NewWithRoot("/proc")
	a.unsupported = !procCgroupSupported()
	return a
}

func (a *Attributor) Supported() bool {
	return !a.unsupported
}

func NewWithRoot(root string) *Attributor {
	return &Attributor{
		procRoot: root,
		prevPIDs: make(map[int]struct{}),
	}
}

func (a *Attributor) Sample() (Sample, error) {
	if a.unsupported {
		return Sample{Cgroups: map[string]*CgroupStats{}}, nil
	}
	entries, err := os.ReadDir(a.procRoot)
	if err != nil {
		return Sample{}, fmt.Errorf("forkattr: ReadDir %s: %w", a.procRoot, err)
	}

	current := make(map[int]struct{}, len(entries))
	cgroups := make(map[string]*CgroupStats)

	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}

		path, comm, ok := a.readPidInfo(pid)
		if !ok {
			continue
		}
		current[pid] = struct{}{}

		_, wasPrev := a.prevPIDs[pid]
		addPID(cgroups, path, comm, pid, a.started && !wasPrev)
	}

	total := 0
	for _, cs := range cgroups {
		total += cs.Count
	}

	a.prevPIDs = current
	a.started = true
	return Sample{Cgroups: cgroups, Total: total}, nil
}

func addPID(cgroups map[string]*CgroupStats, path, comm string, pid int, isNew bool) {
	cs, exists := cgroups[path]
	if !exists {
		cs = &CgroupStats{Path: path}
		cgroups[path] = cs
	}
	cs.PIDs = append(cs.PIDs, pid)
	if cs.Comm == "" {
		cs.Comm = comm
	}
	if isNew {
		cs.Count++
	}
}

func (a *Attributor) readPidInfo(pid int) (path string, comm string, ok bool) {
	dir := fmt.Sprintf("%s/%d", a.procRoot, pid)

	data, err := os.ReadFile(dir + "/cgroup")
	if err != nil {
		return "", "", false
	}
	path, _ = parseCgroupPath(data)

	if commBytes, err := os.ReadFile(dir + "/comm"); err == nil {
		comm = strings.TrimSpace(string(commBytes))
	}

	return path, comm, true
}

func parseCgroupPath(data []byte) (string, bool) {
	text := strings.TrimSpace(string(data))
	if text == "" {
		return "", false
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "0::") {
			return strings.TrimPrefix(line, "0::"), true
		}
	}
	lines := strings.Split(text, "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	fields := strings.SplitN(last, ":", 3)
	if len(fields) == 3 && fields[2] != "" {
		return fields[2], true
	}
	return "", false
}
