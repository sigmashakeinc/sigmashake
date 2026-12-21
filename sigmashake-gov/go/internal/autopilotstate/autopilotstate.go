package autopilotstate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const LedgerMaxBytes = 1_000_000

type TrustTier string

const (
	TrustOff             TrustTier = "off"
	TrustCertified       TrustTier = "certified"
	TrustCertifiedSigned TrustTier = "certified-signed"
	TrustOfficialOnly    TrustTier = "official-only"
)

type ActionType string

const (
	ActionHubUpdateCheck   ActionType = "hub-update-check"
	ActionHubUpdateApply   ActionType = "hub-update-apply"
	ActionHubUpdateSkip    ActionType = "hub-update-skip"
	ActionInsightsScan     ActionType = "insights-scan"
	ActionRuleAutogen      ActionType = "rule-autogen"
	ActionSleepModeEnable  ActionType = "sleep-mode-enable"
	ActionSleepModeDisable ActionType = "sleep-mode-disable"
	ActionSleepRuleAutogen ActionType = "sleep-rule-autogen"
	ActionPause            ActionType = "pause"
	ActionResume           ActionType = "resume"
	ActionRollback         ActionType = "rollback"
)

type Action struct {
	Ts          int64          `json:"ts"`
	Type        ActionType     `json:"type"`
	RulesetID   string         `json:"rulesetId,omitempty"`
	FromVersion *int64         `json:"fromVersion,omitempty"`
	ToVersion   *int64         `json:"toVersion,omitempty"`
	TrustTier   TrustTier      `json:"trustTier,omitempty"`
	Reason      string         `json:"reason,omitempty"`
	Details     map[string]any `json:"details,omitempty"`
}

type State struct {
	Paused       bool   `json:"paused"`
	PausedAt     *int64 `json:"pausedAt,omitempty"`
	PausedReason string `json:"pausedReason,omitempty"`
}

type TrustCheckInput struct {
	Certified   bool
	Signed      bool
	OfficialKey bool
}

func MeetsTrust(tier TrustTier, input TrustCheckInput) bool {
	switch tier {
	case TrustOff:
		return false
	case TrustCertified:
		return input.Certified
	case TrustCertifiedSigned:
		return input.Certified && input.Signed
	case TrustOfficialOnly:
		return input.OfficialKey
	default:
		return false
	}
}

func LedgerPath() string { return config.Path("autopilot-ledger.jsonl") }

func StatePath() string { return config.Path("autopilot-state.json") }

func ensureParent(path string) {
	dir := filepath.Dir(path)
	if _, err := os.Stat(dir); err != nil {
		_ = os.MkdirAll(dir, 0o755)
	}
}

func rotateIfOversized(path string) {
	st, err := os.Stat(path)
	if err != nil {
		return
	}
	if st.Size() > LedgerMaxBytes {
		_ = os.Rename(path, path+".1")
	}
}

func LogAction(action Action) {
	path := LedgerPath()
	ensureParent(path)
	rotateIfOversized(path)

	b, err := json.Marshal(action)
	if err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

func ReadLedger(limit int) []Action {
	if limit <= 0 {
		limit = 100
	}
	raw, err := os.ReadFile(LedgerPath())
	if err != nil {
		return []Action{}
	}

	actions := make([]Action, 0)
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		a, ok := parseLedgerLine(trimmed)
		if !ok {
			continue
		}
		actions = append(actions, a)
	}

	for i, j := 0, len(actions)-1; i < j; i, j = i+1, j-1 {
		actions[i], actions[j] = actions[j], actions[i]
	}

	if len(actions) > limit {
		actions = actions[:limit]
	}
	return actions
}

func parseLedgerLine(trimmed string) (a Action, ok bool) {
	var generic map[string]any
	if err := json.Unmarshal([]byte(trimmed), &generic); err != nil {
		return Action{}, false
	}
	if _, ok := generic["ts"].(float64); !ok {
		return Action{}, false
	}
	if _, ok := generic["type"].(string); !ok {
		return Action{}, false
	}
	if err := json.Unmarshal([]byte(trimmed), &a); err != nil {
		return Action{}, false
	}
	return a, true
}

func ReadState() State {
	raw, err := os.ReadFile(StatePath())
	if err != nil {
		return State{Paused: false}
	}
	var generic map[string]any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return State{Paused: false}
	}
	pausedVal, ok := generic["paused"]
	if !ok {
		return State{Paused: false}
	}
	pausedBool, ok := pausedVal.(bool)
	if !ok {
		return State{Paused: false}
	}
	var s State
	if err := json.Unmarshal(raw, &s); err != nil {
		return State{Paused: false}
	}
	s.Paused = pausedBool
	return s
}

func WriteState(state State) {
	path := StatePath()
	ensureParent(path)
	b, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(path, append(b, '\n'), 0o644)
}
