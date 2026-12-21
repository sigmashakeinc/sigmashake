//go:build windows

package terminal

import (
	"fmt"
	"os/exec"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const claudeLinkFallbackDefault = true

func makeClaudeJunction(src, dst string) error {
	cmd := exec.Command("cmd", "/c", "mklink", "/J", dst, src)
	winhide.Hide(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("mklink /J: %w: %s", err, out)
	}
	return nil
}
