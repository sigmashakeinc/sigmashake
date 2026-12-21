//go:build windows

package daemon

func procSignalable(pid int) bool {
	return processPIDStatus(pid) == processAlive
}
