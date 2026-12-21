package rulesync

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"testing"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

var liveUserRulesDirs = snapshotLiveUserRulesDirs(testing.Testing())

func snapshotLiveUserRulesDirs(isTest bool) []string {
	if !isTest {
		return nil
	}
	dirs := []string{config.Path("rules")}
	for _, home := range []string{config.Home(), osAccountHome()} {
		if home != "" {
			dirs = append(dirs, filepath.Join(home, ".sigmashake", "rules"))
		}
	}
	return dirs
}

func osAccountHome() string {
	if u, err := user.Current(); err == nil {
		return u.HomeDir
	}
	return ""
}

func guardTestRulesDir(dir string) string {
	return guardRulesDir(dir, liveUserRulesDirs)
}

func guardRulesDir(dir string, live []string) string {
	if dir == "" {
		return dir
	}
	for _, l := range live {
		if insideLiveRulesDir(dir, l) {
			scratch := filepath.Join(os.TempDir(), fmt.Sprintf("ssg-test-refused-user-rules-%d", os.Getpid()))
			warnRefusedOnce("testguard:"+l, "a test binary asked for the live user rules dir "+l+": it gets "+scratch+" instead")
			return scratch
		}
	}
	return dir
}

func insideLiveRulesDir(dir, l string) bool {
	if underDirMode(dir, l, foldsCase) {
		return true
	}
	rd, errD := resolveReal(dir)
	rl, errL := resolveReal(l)
	if errD != nil || errL != nil {
		return false
	}
	return underDirMode(rd, rl, foldsCase)
}
