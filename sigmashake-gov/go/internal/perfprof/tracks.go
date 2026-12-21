package perfprof

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"
)

const (
	MaxClientBody  = 1 << 20
	MaxEntries     = 5000
	MaxLag         = 2000
	MaxClientPosts = 16
	maxNameChars   = 200
	maxUAChars     = 200
	minLagMs       = 50

	maxEpochMs  = 1e14
	maxDurMs    = 3.6e6
	maxBytesVal = 1 << 40
)

var (
	ErrInvalid  = errors.New("perfprof: invalid request")
	ErrTooLarge = errors.New("perfprof: body over a limit")
)

type ClientCaps struct {
	Longtask           bool `json:"longtask"`
	LongAnimationFrame bool `json:"long-animation-frame"`
	Event              bool `json:"event"`
	Measure            bool `json:"measure"`
	Resource           bool `json:"resource"`
	Lag                bool `json:"lag"`
}

type LagSample struct {
	T  float64 `json:"t"`
	Ms float64 `json:"ms"`
}

type ScriptRef struct {
	Src string  `json:"src"`
	Fn  string  `json:"fn"`
	Dur float64 `json:"dur"`
}

type ClientEntry struct {
	Type    string      `json:"type"`
	Name    string      `json:"name"`
	T       float64     `json:"t"`
	Dur     float64     `json:"dur"`
	Bytes   float64     `json:"bytes,omitempty"`
	Scripts []ScriptRef `json:"scripts,omitempty"`
}

type ClientTracks struct {
	V       int           `json:"v"`
	Client  string        `json:"client_id"`
	UA      string        `json:"ua"`
	StartMs float64       `json:"start_ms"`
	EndMs   float64       `json:"end_ms"`
	Caps    ClientCaps    `json:"caps"`
	Lag     []LagSample   `json:"lag"`
	Entries []ClientEntry `json:"entries"`
}

var entryTypes = map[string]bool{
	"longtask":             true,
	"long-animation-frame": true,
	"event":                true,
	"measure":              true,
	"resource":             true,
}

func isHex16(s string) bool {
	if len(s) != 16 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n])
}

func noControl(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == 0x2028 || r == 0x2029 {
			return ' '
		}
		return r
	}, s)
}

func inRange(v, max float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 && v <= max
}

type numCheck struct {
	v, max float64
	what   string
}

func firstBad(checks ...numCheck) string {
	for _, c := range checks {
		if !inRange(c.v, c.max) {
			return c.what
		}
	}
	return ""
}

func badEntryNumber(e ClientEntry) string {
	if what := firstBad(
		numCheck{e.T, maxEpochMs, "entries.t"},
		numCheck{e.Dur, maxDurMs, "entries.dur"},
		numCheck{e.Bytes, maxBytesVal, "entries.bytes"},
	); what != "" {
		return what
	}
	for _, sc := range e.Scripts {
		if !inRange(sc.Dur, maxDurMs) {
			return "scripts.dur"
		}
	}
	return ""
}

func (ct ClientTracks) badNumber() string {
	if what := firstBad(
		numCheck{ct.StartMs, maxEpochMs, "start_ms"},
		numCheck{ct.EndMs, maxEpochMs, "end_ms"},
	); what != "" {
		return what
	}
	for _, l := range ct.Lag {
		if what := firstBad(
			numCheck{l.T, maxEpochMs, "lag.t"},
			numCheck{l.Ms, maxDurMs, "lag.ms"},
		); what != "" {
			return what
		}
	}
	for _, e := range ct.Entries {
		if what := badEntryNumber(e); what != "" {
			return what
		}
	}
	return ""
}

func (ct ClientTracks) checkNumbers() error {
	if what := ct.badNumber(); what != "" {
		return fmt.Errorf("%w: %s is not a finite number in range", ErrInvalid, what)
	}
	return nil
}

func (ct ClientTracks) validate() error {
	if ct.V != 1 {
		return fmt.Errorf("%w: v must be 1", ErrInvalid)
	}
	if !isHex16(ct.Client) {
		return fmt.Errorf("%w: client_id must be 16 hex characters", ErrInvalid)
	}
	if len(ct.Entries) > MaxEntries {
		return fmt.Errorf("%w: more than %d entries", ErrTooLarge, MaxEntries)
	}
	if len(ct.Lag) > MaxLag {
		return fmt.Errorf("%w: more than %d lag samples", ErrTooLarge, MaxLag)
	}
	return ct.checkNumbers()
}

func cleanEntry(e ClientEntry) ClientEntry {
	e.Name = clip(noControl(e.Name), maxNameChars)
	if len(e.Scripts) > 20 {
		e.Scripts = e.Scripts[:20]
	}
	for i := range e.Scripts {
		e.Scripts[i].Src = clip(e.Scripts[i].Src, maxNameChars)
		e.Scripts[i].Fn = clip(e.Scripts[i].Fn, maxNameChars)
	}
	return e
}

func (ct ClientTracks) sanitize() (ClientTracks, error) {
	if err := ct.validate(); err != nil {
		return ct, err
	}
	out := ct
	out.UA = clip(noControl(ct.UA), maxUAChars)
	out.Lag = make([]LagSample, 0, len(ct.Lag))
	for _, l := range ct.Lag {
		if l.Ms >= minLagMs {
			out.Lag = append(out.Lag, l)
		}
	}
	out.Entries = make([]ClientEntry, 0, len(ct.Entries))
	for _, e := range ct.Entries {
		if entryTypes[e.Type] {
			out.Entries = append(out.Entries, cleanEntry(e))
		}
	}
	return out, nil
}

func urlPath(name string) string {
	s := name
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
		if j := strings.IndexByte(s, '/'); j >= 0 {
			s = s[j:]
		} else {
			s = "/"
		}
	}
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	return s
}
