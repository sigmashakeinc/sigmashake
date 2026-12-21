package cli

import "time"

func startFromUnix(sec, nsec int64) (time.Time, bool) {
	if sec < 0 || nsec < 0 || (sec == 0 && nsec == 0) {
		return time.Time{}, false
	}
	return time.Unix(sec, nsec), true
}
