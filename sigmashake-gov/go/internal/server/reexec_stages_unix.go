//go:build !windows

package server

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	procMeminfoPath    = "/proc/meminfo"
	procPressureIOPath = "/proc/pressure/io"
	procReadMax        = 8192
	stagesNA           = "na"
)

type reexecStageTimer struct {
	start time.Time
	names []string
	ms    []int64
}

func newReexecStageTimer() *reexecStageTimer {
	return &reexecStageTimer{start: time.Now()}
}

func durMS(d time.Duration) int64 {
	return int64((d + 500*time.Microsecond) / time.Millisecond)
}

func (t *reexecStageTimer) add(name string, d time.Duration) {
	if t == nil {
		return
	}
	t.names = append(t.names, name)
	t.ms = append(t.ms, durMS(d))
}

func (t *reexecStageTimer) begin(name string) func() {
	if t == nil {
		return func() {}
	}
	s := time.Now()
	return func() { t.add(name, time.Since(s)) }
}

func (t *reexecStageTimer) finish(begin, exec hostPressure) (line, envValue string) {
	segs := make([]string, 0, len(t.names)+1)
	kv := make([]string, 0, len(t.names)+1)
	for i, n := range t.names {
		segs = append(segs, n+"="+strconv.FormatInt(t.ms[i], 10))
		kv = append(kv, n+"="+strconv.FormatInt(t.ms[i], 10))
	}
	total := strconv.FormatInt(durMS(time.Since(t.start)), 10)
	segs = append(segs, "total="+total)
	kv = append(kv, "total="+total)
	line = fmt.Sprintf("[serve] reexec stages: %s mem_avail_pct_begin=%s io_full_avg10_begin=%s mem_avail_pct_exec=%s io_full_avg10_exec=%s\n",
		strings.Join(segs, " "), begin.memAvailPct, begin.ioFullAvg10, exec.memAvailPct, exec.ioFullAvg10)
	return line, strings.Join(kv, ",")
}

type hostPressure struct {
	memAvailPct string
	ioFullAvg10 string
}

func sampleHostPressure() hostPressure {
	return samplePressureFrom(procMeminfoPath, procPressureIOPath)
}

func samplePressureFrom(meminfoPath, ioPath string) hostPressure {
	p := hostPressure{memAvailPct: stagesNA, ioFullAvg10: stagesNA}
	if txt, err := readProcBounded(meminfoPath); err == nil {
		p.memAvailPct = parseMemAvailPct(txt)
	}
	if txt, err := readProcBounded(ioPath); err == nil {
		p.ioFullAvg10 = parseIOFullAvg10(txt)
	}
	return p
}

func readProcBounded(path string) (string, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	buf := make([]byte, procReadMax)
	n := 0
	for n < len(buf) {
		m, err := f.Read(buf[n:])
		n += m
		if err != nil || m == 0 {
			break
		}
	}
	if n == 0 {
		return "", fmt.Errorf("empty %s", path)
	}
	return string(buf[:n]), nil
}

func parseMemAvailPct(text string) string {
	var total, avail int64 = -1, -1
	for _, line := range strings.Split(text, "\n") {
		switch {
		case strings.HasPrefix(line, "MemTotal:"):
			total = meminfoKB(line)
		case strings.HasPrefix(line, "MemAvailable:"):
			avail = meminfoKB(line)
		}
	}
	if total <= 0 || avail < 0 || avail > total {
		return stagesNA
	}
	return strconv.FormatInt(avail*100/total, 10)
}

func meminfoKB(line string) int64 {
	f := strings.Fields(line)
	if len(f) < 2 {
		return -1
	}
	v, err := strconv.ParseInt(f[1], 10, 64)
	if err != nil || v < 0 {
		return -1
	}
	return v
}

func parseIOFullAvg10(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(line, "full ") {
			continue
		}
		for _, f := range strings.Fields(line) {
			v, ok := strings.CutPrefix(f, "avg10=")
			if !ok {
				continue
			}
			if x, err := strconv.ParseFloat(v, 64); err != nil || x < 0 {
				return stagesNA
			}
			return v
		}
	}
	return stagesNA
}
