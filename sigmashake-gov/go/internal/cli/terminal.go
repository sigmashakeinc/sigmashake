package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

const termHTTPTimeout = 30 * time.Second

const termPurgeTimeout = 5 * time.Minute

type termSpawnArgs struct {
	Agent   string `json:"agent"`
	Prompt  string `json:"prompt,omitempty"`
	Cwd     string `json:"cwd,omitempty"`
	Title   string `json:"title,omitempty"`
	Account string `json:"account,omitempty"`
}

type termStateArgs struct {
	ID        string  `json:"id"`
	Screen    int     `json:"screen,omitempty"`
	IdleAfter float64 `json:"idle_after,omitempty"`
}

func termCall(method, path string, body any) ([]byte, error) {
	return termCallTimeout(termHTTPTimeout, method, path, body)
}

func termCallTimeout(timeout time.Duration, method, path string, body any) ([]byte, error) {
	tf := dashReadTokenFile()
	if tf == nil || tf.Token == "" {
		return nil, errors.New("dashboard token not found (is `ssg serve` running?)")
	}
	req, err := termNewRequest(method, path, body, tf.Token)
	if err != nil {
		return nil, err
	}

	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("ssg serve is not reachable")
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, termStatusError(resp.StatusCode, raw)
	}
	return raw, nil
}

func termNewRequest(method, path string, body any, token string) (*http.Request, error) {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, dashMakeURL("")+path, rdr)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-SigmaShake-Token", token)
	return req, nil
}

func termStatusError(status int, raw []byte) error {
	var e struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	_ = json.Unmarshal(raw, &e)
	if e.Error == "" {
		e.Error = "HTTP " + strconv.Itoa(status)
	}
	if e.Code == "" {
		return errors.New(e.Error)
	}
	return fmt.Errorf("%s: %s", e.Code, e.Error)
}

