//go:build windows

package procscan

import "runtime"

func newDefault() *Scanner {
	sc := NewWithRoot("/proc")
	sc.native = newWinBackend(realWinSource{}, runtime.NumCPU())
	return sc
}
