//go:build !windows

package terminal

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const ptyRunDrainWait = 2 * time.Second

func RunOnPty(dir string, env []string, timeout time.Duration, name string, args ...string) (string, int, error) {
	master, slave, err := openPtyPair()
	if err != nil {
		return "", -1, err
	}
	defer master.Close()
	if werr := setWinsize(master, 80, 24); werr != nil {
		_ = slave.Close()
		return "", -1, fmt.Errorf("pty: setWinsize: %w", werr)
	}
	resetIgnoredPaneSignals()

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = env
	winhide.Hide(cmd)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 3}
	cmd.ExtraFiles = []*os.File{slave}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	if serr := cmd.Start(); serr != nil {
		_ = slave.Close()
		return "", -1, serr
	}
	_ = slave.Close()

	var out bytes.Buffer
	copied := make(chan struct{})
	go func() {
		defer close(copied)
		_, _ = io.Copy(&out, master)
	}()
	waitErr := cmd.Wait()
	select {
	case <-copied:
	case <-time.After(ptyRunDrainWait):
		_ = master.SetReadDeadline(time.Now())
		<-copied
	}
	return out.String(), ptyRunExitCode(waitErr), waitErr
}

func ptyRunExitCode(err error) int {
	if err == nil {
		return 0
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode()
	}
	return -1
}
