//go:build !windows

package server

import (
	"bytes"
	"io"
	"os"
	"time"
)

var reexecWSHandoffSupportFn = targetSupportsWSHandoff

var reexecCapScanTimeout = 2 * time.Second

func targetSupportsWSHandoff(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	marker := []byte(envReexecWSFDs)
	deadline := time.Now().Add(reexecCapScanTimeout)
	const chunk = 1 << 20
	buf := make([]byte, chunk+len(marker))
	carry := 0
	for {
		n, err := f.Read(buf[carry : carry+chunk])
		if n > 0 {
			window := buf[:carry+n]
			if bytes.Contains(window, marker) {
				return true
			}
			carry = len(marker) - 1
			if carry > len(window) {
				carry = len(window)
			}
			copy(buf, window[len(window)-carry:])
		}
		if err == io.EOF {
			return false
		}
		if err != nil || time.Now().After(deadline) {
			return false
		}
	}
}
