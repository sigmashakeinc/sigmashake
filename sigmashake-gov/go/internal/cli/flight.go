package cli

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/spf13/cobra"
)

func newFlightCmd() *cobra.Command {
	var (
		jsonOut bool
		showAll bool
	)
	cmd := &cobra.Command{
		Use:   "flight",
		Short: "Show flight recorder stats (eval latency, memory, CPU)",
		RunE: func(_ *cobra.Command, _ []string) error {
			return runFlight(jsonOut, showAll)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	f.BoolVar(&showAll, "all", false, "show all sessions (default: last session only)")
	return cmd
}

type flightEntry struct {
	InvocationID string             `json:"invocation_id"`
	CLIVersion   string             `json:"cli_version"`
	Command      string             `json:"command"`
	DurationNS   int64              `json:"duration_ns"`
	CPUUsageUS   int64              `json:"cpu_usage_us"`
	MemoryPeakMB float64            `json:"memory_peak_mb"`
	PhaseTimings map[string]float64 `json:"phase_timings"`
	ExitCode     int                `json:"exit_code"`
	ExitReason   string             `json:"exit_reason"`
	Seq          int
}

type flightSession struct {
	Entries []flightEntry
}

const (
	flightMaxEntries = 10_000
)

func runFlight(jsonOut, showAll bool) error {
	logPath := config.Path("flight_logs.jsonl")
	win, err := readFlightLogWindow(logPath, flightMaxEntries)
	if err != nil {
		return fmt.Errorf("flight: read log: %w", err)
	}
	entries := win.Entries

	if len(entries) == 0 {
		flightPrintEmpty(jsonOut, logPath)
		return nil
	}

	sessions := groupSessions(entries)

	if jsonOut {
		var sessionsOut []flightSessionJSON
		for _, s := range sessions {
			//goperf:ignore GP003 nil result is a wire contract: nil encodes as null in the --json output
			sessionsOut = append(sessionsOut, flightSummarizeSession(s))
		}
		b, _ := json.Marshal(map[string]any{
			"sessions":      sessionsOut,
			"total_entries": win.Total,
			"shown_entries": len(entries),
			"capped":        win.Capped(),
			"cap_entries":   flightMaxEntries,
		})
		fmt.Println(string(b))
		return nil
	}

	flightPrintHuman(win, sessions, showAll)
	return nil
}

func flightPrintHuman(win flightLogWindow, sessions []flightSession, showAll bool) {
	entries := win.Entries
	if win.Capped() {
		fmt.Fprintf(os.Stdout, "\nssg Flight Recorder  (capped: newest %d of %d total invocations)\n\n", len(entries), win.Total)
	} else {
		fmt.Fprintf(os.Stdout, "\nssg Flight Recorder  (%d total invocations)\n\n", len(entries))
	}

	toShow := sessions
	if !showAll && len(toShow) > 1 {
		toShow = toShow[len(toShow)-1:]
	}
	for i, s := range toShow {
		renderFlightSession(s, i, len(toShow))
	}

	if !showAll && len(sessions) > 1 {
		fmt.Fprintf(os.Stdout, "\n  Use --all to see all %d sessions.\n\n", len(sessions))
	} else {
		fmt.Fprintln(os.Stdout)
	}
}

func flightPrintEmpty(jsonOut bool, logPath string) {
	if jsonOut {
		fmt.Println(`{"sessions":[],"total_entries":0,"shown_entries":0,"capped":false}`)
		return
	}
	fmt.Fprintf(os.Stdout, "\nssg Flight Recorder\n\n")
	fmt.Fprintln(os.Stdout, "  No flight data yet.")
	fmt.Fprintf(os.Stdout, "  Flight logs are written to: %s\n", logPath)
	fmt.Fprintf(os.Stdout, "  Run any ssg command to start recording.\n\n")
}

type flightSessionJSON struct {
	Invocations  int     `json:"invocations"`
	TotalNS      int64   `json:"total_ns"`
	AvgNS        int64   `json:"avg_ns"`
	P99NS        int64   `json:"p99_ns"`
	MaxNS        int64   `json:"max_ns"`
	PeakMemoryMB float64 `json:"peak_memory_mb"`
	TotalCPUUS   int64   `json:"total_cpu_us"`
}

func flightSummarizeSession(s flightSession) flightSessionJSON {
	durs := make([]int64, len(s.Entries))
	total := int64(0)
	peakMem := float64(0)
	totalCPU := int64(0)
	for i, e := range s.Entries {
		durs[i] = e.DurationNS
		total += e.DurationNS
		if e.MemoryPeakMB > peakMem {
			peakMem = e.MemoryPeakMB
		}
		totalCPU += e.CPUUsageUS
	}
	sort.Slice(durs, func(a, b int) bool { return durs[a] < durs[b] })
	return flightSessionJSON{
		Invocations:  len(s.Entries),
		TotalNS:      total,
		AvgNS:        total / int64(len(s.Entries)),
		P99NS:        percentileInt64(durs, 99),
		MaxNS:        durs[len(durs)-1],
		PeakMemoryMB: peakMem,
		TotalCPUUS:   totalCPU,
	}
}

type flightLogWindow struct {
	Entries []flightEntry
	Total   int
}

func (w flightLogWindow) Capped() bool {
	return w.Total > len(w.Entries)
}

func readFlightLog(path string) ([]flightEntry, error) {
	w, err := readFlightLogWindow(path, flightMaxEntries)
	return w.Entries, err
}

func readFlightLogWindow(path string, limit int) (flightLogWindow, error) {
	if limit < 1 {
		limit = 1
	}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return flightLogWindow{}, nil
		}
		return flightLogWindow{}, err
	}
	defer f.Close()

	var buf []flightEntry
	total := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var e flightEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			continue
		}
		e.Seq = total
		total++
		buf = append(buf, e)
		if len(buf) >= 2*limit {
			n := copy(buf, buf[len(buf)-limit:])
			buf = buf[:n]
		}
	}
	if len(buf) > limit {
		buf = buf[len(buf)-limit:]
	}
	return flightLogWindow{Entries: buf, Total: total}, sc.Err()
}

