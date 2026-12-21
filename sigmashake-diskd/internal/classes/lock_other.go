//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly)

package classes

func TryLockFile(path string) (release func(), err error) {
	return func() {}, nil
}
