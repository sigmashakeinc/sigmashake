//go:build windows

package procgroup

import (
	"os/exec"
	"strconv"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

func KillGroupOnCancel(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
		winhide.Hide(kill)
		if err := kill.Run(); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
}
