package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	DefaultTerminalPassLabel = "terminal_pass"
	DefaultTerminalFailLabel = "terminal_fail"
)

const (
	terminalExitMarkerPrefix = "__flow_exit_"
	terminalExitMarkerSuffix = "__"
)

type TerminalSessionFunc func() (*terminal.Session, error)

type TerminalCommandFunc func(ctx context.Context, st *State) (string, error)

type TerminalNodeOptions struct {
	Session       TerminalSessionFunc
	Command       TerminalCommandFunc
	WrapCommand   func(cmd, marker string) string
	Timeout       time.Duration
	MaxConcurrent int
	OutputChannel string
	PassLabel     string
	FailLabel     string
}

type CommandResult struct {
	Command  string
	ExitCode int
	Output   string
	Duration time.Duration
}

func DefaultWrapCommand(cmd, marker string) string {
	return cmd + `; echo "` + marker + `$?"`
}

func DecodeState(v any, out any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("flow: encoding state value for decode: %w", err)
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("flow: decoding state value into %T: %w", out, err)
	}
	return nil
}

func SharedTerminalSession(hub *terminal.Hub) TerminalSessionFunc {
	return func() (*terminal.Session, error) {
		restore := scrubTestIsolationEnv()
		defer restore()
		return hub.EnsureSharedExecSession()
	}
}

var testIsolationEnvKeys = [...]string{"SIGMASHAKE_TEST_DIR"}

func scrubTestIsolationEnv() func() {
	type saved struct {
		key   string
		value string
		had   bool
	}
	var restores []saved
	for _, key := range testIsolationEnvKeys {
		prev, had := os.LookupEnv(key)
		if !had {
			continue
		}
		restores = append(restores, saved{key: key, value: prev, had: had})
		_ = os.Unsetenv(key)
	}
	return func() {
		for _, r := range restores {
			_ = os.Setenv(r.key, r.value)
		}
	}
}

type terminalNode struct {
	name          string
	session       TerminalSessionFunc
	command       TerminalCommandFunc
	wrap          func(cmd, marker string) string
	timeout       time.Duration
	outputChannel string
	passLabel     string
	failLabel     string
	sem           chan struct{}
}

func (n *terminalNode) Name() string { return n.name }

func (n *terminalNode) Run(ctx context.Context, st *State) (Outcome, error) {
	select {
	case n.sem <- struct{}{}:
	case <-ctx.Done():
		return Outcome{}, fmt.Errorf("flow: terminal node %q: waiting for a concurrency slot: %w", n.name, ctx.Err())
	}
	defer func() { <-n.sem }()

	runCtx := ctx
	if n.timeout > 0 {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, n.timeout)
		defer cancel()
	}

	cmd, err := n.command(runCtx, st)
	if err != nil {
		return Outcome{}, fmt.Errorf("flow: terminal node %q: deriving command: %w", n.name, err)
	}
	if strings.ContainsAny(cmd, "\n\r") {
		return Outcome{}, fmt.Errorf("flow: terminal node %q: command must be a single line (an embedded newline would smuggle extra shell statements past the exit sentinel): %q", n.name, cmd)
	}

	sess, err := n.session()
	if err != nil {
		return Outcome{}, fmt.Errorf("flow: terminal node %q: resolving governed terminal session: %w", n.name, err)
	}

	result, err := runInGovernedSession(runCtx, sess, cmd, n.wrap)
	if err != nil {
		return Outcome{}, fmt.Errorf("flow: terminal node %q: %w", n.name, err)
	}

	label := n.passLabel
	if result.ExitCode != 0 {
		label = n.failLabel
	}
	outcome := Outcome{Label: label}
	if n.outputChannel != "" {
		outcome.Writes = map[string]any{n.outputChannel: result}
	}
	return outcome, nil
}

func NewTerminalNode(name string, opts TerminalNodeOptions) (Node, error) {
	if opts.Session == nil {
		return nil, fmt.Errorf("flow: terminal node %q: nil Session provider", name)
	}
	if opts.Command == nil {
		return nil, fmt.Errorf("flow: terminal node %q: nil Command func", name)
	}
	if opts.Timeout < 0 {
		return nil, fmt.Errorf("flow: terminal node %q: negative Timeout", name)
	}

	maxConcurrent := opts.MaxConcurrent
	if maxConcurrent <= 0 {
		maxConcurrent = 1
	}
	wrap := opts.WrapCommand
	if wrap == nil {
		wrap = DefaultWrapCommand
	}
	passLabel := opts.PassLabel
	if passLabel == "" {
		passLabel = DefaultTerminalPassLabel
	}
	failLabel := opts.FailLabel
	if failLabel == "" {
		failLabel = DefaultTerminalFailLabel
	}

	return &terminalNode{
		name:          name,
		session:       opts.Session,
		command:       opts.Command,
		wrap:          wrap,
		timeout:       opts.Timeout,
		outputChannel: opts.OutputChannel,
		passLabel:     passLabel,
		failLabel:     failLabel,
		sem:           make(chan struct{}, maxConcurrent),
	}, nil
}

func runInGovernedSession(ctx context.Context, sess *terminal.Session, cmd string, wrap func(cmd, marker string) string) (CommandResult, error) {
	marker := terminalExitMarkerPrefix + newRunID() + terminalExitMarkerSuffix

	done := make(chan struct{})
	_, ch, ok := sess.Attach(done)
	if !ok {
		return CommandResult{}, errors.New("governed terminal session is not attachable (already killed)")
	}
	defer close(done)

	start := time.Now()
	if err := terminal.InjectCommand(sess, wrap(cmd, marker)); err != nil {
		return CommandResult{}, fmt.Errorf("injecting command into governed session: %w", err)
	}

	var buf strings.Builder
	for {
		select {
		case <-ctx.Done():
			return CommandResult{}, fmt.Errorf("waiting for command to exit: %w (last output: %q)", ctx.Err(), transcriptTail(buf.String()))
		case chunk, chOk := <-ch:
			if !chOk || chunk == nil {
				return CommandResult{}, fmt.Errorf("governed terminal session closed before the exit sentinel was observed (last output: %q)", transcriptTail(buf.String()))
			}
			buf.Write(chunk)
			if code, output, found := extractExitCode(buf.String(), marker); found {
				return CommandResult{
					Command:  cmd,
					ExitCode: code,
					Output:   output,
					Duration: time.Since(start),
				}, nil
			}
		}
	}
}

const transcriptTailMax = 800

var terminalEscapeRe = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)?|\x1b[()][0-9A-Za-z]|\x1b[@-Z\\-_]`)
})

func stripTerminalEscapes(s string) string {
	if !strings.Contains(s, "\x1b") {
		return s
	}
	return terminalEscapeRe().ReplaceAllString(s, "")
}

func transcriptTail(s string) string {
	s = stripTerminalEscapes(s)
	if len(s) > transcriptTailMax {
		return s[len(s)-transcriptTailMax:]
	}
	return s
}

func extractExitCode(buf, marker string) (code int, output string, found bool) {
	search := buf
	consumed := 0
	for {
		idx := strings.Index(search, marker)
		if idx < 0 {
			return 0, "", false
		}
		digitsStart := idx + len(marker)
		j := digitsStart
		for j < len(search) && search[j] >= '0' && search[j] <= '9' {
			j++
		}
		if j > digitsStart {
			if n, err := strconv.Atoi(search[digitsStart:j]); err == nil {
				return n, buf[:consumed+idx], true
			}
		}
		consumed += idx + len(marker)
		search = search[idx+len(marker):]
	}
}
