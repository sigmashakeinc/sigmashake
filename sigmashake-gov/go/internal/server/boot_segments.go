package server

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

type bootMark struct {
	name string
	at   time.Time
}

var bootMarks struct {
	mu    sync.Mutex
	marks []bootMark
}

var reexecBeginPeek, reexecAtPeek int64

func init() {
	reexecAtPeek = peekEnvNS(envReexecAtNS)
	terminal.BootMark = BootMark
	BootMark("runtime+init")
}

func peekEnvNS(key string) int64 {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return 0
	}
	ns, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || ns <= 0 {
		return 0
	}
	return ns
}

func BootMark(name string) {
	now := time.Now()
	bootMarks.mu.Lock()
	bootMarks.marks = append(bootMarks.marks, bootMark{name: name, at: now})
	bootMarks.mu.Unlock()
}

func bootSegmentsLine(beginNS, atNS int64, marks []bootMark, end time.Time) string {
	var parts []string
	var prev time.Time
	if beginNS > 0 && atNS >= beginNS {
		parts = append(parts, "predecessor-close="+bootSegmentMS(time.Duration(atNS-beginNS)))
	}
	if atNS > 0 {
		prev = time.Unix(0, atNS)
	}
	parts, prev = bootSegmentMarkParts(parts, prev, marks)
	if !prev.IsZero() {
		parts = append(parts, "accept="+bootSegmentMS(bootSegmentSince(end, prev)))
	}
	start := beginNS
	if start == 0 {
		start = atNS
	}
	if start > 0 {
		parts = append(parts, "total="+bootSegmentMS(end.Sub(time.Unix(0, start))))
	}
	return strings.Join(parts, " ")
}

func bootSegmentMS(d time.Duration) string {
	return fmt.Sprintf("%.1fms", float64(d.Microseconds())/1000)
}

func bootSegmentSince(to, from time.Time) time.Duration {
	d := to.Sub(from)
	if d < 0 {
		d = 0
	}
	return d
}

func bootSegmentMarkParts(parts []string, prev time.Time, marks []bootMark) ([]string, time.Time) {
	for i, m := range marks {
		if i == 0 && prev.IsZero() {
			prev = m.at
			continue
		}
		parts = append(parts, m.name+"="+bootSegmentMS(bootSegmentSince(m.at, prev)))
		prev = m.at
	}
	return parts, prev
}

func logBootSegments(end time.Time) {
	bootMarks.mu.Lock()
	marks := append([]bootMark(nil), bootMarks.marks...)
	bootMarks.mu.Unlock()
	fmt.Fprintf(os.Stderr, "serve: boot segments: %s\n", withPrewarmSegment(bootSegmentsLine(reexecBeginPeek, reexecAtPeek, marks, end), reexecPrewarmPeek))
}
