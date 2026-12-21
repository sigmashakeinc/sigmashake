//go:build linux

package procscan

func newDefault() *Scanner {
	return NewWithRoot("/proc")
}
