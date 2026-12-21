package terminal

import (
	"runtime"
	"sync/atomic"
)

var ptyHandshakeFilterOn atomic.Bool

func init() { ptyHandshakeFilterOn.Store(ptyHandshakeFilterFor(runtime.GOOS)) }

func ptyHandshakeFilterFor(goos string) bool { return goos == "windows" }

func ptyHandshakeOnly(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	i := 0
	for i < len(data) {
		next, ok := ptyDECModeSeqEnd(data, i)
		if !ok {
			return false
		}
		i = next
	}
	return true
}

func ptyDECModeSeqEnd(data []byte, i int) (next int, ok bool) {
	if i+3 >= len(data) || data[i] != 0x1b || data[i+1] != '[' || data[i+2] != '?' {
		return 0, false
	}
	i, digits := ptyScanModeParams(data, i+3)
	if digits == 0 || i >= len(data) || (data[i] != 'h' && data[i] != 'l') {
		return 0, false
	}
	return i + 1, true
}

func ptyScanModeParams(data []byte, i int) (next, digits int) {
	for i < len(data) && (data[i] >= '0' && data[i] <= '9' || data[i] == ';') {
		if data[i] != ';' {
			digits++
		}
		i++
	}
	return i, digits
}
