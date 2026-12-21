//go:build !darwin && !linux && !windows

package secretstore

func defaultOSBackend(_ string) osBackend { return nil }
