package run

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/sigmashakeinc/diskd/internal/volume"
)

const (
	PitstopURL       = "http://127.0.0.1:7915/api/stream"
	PitstopTimeout   = 3 * time.Second
	emergencyDivisor = 2
)

func pitstopReason(ctx context.Context, url string, optional bool) string {
	ctx, cancel := context.WithTimeout(ctx, PitstopTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Sprintf("pitstop request error: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if optional && ctx.Err() == nil {
			return ""
		}
		return fmt.Sprintf("pitstop unreachable: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Sprintf("pitstop answered status %d", resp.StatusCode)
	}
	var ans struct {
		Streaming *bool  `json:"streaming"`
		Strength  string `json:"strength"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&ans); err != nil || ans.Streaming == nil {
		return "pitstop answer is not readable"
	}
	switch {
	case *ans.Streaming:
		return "stream is live"
	case ans.Strength != "strong":
		return fmt.Sprintf("off-air signal is not strong (strength=%q)", ans.Strength)
	}
	return ""
}

func PitstopReason(ctx context.Context, url string, optional bool) string {
	return pitstopReason(ctx, url, optional)
}

func (w *worker) livePause(ctx context.Context) string {
	if !w.asked {
		w.asked = true
		w.pause = w.c.pitstop(ctx)
		if w.pause != "" {
			w.logf("diskd: non-urgent pass skipped: %s; the next run tries again", w.pause)
		}
	}
	return w.pause
}

func (w *worker) gateLive(ctx context.Context, below []string) []string {
	if w.c.Force || w.c.DryRun {
		return below
	}
	switch w.rep.Mode {
	case ModeSweep, ModeRoutine:
		if w.livePause(ctx) != "" {
			w.rep.Mode = ModeLiveSkip
		}
	case ModeBelow:
		if w.livePause(ctx) == "" {
			return below
		}
		var urgent []string
		for _, id := range below {
			if u := w.usage[id]; u.Free < volume.Floor(u.Total)/emergencyDivisor {
				urgent = append(urgent, id)
			}
		}
		if len(urgent) == 0 {
			w.rep.Mode = ModeLiveSkip
			return below
		}
		w.logf("diskd: emergency pass runs while not off air: volumes %v are below half of the floor", urgent)
		return urgent
	}
	return below
}
