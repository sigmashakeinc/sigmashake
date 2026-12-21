//go:build !linux && !darwin && !windows

package procscan

func newDefault() *Scanner {
	return NewWithRoot("/proc")
}
