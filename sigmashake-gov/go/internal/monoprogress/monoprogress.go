package monoprogress

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/agentkit"
	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const (
	SchemaVersion    = 1
	StaleAfterSecond = 1800
	MaxGoalRunes     = 160
	MaxNoteRunes     = 200
	MaxIDRunes       = 64
	MaxLineBytes     = 4096
	DirPrefix        = "mono-run-"
	ProgressFile     = "progress.jsonl"
	FollowupsFile    = "followups.md"
)

const (
	VerdictPass    = "pass"
	VerdictFail    = "fail"
	VerdictBlocked = "blocked"
	VerdictRunning = "running"
)

var RunIDRegexp = regexp.MustCompile(`^run-[0-9]{8}T[0-9]{4}-[0-9a-f]{6}$`)

type Phase = agentkit.Phase

var DefaultPhases = catalogPhases()

func catalogPhases() []Phase {
	cat, err := agentkit.Catalog()
	if err != nil {
		return nil
	}
	return cat.Phases()
}

func PhaseIndex(id string) int {
	for i, p := range DefaultPhases {
		if p.ID == id {
			return i
		}
	}
	return -1
}

func ValidVerdict(v string) bool {
	switch v {
	case "", VerdictPass, VerdictFail, VerdictBlocked, VerdictRunning:
		return true
	}
	return false
}

type Event struct {
	V                 int    `json:"v"`
	TS                string `json:"ts"`
	RunID             string `json:"runId"`
	Phase             string `json:"phase"`
	Gate              string `json:"gate,omitempty"`
	Verdict           string `json:"verdict,omitempty"`
	Goal              string `json:"goal,omitempty"`
	Note              string `json:"note,omitempty"`
	Done              bool   `json:"done"`
	TerminalSessionID string `json:"terminalSessionId"`
	AgentSessionID    string `json:"agentSessionId"`
	Cwd               string `json:"cwd"`
	Host              string `json:"host"`
}

func Truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func RunDir(runID string) string {
	return config.Path(DirPrefix + runID)
}

func Append(runID string, ev Event) error {
	if err := checkEvent(runID, ev); err != nil {
		return err
	}
	normalizeEvent(runID, &ev)
	line, err := marshalLine(ev)
	if err != nil {
		return err
	}
	return appendLine(runID, line)
}

func checkEvent(runID string, ev Event) error {
	if !RunIDRegexp.MatchString(runID) {
		return fmt.Errorf("run id %q must match %s", runID, RunIDRegexp)
	}
	if PhaseIndex(ev.Phase) < 0 {
		return fmt.Errorf("phase %q is not a /mono phase", ev.Phase)
	}
	if !ValidVerdict(ev.Verdict) {
		return fmt.Errorf("verdict %q must be pass, fail, blocked, or running", ev.Verdict)
	}
	return nil
}

func normalizeEvent(runID string, ev *Event) {
	ev.V = SchemaVersion
	ev.RunID = runID
	if ev.TS == "" {
		ev.TS = time.Now().UTC().Format(time.RFC3339)
	}
	ev.Gate = Truncate(ev.Gate, MaxIDRunes)
	ev.Goal = Truncate(ev.Goal, MaxGoalRunes)
	ev.Note = Truncate(ev.Note, MaxNoteRunes)
	ev.TerminalSessionID = Truncate(ev.TerminalSessionID, MaxIDRunes)
	ev.AgentSessionID = Truncate(ev.AgentSessionID, MaxIDRunes)
	ev.Host = Truncate(ev.Host, MaxIDRunes)
}

func marshalLine(ev Event) ([]byte, error) {
	line, err := json.Marshal(ev)
	if err == nil && len(line) >= MaxLineBytes {
		ev.Cwd = ""
		line, err = json.Marshal(ev)
	}
	if err == nil && len(line) >= MaxLineBytes {
		err = errors.New("progress line is longer than 4 KB")
	}
	return line, err
}

func appendLine(runID string, line []byte) error {
	dir := RunDir(runID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, ProgressFile), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(append(line, '\n'))
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}
