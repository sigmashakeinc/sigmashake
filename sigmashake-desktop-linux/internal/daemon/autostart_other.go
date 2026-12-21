//go:build !windows

package daemon

import "fmt"

func isAutostartEnabledWindows() (bool, error) {
	return false, nil
}

func setAutostartWindows(_ bool) error {
	return fmt.Errorf("setAutostartWindows should be handled by autostart_windows.go — build tag missing?")
}
