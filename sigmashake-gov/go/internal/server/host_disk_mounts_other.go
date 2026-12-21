//go:build !linux && !darwin && !windows

package server

func hostDiskMountPaths() []string { return nil }
