//go:build windows

package terminal

import "os"

func (h *Hub) PrepareExecInherit() ([]string, error) {
	return nil, ErrPTYInheritUnsupported
}

func (h *Hub) ClearInheritCloexec() error { return nil }

func (h *Hub) SetInheritCloexec() error { return nil }

func (h *Hub) DisarmExecInherit() {}

func (h *Hub) AdoptFromEnv() error {
	_ = os.Unsetenv(envInheritPID)
	_ = os.Unsetenv(envTermInherit)
	_ = os.Unsetenv(envTermInheritInf)
	_ = os.Unsetenv(envTermInheritScopes)
	return nil
}
