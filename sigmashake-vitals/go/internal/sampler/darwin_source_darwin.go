//go:build darwin

package sampler

import (
	"context"
	"runtime"
	"syscall"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel/pscache"
)

type realDarwinSource struct{}

func rawSysctl(name string) ([]byte, error) {
	s, err := syscall.Sysctl(name)
	if err != nil {
		return nil, err
	}
	return []byte(s), nil
}

func (realDarwinSource) memSize() ([]byte, error)   { return rawSysctl("hw.memsize") }
func (realDarwinSource) loadavg() ([]byte, error)   { return rawSysctl("vm.loadavg") }
func (realDarwinSource) swapUsage() ([]byte, error) { return rawSysctl("vm.swapusage") }

func (realDarwinSource) vmStat(ctx context.Context) ([]byte, error) {
	return pscache.Output(ctx, "vm_stat")
}

func (realDarwinSource) psRows() ([]pscache.Row, error) { return pscache.Default.Get() }

func (realDarwinSource) ncpu() int {
	if n, err := syscall.SysctlUint32("hw.ncpu"); err == nil && n > 0 {
		return int(n)
	}
	return runtime.NumCPU()
}
