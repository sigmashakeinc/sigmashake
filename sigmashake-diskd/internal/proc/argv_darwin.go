//go:build darwin

package proc

import (
	"context"
	"errors"
	"os/exec"
)

func runPs() ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), lsofTimeout)
	defer cancel()
	return exec.CommandContext(ctx, "ps", "-axo", "args=").Output()
}

func argvText() (string, error) {
	out, err := runPs()
	if err != nil {
		return "", err
	}
	if len(out) == 0 {
		return "", errors.New("proc: ps listed no process")
	}
	return string(out), nil
}
