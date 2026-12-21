package agentthreads

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const EnvSwitch = "SSG_AGENT_THREADS"

const ConfigKey = "agent_threads"

//goperf:ignore GP001 wire key order
type Settings struct {
	Enabled               bool     `json:"enabled"`
	DryRun                bool     `json:"dry_run"`
	ChannelName           string   `json:"channel_name"`
	ChannelID             string   `json:"channel_id"`
	GuildID               string   `json:"guild_id"`
	Host                  string   `json:"host"`
	SharedSources         bool     `json:"shared_sources"`
	PollSeconds           int      `json:"poll_seconds"`
	PostIntervalSeconds   int      `json:"post_interval_seconds"`
	CreateIntervalSeconds int      `json:"create_interval_seconds"`
	LookbackHours         int      `json:"lookback_hours"`
	PromptChars           int      `json:"prompt_chars"`
	SessionAgents         []string `json:"session_agents"`
}

const (
	DefaultChannelName   = "sigma-ssg"
	DefaultPoll          = 10 * time.Second
	DefaultPostInterval  = 30 * time.Second
	DefaultCreateGap     = 10 * time.Second
	DefaultLookback      = 6 * time.Hour
	DefaultPromptChars   = 1500
	maxPromptChars       = 1500
	minPostIntervalFloor = 5 * time.Second
	MaxPoll              = 10 * time.Minute
)

func (s Settings) Normalize() Settings {
	if strings.TrimSpace(s.ChannelName) == "" {
		s.ChannelName = DefaultChannelName
	}
	s.ChannelName = strings.TrimPrefix(strings.TrimSpace(s.ChannelName), "#")
	if s.PollSeconds <= 0 {
		s.PollSeconds = int(DefaultPoll / time.Second)
	}
	if s.PollSeconds > int(MaxPoll/time.Second) {
		s.PollSeconds = int(MaxPoll / time.Second)
	}
	if s.PostIntervalSeconds <= 0 {
		s.PostIntervalSeconds = int(DefaultPostInterval / time.Second)
	}
	if time.Duration(s.PostIntervalSeconds)*time.Second < minPostIntervalFloor {
		s.PostIntervalSeconds = int(minPostIntervalFloor / time.Second)
	}
	if s.CreateIntervalSeconds <= 0 {
		s.CreateIntervalSeconds = int(DefaultCreateGap / time.Second)
	}
	if s.LookbackHours <= 0 {
		s.LookbackHours = int(DefaultLookback / time.Hour)
	}
	if s.PromptChars <= 0 || s.PromptChars > maxPromptChars {
		s.PromptChars = DefaultPromptChars
	}
	s.SessionAgents = normalizeAgents(s.SessionAgents)
	return s
}

const DefaultSessionAgent = "claude"

func normalizeAgents(in []string) []string {
	if out := dedupeAgents(in); len(out) > 0 {
		return out
	}
	return []string{DefaultSessionAgent}
}

func cleanAgentName(raw string) string { return strings.ToLower(strings.TrimSpace(raw)) }

func dedupeAgents(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, raw := range in {
		if a := cleanAgentName(raw); a != "" && !seen[a] {
			seen[a] = true
			out = append(out, a)
		}
	}
	return out
}

func (s Settings) Poll() time.Duration { return time.Duration(s.PollSeconds) * time.Second }

func (s Settings) PostInterval() time.Duration {
	return time.Duration(s.PostIntervalSeconds) * time.Second
}

func (s Settings) CreateGap() time.Duration {
	return time.Duration(s.CreateIntervalSeconds) * time.Second
}

func (s Settings) Lookback() time.Duration { return time.Duration(s.LookbackHours) * time.Hour }

func LoadSettings(path string) (Settings, error) {
	var s Settings
	raw, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return Settings{}.Normalize(), err
	default:
		var top map[string]json.RawMessage
		if err := json.Unmarshal(raw, &top); err != nil {
			return Settings{}.Normalize(), err
		}
		if blob, ok := top[ConfigKey]; ok {
			if err := json.Unmarshal(blob, &s); err != nil {
				return Settings{}.Normalize(), err
			}
		}
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv(EnvSwitch))) {
	case "1", "on", "true", "yes":
		s.Enabled = true
	case "dry-run", "dryrun":
		s.Enabled, s.DryRun = true, true
	case "0", "off", "false", "no":
		s.Enabled = false
	}
	return s.Normalize(), nil
}

