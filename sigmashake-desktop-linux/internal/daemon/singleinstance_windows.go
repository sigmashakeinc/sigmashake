//go:build windows

package daemon

import "errors"

func AcquireSingleInstanceLock() bool {
	logLine("single-instance: not implemented on Windows — proceeding without enforcement")
	return true
}

func ReleaseSingleInstanceLock() {}

type FocusMessage struct {
	Args []string `json:"args"`
	Cwd  string   `json:"cwd"`
}

func FocusSocketPath() string { return "" }

func StartFocusServer(onMessage func(FocusMessage)) (stop func(), err error) {
	return nil, errors.New("focus-ipc: not implemented on Windows")
}

func ForwardToRunningInstance(args []string) error {
	return errors.New("focus-ipc: not implemented on Windows")
}
