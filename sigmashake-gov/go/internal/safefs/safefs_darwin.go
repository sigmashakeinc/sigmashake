package safefs

import "golang.org/x/sys/unix"

func safeSetTimes(fd int, ts []unix.Timespec) error {
	if len(ts) != 2 {
		return unix.EINVAL
	}
	tv := []unix.Timeval{
		unix.NsecToTimeval(unix.TimespecToNsec(ts[0])),
		unix.NsecToTimeval(unix.TimespecToNsec(ts[1])),
	}
	return unix.Futimes(fd, tv)
}