func termSpawn(a termSpawnArgs) ([]byte, string, error) {
	if strings.TrimSpace(a.Agent) == "" {
		return nil, "", errors.New("agent is required")
	}
	body := map[string]any{"agent": a.Agent}
	if a.Prompt != "" {
		body["prompt"] = a.Prompt
	}
	if a.Cwd != "" {
		body["cwd"] = a.Cwd
	}
	if a.Title != "" {
		body["title"] = a.Title
	}
	if a.Account != "" {
		body["claudeAccount"] = a.Account
	}
	raw, err := termCall(http.MethodPost, "/api/terminal/sessions", body)
	if err != nil {
		return nil, "", err
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.ID == "" {
		return nil, "", errors.New("ssg serve returned a response with no session id")
	}
	return raw, out.ID, nil
}

func termState(a termStateArgs) ([]byte, error) {
	if strings.TrimSpace(a.ID) == "" {
		return nil, errors.New("session id is required")
	}
	q := url.Values{}
	if a.Screen > 0 {
		q.Set("screen", strconv.Itoa(a.Screen))
	}
	if a.IdleAfter > 0 {
		q.Set("idleAfter", strconv.FormatFloat(a.IdleAfter, 'f', -1, 64))
	}
	path := "/api/terminal/sessions/" + url.PathEscape(a.ID)
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	return termCall(http.MethodGet, path, nil)
}

func termStateSummary(raw []byte) (string, error) {
	var s struct {
		State       string  `json:"state"`
		Agent       string  `json:"agent"`
		LiveAgent   string  `json:"liveAgent"`
		IdleSeconds float64 `json:"idleSeconds"`
		Screen      *string `json:"screen"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", fmt.Errorf("decode state response: %w", err)
	}
	out := fmt.Sprintf("state: %s\nagent: %s\nliveAgent: %s\nidleSeconds: %.1f\n",
		s.State, s.Agent, s.LiveAgent, s.IdleSeconds)
	if s.Screen != nil {
		out += "screen:\n" + *s.Screen + "\n"
	}
	return out, nil
}

func termReadPrompt(cmd *cobra.Command, prompt, file string) (string, error) {
	if prompt != "" && file != "" {
		return "", errors.New("use only one of --prompt and --prompt-file")
	}
	if file == "" {
		return prompt, nil
	}
	var b []byte
	var err error
	if file == "-" {
		b, err = io.ReadAll(cmd.InOrStdin())
	} else {
		b, err = os.ReadFile(file)
	}
	if err != nil {
		return "", fmt.Errorf("read prompt file: %w", err)
	}
	return strings.TrimRight(string(b), "\r\n"), nil
}

func newTerminalCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "terminal",
		Short: "Control governed terminal sessions of ssg serve",
		Long: "Control governed terminal sessions. These commands call the routes\n" +
			"/api/terminal/sessions of the running `ssg serve`.",
	}
	cmd.AddCommand(newTerminalSpawnCmd(), newTerminalStateCmd(), newTerminalBangCmd(), newTerminalAcceptCmd(), newTerminalSendCmd(), newTerminalPurgeCmd(), newTerminalVertexCmd())
	return cmd
}

func newTerminalSpawnCmd() *cobra.Command {
	var a termSpawnArgs
	var promptFile string
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "spawn --agent <id> [--prompt <text> | --prompt-file <path|->]",
		Short: "Create a governed terminal session and launch an agent",
		Long: "Create a governed terminal session. If --prompt or --prompt-file is set,\n" +
			"the server types the agent launch with the prompt into the new session.\n" +
			"Use --prompt-file - to read the prompt from standard input.\n" +
			"The command prints the session id. With --json it prints the full response.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			prompt, err := termReadPrompt(cmd, a.Prompt, promptFile)
			if err != nil {
				return err
			}
			a.Prompt = prompt
			raw, id, err := termSpawn(a)
			if err != nil {
				return err
			}
			if jsonOut {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), strings.TrimSpace(string(raw)))
				return nil
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), id)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&a.Agent, "agent", "", "agent id to launch (required)")
	f.StringVar(&a.Prompt, "prompt", "", "prompt text to type into the agent")
	f.StringVar(&promptFile, "prompt-file", "", "read the prompt from this file (- for standard input)")
	f.StringVar(&a.Cwd, "cwd", "", "absolute working directory of the session")
	f.StringVar(&a.Title, "title", "", "session title")
	f.StringVar(&a.Account, "account", "", "Claude account id to bind to the session")
	f.BoolVar(&jsonOut, "json", false, "print the full response as JSON")
	_ = cmd.MarkFlagRequired("agent")
	return cmd
}

func newTerminalStateCmd() *cobra.Command {
	var a termStateArgs
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "state <id> [--screen N] [--idle-after S]",
		Short: "Show the state of a governed terminal session",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a.ID = args[0]
			raw, err := termState(a)
			if err != nil {
				return err
			}
			if jsonOut {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), strings.TrimSpace(string(raw)))
				return nil
			}
			text, err := termStateSummary(raw)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprint(cmd.OutOrStdout(), text)
			return nil
		},
	}
	f := cmd.Flags()
	f.IntVar(&a.Screen, "screen", 0, "include the last N lines of terminal text (0 to 500)")
	f.Float64Var(&a.IdleAfter, "idle-after", 0, "seconds without output before the state is idle (1 to 3600)")
	f.BoolVar(&jsonOut, "json", false, "print the full response as JSON")
	return cmd
}

func termBang(id string) ([]byte, error) {
	if strings.TrimSpace(id) == "" {
		return nil, errors.New("session id is required")
	}
	return termCall(http.MethodGet, "/api/terminal/sessions/"+url.PathEscape(id)+"/bang-commands", nil)
}

func newTerminalBangCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "bang <id>",
		Short: "Show the bang-commands state of a Claude terminal session (read only)",
		Long: "Print the JSON of GET /api/terminal/sessions/<id>/bang-commands: supported,\n" +
			"turnEnded, bashReply and prompt.ready / bashMode / hasDraft. Read only.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			raw, err := termBang(args[0])
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), strings.TrimSpace(string(raw)))
			return nil
		},
	}
	return cmd
}

type termPurgeArgs struct {
	NotLive bool `json:"notLive"`
	DryRun  bool `json:"dryRun"`
}

type termPurgeFile struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
	Kept  string `json:"kept"`
}

type termPurgeReport struct {
	Sessions   []string        `json:"sessions"`
	Files      []termPurgeFile `json:"files"`
	FreedBytes int64           `json:"freedBytes"`
	DryRun     bool            `json:"dryRun"`
	KeptBy     map[string]int  `json:"keptBy"`
}

func termPurge(a termPurgeArgs) ([]byte, error) {
	if !a.NotLive {
		return nil, errors.New("--not-live is required")
	}
	return termCallTimeout(termPurgeTimeout, http.MethodPost, "/api/terminal/purge", a)
}

func termPurgeSummary(raw []byte) (string, error) {
	var rep termPurgeReport
	if err := json.Unmarshal(raw, &rep); err != nil {
		return "", fmt.Errorf("decode purge response: %w", err)
	}
	deleted := 0
	kept := map[string]int{}
	for _, f := range rep.Files {
		if f.Kept == "" {
			deleted++
		} else {
			kept[f.Kept]++
		}
	}
	verb, freed := "ended", "freed"
	if rep.DryRun {
		verb, freed = "would end", "would free"
	}
	out := fmt.Sprintf("%s %d panes\ndeleted files: %d\n%s: %.1f MB\nkept files: %d\n",
		verb, len(rep.Sessions), deleted, freed, float64(rep.FreedBytes)/(1<<20), len(rep.Files)-deleted)
	reasons := make([]string, 0, len(kept))
	for r := range kept {
		reasons = append(reasons, r)
	}
	sort.Strings(reasons)
	for _, r := range reasons {
		out += fmt.Sprintf("  kept: %s (%d)\n", r, kept[r])
	}
	return out + termPurgeKeptPanes(rep.KeptBy), nil
}

func termPurgeKeptPanes(by map[string]int) string {
	if len(by) == 0 {
		return ""
	}
	total := 0
	reasons := make([]string, 0, len(by))
	for r, n := range by {
		total += n
		reasons = append(reasons, r)
	}
	sort.Strings(reasons)
	out := fmt.Sprintf("kept panes: %d\n", total)
	for _, r := range reasons {
		out += fmt.Sprintf("  kept pane: %s (%d)\n", r, by[r])
	}
	return out
}

func newTerminalPurgeCmd() *cobra.Command {
	var a termPurgeArgs
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "purge --not-live [--dry-run] [--json]",
		Short: "End the panes with no live agent and delete their Claude files",
		Long: "End every pane that has no live agent, and delete the Claude files of every\n" +
			"conversation that is not live. A pane has no live agent when its agent\n" +
			"exited. A plain shell pane also has none when the operator ran Claude in it\n" +
			"by hand. The Claude record of a pane never expires, so any pane where\n" +
			"Claude ran once qualifies. The shell must be at its prompt, the pane must\n" +
			"print nothing for 10 minutes, and the shell must be the only process in\n" +
			"the pane. A dormant plain shell pane (no process) also ends, even when no\n" +
			"agent ran in it, and the sweep deletes its data. The server does not\n" +
			"restore plain shells at boot. After a restart of the server, every hidden\n" +
			"plain shell that nobody opened again is dormant, and it qualifies. This\n" +
			"includes a shell that the API made and that no layout lists. Only a hidden\n" +
			"pane qualifies: a pane that a window layout shows stays, and so does every\n" +
			"pane when the layout is unknown (no workspace, or no workspace has a\n" +
			"window). A pane with an attached person stays. A\n" +
			"machine tail, such as the chat-bridge mirror, is not a person. A live plain\n" +
			"shell pane stays when it has no Claude record, or when the server cannot\n" +
			"read its processes (Windows and macOS). The summary counts the panes that\n" +
			"stay for each reason, and --json lists the reason of each pane.\n" +
			"A conversation is live when another pane holds it, a running claude names\n" +
			"it, or its transcript changed in the last 10 minutes. The server deletes a\n" +
			"file only after the token ledger has ingested it. Use --dry-run to list the\n" +
			"result and change nothing.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			raw, err := termPurge(a)
			if err != nil {
				return err
			}
			if jsonOut {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), strings.TrimSpace(string(raw)))
				return nil
			}
			text, err := termPurgeSummary(raw)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprint(cmd.OutOrStdout(), text)
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVar(&a.NotLive, "not-live", false, "sweep every pane and conversation that is not live (required)")
	f.BoolVar(&a.DryRun, "dry-run", false, "list the result and change nothing")
	f.BoolVar(&jsonOut, "json", false, "print the full response as JSON")
	_ = cmd.MarkFlagRequired("not-live")
	return cmd
}

func mcpTerminalTools() []mcpToolDef {
	return []mcpToolDef{
		{
			Name: "ssg_terminal_spawn",
			Description: "Create a governed terminal session in ssg serve and launch an agent in it. " +
				"If prompt is set, the server types the agent launch with the prompt. " +
				"Returns the session JSON (id, launched).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"agent":   map[string]any{"type": "string", "description": "Agent id to launch."},
					"prompt":  map[string]any{"type": "string", "description": "Prompt text to type into the agent."},
					"cwd":     map[string]any{"type": "string", "description": "Absolute working directory."},
					"title":   map[string]any{"type": "string", "description": "Session title."},
					"account": map[string]any{"type": "string", "description": "Claude account id to bind."},
				},
				"required": []string{"agent"},
			},
		},
		{
			Name: "ssg_terminal_state",
			Description: "Read the state of a governed terminal session: state (starting|running|idle|dormant), " +
				"alive, idleSeconds, liveAgent, and the screen text if screen is set.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":         map[string]any{"type": "string", "description": "Session id."},
					"screen":     map[string]any{"type": "integer", "description": "Last N screen lines (0 to 500)."},
					"idle_after": map[string]any{"type": "number", "description": "Seconds without output before idle (1 to 3600)."},
				},
				"required": []string{"id"},
			},
		},
		mcpTerminalAcceptTool(),
	}
}

func mcpHandleTerminalSpawn(args json.RawMessage) mcpToolResult {
	var a termSpawnArgs
	if err := json.Unmarshal(args, &a); err != nil {
		return mcpErrorResult("ssg_terminal_spawn: invalid arguments: " + err.Error())
	}
	raw, _, err := termSpawn(a)
	if err != nil {
		return mcpErrorResult("ssg_terminal_spawn: " + err.Error())
	}
	return mcpTextResult(string(raw), false)
}

func mcpHandleTerminalState(args json.RawMessage) mcpToolResult {
	var a termStateArgs
	if err := json.Unmarshal(args, &a); err != nil {
		return mcpErrorResult("ssg_terminal_state: invalid arguments: " + err.Error())
	}
	raw, err := termState(a)
	if err != nil {
		return mcpErrorResult("ssg_terminal_state: " + err.Error())
	}
	return mcpTextResult(string(raw), false)
}
