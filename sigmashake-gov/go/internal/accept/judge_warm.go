package accept

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const (
	defaultWarmMaxAge = 10 * time.Minute
	warmSpawnGap      = 10 * time.Second
)

var warmRetireWait = judgeKillDelay

var warmArgs = append(append([]string(nil), judgeArgs[:len(judgeArgs)-2]...),
	"--input-format", "stream-json", "--output-format", "stream-json", "--verbose")

var errWarmFallback = errors.New("judge: warm process unusable")

type warmer interface {
	Prewarm()
	StopWarm()
}

var _ warmer = (*ClaudeJudge)(nil)

func (e *Engine) judgeWarm(on bool) {
	w, ok := e.cfg.Judge.(warmer)
	if !ok {
		return
	}
	if on {
		w.Prewarm()
	} else {
		w.StopWarm()
	}
}

type warmPool struct {
	mu      sync.Mutex
	on      bool
	slot    *warmProc
	live    map[*warmProc]struct{}
	spawned time.Time
}

type warmProc struct {
	cmd     *exec.Cmd
	in      io.WriteCloser
	started time.Time
	sink    *resultSink
	key     string
	exited  chan struct{}
}

type resultSink struct {
	mu    sync.Mutex
	rest  []byte
	size  int
	raw   []byte
	ready chan struct{}
	once  sync.Once
}

func newResultSink() *resultSink { return &resultSink{ready: make(chan struct{})} }

func (s *resultSink) finish() { s.once.Do(func() { close(s.ready) }) }

func (s *resultSink) result() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.raw
}

func (s *resultSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.raw != nil || s.size >= maxJudgeOutput {
		return len(p), nil
	}
	s.size += len(p)
	s.rest = append(s.rest, p...)
	for {
		i := bytes.IndexByte(s.rest, '\n')
		if i < 0 {
			return len(p), nil
		}
		line := s.rest[:i]
		s.rest = s.rest[i+1:]
		if isResultLine(line) {
			s.raw, s.rest = bytes.Clone(line), nil
			s.finish()
			return len(p), nil
		}
	}
}

func isResultLine(line []byte) bool {
	var h struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(line, &h) == nil && h.Type == "result"
}

type streamUserMessage struct {
	Type    string        `json:"type"`
	Message streamContent `json:"message"`
}

type streamContent struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

func (c *ClaudeJudge) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *ClaudeJudge) maxAge() time.Duration {
	if c.WarmMaxAge > 0 {
		return c.WarmMaxAge
	}
	return defaultWarmMaxAge
}

func (c *ClaudeJudge) Prewarm() {
	c.pool.mu.Lock()
	defer c.pool.mu.Unlock()
	c.pool.on = true
	c.refillLocked()
}

func (c *ClaudeJudge) StopWarm() {
	c.pool.mu.Lock()
	defer c.pool.mu.Unlock()
	c.pool.on, c.pool.slot, c.pool.spawned = false, nil, time.Time{}
	for w := range c.pool.live {
		killWarm(w)
	}
}

func (c *ClaudeJudge) fresh(w *warmProc) bool {
	select {
	case <-w.exited:
		return false
	default:
	}
	return c.clock().Sub(w.started) < c.maxAge() && w.key == c.acctKey()
}

func (c *ClaudeJudge) refillLocked() {
	p := &c.pool
	if p.slot != nil {
		if c.fresh(p.slot) {
			return
		}
		killWarm(p.slot)
		p.slot = nil
	}
	if now := c.clock(); now.Sub(p.spawned) >= warmSpawnGap {
		p.spawned = now
		p.slot = c.startWarm(now)
	}
}

func (c *ClaudeJudge) takeWarm() *warmProc {
	c.pool.mu.Lock()
	defer c.pool.mu.Unlock()
	if !c.pool.on {
		return nil
	}
	w := c.pool.slot
	c.pool.slot = nil
	if w != nil && !c.fresh(w) {
		killWarm(w)
		w = nil
	}
	if w != nil {
		c.pool.spawned = time.Time{}
	}
	c.refillLocked()
	return w
}

func (c *ClaudeJudge) startWarm(now time.Time) *warmProc {
	bin, err := c.binary()
	if err != nil {
		return nil
	}
	dir, err := judgeCwd()
	if err != nil {
		return nil
	}
	key := c.acctKey()
	env, err := spawnEnv(key)
	if err != nil {
		return nil
	}
	w := &warmProc{key: key, started: now, sink: newResultSink(), exited: make(chan struct{})}
	cmd := exec.Command(bin, warmArgs...)
	winhide.Hide(cmd)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdout = w.sink
	cmd.WaitDelay = judgeKillDelay
	in, err := cmd.StdinPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		return nil
	}
	w.cmd, w.in = cmd, in
	if c.pool.live == nil {
		c.pool.live = map[*warmProc]struct{}{}
	}
	c.pool.live[w] = struct{}{}
	go func() {
		_ = cmd.Wait()
		w.sink.finish()
		c.pool.mu.Lock()
		delete(c.pool.live, w)
		c.pool.mu.Unlock()
		close(w.exited)
	}()
	return w
}

func killWarm(w *warmProc) { _ = w.cmd.Process.Kill() }

func retireWarm(w *warmProc) {
	_ = w.in.Close()
	wait := warmRetireWait
	go func() {
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case <-w.exited:
		case <-t.C:
			killWarm(w)
		}
	}()
}

func (c *ClaudeJudge) judgeWarm(ctx context.Context, w *warmProc, prompt string, timeout time.Duration) (Verdict, error) {
	defer retireWarm(w)
	msg, _ := json.Marshal(streamUserMessage{Type: "user", Message: streamContent{Role: "user", Content: prompt}})
	if _, err := w.in.Write(append(msg, '\n')); err != nil {
		return Verdict{}, errWarmFallback
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-w.sink.ready:
	case <-ctx.Done():
		killWarm(w)
		return Verdict{}, transport(ctx.Err())
	case <-timer.C:
		killWarm(w)
		return Verdict{}, transport(&timedOutError{timeout})
	}
	raw := w.sink.result()
	var env cliOutput
	if raw == nil || json.Unmarshal(raw, &env) != nil || env.IsError == nil {
		return Verdict{}, errWarmFallback
	}
	if *env.IsError {
		c.warmAuthFailed(w, env)
		return Verdict{}, warmErrorResult(w, env)
	}
	return parseJudgeOutput(raw)
}

func (c *ClaudeJudge) warmAuthFailed(w *warmProc, env cliOutput) {
	if !strings.HasPrefix(w.key, "+") {
		return
	}
	text := env.failText()
	if !authFailText(text, statusOf(env, text)) {
		return
	}
	dir := w.key[1:]
	log.Printf("[accept/judge] path=local (warm) account %s has no valid login (run claude auth login for it), next account", acctName(dir))
	if c.Accounts == nil {
		return
	}
	list := c.Accounts()
	if len(list) < 2 {
		return
	}
	c.acctMu.Lock()
	defer c.acctMu.Unlock()
	first := 0
	for i, d := range list {
		if d == c.acct {
			first = i
			break
		}
	}
	if list[first] == dir {
		c.acct = list[(first+1)%len(list)]
	}
}

func warmErrorResult(w *warmProc, env cliOutput) error {
	text := truncate(env.failText(), maxFailText)
	ce := &cliError{head: "judge: the CLI reported an error", text: text, status: statusOf(env, text)}
	if w.key == gatewayKey && ce.gatewayDown() {
		return transport(ce)
	}
	return errWarmFallback
}
