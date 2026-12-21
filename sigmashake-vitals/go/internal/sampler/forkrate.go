package sampler

import (
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel"
)

const (
	forkWarnEnv   = "SIGMASHAKE_VITALS_FORK_WARN"
	forkStormEnv  = "SIGMASHAKE_VITALS_FORK_STORM"
	forkWindowEnv = "SIGMASHAKE_VITALS_FORK_WINDOW_SEC"

	defaultForkWarn   = 800.0
	defaultForkStorm  = 2000.0
	defaultForkWindow = 60 * time.Second

	forkMaxGap = 5 * time.Minute

	forkRingCap = 4096

	forkMinSamples = 10

	forkLowPercentile = 0.10
)

func (s *Sampler) sampleForkRate(now time.Time, statBytes []byte, statErr error) (float64, vmodel.ForkBand) {
	if s.forkBander == nil {
		s.forkBander = newForkBander()
	}

	if statErr != nil {
		return 0, s.forkBander.Observe(now, 0)
	}

	curr, ok := parseProcesses(statBytes)
	if !ok {
		return 0, s.forkBander.Observe(now, 0)
	}

	if !s.prevForksValid {
		s.prevForks = curr
		s.prevForksTime = now
		s.prevForksValid = true
		return 0, s.forkBander.Observe(now, 0)
	}

	dt := now.Sub(s.prevForksTime)
	if dt > forkMaxGap {
		s.prevForks = curr
		s.prevForksTime = now
		s.forkBander.reset()
		return 0, s.forkBander.Observe(now, 0)
	}
	if dt <= 0 {
		return 0, s.forkBander.Observe(now, 0)
	}
	if curr < s.prevForks {
		s.prevForks = curr
		s.prevForksTime = now
		s.forkBander.reset()
		return 0, s.forkBander.Observe(now, 0)
	}

	rate := float64(curr-s.prevForks) / dt.Seconds()
	s.prevForks = curr
	s.prevForksTime = now
	return rate, s.forkBander.Observe(now, rate)
}

func parseProcesses(data []byte) (uint64, bool) {
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "processes") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return 0, false
		}
		v, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			return 0, false
		}
		return v, true
	}
	return 0, false
}

type forkSample struct {
	t    time.Time
	rate float64
}

type forkBander struct {
	warn   float64
	storm  float64
	window time.Duration
	ring   []forkSample
}

func newForkBander() *forkBander {
	warn := readEnvFloat(forkWarnEnv, defaultForkWarn)
	storm := readEnvFloat(forkStormEnv, defaultForkStorm)
	window := readEnvDuration(forkWindowEnv, defaultForkWindow)
	if storm <= warn {
		warn, storm = defaultForkWarn, defaultForkStorm
	}
	return &forkBander{warn: warn, storm: storm, window: window}
}

func readEnvFloat(key string, def float64) float64 {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f <= 0 {
		return def
	}
	return f
}

func readEnvDuration(key string, def time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	secs, err := strconv.ParseFloat(v, 64)
	if err != nil || secs <= 0 {
		return def
	}
	return time.Duration(secs * float64(time.Second))
}

func (b *forkBander) reset() {
	b.ring = b.ring[:0]
}

func (b *forkBander) Observe(t time.Time, rate float64) vmodel.ForkBand {
	b.ring = append(b.ring, forkSample{t: t, rate: rate})
	if len(b.ring) > forkRingCap {
		b.ring = b.ring[len(b.ring)-forkRingCap:]
	}

	cutoff := t.Add(-b.window)
	i := 0
	for i < len(b.ring) && b.ring[i].t.Before(cutoff) {
		i++
	}
	if i > 1 {
		b.ring = b.ring[i-1:]
	}

	if len(b.ring) == 0 {
		return vmodel.ForkOK
	}

	span := b.ring[len(b.ring)-1].t.Sub(b.ring[0].t)
	if span < b.window || len(b.ring) < forkMinSamples {
		return vmodel.ForkOK
	}

	p10 := b.percentileRate(forkLowPercentile)
	switch {
	case p10 >= b.storm:
		return vmodel.ForkStorm
	case p10 >= b.warn:
		return vmodel.ForkWatch
	default:
		return vmodel.ForkOK
	}
}

func (b *forkBander) percentileRate(p float64) float64 {
	n := len(b.ring)
	rates := make([]float64, n)
	for idx, sm := range b.ring {
		rates[idx] = sm.rate
	}
	sort.Float64s(rates)
	rank := int(p * float64(n-1))
	if rank < 0 {
		rank = 0
	}
	if rank > n-1 {
		rank = n - 1
	}
	return rates[rank]
}
