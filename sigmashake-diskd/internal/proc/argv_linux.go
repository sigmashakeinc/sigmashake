//go:build linux

package proc

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func argvText() (string, error) { return argvProc("/proc") }

func argvProc(procDir string) (string, error) {
	entries, err := os.ReadDir(procDir)
	if err != nil {
		return "", fmt.Errorf("proc: read %s: %w", procDir, err)
	}
	var lines []string
	for _, e := range entries {
		if _, perr := strconv.ParseUint(e.Name(), 10, 64); perr != nil {
			continue
		}
		raw, rerr := os.ReadFile(filepath.Join(procDir, e.Name(), "cmdline"))
		switch {
		case rerr != nil && skippable(rerr):
		case rerr != nil:
			return "", fmt.Errorf("proc: pid %s: %w", e.Name(), rerr)
		default:
			lines = append(lines, joinArgv(raw))
		}
	}
	if len(lines) == 0 {
		return "", fmt.Errorf("proc: no command line could be read")
	}
	return strings.Join(lines, "\n"), nil
}
