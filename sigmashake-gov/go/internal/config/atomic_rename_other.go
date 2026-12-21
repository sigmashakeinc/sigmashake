//go:build !windows

package config

func renameRetryablePlatform(error) bool { return false }
