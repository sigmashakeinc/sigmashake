//go:build darwin

package proc

import (
	"context"
	"os"
	"os/exec"
	"time"
)

const lsofTimeout = 20 * time.Second

func runLsof() ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), lsofTimeout)
	defer cancel()
	return exec.CommandContext(ctx, "lsof", lsofCwdArgs()...).Output()
}

func runLsofOpen() ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), lsofTimeout)
	defer cancel()
	return exec.CommandContext(ctx, "lsof", lsofOpenArgs(os.Getuid())...).Output()
}

func CwdUnder(root string) (bool, error) {
	return cwdUnderLsof(root, runLsof)
}

func takeSnapshot() (*Snapshot, error) {
	return snapshotLsof(runLsof)
}

func takeOpenSnapshot() (*Snapshot, error) {
	return snapshotLsofOpen(runLsofOpen)
}
