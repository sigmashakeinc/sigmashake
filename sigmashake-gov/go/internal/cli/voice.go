package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/voicesettings"
	"github.com/spf13/cobra"
)

const (
	voiceDaemonLockRetries    = 3
	voiceDaemonLockRetryDelay = 200 * time.Millisecond
)

func newVoiceCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "voice",
		Short: "Manage the Voice Pilot S2S transport",
		Long: "Enable or disable the Voice Pilot S2S (speech-to-speech) transport.\n" +
			"Both subcommands go through the daemon when one is running (the\n" +
			"authenticated local API), or write the settings file directly when no\n" +
			"daemon is running — never both, and never behind a live daemon's back.",
	}
	cmd.AddCommand(newVoiceEnableCmd())
	cmd.AddCommand(newVoiceDisableCmd())
	return cmd
}

func newVoiceEnableCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "enable",
		Short: "Enable the Voice Pilot S2S transport",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return voiceSetEnabled(true)
		},
	}
}

func newVoiceDisableCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "disable",
		Short: "Disable the Voice Pilot S2S transport",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return voiceSetEnabled(false)
		},
	}
}

func voiceSetEnabled(enabled bool) error {
	store := voicesettings.New()

	var lastLiveErr error
	for attempt := 0; attempt <= voiceDaemonLockRetries; attempt++ {
		release, acquired, err := store.TryDaemonLock()
		if err != nil {
			return fmt.Errorf("ssg voice: probe daemon lock: %w", err)
		}
		if acquired {
			next, err := store.Update(func(cur voicesettings.State) (voicesettings.State, error) {
				cur.Enabled = enabled
				return cur, nil
			})
			release()
			if err != nil {
				return fmt.Errorf("ssg voice: %w", err)
			}
			printVoiceState(next)
			fmt.Println("No daemon running — change takes effect on next daemon start.")
			return nil
		}

		next, liveErr := voiceSetEnabledLive(enabled)
		if liveErr == nil {
			printVoiceState(next)
			return nil
		}
		lastLiveErr = liveErr
		if attempt < voiceDaemonLockRetries {
			time.Sleep(voiceDaemonLockRetryDelay)
		}
	}
	return fmt.Errorf(
		"ssg voice: daemon lock is held but no daemon answered the local API after %d attempts (last error: %v) — refusing to write unguarded",
		voiceDaemonLockRetries+1, lastLiveErr,
	)
}

type voiceSettingsPatch struct {
	Enabled *bool `json:"enabled"`
}

func voiceSetEnabledLive(enabled bool) (voicesettings.State, error) {
	tok := dashReadTokenFile()
	if tok == nil || tok.Token == "" {
		return voicesettings.State{}, fmt.Errorf("dashboard token not found (daemon not running?)")
	}
	token := tok.Token

	body, err := json.Marshal(voiceSettingsPatch{Enabled: &enabled})
	if err != nil {
		return voicesettings.State{}, err
	}

	req, err := http.NewRequest(http.MethodPost, "http://127.0.0.1:7901/api/voice/s2s/settings", bytes.NewReader(body))
	if err != nil {
		return voicesettings.State{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-SigmaShake-Token", token)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return voicesettings.State{}, fmt.Errorf("daemon not reachable: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return voicesettings.State{}, fmt.Errorf("daemon returned HTTP %d", resp.StatusCode)
	}

	var out struct {
		OK       bool                `json:"ok"`
		Settings voicesettings.State `json:"settings"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return voicesettings.State{}, fmt.Errorf("decode settings response: %w", err)
	}
	if !out.OK {
		return voicesettings.State{}, fmt.Errorf("daemon rejected the settings update")
	}
	return out.Settings, nil
}

func printVoiceState(st voicesettings.State) {
	word := "disabled"
	if st.Enabled {
		word = "enabled"
	}
	fmt.Printf("Voice Pilot S2S: %s\n", word)
	fmt.Printf("  endpoint: %s\n", st.Endpoint)
	fmt.Printf("  model:    %s\n", st.Model)
	fmt.Printf("  talkback: %s\n", st.Talkback)
}
