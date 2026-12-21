package terminal

import (
	"bytes"
	"math"
	"strconv"
)

func parsePsTable(out []byte) []procRow {
	var rows []procRow
	for _, line := range bytes.Split(out, []byte{'\n'}) {
		f := bytes.Fields(line)
		if len(f) != 3 {
			continue
		}
		pid, err1 := strconv.Atoi(string(f[0]))
		ppid, err2 := strconv.Atoi(string(f[1]))
		kib, err3 := strconv.ParseUint(string(f[2]), 10, 64)
		if err1 != nil || err2 != nil || err3 != nil || pid < 0 || ppid < 0 {
			continue
		}
		if kib > math.MaxUint64>>10 {
			continue
		}
		rows = append(rows, procRow{pid: pid, ppid: ppid, rss: kib << 10})
	}
	return rows
}
