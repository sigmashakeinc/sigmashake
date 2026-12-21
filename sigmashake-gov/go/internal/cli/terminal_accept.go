package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

const (
	termAcceptStatus  = "status"
	termAcceptOn      = "on"
	termAcceptOff     = "off"
	termAcceptSession = "session"
)

const termGuardEnv = "SSG_GUARD_ENABLED"

var errTermAcceptHumanOnly = errors.New("only a human can turn auto-accept on: " +
	"use the AUTO-ACCEPT toggle in SS Terminal")

func termAcceptGoverned() bool { return os.Getenv(termGuardEnv) == "1" }

func termAcceptEnables(a termAcceptArgs) bool {
	switch a.Action {
	case termAcceptOn:
		return true
	case termAcceptSession:
		return a.Mode == "on" || a.Mode == "inherit"
	}
	return false
}

type termAcceptArgs struct {
	Action  string `json:"action"`
	Session string `json:"session,omitempty"`
	Mode    string `json:"mode,omitempty"`
}

func termAcceptModeOK(mode string) bool {
	return mode == "inherit" || mode == "on" || mode == "off"
}

func termAccept(a termAcceptArgs) ([]byte, error) {
	var raw []byte
	var err error
	if termAcceptEnables(a) && termAcceptGoverned() {
		return nil, errTermAcceptHumanOnly
	}
	switch a.Action {
	case termAcceptStatus:
		raw, err = termCall(http.MethodGet, "/api/terminal/accept", nil)
	case termAcceptOn, termAcceptOff:
		raw, err = termCall(http.MethodPut, "/api/terminal/accept",
			map[string]any{"enabled": a.Action == termAcceptOn})
	case termAcceptSession:
		if strings.TrimSpace(a.Session) == "" {
			return nil, errors.New("session id is required")
		}
		if !termAcceptModeOK(a.Mode) {
			return nil, errors.New("mode must be inherit, on, or off")
		}
		raw, err = termCall(http.MethodPut,
			"/api/terminal/sessions/"+url.PathEscape(a.Session)+"/accept",
			map[string]any{"mode": a.Mode})
	default:
		return nil, fmt.Errorf("action must be %s, %s, %s, or %s",
			termAcceptStatus, termAcceptOn, termAcceptOff, termAcceptSession)
	}
	return raw, err
}

type termAcceptEvent struct {
	At        time.Time `json:"at"`
	SessionID string    `json:"session_id"`
	Kind      string    `json:"kind"`
	Label     string    `json:"label"`
	Result    string    `json:"result"`
	Reason    string    `json:"reason"`
}

//goperf:ignore GP001 wire key order
type termAcceptReply struct {
	Enabled   bool             `json:"enabled"`
	Supported bool             `json:"supported"`
	Judge     bool             `json:"judge"`
	Running   bool             `json:"running"`
	Accepted  int              `json:"accepted"`
	Skipped   int              `json:"skipped"`
	Held      int              `json:"held"`
	HeldWhy   map[string]int   `json:"heldReasons"`
	Last      *termAcceptEvent `json:"last"`
	ID        string           `json:"id"`
	Mode      string           `json:"mode"`
	Effective bool             `json:"effective"`
}

func termAcceptYesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

func termAcceptHeldWhy(m map[string]int) string {
	if len(m) == 0 {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s=%d", k, m[k])
	}
	return " (" + strings.Join(parts, ", ") + ")"
}

func termAcceptSummary(raw []byte) (string, error) {
	var s termAcceptReply
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", fmt.Errorf("decode accept response: %w", err)
	}
	var b strings.Builder
	if s.ID != "" {
		fmt.Fprintf(&b, "session %s: mode %s (effective: %s)\n", s.ID, s.Mode, termAcceptYesNo(s.Effective))
	}
	state := "off"
	if s.Enabled {
		state = "on"
	}
	fmt.Fprintf(&b, "auto-accept: %s\n", state)
	fmt.Fprintf(&b, "supported: %s\njudge: %s\nrunning: %s\n",
		termAcceptYesNo(s.Supported), termAcceptYesNo(s.Judge), termAcceptYesNo(s.Running))
	fmt.Fprintf(&b, "accepted: %d\nskipped: %d\n", s.Accepted, s.Skipped)
	fmt.Fprintf(&b, "held: %d%s\n", s.Held, termAcceptHeldWhy(s.HeldWhy))
	if s.Last != nil {
		l := s.Last
		fmt.Fprintf(&b, "last: %s %s %s", l.At.Format(time.RFC3339), l.Result, l.Kind)
		if l.Label != "" {
			fmt.Fprintf(&b, " %q", l.Label)
		}
		if l.Reason != "" {
			fmt.Fprintf(&b, " (%s)", l.Reason)
		}
		fmt.Fprintf(&b, " session %s\n", l.SessionID)
	} else {
		b.WriteString("last: none\n")
	}
	return b.String(), nil
}

