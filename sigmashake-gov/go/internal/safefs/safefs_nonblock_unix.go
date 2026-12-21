//go:build unix

package safefs

import "syscall"

const openNonblock = syscall.O_NONBLOCK
