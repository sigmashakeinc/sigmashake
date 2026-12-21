package chatbridge

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/agentthreads"
)

var (
	mentionRe = lazyRe(`^\s*<@[!&]?[A-Za-z0-9]+>`)
	crlfRe    = lazyRe("\r+\n")
)

func StripANSI(s string) string {
	s = agentthreads.StripEscapes(s)
	s = crlfRe().ReplaceAllString(s, "\n")
	lines := strings.Split(s, "\n")
	for i, ln := range lines {
		if j := strings.LastIndexByte(ln, '\r'); j >= 0 {
			ln = ln[j+1:]
		}
		lines[i] = strings.Map(func(r rune) rune {
			if r == '\t' || (r >= 0x20 && r != 0x7f) {
				return r
			}
			return -1
		}, ln)
	}
	return strings.Join(lines, "\n")
}

func lastLines(s string, n int) string {
	var keep []string
	for _, ln := range strings.Split(s, "\n") {
		if strings.TrimSpace(ln) != "" {
			keep = append(keep, strings.TrimRight(ln, " \t"))
		}
	}
	if len(keep) > n {
		keep = keep[len(keep)-n:]
	}
	return strings.Join(keep, "\n")
}

func sanitizeInput(s string) string {
	s = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(s)
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > maxInputRunes {
		s = string([]rune(s)[:maxInputRunes])
	}
	return s
}

const maxInputRunes = 4000

const (
	markOK   = "✅ "
	markWarn = "⚠️ "
	markInfo = "ℹ️ "
	markAsk  = "❓ "
)

func tailRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[len(r)-n:])
	}
	return s
}

func chunkText(s string, max int) []string {
	if max <= 0 {
		max = 1
	}
	var out []string
	var cur []string
	curLen := 0
	flush := func() {
		if len(cur) > 0 {
			out = append(out, strings.Join(cur, "\n"))
			cur, curLen = nil, 0
		}
	}
	for _, ln := range strings.Split(s, "\n") {
		for utf8.RuneCountInString(ln) > max {
			flush()
			r := []rune(ln)
			out = append(out, string(r[:max]))
			ln = string(r[max:])
		}
		l := utf8.RuneCountInString(ln)
		add := l
		if len(cur) > 0 {
			add++
		}
		if curLen+add > max {
			flush()
			add = l
		}
		cur = append(cur, ln)
		curLen += add
	}
	flush()
	return out
}

func codeBlock(s string, max int) []string {
	s = strings.ReplaceAll(s, "```", "'''")
	parts := chunkText(s, max-8)
	for i, p := range parts {
		parts[i] = "```\n" + p + "\n```"
	}
	return parts
}

func stripMentions(s string) string {
	for {
		loc := mentionRe().FindStringIndex(s)
		if loc == nil {
			return strings.TrimSpace(s)
		}
		s = s[loc[1]:]
	}
}

const maxTitleRunes = 80

func sanitizeTitle(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return ' '
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > maxTitleRunes {
		s = strings.TrimSpace(string(r[:maxTitleRunes]))
	}
	return s
}

func SanitizeTitle(s string) string { return sanitizeTitle(s) }

func truncateBlock(s string, maxLines, maxRunes int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	var kept []string
	used := 0
	for _, ln := range lines {
		n := utf8.RuneCountInString(ln) + 1
		if len(kept) >= maxLines || used+n > maxRunes {
			break
		}
		kept = append(kept, ln)
		used += n
	}
	if len(kept) == 0 && len(lines) > 0 {
		r := []rune(lines[0])
		kept = []string{string(r[:min(maxRunes, len(r))]) + "…"}
	}
	if rest := len(lines) - len(kept); rest > 0 {
		kept = append(kept, "… ("+strconv.Itoa(rest)+" more lines)")
	}
	return strings.Join(kept, "\n")
}

type bucket struct {
	mu     sync.Mutex
	tokens float64
	max    float64
	rate   float64
	last   time.Time
	now    func() time.Time
}

func newBucket(burst int, per time.Duration, now func() time.Time) *bucket {
	return &bucket{tokens: float64(burst), max: float64(burst), rate: float64(burst) / per.Seconds(), last: now(), now: now}
}

func (b *bucket) reserve() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.now()
	b.tokens += t.Sub(b.last).Seconds() * b.rate
	if b.tokens > b.max {
		b.tokens = b.max
	}
	b.last = t
	b.tokens--
	if b.tokens >= 0 {
		return 0
	}
	return time.Duration(-b.tokens / b.rate * float64(time.Second))
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func mdEscape(s string) string {
	var b strings.Builder
	rs := []rune(s)
	for i, r := range rs {
		switch {
		case strings.ContainsRune("@<", r):
			b.WriteRune(r)
			b.WriteRune('\u200b')
		case r == '(' && i > 0 && rs[i-1] == ']':
			b.WriteString("\\(")
		case strings.ContainsRune("\\*~`|", r):
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
