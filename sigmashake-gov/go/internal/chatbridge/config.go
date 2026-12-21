package chatbridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const (
	EnvDiscordToken     = "SSG_CHAT_DISCORD_TOKEN"
	EnvSlackAppToken    = "SSG_CHAT_SLACK_APP_TOKEN"
	EnvSlackBotToken    = "SSG_CHAT_SLACK_BOT_TOKEN"
	EnvNotifyNeedsInput = "SSG_CHAT_NOTIFY_NEEDS_INPUT"
	EnvUsageBoard       = "SSG_CHAT_USAGE_BOARD"
	configFileName      = "config.json"
	sessionsFileName    = "sessions.json"
	chatbridgeDirName   = "chatbridge"
	usageBoardFileName  = "usage-board.json"
)

type DiscordConfig struct {
	BotToken         string   `json:"bot_token"`
	ChannelIDs       []string `json:"channel_ids"`
	Mirror           bool     `json:"mirror"`
	MirrorChannelID  string   `json:"mirror_channel_id"`
	Commands         string   `json:"commands"`
	MirrorMinPostSec int      `json:"mirror_min_post_sec"`
}

type SlackConfig struct {
	AppToken   string   `json:"app_token"`
	BotToken   string   `json:"bot_token"`
	ChannelIDs []string `json:"channel_ids"`
}

type AllowedUsers struct {
	Discord []string `json:"discord"`
	Slack   []string `json:"slack"`
}

type Config struct {
	Enabled          bool              `json:"enabled"`
	Discord          DiscordConfig     `json:"discord"`
	Slack            SlackConfig       `json:"slack"`
	AllowedUsers     AllowedUsers      `json:"allowed_users"`
	Projects         map[string]string `json:"projects"`
	DefaultAgent     string            `json:"default_agent"`
	DefaultProject   string            `json:"default_project"`
	NotifyNeedsInput *bool             `json:"notify_needs_input,omitempty"`
	UsageBoard       *bool             `json:"usage_board,omitempty"`
	Host             string            `json:"host"`
}

func ConfigPath() string { return filepath.Join(config.Dir(), chatbridgeDirName, configFileName) }

func StatePath() string { return filepath.Join(config.Dir(), chatbridgeDirName, sessionsFileName) }

func UsageBoardStatePath() string {
	return filepath.Join(config.Dir(), chatbridgeDirName, usageBoardFileName)
}

func LoadConfig(path string) (Config, error) {
	if path == "" {
		path = ConfigPath()
	}
	var cfg Config
	st, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return Config{}, err
	default:
		if err := loadConfigFile(path, st, &cfg); err != nil {
			return Config{}, err
		}
	}
	applyEnvTokens(&cfg)
	return cfg, nil
}

func loadConfigFile(path string, st os.FileInfo, cfg *Config) error {
	if runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("chatbridge config %s is accessible by group/others (mode %04o); chmod 600 it", path, st.Mode().Perm())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, cfg); err != nil {
		return fmt.Errorf("chatbridge config %s: %w", path, err)
	}
	return nil
}

func applyEnvTokens(cfg *Config) {
	if v := os.Getenv(EnvDiscordToken); v != "" {
		cfg.Discord.BotToken = v
	}
	if v := os.Getenv(EnvSlackAppToken); v != "" {
		cfg.Slack.AppToken = v
	}
	if v := os.Getenv(EnvSlackBotToken); v != "" {
		cfg.Slack.BotToken = v
	}
}

func (c Config) notifyNeedsInput() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(EnvNotifyNeedsInput))) {
	case "0", "false", "off", "no":
		return false
	case "1", "true", "on", "yes":
		return c.Discord.BotToken != "" && len(c.Discord.ChannelIDs) > 0
	}
	if c.NotifyNeedsInput != nil {
		return *c.NotifyNeedsInput
	}
	return c.Enabled && c.Discord.BotToken != "" && len(c.Discord.ChannelIDs) > 0
}

func (c Config) UsageBoardOn() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(EnvUsageBoard))) {
	case "0", "false", "off", "no":
		return false
	case "1", "true", "on", "yes":
		return true
	}
	if c.UsageBoard != nil {
		return *c.UsageBoard
	}
	return true
}

func redactToken(s string) string {
	if s == "" {
		return ""
	}
	return "set"
}

func (c Config) Redacted() Config {
	out := c
	out.Discord.BotToken = redactToken(c.Discord.BotToken)
	out.Slack.AppToken = redactToken(c.Slack.AppToken)
	out.Slack.BotToken = redactToken(c.Slack.BotToken)
	out.Discord.ChannelIDs = append([]string(nil), c.Discord.ChannelIDs...)
	out.Slack.ChannelIDs = append([]string(nil), c.Slack.ChannelIDs...)
	out.AllowedUsers.Discord = append([]string(nil), c.AllowedUsers.Discord...)
	out.AllowedUsers.Slack = append([]string(nil), c.AllowedUsers.Slack...)
	out.Projects = make(map[string]string, len(c.Projects))
	for k, v := range c.Projects {
		out.Projects[k] = v
	}
	return out
}

func (c Config) Secrets() []string {
	return []string{c.Discord.BotToken, c.Slack.AppToken, c.Slack.BotToken}
}

func contains(list []string, s string) bool {
	if s == "" {
		return false
	}
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func (c Config) channelAllowed(provider, id string) bool {
	switch provider {
	case "discord":
		return contains(c.Discord.ChannelIDs, id)
	case "slack":
		return contains(c.Slack.ChannelIDs, id)
	}
	return false
}

func (c Config) userAllowed(provider, id string) bool {
	switch provider {
	case "discord":
		return contains(c.AllowedUsers.Discord, id)
	case "slack":
		return contains(c.AllowedUsers.Slack, id)
	}
	return false
}
