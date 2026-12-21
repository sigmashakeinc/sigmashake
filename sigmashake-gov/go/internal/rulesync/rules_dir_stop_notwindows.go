//go:build !windows

package rulesync

func ancestorCheckStop(cwd, walkStop string) string { return walkStop }
