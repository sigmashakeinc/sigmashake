//go:build !linux

package server

func adviseWillNeed(fd uintptr) {}
