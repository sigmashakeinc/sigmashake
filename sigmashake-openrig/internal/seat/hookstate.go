package seat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

type HookState struct {
	//goperf:ignore GP001 the serialized field order is fixed
	Pane          string `json:"pane"`
	TurnKnown     bool   `json:"turnKnown"`
	Busy          bool   `json:"busy"`
	BgTasks       int    `json:"bgTasks"`
	Crons         int    `json:"crons"`
	CronsKnown    bool   `json:"cronsKnown"`
	LiveSubagents int    `json:"liveSubagents"`
	BusySinceMs   int64  `json:"busySinceMs"`
	LastStopAtMs  int64  `json:"lastStopAtMs"`
	LastEventAtMs int64  `json:"lastEventAtMs"`
}

func (h HookState) QuietFor(now time.Time, d time.Duration) bool {
	if !h.TurnKnown || h.Busy || h.BgTasks > 0 || h.LiveSubagents > 0 || !h.CronsKnown || h.Crons > 0 {
		return false
	}
	if h.LastStopAtMs < h.BusySinceMs {
		return false
	}
	return h.LastEventAtMs > 0 && now.Sub(time.UnixMilli(h.LastEventAtMs)) >= d
}

func (c *Client) HookStates(ctx context.Context) (map[string]HookState, error) {
	status, raw, err := c.do(ctx, orDefault(c.CallTimeout, defaultCallTimeout), http.MethodGet, "/api/terminal/claude-state", nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, httpErr("claude state", status, raw)
	}
	var out struct {
		Enabled bool        `json:"enabled"`
		Panes   []HookState `json:"panes"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("seat: claude state is not valid: %w", err)
	}
	if !out.Enabled {
		return nil, errors.New("seat: serve has the Claude state mod off")
	}
	states := make(map[string]HookState, len(out.Panes))
	for _, p := range out.Panes {
		states[p.Pane] = p
	}
	return states, nil
}
