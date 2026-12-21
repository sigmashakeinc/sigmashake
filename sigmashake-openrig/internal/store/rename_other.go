//go:build !windows

package store

func transientRename(error) bool { return false }
