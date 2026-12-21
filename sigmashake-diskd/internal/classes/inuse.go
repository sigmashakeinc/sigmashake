package classes

import (
	"errors"
	"fmt"
	"os"
	"runtime"

	"github.com/sigmashakeinc/diskd/internal/proc"
)

const inUseDryNote = "; in-use check skipped (dry run)"

const inUseProbeSuffix = ".diskd-probe"

var (
	ipGOOS   = runtime.GOOS
	ipRename = os.Rename
)

type busyChecker struct {
	take func() (*proc.Snapshot, error)

	snap     *proc.Snapshot
	snapErr  error
	dry      bool
	snapDone bool
}

func newBusyChecker(take func() (*proc.Snapshot, error), dry bool) *busyChecker {
	return &busyChecker{take: take, dry: dry}
}

func (b *busyChecker) why(p string) (why, note string, stuck error) {
	if ipGOOS == "windows" {
		return b.whyWindows(p)
	}
	if !b.snapDone {
		b.snap, b.snapErr = b.take()
		b.snapDone = true
	}
	switch {
	case b.snapErr != nil:
		return "cannot list the processes: " + b.snapErr.Error(), "", nil
	case b.snap.Under(p):
		return "a process works inside it or has a file open inside it", "", nil
	}
	return "", "", nil
}

func (b *busyChecker) whyWindows(p string) (why, note string, stuck error) {
	if b.dry {
		return "", inUseDryNote, nil
	}
	busy, err := probeRename(p)
	switch {
	case errors.Is(err, errWtProbeStuck):
		return "", "", err
	case err != nil:
		return "the in-use check failed: " + err.Error(), "", nil
	case busy:
		return "a process holds it open (the rename was refused)", "", nil
	}
	return "", "", nil
}

func probeRename(p string) (bool, error) {
	if _, err := os.Lstat(p + inUseProbeSuffix); err == nil {
		return true, nil
	} else if !os.IsNotExist(err) {
		return false, fmt.Errorf("cannot test %s: %w", p+inUseProbeSuffix, err)
	}
	return wtRenameProbe(p, ipRename)
}
