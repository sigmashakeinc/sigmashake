//go:build !linux && !windows && !darwin

package terminal

func platformMemAvailable() (uint64, bool) { return 0, false }
