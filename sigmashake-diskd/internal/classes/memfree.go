package classes

import (
	"bufio"
	"bytes"
	"strconv"
	"strings"
)

const (
	wtLowMemBytes   = uint64(20) << 30
	wtLowMemWorkers = 4
)

func wtWorkerCount(free func() (uint64, bool)) int {
	if free == nil {
		free = memFreeOS
	}
	if n, ok := free(); ok && n >= wtLowMemBytes {
		return wtWorkers
	}
	return wtLowMemWorkers
}

func parseMeminfo(data []byte) (uint64, bool) {
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		rest, ok := strings.CutPrefix(sc.Text(), "MemAvailable:")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 1 {
			return 0, false
		}
		kb, err := strconv.ParseUint(f[0], 10, 64)
		if err != nil {
			return 0, false
		}
		return kb << 10, true
	}
	return 0, false
}

func parseVMStat(data []byte) (uint64, bool) {
	var pageSize, pages uint64
	for _, line := range strings.Split(string(data), "\n") {
		if i := strings.Index(line, "page size of "); i >= 0 {
			f := strings.Fields(line[i+len("page size of "):])
			if len(f) > 0 {
				pageSize, _ = strconv.ParseUint(f[0], 10, 64)
			}
			continue
		}
		name, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(name) {
		case "Pages free", "Pages inactive", "Pages speculative":
			n, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(val), "."), 10, 64)
			if err != nil {
				return 0, false
			}
			pages += n
		}
	}
	if pageSize == 0 || pages == 0 {
		return 0, false
	}
	return pages * pageSize, true
}
