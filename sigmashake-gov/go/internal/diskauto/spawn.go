package diskauto

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/procgroup"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const childWaitDelay = 5 * time.Second

const maxChildOutput = 2048

var gitEnvPrefixes = []string{"GIT_DIR=", "GIT_WORK_TREE=", "GIT_INDEX_FILE=", "GIT_COMMON_DIR="}

func childEnv(env []string) []string {
	out := make([]string, 0, len(env))
nextVar:
	for _, kv := range env {
		for _, p := range gitEnvPrefixes {
			if strings.HasPrefix(kv, p) {
				continue nextVar
			}
		}
		out = append(out, kv)
	}
	return out
}

type headBuffer struct{ b []byte }

func (h *headBuffer) Write(p []byte) (int, error) {
	if room := maxChildOutput - len(h.b); room > 0 {
		if len(p) < room {
			room = len(p)
		}
		h.b = append(h.b, p[:room]...)
	}
	return len(p), nil
}

func SpawnChild(ctx context.Context, exe string, args []string) error {
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Env = childEnv(os.Environ())
	out := &headBuffer{}
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = childWaitDelay
	procgroup.KillGroupOnCancel(cmd)
	winhide.Hide(cmd)
	lowPriorityBeforeStart(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", exe, err)
	}
	lowPriorityAfterStart(cmd)
	if err := cmd.Wait(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out.b)))
		}
		return err
	}
	return nil
}
