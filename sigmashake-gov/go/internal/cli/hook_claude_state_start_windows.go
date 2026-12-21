//go:build windows

package cli

import (
	"time"

	"golang.org/x/sys/windows"
)

func claudeStateProcStart(time.Time) (time.Time, bool) {
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(windows.CurrentProcess(), &creation, &exit, &kernel, &user); err != nil {
		return time.Time{}, false
	}
	return startFromUnix(0, creation.Nanoseconds())
}
