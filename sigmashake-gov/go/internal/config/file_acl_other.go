//go:build !windows

package config

func HardenFileACL(path string) error { return nil }
