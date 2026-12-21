//go:build !(windows || linux || darwin || freebsd || netbsd || openbsd || dragonfly)

package run

func acquire(path string) (func(), error) {
	return tryExclLock(path, pidAlive)
}

func pidAlive(int) bool { return true }
