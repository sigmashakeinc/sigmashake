//go:build darwin

package ccusage

import (
	"bytes"
	"context"
	"os/exec"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/hostguard"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const keychainSupportedDefault = true

func runSecurity(ctx context.Context, service, account string) ([]byte, error) {
	hostguard.Forbid("macOS Keychain read")
	cmd := exec.CommandContext(ctx, "/usr/bin/security", "find-generic-password", "-s", service, "-a", account, "-w")
	winhide.Hide(cmd)
	return cmd.Output()
}

func writeSecurity(ctx context.Context, service, account string, secret []byte) error {
	hostguard.Forbid("macOS Keychain write")
	args, stdin, err := securityWriteInput(service, account, secret)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/security", args...)
	winhide.Hide(cmd)
	cmd.Stdin = strings.NewReader(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil || stderr.Len() > 0 {
		return errKeychainWrite
	}
	return nil
}

func runPSEnv(ctx context.Context) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "/bin/ps", "-axwwE", "-o", "pid=,command=")
	winhide.Hide(cmd)
	return cmd.Output()
}
