//go:build !linux

package terminal

func snapshotSessionTree(_ *Session) func() int { return func() int { return 0 } }

func detectShellForeignJobs(_ *Session) bool { return true }
