package daemon

import (
	"fmt"
	"os"
	"syscall"
)

func openOSFile(path string) (*os.File, error) {
	return os.Open(path)
}

func scanStatm(f interface{ Close() error }, total, rss *int64) (int, error) {
	of, ok := f.(*os.File)
	if !ok {
		return 0, fmt.Errorf("scanStatm: not an *os.File")
	}
	var t, r int64
	_, err := fmt.Fscan(of, &t, &r)
	if err != nil {
		return 0, err
	}
	if total != nil {
		*total = t
	}
	if rss != nil {
		*rss = r
	}
	return 2, nil
}

func realPageSize() int {
	return syscall.Getpagesize()
}

func init() {
	_syscallPageSize = realPageSize
}
