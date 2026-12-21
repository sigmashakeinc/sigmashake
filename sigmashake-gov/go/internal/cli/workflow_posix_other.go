//go:build !windows

package cli

func wfResolvePosixShellOS() string { return "sh" }
