//go:build !linux && !windows

package daemon

func processRSSBytes() (int64, bool) {
	return defaultPSRSS.sample()
}
