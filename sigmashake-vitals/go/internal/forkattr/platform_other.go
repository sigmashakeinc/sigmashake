//go:build !linux

package forkattr

func procCgroupSupported() bool { return false }
