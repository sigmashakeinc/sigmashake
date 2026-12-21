//go:build !linux && !darwin && !windows

package enforce

import "errors"

const prioProcess = 0

func defaultSetpriority(which, who, prio int) error {
	return errors.New("enforce: renice is not supported on this OS")
}
