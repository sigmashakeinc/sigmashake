//go:build linux

package sessions

import (
	"os"
	"strconv"
	"sync"
	"time"
)

const userHZ = 100

func newProcStartReader() func(pid int) (time.Time, bool) {
	return newProcStartReaderFrom(os.ReadFile)
}

func newProcStartReaderFrom(readFile func(name string) ([]byte, error)) func(pid int) (time.Time, bool) {
	var once sync.Once
	var btime int64
	var haveBtime bool
	return func(pid int) (time.Time, bool) {
		once.Do(func() {
			if data, err := readFile("/proc/stat"); err == nil {
				btime, haveBtime = parseBtime(string(data))
			}
		})
		if !haveBtime {
			return time.Time{}, false
		}
		data, err := readFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil {
			return time.Time{}, false
		}
		ticks, ok := parseStatStart(string(data))
		if !ok {
			return time.Time{}, false
		}
		return time.Unix(btime+int64(ticks/userHZ), 0), true
	}
}
