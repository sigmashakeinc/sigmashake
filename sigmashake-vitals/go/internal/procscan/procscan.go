package procscan

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel"
)

const clkTck = 100

var pageSize = int64(os.Getpagesize())

type pidState struct {
	jiffies uint64
	wallAt  time.Time
}

type Scanner struct {
	procRoot string
	prev     map[int]pidState
	prevWall time.Time

	native nativeScanner
}

type nativeScanner interface {
	scan(now time.Time, interval float64) ([]vmodel.Proc, error)
}

func New() *Scanner {
	return newDefault()
}

func NewWithRoot(root string) *Scanner {
	return &Scanner{
		procRoot: root,
		prev:     make(map[int]pidState),
	}
}

func (sc *Scanner) Scan() ([]vmodel.Proc, error) {
	now := time.Now()
	interval := now.Sub(sc.prevWall).Seconds()

	if sc.native != nil {
		procs, err := sc.native.scan(now, interval)
		sc.prevWall = now
		return procs, err
	}

	entries, err := os.ReadDir(sc.procRoot)
	if err != nil {
		return nil, fmt.Errorf("procscan: ReadDir %s: %w", sc.procRoot, err)
	}

	next := make(map[int]pidState, len(sc.prev))
	var procs []vmodel.Proc

	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}

		p, state, ok := sc.readProc(pid, now, interval)
		if !ok {
			continue
		}
		next[pid] = state
		procs = append(procs, p)
	}

	sc.prev = next
	sc.prevWall = now
	return procs, nil
}

func (sc *Scanner) readProc(pid int, now time.Time, interval float64) (vmodel.Proc, pidState, bool) {
	dir := fmt.Sprintf("%s/%d", sc.procRoot, pid)

	statBytes, err := os.ReadFile(dir + "/stat")
	if err != nil {
		return vmodel.Proc{}, pidState{}, false
	}
	comm, ppid, utime, stime, ok := parseProcStat(statBytes)
	if !ok {
		return vmodel.Proc{}, pidState{}, false
	}
	jiffies := utime + stime

	cpuPct, cpuKnown := cpuPctFromJiffies(sc.prev, pid, jiffies, interval, runtime.NumCPU())

	var rssMB int64
	if statmBytes, err := os.ReadFile(dir + "/statm"); err == nil {
		rssMB = parseStatm(statmBytes, pageSize)
	} else {
		if statusBytes, err := os.ReadFile(dir + "/status"); err == nil {
			rssMB = parseStatusRSS(statusBytes)
		}
	}

	var cmdline string
	if cmdBytes, err := os.ReadFile(dir + "/cmdline"); err == nil {
		cmdline = joinCmdline(cmdBytes)
	}

	cwd, _ := os.Readlink(dir + "/cwd")

	p := vmodel.Proc{
		PID:      pid,
		PPID:     ppid,
		Comm:     comm,
		Cmdline:  cmdline,
		Cwd:      cwd,
		CPUPct:   cpuPct,
		CPUKnown: cpuKnown,
		RSSMB:    rssMB,
	}
	state := pidState{jiffies: jiffies, wallAt: now}
	return p, state, true
}

func cpuPctFromCounter(prev, cur uint64, unitsPerSec, intervalSec float64, ncpu int) (float64, bool) {
	if intervalSec <= 0 || ncpu < 1 || cur < prev {
		return 0, false
	}
	busySec := float64(cur-prev) / unitsPerSec
	return busySec / (intervalSec * float64(ncpu)) * 100, true
}

func cpuPctFromJiffies(prev map[int]pidState, pid int, jiffies uint64, interval float64, ncpu int) (float64, bool) {
	old, ok := prev[pid]
	if !ok {
		return 0, false
	}
	return cpuPctFromCounter(old.jiffies, jiffies, clkTck, interval, ncpu)
}

func joinCmdline(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	s := strings.Map(func(r rune) rune {
		if r == 0 {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, string(data))
	return strings.TrimSpace(s)
}

func parseProcStat(data []byte) (comm string, ppid int, utime, stime uint64, ok bool) {
	s := strings.TrimSpace(string(data))

	openParen := strings.IndexByte(s, '(')
	closeParen := strings.LastIndexByte(s, ')')
	if openParen < 0 || closeParen < 0 || closeParen <= openParen {
		return
	}
	comm = s[openParen+1 : closeParen]

	rest := strings.TrimSpace(s[closeParen+1:])
	fields := strings.Fields(rest)
	if len(fields) < 13 {
		return
	}
	ppidParsed, err := strconv.Atoi(fields[1])
	if err != nil {
		return
	}
	ppid = ppidParsed

	utime2, err2 := strconv.ParseUint(fields[11], 10, 64)
	stime2, err3 := strconv.ParseUint(fields[12], 10, 64)
	if err2 != nil || err3 != nil {
		return
	}
	utime = utime2
	stime = stime2
	ok = true
	return
}

func parseStatm(data []byte, pageSz int64) int64 {
	fields := strings.Fields(string(data))
	if len(fields) < 2 {
		return 0
	}
	pages, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || pages < 0 {
		return 0
	}
	return (pages * pageSz) / (1024 * 1024)
}

func parseStatusRSS(data []byte) int64 {
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "VmRSS:") {
			continue
		}
		kv := strings.SplitN(line, ":", 2)
		if len(kv) != 2 {
			break
		}
		valStr := strings.TrimSpace(kv[1])
		valStr = strings.TrimSuffix(valStr, " kB")
		v, err := strconv.ParseInt(strings.TrimSpace(valStr), 10, 64)
		if err != nil {
			break
		}
		return v / 1024
	}
	return 0
}
