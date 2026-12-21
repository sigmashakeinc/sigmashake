package resourceguard

import (
	"context"
	"os/exec"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

func execCommand(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	winhide.Hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(out), "\r\n"), nil
}
