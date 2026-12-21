//go:build !linux

package winopts

func ScreenComposited() bool { return false }