type SettingsPatch struct {
	Enabled       *bool    `json:"enabled,omitempty"`
	DryRun        *bool    `json:"dry_run,omitempty"`
	SharedSources *bool    `json:"shared_sources,omitempty"`
	SessionAgents []string `json:"session_agents,omitempty"`
}

func (p SettingsPatch) Empty() bool {
	return p.Enabled == nil && p.DryRun == nil && p.SharedSources == nil && p.SessionAgents == nil
}

const MaxSessionAgents = 12

func ValidateSessionAgents(in, known []string) ([]string, error) {
	switch {
	case len(in) == 0:
		return nil, errors.New("session_agents needs at least one agent")
	case len(in) > MaxSessionAgents:
		return nil, fmt.Errorf("session_agents has %d names; the limit is %d", len(in), MaxSessionAgents)
	}
	for _, raw := range in {
		name := cleanAgentName(raw)
		if name == "" {
			return nil, errors.New("session_agents must not have an empty name")
		}
		if !slices.Contains(known, name) {
			return nil, fmt.Errorf("session_agents: unknown agent %q (known: %s)", raw, strings.Join(known, ", "))
		}
	}
	return dedupeAgents(in), nil
}

func (p *SettingsPatch) Validate(known []string) error {
	if p.SessionAgents == nil {
		return nil
	}
	list, err := ValidateSessionAgents(p.SessionAgents, known)
	if err != nil {
		return err
	}
	p.SessionAgents = list
	return nil
}

func EnvOverride() string { return strings.TrimSpace(os.Getenv(EnvSwitch)) }

func SaveSettings(path string, p SettingsPatch) error {
	if p.Empty() {
		return errors.New("agent_threads: no setting to change")
	}
	return UpdateConfigFile(path, func(top map[string]json.RawMessage) error {
		obj := map[string]json.RawMessage{}
		if blob, ok := top[ConfigKey]; ok {
			if err := json.Unmarshal(blob, &obj); err != nil {
				return fmt.Errorf("agent_threads: %q is not an object: %w", ConfigKey, err)
			}
		}
		p.mergeInto(obj)
		blob, _ := json.Marshal(obj)
		top[ConfigKey] = blob
		return nil
	})
}

func UpdateConfigFile(path string, fn func(top map[string]json.RawMessage) error) error {
	top, mode, err := readConfigFile(path)
	if err != nil {
		return err
	}
	if err := fn(top); err != nil {
		return err
	}
	if mode&0o077 != 0 && holdsToken(top) {
		mode = 0o600
	}
	out, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return err
	}
	return writeConfigFile(path, append(out, '\n'), mode)
}

func (p SettingsPatch) mergeInto(obj map[string]json.RawMessage) {
	set := func(key string, v any) {
		obj[key], _ = json.Marshal(v)
	}
	for key, v := range map[string]*bool{"enabled": p.Enabled, "dry_run": p.DryRun, "shared_sources": p.SharedSources} {
		if v != nil {
			set(key, *v)
		}
	}
	if p.SessionAgents != nil {
		set("session_agents", p.SessionAgents)
	}
}

func readConfigFile(path string) (map[string]json.RawMessage, os.FileMode, error) {
	top := map[string]json.RawMessage{}
	mode := os.FileMode(0o600)
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return top, mode, nil
	}
	if err != nil {
		return nil, 0, err
	}
	if st, serr := os.Stat(path); serr == nil {
		mode = st.Mode().Perm()
	}
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, 0, fmt.Errorf("config is not valid JSON: %w", err)
	}
	return top, mode, nil
}

var configHardenFn = config.HardenFileACL

func writeConfigFile(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_ = tmp.Chmod(mode)
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(name)
		return errors.Join(werr, cerr)
	}
	if err := configHardenFn(name); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("config: cannot make the new file owner-only: %w", config.ErrWithoutPath(err))
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

func holdsToken(top map[string]json.RawMessage) bool {
	for _, section := range []string{"discord", "slack"} {
		var obj map[string]json.RawMessage
		if json.Unmarshal(top[section], &obj) != nil {
			continue
		}
		for _, key := range []string{"bot_token", "app_token"} {
			var v string
			if json.Unmarshal(obj[key], &v) == nil && v != "" {
				return true
			}
		}
	}
	return false
}
