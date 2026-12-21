//go:build !windows

package winhide

import "os/exec"

func Hide(_ *exec.Cmd) {}
