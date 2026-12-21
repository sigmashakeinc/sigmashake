//go:build linux

package gate

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func (r *Reader) realSpawn(gateName string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), spawnTimeout)
	defer cancel()

	script := filepath.Join(r.repoRoot, "scripts", "build-gate.sh")
	cmd := exec.CommandContext(ctx, "bash", script, "--status-json")
	cmd.Env = spawnEnv(os.Environ(), gateName)
	cmd.Dir = r.repoRoot
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return nil, err
	}

	waitErr := make(chan error, 1)
	go func() { waitErr <- cmd.Wait() }()

	select {
	case err := <-waitErr:
		if err != nil {
			return nil, err
		}
		return stdout.Bytes(), nil

	case <-ctx.Done():
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		<-waitErr
		return nil, ctx.Err()
	}
}
