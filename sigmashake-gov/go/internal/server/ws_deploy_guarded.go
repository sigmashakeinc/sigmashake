package server

import (
	"context"
	"io"
	"os/exec"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/procgroup"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

func runDeployGuardedCheck(timeout time.Duration, dir, gate string, stderr io.Writer) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", gate, "--check")
	cmd.Dir = dir
	cmd.Stderr = stderr
	cmd.WaitDelay = wscertGitWaitDelay
	procgroup.KillGroupOnCancel(cmd)
	winhide.Hide(cmd)
	runErr := cmd.Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return runErr
}

type wsTailWriter struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (w *wsTailWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	if len(w.buf) > w.max {
		w.buf = append([]byte(nil), w.buf[len(w.buf)-w.max:]...)
	}
	return len(p), nil
}

func (w *wsTailWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return string(w.buf)
}
