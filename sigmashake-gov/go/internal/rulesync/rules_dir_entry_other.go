//go:build !unix && !windows

package rulesync

func entryRefusalOS(path string) string { return "" }
