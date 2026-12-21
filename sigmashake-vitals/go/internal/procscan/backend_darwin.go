//go:build darwin

package procscan

import (
	"runtime"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel/pscache"
)

func newDefault() *Scanner {
	sc := NewWithRoot("/proc")
	sc.native = &psBackend{get: pscache.Default.Get, ncpu: runtime.NumCPU()}
	return sc
}
