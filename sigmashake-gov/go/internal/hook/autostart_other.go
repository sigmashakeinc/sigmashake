//go:build !unix && !windows

package hook

func spawnDetachedDaemon(opts EvalOptions, args []string) bool { return false }
