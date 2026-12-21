package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	claudeStateMaxStdin    = 256 << 10
	claudeStatePostTimeout = 2 * time.Second
	claudeStateMaxText     = 300
	claudeStateMaxTasks    = 1024
)

func newHookClaudeStateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "claude-state",
		Short: "Claude Code state mod hook — report hook state to ssg serve (always exits 0, prints nothing)",
		Run: func(_ *cobra.Command, _ []string) {
			runHookClaudeState(os.Stdin)
			osExit(0)
		},
	}
}

type claudeStateEvent struct {
	Event            string   `json:"event"`
	SessionID        string   `json:"session_id"`
	Pane             string   `json:"pane"`
	Slot             string   `json:"slot,omitempty"`
	Source           string   `json:"source,omitempty"`
	Reason           string   `json:"reason,omitempty"`
	Error            string   `json:"error,omitempty"`
	ErrorText        string   `json:"error_text,omitempty"`
	LimitKind        string   `json:"limit_kind,omitempty"`
	BgCount          *int     `json:"bg_count,omitempty"`
	BgKinds          []string `json:"bg_kinds,omitempty"`
	BgUnknown        bool     `json:"bg_unknown,omitempty"`
	CronCount        *int     `json:"cron_count,omitempty"`
	AgentID          string   `json:"agent_id,omitempty"`
	AgentType        string   `json:"agent_type,omitempty"`
	NotificationType string   `json:"notification_type,omitempty"`
	TsMs             int64    `json:"ts_ms"`
}

var claudeStateInit = time.Now()

var claudeStateStartFn = func() time.Time { return claudeStateStartedAt(time.Now()) }

func claudeStateStartedAt(now time.Time) time.Time {
	if t, ok := claudeStateProcStart(now); ok && believeClaudeStateProcStart(t, now) {
		return t
	}
	if !claudeStateInit.After(now) {
		return claudeStateInit
	}
	return now
}

func believeClaudeStateProcStart(t, now time.Time) bool {
	return !t.After(now) && now.Sub(t) <= 10*time.Minute
}

func claudeStateOff() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SSG_CLAUDE_STATE_MOD"))) {
	case "0", "false", "off", "no":
		return true
	}
	return false
}

func runHookClaudeState(stdin io.Reader) {
	started := claudeStateStartFn()
	if claudeStateOff() {
		return
	}
	pane := strings.TrimSpace(os.Getenv(terminal.EnvTerminalSessionID))
	key := strings.TrimSpace(os.Getenv(terminal.EnvTerminalHookKey))
	if pane == "" || key == "" {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(stdin, claudeStateMaxStdin))
	if err != nil || len(raw) == 0 {
		return
	}
	ev, ok := buildClaudeStateEvent(raw, pane, os.Getenv("CLAUDE_CONFIG_DIR"), started)
	if !ok {
		return
	}
	body, err := json.Marshal(ev)
	if err != nil {
		return
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/api/terminal/claude-state", lifecycleServePort())
	lifecyclePostJSONHeaders(url, body, map[string]string{terminal.ClaudeHookKeyHeader: key}, claudeStatePostTimeout)
}

func claudeStateLeadingFields(raw []byte) map[string]json.RawMessage {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	out := map[string]json.RawMessage{}
	for dec.More() {
		kt, err := dec.Token()
		key, isKey := kt.(string)
		if err != nil || !isKey {
			break
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			break
		}
		out[key] = v
	}
	return out
}

func buildClaudeStateEvent(raw []byte, pane, configDir string, ts time.Time) (claudeStateEvent, bool) {
	in, cut, ok := claudeStateParseFields(raw)
	if !ok {
		return claudeStateEvent{}, false
	}
	ev := claudeStateEvent{
		Event:     claudeStateField(in, "hook_event_name"),
		SessionID: claudeStateField(in, "session_id"),
		Pane:      pane,
		TsMs:      ts.UnixMilli(),
	}
	if ev.Event == "" || ev.SessionID == "" {
		return claudeStateEvent{}, false
	}
	if configDir != "" {
		ev.Slot = filepath.Base(filepath.Clean(configDir))
	}
	claudeStateApplyEventFields(&ev, in, cut)
	claudeStateApplyCronCount(&ev, in, cut)
	return ev, true
}

func claudeStateParseFields(raw []byte) (in map[string]json.RawMessage, cut, ok bool) {
	if err := json.Unmarshal(raw, &in); err != nil {
		if len(raw) < claudeStateMaxStdin {
			return nil, false, false
		}
		if in = claudeStateLeadingFields(raw); in == nil {
			return nil, false, false
		}
		cut = true
	}
	return in, cut, true
}

func claudeStateField(in map[string]json.RawMessage, k string) string {
	var s string
	if v, ok := in[k]; ok {
		_ = json.Unmarshal(v, &s)
	}
	return s
}

func claudeStateApplyEventFields(ev *claudeStateEvent, in map[string]json.RawMessage, cut bool) {
	switch ev.Event {
	case "SessionStart":
		ev.Source = claudeStateField(in, "source")
	case "SessionEnd":
		ev.Reason = claudeStateField(in, "reason")
	case "StopFailure":
		ev.Error = claudeStateField(in, "error")
		if ev.Error == "rate_limit" {
			ev.ErrorText = clipClaudeStateText(terminal.RedactClaudeHookText(claudeStateField(in, "error_details")), claudeStateMaxText)
			ev.LimitKind = terminal.ClaudeLimitKind(claudeStateField(in, "last_assistant_message"))
		}
	case "Stop":
		claudeStateApplyStop(ev, in, cut)
	case "SubagentStart", "SubagentStop":
		ev.AgentID = claudeStateField(in, "agent_id")
		ev.AgentType = claudeStateField(in, "agent_type")
	case "Notification":
		ev.NotificationType = claudeStateField(in, "notification_type")
	}
}

func claudeStateApplyStop(ev *claudeStateEvent, in map[string]json.RawMessage, cut bool) {
	v, ok := in["background_tasks"]
	if !ok {
		if cut {
			ev.BgUnknown = true
		}
		return
	}
	var tasks []map[string]json.RawMessage
	if json.Unmarshal(v, &tasks) != nil {
		return
	}
	n := len(tasks)
	ev.BgCount = &n
	for i, t := range tasks {
		if i >= claudeStateMaxTasks {
			break
		}
		var kind string
		_ = json.Unmarshal(t["type"], &kind)
		if kind != "" {
			ev.BgKinds = append(ev.BgKinds, kind)
		}
	}
}

func claudeStateApplyCronCount(ev *claudeStateEvent, in map[string]json.RawMessage, cut bool) {
	if v, ok := in["session_crons"]; ok {
		var crons []json.RawMessage
		if json.Unmarshal(v, &crons) == nil && crons != nil {
			n := len(crons)
			ev.CronCount = &n
		}
	}
	if cut && ev.CronCount == nil {
		if _, seen := in["session_crons"]; !seen {
			unknown := -1
			ev.CronCount = &unknown
		}
	}
}

func clipClaudeStateText(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n])
}
