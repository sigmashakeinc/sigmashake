package cli

import (
	"errors"
	"os/exec"
)

func runHostCommand(argv []string) ([]byte, error) {
	if len(argv) == 0 {
		return nil, errors.New("empty command")
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	hideWindow(cmd)
	return cmd.CombinedOutput()
}
