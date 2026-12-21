package terminal

import (
	"os"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

func startCwd(saved string) string {
	if usableDir(saved) {
		return saved
	}
	if root := config.ProjectRoot(); usableDir(root) {
		return root
	}
	if wd, err := os.Getwd(); err == nil && usableDir(wd) {
		return wd
	}
	return homeDir()
}

func usableDir(dir string) bool {
	if dir == "" {
		return false
	}
	st, err := os.Stat(dir)
	return err == nil && st.IsDir() && dirSearchable(dir)
}

func (s *Session) Cwd() string { return s.capturedCwd() }

func (s *Session) ShellInForeground() (inForeground, known bool) {
	return shellInForeground(s)
}
