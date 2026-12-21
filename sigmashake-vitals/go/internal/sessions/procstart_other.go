//go:build !linux

package sessions

import "time"

func newProcStartReader() func(pid int) (time.Time, bool) {
	return unknownProcStart
}
