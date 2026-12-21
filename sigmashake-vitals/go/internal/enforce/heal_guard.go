package enforce

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/forkattr"
)

const defaultHealProcRoot = "/proc"

func (e *Enforcer) healRefusal(t HealTarget) string {
	if t.PID <= 0 {
		return fmt.Sprintf("invalid PID %d", t.PID)
	}
	cgroup, comm, err := e.readIdentity(t.PID)
	if err != nil {
		return fmt.Sprintf("cannot read the cgroup or comm of PID %d (fail closed): %v", t.PID, err)
	}
	if protected, why := forkattr.IsProtected(cgroup, comm, t.PID); protected {
		return fmt.Sprintf("PID %d (%s) is protected: %s", t.PID, comm, why)
	}
	if t.Comm != "" && t.Comm != comm {
		if protected, why := forkattr.IsProtected(cgroup, t.Comm, t.PID); protected {
			return fmt.Sprintf("PID %d (%s) is protected: %s", t.PID, t.Comm, why)
		}
	}
	nice, err := e.getNice(t.PID)
	if err != nil {
		return fmt.Sprintf("cannot read the nice value of PID %d (fail closed): %v", t.PID, err)
	}
	if nice < 0 {
		return fmt.Sprintf("PID %d has nice %d (boosted): never raise the nice value of a boosted process", t.PID, nice)
	}
	if nice >= reniceNice {
		return fmt.Sprintf("PID %d already has nice %d (>= +%d): nothing to throttle", t.PID, nice, reniceNice)
	}
	return ""
}

func procIdentity(root string, pid int) (cgroup, comm string, err error) {
	dir := filepath.Join(root, strconv.Itoa(pid))
	data, err := os.ReadFile(filepath.Join(dir, "cgroup"))
	if err != nil {
		return "", "", err
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.HasPrefix(line, "0::") {
			cgroup = strings.TrimPrefix(line, "0::")
			break
		}
	}
	if cgroup == "" {
		return "", "", errors.New("no cgroup v2 path")
	}
	cb, err := os.ReadFile(filepath.Join(dir, "comm"))
	if err != nil {
		return "", "", err
	}
	comm = strings.TrimSpace(string(cb))
	if comm == "" {
		return "", "", errors.New("empty comm")
	}
	return cgroup, comm, nil
}

func parseStatNice(stat []byte) (int, error) {
	s := string(stat)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0, errors.New("stat: no closing bracket after comm")
	}
	f := strings.Fields(s[i+1:])
	const niceIdx = 16
	if len(f) <= niceIdx {
		return 0, errors.New("stat: too few fields")
	}
	n, err := strconv.Atoi(f[niceIdx])
	if err != nil {
		return 0, fmt.Errorf("stat: nice field: %w", err)
	}
	return n, nil
}

func procNice(root string, pid int) (int, error) {
	data, err := os.ReadFile(filepath.Join(root, strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, err
	}
	return parseStatNice(data)
}
