package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/agentthreads"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
	"github.com/spf13/cobra"
)

const (
	agentThreadsStatePath    = "/api/agent-threads"
	agentThreadsSettingsPath = "/api/agent-threads/settings"
)

func agentThreadsState() ([]byte, error) {
	return termCall(http.MethodGet, agentThreadsStatePath, nil)
}

func agentThreadsSet(p agentthreads.SettingsPatch) ([]byte, error) {
	if p.Empty() {
		return nil, fmt.Errorf("set at least one of enabled, dry_run, shared_sources, session_agents")
	}
	if err := p.Validate(terminal.KnownAgentIDs()); err != nil {
		return nil, err
	}
	return termCall(http.MethodPost, agentThreadsSettingsPath, p)
}

func agentThreadsSummary(raw []byte) (string, error) {
	var s struct {
		Enabled       bool     `json:"enabled"`
		DryRun        bool     `json:"dry_run"`
		Running       bool     `json:"running"`
		SharedSources bool     `json:"shared_sources"`
		SessionAgents []string `json:"session_agents"`
		ChannelName   string   `json:"channel_name"`
		ChannelState  string   `json:"channel_state"`
		Reason        string   `json:"reason"`
		Threads       int      `json:"threads"`
		Queued        int      `json:"queued"`
		Posted        int64    `json:"posted"`
		Errors        int64    `json:"errors"`
		Deferred      int      `json:"deferred_to_bridge"`
		LastError     string   `json:"last_error"`
		Note          string   `json:"note"`
		EnvOverride   string   `json:"env_override"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", fmt.Errorf("decode state response: %w", err)
	}
	mode := "off"
	switch {
	case s.Enabled && s.DryRun:
		mode = "dry-run"
	case s.Enabled:
		mode = "live"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "agent threads: %s (%s)\n", mode, map[bool]string{true: "running", false: "not running"}[s.Running])
	fmt.Fprintf(&b, "channel: #%s %s\n", s.ChannelName, s.ChannelState)
	fmt.Fprintf(&b, "shared sources: %t\n", s.SharedSources)
	fmt.Fprintf(&b, "session agents: %s\n", strings.Join(s.SessionAgents, ", "))
	fmt.Fprintf(&b, "threads: %d  queued: %d  posted: %d  errors: %d\n", s.Threads, s.Queued, s.Posted, s.Errors)
	if s.Deferred > 0 {
		fmt.Fprintf(&b, "deferred to the bridge mirror: %d terminal sessions\n", s.Deferred)
	}
	for _, kv := range [][2]string{
		{"reason", s.Reason}, {"last error", s.LastError}, {"note", s.Note}, {"env override", s.EnvOverride},
	} {
		if kv[1] != "" {
			fmt.Fprintf(&b, "%s: %s\n", kv[0], kv[1])
		}
	}
	return b.String(), nil
}

func agentThreadsPrint(cmd *cobra.Command, raw []byte, jsonOut bool) error {
	if jsonOut {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), strings.TrimSpace(string(raw)))
		return nil
	}
	text, err := agentThreadsSummary(raw)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprint(cmd.OutOrStdout(), text)
	return nil
}

func newAgentThreadsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "agent-threads",
		Short: "Mirror agent sessions, swarms, hosts and accounts into Discord threads",
		Long: "Control the agent thread mirror of the running `ssg serve`. The mirror puts one\n" +
			"Discord thread in the #sigma-ssg channel for each agent session, swarm, host and\n" +
			"account. It is off by default. It needs the Discord bot of the chat bridge, and the\n" +
			"channel must not be readable by @everyone. These commands call the routes\n" +
			"/api/agent-threads of `ssg serve`.",
	}
	cmd.AddCommand(newAgentThreadsStatusCmd(), newAgentThreadsEnableCmd(), newAgentThreadsDisableCmd())
	return cmd
}

func newAgentThreadsStatusCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show the state of the agent thread mirror",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			raw, err := agentThreadsState()
			if err != nil {
				return err
			}
			return agentThreadsPrint(cmd, raw, jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "print the full response as JSON")
	return cmd
}

func newAgentThreadsEnableCmd() *cobra.Command {
	var dryRun, shared, jsonOut bool
	var agents []string
	cmd := &cobra.Command{
		Use:   "enable [--dry-run] [--shared-sources] [--session-agents claude,codex]",
		Short: "Turn the agent thread mirror on",
		Long: "Turn the mirror on. With --dry-run, the mirror logs what it would post and makes no\n" +
			"Discord call. Without it, the mirror posts to Discord. Use --shared-sources on one\n" +
			"host only: it adds the coordination board and the mailbox swarms. Use\n" +
			"--session-agents to choose the agents whose terminal sessions get a thread (1 to 8\n" +
			"known agent ids, default claude).",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			on := true
			p := agentthreads.SettingsPatch{Enabled: &on, DryRun: &dryRun}
			if cmd.Flags().Changed("shared-sources") {
				p.SharedSources = &shared
			}
			if cmd.Flags().Changed("session-agents") {
				p.SessionAgents = append([]string{}, agents...)
			}
			raw, err := agentThreadsSet(p)
			if err != nil {
				return err
			}
			return agentThreadsPrint(cmd, raw, jsonOut)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&dryRun, "dry-run", false, "log what the mirror would post; call nothing")
	f.StringSliceVar(&agents, "session-agents", nil, "agents whose terminal sessions get a thread, for example claude,codex")
	f.BoolVar(&shared, "shared-sources", false, "mirror the coordination board and mailbox swarms (one host only)")
	f.BoolVar(&jsonOut, "json", false, "print the full response as JSON")
	return cmd
}

func newAgentThreadsDisableCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "disable",
		Short: "Turn the agent thread mirror off",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			off := false
			raw, err := agentThreadsSet(agentthreads.SettingsPatch{Enabled: &off})
			if err != nil {
				return err
			}
			return agentThreadsPrint(cmd, raw, jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "print the full response as JSON")
	return cmd
}

func mcpAgentThreadsTools() []mcpToolDef {
	return []mcpToolDef{
		{
			Name: "ssg_agent_threads_status",
			Description: "Read the state of the agent thread mirror of ssg serve: enabled, dry_run, running, " +
				"channel_state (ok, public, missing, ...), thread count, queue and error counters. " +
				"No prompt and no token.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
				"required":   []string{},
			},
		},
		{
			Name: "ssg_agent_threads_set",
			Description: "Set the switches of the agent thread mirror and restart it. The mirror puts one Discord " +
				"thread in the #sigma-ssg channel for each agent session, swarm, host and account. " +
				"Use dry_run to log what it would post without a Discord call. Returns the new state.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"enabled":        map[string]any{"type": "boolean", "description": "Turn the mirror on or off."},
					"dry_run":        map[string]any{"type": "boolean", "description": "Log the calls; make no Discord call."},
					"shared_sources": map[string]any{"type": "boolean", "description": "Mirror the board and mailbox swarms (one host only)."},
					"session_agents": map[string]any{
						"type": "array", "minItems": 1, "maxItems": agentthreads.MaxSessionAgents,
						"items":       map[string]any{"type": "string", "enum": terminal.KnownAgentIDs()},
						"description": "Agents whose terminal sessions get a thread (default [\"claude\"]).",
					},
				},
				"required": []string{},
			},
		},
	}
}

func mcpHandleAgentThreadsStatus() mcpToolResult {
	raw, err := agentThreadsState()
	if err != nil {
		return mcpErrorResult("ssg_agent_threads_status: " + err.Error())
	}
	return mcpTextResult(string(raw), false)
}

func mcpHandleAgentThreadsSet(args json.RawMessage) mcpToolResult {
	var p agentthreads.SettingsPatch
	if err := json.Unmarshal(args, &p); err != nil {
		return mcpErrorResult("ssg_agent_threads_set: invalid arguments: " + err.Error())
	}
	raw, err := agentThreadsSet(p)
	if err != nil {
		return mcpErrorResult("ssg_agent_threads_set: " + err.Error())
	}
	return mcpTextResult(string(raw), false)
}