func termAcceptRun(cmd *cobra.Command, a termAcceptArgs, jsonOut bool) error {
	raw, err := termAccept(a)
	if err != nil {
		return err
	}
	if jsonOut {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), strings.TrimSpace(string(raw)))
		return nil
	}
	text, err := termAcceptSummary(raw)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprint(cmd.OutOrStdout(), text)
	return nil
}

func newTerminalAcceptCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "accept",
		Short: "Control the auto-accept engine of governed terminal sessions",
		Long: "Control the auto-accept engine of ssg serve. The engine answers Claude Code\n" +
			"dialogs in governed terminal sessions. It is off by default.\n" +
			"Every key that it types has an audit row.\n" +
			"Only a human turns it on. Inside a governed SS Terminal pane, the on and\n" +
			"session on commands refuse to run. Use the AUTO-ACCEPT toggle in SS Terminal.\n" +
			"Use --json to print the full response as JSON.",
	}
	cmd.PersistentFlags().BoolVar(&jsonOut, "json", false, "print the full response as JSON")
	cmd.AddCommand(
		&cobra.Command{
			Use:   "status",
			Short: "Show the state of the auto-accept engine",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return termAcceptRun(cmd, termAcceptArgs{Action: termAcceptStatus}, jsonOut)
			},
		},
		&cobra.Command{
			Use:   "on",
			Short: "Turn the global auto-accept switch on (not inside a governed SS Terminal pane)",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return termAcceptRun(cmd, termAcceptArgs{Action: termAcceptOn}, jsonOut)
			},
		},
		&cobra.Command{
			Use:   "off",
			Short: "Turn the global auto-accept switch off",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return termAcceptRun(cmd, termAcceptArgs{Action: termAcceptOff}, jsonOut)
			},
		},
		&cobra.Command{
			Use:   "session <id> on|off|inherit",
			Short: "Set the auto-accept mode of one session",
			Long: "Set the auto-accept mode of one session.\n" +
				"on: the engine acts on this session. off: it never acts on this session.\n" +
				"inherit: the global switch decides.\n" +
				"on and inherit do not run inside a governed SS Terminal pane. Use the\n" +
				"AUTO-ACCEPT toggle in SS Terminal. off runs everywhere.",
			Args: cobra.ExactArgs(2),
			RunE: func(cmd *cobra.Command, args []string) error {
				return termAcceptRun(cmd, termAcceptArgs{Action: termAcceptSession, Session: args[0], Mode: args[1]}, jsonOut)
			},
		},
	)
	return cmd
}

func mcpTerminalAcceptTool() mcpToolDef {
	return mcpToolDef{
		Name: "ssg_terminal_accept",
		Description: "Read the state of the auto-accept engine of governed terminal sessions in ssg serve, " +
			"or turn it off. " +
			"action status: read the state (enabled, supported, counts, last action). " +
			"action off: turn the global switch off. " +
			"action session with mode off: turn the engine off for one session (session is required). " +
			"This tool cannot turn auto-accept on. Only a human can do that, with the AUTO-ACCEPT toggle in SS Terminal. " +
			"Returns the status JSON.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":  map[string]any{"type": "string", "enum": []string{"status", "off", "session"}, "description": "What to do."},
				"session": map[string]any{"type": "string", "description": "Session id. Required for action session."},
				"mode":    map[string]any{"type": "string", "enum": []string{"off"}, "description": "Per-session mode. Only off. Required for action session."},
			},
			"required": []string{"action"},
		},
	}
}

func mcpHandleTerminalAccept(args json.RawMessage) mcpToolResult {
	var a termAcceptArgs
	if err := json.Unmarshal(args, &a); err != nil {
		return mcpErrorResult("ssg_terminal_accept: invalid arguments: " + err.Error())
	}
	if termAcceptEnables(a) {
		return mcpErrorResult("ssg_terminal_accept: " + errTermAcceptHumanOnly.Error())
	}
	raw, err := termAccept(a)
	if err != nil {
		return mcpErrorResult("ssg_terminal_accept: " + err.Error())
	}
	return mcpTextResult(string(raw), false)
}
