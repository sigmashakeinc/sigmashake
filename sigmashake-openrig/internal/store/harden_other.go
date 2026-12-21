//go:build !windows

package store

func Harden(string, func(string, ...any)) {}
