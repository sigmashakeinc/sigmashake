package chatbridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/sigmashakeinc/ssg-go/internal/agentthreads"
)

type MirrorPatch struct {
	Enabled   *bool   `json:"enabled"`
	ChannelID *string `json:"channel_id"`
	Host      *string `json:"host"`
	Commands  *string `json:"commands"`
}

func (p MirrorPatch) Empty() bool {
	return p.Enabled == nil && p.ChannelID == nil && p.Host == nil && p.Commands == nil
}

var snowflakeRe = lazyRe(`^[0-9]{5,25}$`)

func (p MirrorPatch) Validate() error {
	if p.Empty() {
		return errors.New("set at least one of enabled, channel_id, host, commands")
	}
	if c := p.ChannelID; c != nil && *c != "" && !snowflakeRe().MatchString(*c) {
		return errors.New("channel_id must be a Discord channel id (digits only)")
	}
	if h := p.Host; h != nil {
		if len([]rune(*h)) > maxHostRunes || strings.IndexFunc(*h, unicode.IsControl) >= 0 {
			return fmt.Errorf("host must have at most %d characters and no control character", maxHostRunes)
		}
	}
	if c := p.Commands; c != nil {
		switch strings.ToLower(strings.TrimSpace(*c)) {
		case CommandsAll, CommandsAddressed, CommandsOff:
		default:
			return errors.New("commands must be all, addressed, or off")
		}
	}
	return nil
}

func SaveMirror(path string, p MirrorPatch) error {
	if err := p.Validate(); err != nil {
		return err
	}
	return agentthreads.UpdateConfigFile(path, p.mergeInto)
}

func mirrorPut(m map[string]json.RawMessage, key string, v any) {
	b, _ := json.Marshal(v)
	m[key] = b
}

func (p MirrorPatch) mergeInto(top map[string]json.RawMessage) error {
	disc := map[string]json.RawMessage{}
	if blob, ok := top["discord"]; ok {
		if err := json.Unmarshal(blob, &disc); err != nil {
			return fmt.Errorf(`"discord" is not an object: %w`, err)
		}
	}
	if p.Enabled != nil {
		mirrorPut(disc, "mirror", *p.Enabled)
		if *p.Enabled {
			mirrorPut(top, "enabled", true)
		}
	}
	if p.ChannelID != nil {
		mirrorPut(disc, "mirror_channel_id", *p.ChannelID)
	}
	if p.Commands != nil {
		mirrorPut(disc, "commands", strings.ToLower(strings.TrimSpace(*p.Commands)))
	}
	if p.Host != nil {
		mirrorPut(top, "host", strings.TrimSpace(*p.Host))
	}
	mirrorPut(top, "discord", disc)
	return nil
}

func (c Config) HostLabel() string { return c.hostLabel() }

func (c Config) MirrorChannel() string { return c.mirrorChannel() }

func (c Config) CommandsMode() string {
	m, _ := c.commandsMode()
	return m
}