func groupSessions(entries []flightEntry) []flightSession {
	if len(entries) == 0 {
		return nil
	}
	var sessions []flightSession
	cur := []flightEntry{entries[0]}
	for i := 1; i < len(entries); i++ {
		if entries[i].Seq-entries[i-1].Seq > 1 {
			sessions = append(sessions, flightSession{Entries: cur})
			cur = nil
		}
		cur = append(cur, entries[i])
	}
	if len(cur) > 0 {
		sessions = append(sessions, flightSession{Entries: cur})
	}
	return sessions
}

func renderFlightSession(s flightSession, idx, total int) {
	entries := s.Entries
	durs := make([]int64, len(entries))
	totalNS := int64(0)
	peakMem := float64(0)
	totalCPU := int64(0)
	for i, e := range entries {
		durs[i] = e.DurationNS
		totalNS += e.DurationNS
		if e.MemoryPeakMB > peakMem {
			peakMem = e.MemoryPeakMB
		}
		totalCPU += e.CPUUsageUS
	}
	sort.Slice(durs, func(a, b int) bool { return durs[a] < durs[b] })
	avgNS := totalNS / int64(len(entries))
	p99NS := percentileInt64(durs, 99)
	maxNS := durs[len(durs)-1]

	label := "Last Session"
	if total > 1 {
		label = fmt.Sprintf("Session %d", total-idx)
	}

	const boxInner = 51
	bl := func(content string) string {
		if len(content) > boxInner {
			content = content[:boxInner]
		}
		return "│" + content + strings.Repeat(" ", boxInner-len(content)) + "│"
	}

	dashes := strings.Repeat("─", max(0, 48-len(label)))
	fmt.Fprintf(os.Stdout, "\n┌─ %s %s┐\n", label, dashes)
	fmt.Fprintln(os.Stdout, bl(fmt.Sprintf("  Invocations : %d", len(entries))))
	fmt.Fprintln(os.Stdout, bl(fmt.Sprintf("  Total time  : %s", fmtNS(totalNS))))
	fmt.Fprintln(os.Stdout, bl(fmt.Sprintf("  Avg latency : %-10s  p99: %s", fmtNS(avgNS), fmtNS(p99NS))))
	fmt.Fprintln(os.Stdout, bl(fmt.Sprintf("  Max latency : %s", fmtNS(maxNS))))
	fmt.Fprintln(os.Stdout, bl(fmt.Sprintf("  Peak memory : %.1fMB", peakMem)))
	fmt.Fprintln(os.Stdout, bl(fmt.Sprintf("  CPU time    : %s", fmtNS(totalCPU*1000))))
	fmt.Fprintf(os.Stdout, "└%s┘\n", strings.Repeat("─", boxInner))

	cmdCounts := map[string]int{}
	for _, e := range entries {
		cmdCounts[e.Command]++
	}
	type kv struct {
		k string
		v int
	}
	kvs := make([]kv, 0, len(cmdCounts))
	for k, v := range cmdCounts {
		kvs = append(kvs, kv{k, v})
	}
	sort.Slice(kvs, func(a, b int) bool { return kvs[a].v > kvs[b].v })
	if len(kvs) > 0 {
		maxCount := kvs[0].v
		fmt.Fprintln(os.Stdout, "\n  Command Distribution")
		for _, pair := range kvs {
			b := flightBar(pair.v, maxCount, 24)
			fmt.Fprintf(os.Stdout, "  %-12s %s %4d\n", pair.k, b, pair.v)
		}
	}
}

func flightBar(value, max, width int) string {
	if max == 0 {
		return strings.Repeat(" ", width)
	}
	filled := int(math.Round(float64(value) / float64(max) * float64(width)))
	if filled > width {
		filled = width
	}
	return strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
}

func percentileInt64(sorted []int64, p int) int64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Ceil(float64(p)/100*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func fmtNS(ns int64) string {
	switch {
	case ns >= 1_000_000_000:
		return fmt.Sprintf("%.2fs", float64(ns)/1e9)
	case ns >= 1_000_000:
		return fmt.Sprintf("%.1fms", float64(ns)/1e6)
	case ns >= 1_000:
		return fmt.Sprintf("%.1fµs", float64(ns)/1e3)
	default:
		return fmt.Sprintf("%dns", ns)
	}
}
