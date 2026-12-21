//go:build !windows

package terminal

import "errors"

const claudeLinkFallbackDefault = false

func makeClaudeJunction(_, _ string) error {
	return errors.New("directory junctions exist only on Windows")
}
