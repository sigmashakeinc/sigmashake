package sampler

import (
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	swapRateMinInterval = 100 * time.Millisecond

	swapRateMaxAge = 60 * time.Second
)

func parseVmstatSwap(data []byte) (in, out uint64, ok bool) {
	var gotIn, gotOut bool
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		switch fields[0] {
		case "pswpin":
			v, err := strconv.ParseUint(fields[1], 10, 64)
			if err != nil {
				return 0, 0, false
			}
			in, gotIn = v, true
		case "pswpout":
			v, err := strconv.ParseUint(fields[1], 10, 64)
			if err != nil {
				return 0, 0, false
			}
			out, gotOut = v, true
		}
		if gotIn && gotOut {
			return in, out, true
		}
	}
	return 0, 0, false
}

func swapRates(prevIn, prevOut uint64, prevAt time.Time, curIn, curOut uint64, curAt time.Time) (inPPS, outPPS float64, ok bool) {
	dt := curAt.Sub(prevAt)
	if dt < swapRateMinInterval || dt > swapRateMaxAge {
		return 0, 0, false
	}
	if curIn < prevIn || curOut < prevOut {
		return 0, 0, false
	}
	secs := dt.Seconds()
	return float64(curIn-prevIn) / secs, float64(curOut-prevOut) / secs, true
}

func (s *Sampler) sampleSwapActivity(now time.Time) (inPPS, outPPS float64, known bool) {
	data, err := os.ReadFile(s.procRoot + "/vmstat")
	if err != nil {
		s.prevSwapValid = false
		return 0, 0, false
	}
	curIn, curOut, ok := parseVmstatSwap(data)
	if !ok {
		s.prevSwapValid = false
		return 0, 0, false
	}
	return s.observeSwap(curIn, curOut, now)
}

func (s *Sampler) observeSwap(curIn, curOut uint64, now time.Time) (inPPS, outPPS float64, known bool) {
	if !s.prevSwapValid {
		s.setSwapBaseline(curIn, curOut, now)
		return 0, 0, false
	}
	if now.Sub(s.prevSwapTime) < swapRateMinInterval {
		return 0, 0, false
	}
	inPPS, outPPS, known = swapRates(s.prevSwapIn, s.prevSwapOut, s.prevSwapTime, curIn, curOut, now)
	s.setSwapBaseline(curIn, curOut, now)
	return inPPS, outPPS, known
}

func (s *Sampler) setSwapBaseline(in, out uint64, at time.Time) {
	s.prevSwapIn, s.prevSwapOut, s.prevSwapTime, s.prevSwapValid = in, out, at, true
}
