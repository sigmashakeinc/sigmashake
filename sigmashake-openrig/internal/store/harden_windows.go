//go:build windows

package store

import (
	"os"
	"os/exec"
	"os/user"

	"sigmashake-openrig/internal/winhide"
)

func Harden(dir string, logf func(string, ...any)) {
	sid := ""
	u, err := user.Current()
	if err == nil {
		sid = u.Uid
	}
	hardenWith(dir, sid, err, os.Getenv, runIcacls, logf)
}

func runIcacls(name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	winhide.Hide(cmd)
	return cmd.CombinedOutput()
}
