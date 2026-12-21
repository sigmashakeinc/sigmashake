package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
)

const (
	serveSigWindow     = 10 * time.Second
	serveSigBudget     = 250 * time.Millisecond
	serveSigMaxEntries = 24
	serveSigCmdMax     = 160
	serveClkTck        = 100
)

type serveProcEntry struct {
	PID, PPID int
	Start     time.Time
	Cmd       string
}

var serveSignalOut = func(line string) { fmt.Println(line) }

func serveLogSignal(sig os.Signal) {
	now := time.Now()
	entries, cut := serveRecentProcs("/proc", now, serveSigWindow, serveSigBudget, time.Now)
	serveSignalOut(serveFormatSignalLine(sig, entries, cut))
}

func serveShutdownReasonLine(sig os.Signal, exit int) string {
	name := sig.String()
	switch sig {
	case syscall.SIGTERM:
		name = "SIGTERM"
	case syscall.SIGINT:
		name = "SIGINT"
	}
	return fmt.Sprintf("Shutting down ssg dashboard... reason=signal:%s exit=%d", name, exit)
}

func serveFormatSignalLine(sig os.Signal, entries []serveProcEntry, cut bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[serve] received %v; ssg/ssg-go/systemctl processes started in the last %s:", sig, serveSigWindow)
	if len(entries) == 0 {
		b.WriteString(" none")
	}
	for _, e := range entries {
		fmt.Fprintf(&b, " [pid=%d ppid=%d start=%s cmd=%q]", e.PID, e.PPID, e.Start.Format("15:04:05.00"), e.Cmd)
	}
	if cut {
		fmt.Fprintf(&b, " (snapshot cut after %s)", serveSigBudget)
	}
	return b.String()
}

func serveRecentProcs(root string, now time.Time, window, budget time.Duration, clk func() time.Time) (out []serveProcEntry, cut bool) {
	boot, ok := serveBootTime(root)
	if !ok {
		return nil, false
	}
	dirs, err := os.ReadDir(root)
	if err != nil {
		return nil, false
	}
	deadline := clk().Add(budget)
	for _, d := range dirs {
		pid, err := strconv.Atoi(d.Name())
		if err != nil || pid <= 0 {
			continue
		}
		if clk().After(deadline) {
			cut = true
			break
		}
		if entry, ok := serveProcEntryOf(root, d.Name(), pid, boot, now, window); ok {
			out = append(out, entry)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Start.Equal(out[j].Start) {
			return out[i].Start.Before(out[j].Start)
		}
		return out[i].PID < out[j].PID
	})
	if len(out) > serveSigMaxEntries {
		out = out[len(out)-serveSigMaxEntries:]
	}
	return out, cut
}

func serveProcEntryOf(root, name string, pid int, boot, now time.Time, window time.Duration) (serveProcEntry, bool) {
	comm, ppid, ticks, ok := serveReadStat(filepath.Join(root, name, "stat"))
	if !ok {
		return serveProcEntry{}, false
	}
	start := boot.Add(time.Duration(ticks) * time.Second / serveClkTck)
	if age := now.Sub(start); age < 0 || age > window {
		return serveProcEntry{}, false
	}
	argv := serveReadCmdline(filepath.Join(root, name, "cmdline"))
	if !serveSigMatch(comm, argv) {
		return serveProcEntry{}, false
	}
	return serveProcEntry{PID: pid, PPID: ppid, Start: start, Cmd: serveSigCmd(argv, comm)}, true
}

func serveBootTime(root string) (time.Time, bool) {
	raw, err := os.ReadFile(filepath.Join(root, "stat"))
	if err != nil {
		return time.Time{}, false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if v, ok := strings.CutPrefix(line, "btime "); ok {
			n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			if err != nil || n <= 0 {
				return time.Time{}, false
			}
			return time.Unix(n, 0), true
		}
	}
	return time.Time{}, false
}

func serveReadStat(path string) (comm string, ppid int, startTicks int64, ok bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", 0, 0, false
	}
	s := string(raw)
	l, r := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if l < 0 || r < l {
		return "", 0, 0, false
	}
	comm = s[l+1 : r]
	f := strings.Fields(s[r+1:])
	if len(f) < 20 {
		return "", 0, 0, false
	}
	ppid, err1 := strconv.Atoi(f[1])
	startTicks, err2 := strconv.ParseInt(f[19], 10, 64)
	if err1 != nil || err2 != nil {
		return "", 0, 0, false
	}
	return comm, ppid, startTicks, true
}

func serveReadCmdline(path string) []string {
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return nil
	}
	return strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
}

func serveSigMatch(comm string, argv []string) bool {
	hit := func(name string) bool { return strings.HasPrefix(name, "ssg") || name == "systemctl" }
	if hit(comm) {
		return true
	}
	return len(argv) > 0 && hit(filepath.Base(argv[0]))
}

var serveSecretWords = []string{"token", "secret", "passw", "apikey", "api-key", "api_key", "credential", "auth"}

func serveSecretLike(s string) bool {
	l := strings.ToLower(s)
	for _, w := range serveSecretWords {
		if strings.Contains(l, w) {
			return true
		}
	}
	return false
}

func serveSigCmd(argv []string, comm string) string {
	if len(argv) == 0 {
		return "[" + comm + "]"
	}
	parts := serveRedactArgs(argv)
	joined := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.Join(parts, " "))
	if r := []rune(joined); len(r) > serveSigCmdMax {
		joined = string(r[:serveSigCmdMax]) + "…"
	}
	return joined
}

func serveRedactArgs(argv []string) []string {
	parts := make([]string, 0, len(argv))
	redactNext := false
	for _, a := range argv {
		switch {
		case redactNext:
			a, redactNext = "<redacted>", false
		case strings.HasPrefix(a, "-") && !strings.Contains(a, "=") && serveSecretLike(a):
			redactNext = true
		case strings.Contains(a, "=") && serveSecretLike(a[:strings.Index(a, "=")]):
			a = a[:strings.Index(a, "=")+1] + "<redacted>"
		}
		parts = append(parts, a)
	}
	return parts
}
