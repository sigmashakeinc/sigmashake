//go:build darwin

package classes

import "os/exec"

func memFreeOS() (uint64, bool) {
	out, err := exec.Command("vm_stat").Output()
	if err != nil {
		return 0, false
	}
	return parseVMStat(out)
}
