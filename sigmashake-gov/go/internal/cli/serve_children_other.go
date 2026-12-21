//go:build !linux && !darwin

package cli

func serveChildPIDs() []int { return nil }
