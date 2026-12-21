package clients

import (
	"bytes"
	"context"
	"os/exec"
	"time"

	"sigmashake-openrig/internal/winhide"
)

const wtTimeout = 5 * time.Minute

func RunWt(ctx context.Context, dir string, args ...string) (string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, wtTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "wt", args...)
	winhide.Hide(cmd)
	cmd.Dir = dir
	cmd.WaitDelay = 5 * time.Second
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	return out.String(), errOut.String(), err
}
