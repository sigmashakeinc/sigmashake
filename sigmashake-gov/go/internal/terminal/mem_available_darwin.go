//go:build darwin

package terminal

import (
	"context"
	"os/exec"
	"time"
)

const vmStatTimeout = 2 * time.Second

var vmStatCache memCache

var runVMStat = func() ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), vmStatTimeout)
	defer cancel()
	return exec.CommandContext(ctx, "/usr/bin/vm_stat").Output()
}

func platformMemAvailable() (uint64, bool) {
	return vmStatCache.get(time.Now(), func() (uint64, bool) {
		out, err := runVMStat()
		if err != nil {
			return 0, false
		}
		return parseVMStat(string(out))
	})
}
