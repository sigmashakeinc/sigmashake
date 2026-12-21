//go:build !unix && !windows

package rulesync

func ancestorRefusalOS(candidate, stop string) string { return "" }
