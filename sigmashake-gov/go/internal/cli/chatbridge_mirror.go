package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"
)

const chatbridgeMirrorPath = "/api/chatbridge/mirror"

type chatbridgeMirrorPatch struct {
	Enabled   *bool   `json:"enabled,omitempty"`
	ChannelID *string `json:"channel_id,omitempty"`
	Host      *string `json:"host,omitempty"`
	Commands  *string `json:"commands,omitempty"`
}

func chatbridgeMirrorSummary(raw []byte) (string, error) {
	var s struct {
		Enabled       bool   `json:"enabled"`
		Running       bool   `json:"running"`
		ChannelID     string `json:"channel_id"`
		Host          string `json:"host"`
		Commands      string `json:"commands"`
		Bindings      int    `json:"mirror_bindings"`
		BlockedReason string `json:"mirror_blocked_reason"`
		Note          string `json:"note"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", fmt.Errorf("decode mirror response: %w", err)
	}
	var b strings.Builder
	mode := map[bool]string{true: "on", false: "off"}[s.Enabled]
	fmt.Fprintf(&b, "mirror: %s (%s)\n", mode, map[bool]string{true: "bridge running", false: "bridge not running"}[s.Running])
	fmt.Fprintf(&b, "host: %s  commands: %s  channel: %s\n", s.Host, s.Commands, orDash(s.ChannelID))
	fmt.Fprintf(&b, "threads: %d\n", s.Bindings)
	for _, kv := range [][2]string{
		{"blocked", s.BlockedReason}, {"note", s.Note},
	} {
		if kv[1] != "" {
			fmt.Fprintf(&b, "%s: %s\n", kv[0], kv[1])
		}
	}
	return b.String(), nil
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func newChatbridgeCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "chatbridge",
		Short: "Control the Discord and Slack chat bridge of ssg serve",
	}
	cmd.AddCommand(newChatbridgeMirrorCmd())
	return cmd
}

func chatbridgeMirrorCall(cmd *cobra.Command, action, channel, host, commands string) ([]byte, error) {
	switch strings.ToLower(action) {
	case "status":
		return termCall(http.MethodGet, chatbridgeMirrorPath, nil)
	case "on", "off":
		on := strings.EqualFold(action, "on")
		p := chatbridgeMirrorPatch{Enabled: &on}
		if cmd.Flags().Changed("channel") {
			p.ChannelID = &channel
		}
		if cmd.Flags().Changed("host") {
			p.Host = &host
		}
		if cmd.Flags().Changed("commands") {
			p.Commands = &commands
		}
		return termCall(http.MethodPost, chatbridgeMirrorPath, p)
	}
	return nil, errors.New("use on, off, or status")
}

func newChatbridgeMirrorCmd() *cobra.Command {
	var channel, host, commands string
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "mirror on|off|status",
		Short: "Mirror each terminal session of this host into its own Discord thread",
		Long: "Turn the terminal mirror of the running `ssg serve` on or off, or show its state.\n" +
			"The mirror opens one Discord thread for each live terminal session. It is off by\n" +
			"default. It needs the bot token of the chat bridge. The channel must not be\n" +
			"readable by @everyone: the mirror checks this and posts nothing otherwise.\n" +
			"These commands call the routes /api/chatbridge/mirror of `ssg serve`. The server\n" +
			"stores the settings and restarts the bridge. A serve restart is not needed.\n\n" +
			"  --channel   the channel for the threads (default: the first discord.channel_ids entry)\n" +
			"  --host      the label of this host (default: the short host name)\n" +
			"  --commands  all | addressed | off. Use addressed on every host but one.",
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{"on", "off", "status"},
		RunE: func(cmd *cobra.Command, args []string) error {
			raw, err := chatbridgeMirrorCall(cmd, args[0], channel, host, commands)
			if err != nil {
				return err
			}
			if jsonOut {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), strings.TrimSpace(string(raw)))
				return nil
			}
			text, err := chatbridgeMirrorSummary(raw)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprint(cmd.OutOrStdout(), text)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&channel, "channel", "", "Discord channel id for the mirror threads")
	f.StringVar(&host, "host", "", "label of this host in thread names")
	f.StringVar(&commands, "commands", "", "top-level commands: all, addressed, or off")
	f.BoolVar(&jsonOut, "json", false, "print the full response as JSON")
	return cmd
}
