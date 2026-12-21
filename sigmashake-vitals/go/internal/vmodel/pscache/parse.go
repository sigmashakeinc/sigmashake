package pscache

import (
	"math"
	"strconv"
	"strings"
)

type Row struct {
	PID    int
	PPID   int
	RSSKiB int64
	CPUPct float64
	Comm   string
	Args   string
}

func Parse(data []byte) []Row {
	var rows []Row
	for _, line := range strings.Split(string(data), "\n") {
		if r, ok := parseLine(line); ok {
			rows = append(rows, r)
		}
	}
	return rows
}

func parseLine(line string) (Row, bool) {
	var r Row
	rest := strings.TrimSpace(line)
	var f [4]string
	for i := range f {
		var ok bool
		f[i], rest, ok = nextField(rest)
		if !ok {
			return r, false
		}
	}
	r, ok := parseNumericColumns(f)
	if !ok {
		return Row{}, false
	}
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return Row{}, false
	}
	comm, args := splitCommArgs(rest)
	r.Comm, r.Args = baseName(comm), args
	return r, true
}

func parseNumericColumns(f [4]string) (Row, bool) {
	pid, err1 := strconv.Atoi(f[0])
	ppid, err2 := strconv.Atoi(f[1])
	rss, err3 := strconv.ParseInt(f[2], 10, 64)
	cpu, err4 := strconv.ParseFloat(f[3], 64)
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil {
		return Row{}, false
	}
	if rss < 0 || math.IsNaN(cpu) || math.IsInf(cpu, 0) || cpu < 0 {
		return Row{}, false
	}
	return Row{PID: pid, PPID: ppid, RSSKiB: rss, CPUPct: cpu}, true
}

func nextField(s string) (field, rest string, ok bool) {
	s = strings.TrimLeft(s, " \t")
	if s == "" {
		return "", "", false
	}
	i := strings.IndexAny(s, " \t")
	if i < 0 {
		return s, "", true
	}
	return s[:i], s[i:], true
}

func splitCommArgs(s string) (comm, args string) {
	for i := 0; i < len(s); i++ {
		if s[i] != ' ' && s[i] != '\t' {
			continue
		}
		c := s[:i]
		rest := strings.TrimLeft(s[i:], " \t")
		if strings.HasPrefix(rest, c) && (len(rest) == len(c) || rest[len(c)] == ' ' || rest[len(c)] == '\t') {
			return c, rest
		}
	}
	if !strings.ContainsAny(s, " \t") {
		return s, s
	}
	first, _, _ := nextField(s)
	return first, s
}

func baseName(path string) string {
	if i := strings.LastIndexByte(path, '/'); i >= 0 && i+1 < len(path) {
		return path[i+1:]
	}
	return path
}
