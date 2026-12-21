package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sigmashakeinc/ssg-go/internal/pathx"
)

var underTestBinary = func() bool { return testing.Testing() || RunningFromTestBinary() }

func GuardAutostartWrite(path string) error {
	if !underTestBinary() || pathInsideTempDir(path) {
		return nil
	}
	return fmt.Errorf("autostart: refusing to change %q from a go test binary; set HOME to t.TempDir()", path)
}

func pathInsideTempDir(p string) bool {
	var roots []string
	addRoot := func(dir string) {
		if r, err := pathx.ResolveExistingPrefix(dir); err == nil {
			roots = append(roots, r)
		}
	}
	addRoot(os.TempDir())
	if g := os.Getenv("GOTMPDIR"); g != "" {
		addRoot(g)
	}
	c, err := pathx.ResolveExistingPrefix(p)
	if err != nil {
		return false
	}
	for _, root := range roots {
		if c == root || strings.HasPrefix(c, root+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
