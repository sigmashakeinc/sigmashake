//go:build !linux

package daemon

import "syscall"

func bindToParentLife(_ *syscall.SysProcAttr) {}

func pidfdOpen(_ int) (int, error) { return -1, syscall.ENOSYS }

func pidfdSendSignal(_ int, _ syscall.Signal) error { return syscall.ENOSYS }

func pidfdClose(_ int) {}

func startOnOwnerThread(start func() error) error { return start() }
