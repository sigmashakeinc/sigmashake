package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
	"github.com/sigmashakeinc/ssg-go/internal/wsclient"
)

const (
	termSendChunkBytes = 2048
	termSendMaxBytes   = 1 << 20
	termSendReplayCap  = 4096
	termSendAttachWait = 15 * time.Second
	termSendCloseWait  = 3 * time.Second
)

var termSendEnterDelay = 250 * time.Millisecond

type termSendArgs struct {
	ID    string
	Text  string
	Enter bool
	Self  bool
}

//goperf:ignore GP001 wire key order
type termSendResult struct {
	ID     string `json:"id"`
	Sent   bool   `json:"sent"`
	Bytes  int    `json:"bytes"`
	Frames int    `json:"frames"`
	Enter  bool   `json:"enter"`
}

func termSendFrames(text string, enter bool) ([][]byte, error) {
	var chunks []string
	for len(text) > 0 {
		n := min(termSendChunkBytes, len(text))
		chunks = append(chunks, text[:n])
		text = text[n:]
	}
	if enter {
		chunks = append(chunks, "\r")
	}
	frames := make([][]byte, 0, len(chunks))
	for _, c := range chunks {
		b, err := json.Marshal(map[string]string{
			"type": "input",
			"data": base64.StdEncoding.EncodeToString([]byte(c)),
		})
		if err != nil {
			return nil, err
		}
		frames = append(frames, b)
	}
	return frames, nil
}

func termSendControl(op byte, msg []byte) (typ, text string, ok bool) {
	if op != wsclient.OpText || len(msg) == 0 {
		return "", "", false
	}
	var f struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	if json.Unmarshal(msg, &f) != nil || f.Type == "" {
		return "", "", false
	}
	return f.Type, f.Message, true
}

func termSendDialError(id string, err error) error {
	var he *wsclient.HandshakeError
	if errors.As(err, &he) {
		switch he.Status {
		case http.StatusNotFound:
			return fmt.Errorf("unknown session id %q (ssg serve has no such session)", id)
		case http.StatusUnauthorized:
			return errors.New("authentication failed: ssg serve did not accept the dashboard token")
		default:
			return fmt.Errorf("ssg serve refused the connection: %s", he.Line)
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("timed out while connecting to ssg serve")
	}
	var ne net.Error
	if errors.As(err, &ne) {
		if ne.Timeout() {
			return errors.New("timed out while connecting to ssg serve")
		}
		return errors.New("ssg serve is not reachable")
	}
	return fmt.Errorf("connect error: %w", err)
}

func termSendWaitReady(conn *wsclient.Conn) error {
	_ = conn.SetReadDeadline(time.Now().Add(termSendAttachWait))
	defer func() { _ = conn.SetReadDeadline(time.Time{}) }()
	for {
		op, msg, err := conn.ReadMessageOp()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return errors.New("ssg serve closed the socket before the session was ready")
			}
			return fmt.Errorf("session did not become ready: %w", err)
		}
		switch typ, text, ok := termSendControl(op, msg); {
		case !ok:
		case typ == "error":
			return fmt.Errorf("ssg serve reported an error: %s", text)
		case typ == "closed":
			return errors.New("the session has ended")
		case typ == "replay-complete":
			return nil
		}
	}
}

func termSend(ctx context.Context, a termSendArgs) (termSendResult, error) {
	res := termSendResult{ID: a.ID, Enter: a.Enter}
	if err := termSendCheckArgs(a); err != nil {
		return res, err
	}
	frames, err := termSendGuardedFrames(a.Text, a.Enter)
	if err != nil {
		return res, err
	}

	token, err := termSendToken()
	if err != nil {
		return res, err
	}
	q := url.Values{}
	q.Set("id", a.ID)
	q.Set("replay", strconv.Itoa(termSendReplayCap))
	target := dashMakeURL("") + "/api/terminal/connect?" + q.Encode()
	hdr := http.Header{}
	hdr.Set("X-SigmaShake-Token", token)

	dialCtx, cancel := context.WithTimeout(ctx, termSendAttachWait)
	defer cancel()
	conn, err := wsclient.DialHeaders(dialCtx, target, hdr)
	if err != nil {
		return res, termSendDialError(a.ID, err)
	}
	closed := false
	defer func() {
		if !closed {
			conn.Close()
		}
	}()

	if err := termSendWaitReady(conn); err != nil {
		return res, err
	}

	rd := &termSendReader{done: make(chan struct{})}
	go rd.run(conn)
	readDone := rd.done

	sendErr := termSendWriteFrames(conn, frames, a.Enter, &res)

	termSendCloseSocket(conn, sendErr, readDone)
	closed = true
	<-readDone

	rd.mu.Lock()
	defer rd.mu.Unlock()
	if sendErr != nil {
		return res, sendErr
	}
	if rd.srvErr != "" {
		return res, fmt.Errorf("ssg serve reported an error: %s", rd.srvErr)
	}
	res.Sent = true
	res.Bytes = len(a.Text)
	if a.Enter {
		res.Bytes++
	}
	return res, nil
}

func termSendToken() (string, error) {
	tf := dashReadTokenFile()
	if tf == nil || tf.Token == "" {
		return "", errors.New("dashboard token not found (is `ssg serve` running?)")
	}
	return tf.Token, nil
}

