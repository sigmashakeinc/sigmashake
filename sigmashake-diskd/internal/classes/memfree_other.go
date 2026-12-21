//go:build !linux && !darwin && !windows

package classes

func memFreeOS() (uint64, bool) { return 0, false }
