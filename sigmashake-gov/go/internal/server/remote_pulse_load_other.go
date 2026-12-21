//go:build !darwin && !linux && !windows

package server

import "runtime"

func pulseReadLoad() pulseLoad {
	return pulseLoad{pulseEnv: pulseState(pulseStatusNoSupp, "load average is not supported on "+runtime.GOOS, ""), Cores: runtime.NumCPU()}
}

func pulseReadMemory() (pulseNativeMem, bool) { return pulseNativeMem{}, false }