func termSendCloseSocket(conn *wsclient.Conn, sendErr error, readDone <-chan struct{}) {
	if sendErr == nil {
		_ = conn.WriteClose(1000)
		select {
		case <-readDone:
		case <-time.After(termSendCloseWait):
		}
	}
	nc, _ := conn.Raw()
	_ = nc.Close()
}

func termSendCheckArgs(a termSendArgs) error {
	if strings.TrimSpace(a.ID) == "" {
		return errors.New("session id is required")
	}
	if own := strings.TrimSpace(os.Getenv(terminal.EnvTerminalSessionID)); !a.Self && own != "" && own == strings.TrimSpace(a.ID) {
		return fmt.Errorf("refused: %q is the pane that runs this command. Use --self to send to it", a.ID)
	}
	if a.Text == "" && !a.Enter {
		return errors.New("nothing to send (the text is empty and --enter is not set)")
	}
	if len(a.Text) > termSendMaxBytes {
		return fmt.Errorf("text is too long (%d bytes, limit %d)", len(a.Text), termSendMaxBytes)
	}
	return nil
}

type termSendReader struct {
	mu     sync.Mutex
	srvErr string
	done   chan struct{}
}

func (r *termSendReader) run(conn *wsclient.Conn) {
	defer close(r.done)
	for {
		op, msg, err := conn.ReadMessageOp()
		if err != nil {
			return
		}
		if typ, text, ok := termSendControl(op, msg); ok && typ == "error" {
			r.mu.Lock()
			if r.srvErr == "" {
				r.srvErr = text
			}
			r.mu.Unlock()
		}
	}
}

func termSendWriteFrames(conn *wsclient.Conn, frames [][]byte, enter bool, res *termSendResult) error {
	for i, f := range frames {
		if enter && i == len(frames)-1 && len(frames) > 1 {
			time.Sleep(termSendEnterDelay)
		}
		if err := conn.WriteText(f); err != nil {
			return fmt.Errorf("connection lost after %d of %d frames: %w", i, len(frames), err)
		}
		res.Frames++
	}
	return nil
}

func termSendReadStdin(in io.Reader) (string, error) {
	b, err := io.ReadAll(io.LimitReader(in, termSendMaxBytes+1))
	if err != nil {
		return "", fmt.Errorf("read standard input: %w", err)
	}
	if len(b) > termSendMaxBytes {
		return "", fmt.Errorf("standard input is too long (limit %d bytes)", termSendMaxBytes)
	}
	return string(b), nil
}

func termSendCollectText(cmd *cobra.Command, a *termSendArgs, useStdin bool) error {
	textSet := cmd.Flags().Changed("text")
	switch {
	case textSet && useStdin:
		return errors.New("use only one of --text and --stdin")
	case !textSet && !useStdin:
		return errors.New("one of --text and --stdin is required")
	case useStdin:
		text, err := termSendReadStdin(cmd.InOrStdin())
		if err != nil {
			return err
		}
		a.Text = text
	}
	return nil
}

func termSendPrintResult(cmd *cobra.Command, res termSendResult, jsonOut bool) error {
	if jsonOut {
		b, err := json.Marshal(res)
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), string(b))
		return nil
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "sent %d bytes to %s\n", res.Bytes, res.ID)
	return nil
}

func newTerminalSendCmd() *cobra.Command {
	var a termSendArgs
	var useStdin, jsonOut bool
	cmd := &cobra.Command{
		Use:   "send <id> (--text <s> | --stdin) [--enter] [--self] [--json]",
		Short: "Type text into an existing governed terminal session",
		Long: "Type text into one existing governed terminal session. The command connects\n" +
			"to the terminal WebSocket of the running `ssg serve`, sends the text as\n" +
			"input frames, and closes the socket.\n\n" +
			"Use --text for the text, or --stdin to read it from standard input. Use only\n" +
			"one of them. The command sends every byte as it is.\n" +
			"--enter sends the Enter key (a carriage return) after the text. The Enter key\n" +
			"goes in its own frame, a short time after the text.\n\n" +
			"The command sends no resize frame, so it does not change the pane size.\n" +
			"It refuses the pane that runs it (SSG_TERMINAL_SESSION_ID) unless you set --self.\n" +
			"It also refuses a text that has a line which names a governance command that\n" +
			"only a person may run (rule sync, hub pull, rule install or uninstall, mode off):\n" +
			"the guard of a pane treats a line at its prompt as typed by a person.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a.ID = args[0]
			if err := termSendCollectText(cmd, &a, useStdin); err != nil {
				return err
			}
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			res, err := termSend(ctx, a)
			if err != nil {
				return err
			}
			return termSendPrintResult(cmd, res, jsonOut)
		},
	}
	f := cmd.Flags()
	f.StringVar(&a.Text, "text", "", "text to type into the session")
	f.BoolVar(&useStdin, "stdin", false, "read the text from standard input")
	f.BoolVar(&a.Enter, "enter", false, "send the Enter key (a carriage return) after the text")
	f.BoolVar(&a.Self, "self", false, "allow the pane that runs this command (SSG_TERMINAL_SESSION_ID)")
	f.BoolVar(&jsonOut, "json", false, "print the result as JSON")
	return cmd
}
