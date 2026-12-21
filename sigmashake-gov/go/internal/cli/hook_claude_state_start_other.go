//go:build !linux && !darwin && !windows

package cli

import "time"

func claudeStateProcStart(time.Time) (time.Time, bool) { return time.Time{}, false }
