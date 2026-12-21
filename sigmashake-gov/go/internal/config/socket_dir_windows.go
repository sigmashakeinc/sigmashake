//go:build windows

package config

func ownedSocketDir(dir string) (exists, safe bool) { return false, false }
