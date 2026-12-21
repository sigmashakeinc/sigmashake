package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/sigmashakeinc/ssg-go/internal/chatbridge"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	chatSpawnCols       = 120
	chatSpawnRows       = 40
	chatFirstOutputWait = 2 * time.Second
	chatScreenPeekBytes = 64 << 10
	chatSubscribeBuf    = 64
)

var (
	errChatNoSession  = errors.New("chatbridge: no such terminal session")
	errChatUngoverned = errors.New("chatbridge: refusing to run an ungoverned terminal session ([terminal].govern is off)")
)

func terminalAgentLaunch(ag terminal.Agent, sess *terminal.Session, acct *terminal.ClaudeAccount, prefix string) string {
	return terminalWrapLaunch(sess, acct, prefix+ag.BuildLaunch(sess.AgentSessionIDSnapshot()))
}

func terminalWrapLaunch(sess *terminal.Session, acct *terminal.ClaudeAccount, launch string) string {
	return terminalWrapLaunchFamily(terminal.RunningShellFamily(sess.ShellPref, runtime.GOOS), sess, acct, launch)
}

type chatSpawner struct {
	hub         func() *terminal.Hub
	store       func() *terminal.ClaudeAccountStore
	agents      func() []terminal.AgentStatus
	homeDir     func() string
	goos        string
	firstOutput time.Duration

	glob func(pattern string) ([]string, error)

	mu      sync.Mutex
	dirs    map[string]string
	found   map[string]string
	screens map[string]chatScreenMemo
}

const chatScreenMemoMax = 256

type chatScreenMemo struct {
	end               uint64
	epoch             string
	cols, rows, lines int
	text              string
}

func newChatSpawner(r *Router) *chatSpawner {
	return &chatSpawner{
		hub:         func() *terminal.Hub { return r.termHub },
		store:       func() *terminal.ClaudeAccountStore { return claudeAccountStoreFunc() },
		agents:      terminal.DetectAgents,
		homeDir:     func() string { h, _ := os.UserHomeDir(); return h },
		goos:        runtime.GOOS,
		firstOutput: chatFirstOutputWait,
		dirs:        map[string]string{},
	}
}

func (s *chatSpawner) Agents() []chatbridge.AgentInfo {
	out := []chatbridge.AgentInfo{}
	for _, st := range s.agents() {
		if st.Available {
			out = append(out, chatbridge.AgentInfo{ID: st.Agent.ID, Label: st.Agent.Label})
		}
	}
	return out
}

func (s *chatSpawner) Accounts() []string {
	accts, err := s.store().List()
	if err != nil {
		return nil
	}
	var ids []string
	for _, a := range accts {
		if a.Enabled {
			ids = append(ids, a.ID)
		}
	}
	return ids
}

func validateChatProjectDir(dir string) error {
	if dir == "" || strings.ContainsFunc(dir, unicode.IsControl) {
		return errors.New("chatbridge: project dir is empty or contains control characters")
	}
	if err := terminal.CheckPromptForPOSIXTyping(dir); err != nil {
		return fmt.Errorf("chatbridge: project dir %q cannot be typed into a shell: %w", dir, err)
	}
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("chatbridge: project dir %q is not absolute", dir)
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return fmt.Errorf("chatbridge: project dir %q is not an existing directory", dir)
	}
	return nil
}

func (s *chatSpawner) findAgent(id string) (terminal.Agent, error) {
	for _, st := range s.agents() {
		if st.Agent.ID == id {
			if !st.Available {
				return terminal.Agent{}, fmt.Errorf("chatbridge: agent %q is not installed", id)
			}
			return st.Agent, nil
		}
	}
	return terminal.Agent{}, fmt.Errorf("chatbridge: unknown agent %q", id)
}

func (s *chatSpawner) resolveAccount(agent, want string) (*terminal.ClaudeAccount, error) {
	if want == "" {
		return nil, nil
	}
	if agent != "claude" {
		return nil, errors.New(`chatbridge: an account requires agent "claude"`)
	}
	if !terminal.ValidClaudeAccountID(want) {
		return nil, fmt.Errorf("chatbridge: invalid claude account id %q", want)
	}
	store := s.store()
	a, err := store.Get(want)
	if err != nil {
		return nil, err
	}
	if !a.Enabled {
		return nil, fmt.Errorf("chatbridge: claude account %q is disabled", want)
	}
	if err := store.VerifyGoverned(a); err != nil {
		return nil, err
	}
	return &a, nil
}

func chatLaunchLine(family terminal.ShellFamily, dir, launch string) string {
	return "cd " + terminal.QuoteForShell(family, dir) + " && " + launch + " || exit\r"
}

func (s *chatSpawner) Spawn(req chatbridge.SpawnRequest) (chatbridge.SessionInfo, error) {
	info, err := s.spawn(req)
	if err != nil {
		log.Printf("[chatbridge] spawn failed: agent=%q: %v", req.Agent, err)
		return info, err
	}
	log.Printf("[chatbridge] spawned session=%s agent=%s", info.ID, info.Agent)
	return info, nil
}

func (s *chatSpawner) spawn(req chatbridge.SpawnRequest) (chatbridge.SessionInfo, error) {
	if err := validateChatProjectDir(req.ProjectDir); err != nil {
		return chatbridge.SessionInfo{}, err
	}
	ag, err := s.findAgent(req.Agent)
	if err != nil {
		return chatbridge.SessionInfo{}, err
	}
	family := terminal.ShellFamilyFor("", s.goos)
	if family != terminal.ShellPOSIX {
		return chatbridge.SessionInfo{}, errors.New("chatbridge: chat sessions need a POSIX shell (`cd … && exec …`)")
	}
	acct, err := s.resolveAccount(ag.ID, req.Account)
	if err != nil {
		return chatbridge.SessionInfo{}, err
	}
	acctID := ""
	if acct != nil {
		acctID = acct.ID
	}
	title := req.Title
	if title == "" {
		title = "chat · " + ag.ID
	}
	hub := s.hub()
	sess, err := hub.CreateWithClaudeAccount(title, chatSpawnCols, chatSpawnRows, ag.ID, "", nil, acctID)
	if err != nil {
		return chatbridge.SessionInfo{}, fmt.Errorf("chatbridge: create session: %w", err)
	}
	if !sess.Governed() {
		hub.Kill(sess.ID)
		return chatbridge.SessionInfo{}, errChatUngoverned
	}
	launch := terminalAgentLaunch(ag, sess, acct, "exec ")
	launch = terminal.WithRemoteControlName(family, launch, chatRemoteControlName(req.Project, sess.ID))
	line := chatLaunchLine(family, req.ProjectDir, launch)
	if err := typeLineWhenReady(sess, s.firstOutput, line); err != nil {
		hub.Kill(sess.ID)
		return chatbridge.SessionInfo{}, fmt.Errorf("chatbridge: type launch line: %w", err)
	}
	s.mu.Lock()
	s.dirs[sess.ID] = req.ProjectDir
	s.mu.Unlock()
	return chatbridge.SessionInfo{ID: sess.ID, Agent: ag.ID, Project: req.Project, Account: acctID}, nil
}

func chatRemoteControlName(project, sessionID string) string {
	clean := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r < 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '_' || r == '-') {
				return r
			}
			return '-'
		}, s)
	}
	short := sessionID
	if len(short) > 8 {
		short = short[:8]
	}
	name := "ssg-" + clean(project) + "-" + clean(short)
	for strings.Contains(name, "--") {
		name = strings.ReplaceAll(name, "--", "-")
	}
	return name
}

func (s *chatSpawner) SetTitle(id, expect, title string) (bool, error) {
	sess, err := s.session(id)
	if err != nil {
		return false, err
	}
	return sess.SetTitleIf(expect, title), nil
}

func (s *chatSpawner) session(id string) (*terminal.Session, error) {
	if sess := s.hub().Get(id); sess != nil {
		return sess, nil
	}
	return nil, errChatNoSession
}

func (s *chatSpawner) AcquireInputLane(ctx context.Context, id string) (func(), error) {
	sess, err := s.session(id)
	if err != nil {
		return nil, err
	}
	return sess.AcquireInputLane(ctx)
}

var _ chatbridge.InputLaner = (*chatSpawner)(nil)

func (s *chatSpawner) Write(id, text string) error {
	sess, err := s.session(id)
	if err != nil {
		return err
	}
	sess.NoteOperatorInput()
	sess.NoteOperatorBytes([]byte(text))
	_, err = sess.Write([]byte(text))
	return err
}

func (s *chatSpawner) WriteAnswer(id, text string) error {
	sess, err := s.session(id)
	if err != nil {
		return err
	}
	sess.NoteOperatorInput()
	_, err = sess.Write([]byte(text))
	return err
}

var _ chatbridge.AnswerWriter = (*chatSpawner)(nil)

type chatAnswerPort struct{ *chatSpawner }

func (p chatAnswerPort) Write(id, text string) error { return p.chatSpawner.WriteAnswer(id, text) }

func (s *chatSpawner) LiveSessions() []chatbridge.SessionMeta {
	hub := s.hub()
	if hub == nil {
		return nil
	}
	var out []chatbridge.SessionMeta
	for _, sess := range hub.List() {
		if sess.ID == terminal.SharedExecSessionID || sess.IsDormant() {
			continue
		}
		out = append(out, chatbridge.SessionMeta{ID: sess.ID, Title: sess.TitleSnapshot(), Host: sess.Host,
			Agent: sess.AgentSnapshot(), Cwd: sess.Cwd, LastOutput: sess.LastOutput(), OutputAt: sess.LastOutput, ShellForeground: sess.ShellInForeground, Ungoverned: !sess.Governed()})
	}
	return out
}

func (s *chatSpawner) Alive(id string) bool {
	sess, err := s.session(id)
	if alive := err == nil && !sess.IsDormant(); alive {
		return true
	}
	s.forgetScreen(id)
	return false
}

func (s *chatSpawner) forgetScreen(id string) {
	s.mu.Lock()
	delete(s.screens, id)
	s.mu.Unlock()
}

func (s *chatSpawner) Stop(id string) error {
	if !s.hub().Kill(id) {
		return errChatNoSession
	}
	s.mu.Lock()
	delete(s.dirs, id)
	delete(s.screens, id)
	s.mu.Unlock()
	return nil
}

func (s *chatSpawner) Screen(id string, maxLines int) (string, error) {
	sess, err := s.session(id)
	if err != nil {
		s.forgetScreen(id)
		return "", err
	}
	if maxLines <= 0 {
		return "", nil
	}
	end, epoch := sess.ScrollVersion()
	cols, rows := sess.Size()
	key := chatScreenMemo{end: end, epoch: epoch, cols: int(cols), rows: int(rows), lines: maxLines}
	s.mu.Lock()
	m, hit := s.screens[id]
	s.mu.Unlock()
	if hit && m.sameKey(key) {
		return m.text, nil
	}
	tail, _ := sess.Peek(chatScreenPeekBytes)
	key.text = chatbridge.RenderScreen(string(tail), key.cols, key.rows, maxLines)
	s.storeScreenMemo(id, key)
	return key.text, nil
}

func (m chatScreenMemo) sameKey(k chatScreenMemo) bool {
	return m.end == k.end && m.epoch == k.epoch &&
		m.cols == k.cols && m.rows == k.rows && m.lines == k.lines
}

func (s *chatSpawner) storeScreenMemo(id string, key chatScreenMemo) {
	s.mu.Lock()
	if s.screens == nil || len(s.screens) >= chatScreenMemoMax {
		if _, held := s.screens[id]; !held {
			s.screens = make(map[string]chatScreenMemo)
		}
	}
	s.screens[id] = key
	s.mu.Unlock()
}

func (s *chatSpawner) Subscribe(id string) (<-chan []byte, func(), error) {
	sess, err := s.session(id)
	if err != nil {
		return nil, nil, err
	}
	done := make(chan struct{})
	_, in, ok := sess.AttachObserver(done, terminal.ReplayCapMin)
	if !ok {
		return nil, nil, errChatNoSession
	}
	var once sync.Once
	cancel := func() { once.Do(func() { close(done) }) }
	out := make(chan []byte, chatSubscribeBuf)
	go func() {
		defer close(out)
		defer cancel()
		chatSubscribePump(out, in, done)
	}()
	return out, cancel, nil
}

func chatSubscribePump(out chan<- []byte, in <-chan []byte, done <-chan struct{}) {
	for {
		select {
		case <-done:
			return
		case b, open := <-in:
			if !open || b == nil {
				return
			}
			select {
			case out <- b:
			case <-done:
				return
			}
		}
	}
}

func claudeProjectSlug(dir string) string {
	return config.ClaudeProjectSlug(dir)
}

func (s *chatSpawner) claudeConfigDirFor(sess *terminal.Session) (string, bool) {
	if id := sess.ClaudeAccountSnapshot(); id != "" && id != terminal.DefaultClaudeAccountID {
		a, err := s.store().Get(id)
		if err != nil || a.ConfigDir == "" {
			return "", false
		}
		return a.ConfigDir, true
	}
	home := s.homeDir()
	if home == "" {
		return "", false
	}
	return filepath.Join(home, ".claude"), true
}

func (s *chatSpawner) TranscriptPath(id string) (string, bool) {
	sess, err := s.session(id)
	if err != nil || sess.AgentSnapshot() != "claude" {
		return "", false
	}
	sid := sess.AgentSessionIDSnapshot()
	if !terminal.ValidAgentSessionID(sid) {
		return "", false
	}
	cfg, ok := s.claudeConfigDirFor(sess)
	if !ok {
		return "", false
	}
	s.mu.Lock()
	dir, known := s.dirs[id]
	s.mu.Unlock()
	guess := ""
	if known {
		guess = filepath.Join(cfg, "projects", claudeProjectSlug(dir), sid+".jsonl")
		if _, err := os.Stat(guess); err == nil {
			return guess, true
		}
	}
	if p, ok := s.globTranscript(filepath.Join(cfg, "projects", "*", sid+".jsonl")); ok {
		return p, true
	}
	return guess, guess != ""
}

func (s *chatSpawner) globTranscript(pattern string) (string, bool) {
	s.mu.Lock()
	p, ok := s.found[pattern]
	glob := s.glob
	s.mu.Unlock()
	if ok {
		if _, err := os.Stat(p); err == nil {
			return p, true
		}
	}
	if glob == nil {
		glob = filepath.Glob
	}
	m, _ := glob(pattern)
	if len(m) == 0 {
		return "", false
	}
	s.mu.Lock()
	if s.found == nil || len(s.found) >= chatScreenMemoMax {
		s.found = map[string]string{}
	}
	s.found[pattern] = m[0]
	s.mu.Unlock()
	return m[0], true
}

const terminalDefaultTitle = "terminal"

func terminalFeedTitle(layoutTitles map[string]string, id, sessionTitle string) string {
	if t, ok := layoutTitles[id]; ok {
		return t
	}
	if t := strings.TrimSpace(sessionTitle); t != "" && t != terminalDefaultTitle {
		return sessionTitle
	}
	return ""
}

func (s *chatSpawner) Sessions() []chatbridge.SessionInfo {
	hub := s.hub()
	if hub == nil {
		return nil
	}
	cwdByID := map[string]string{}
	for _, wm := range hub.Workspaces() {
		if ws, ok := hub.Workspace(wm.ID); ok {
			for _, sm := range ws.Sessions {
				cwdByID[sm.ID] = sm.Cwd
			}
		}
	}
	list := hub.List()
	titles := hub.DisplayTitles()
	out := make([]chatbridge.SessionInfo, 0, len(list))
	for _, sess := range list {
		out = append(out, chatbridge.SessionInfo{
			ID: sess.ID, Title: terminalFeedTitle(titles, sess.ID, sess.TitleSnapshot()), Agent: sess.AgentSnapshot(),
			Account: sess.ClaudeAccountSnapshot(), Host: sess.Host, Cwd: cwdByID[sess.ID],
			Live: !sess.IsDormant(), Created: sess.Created,
		})
	}
	return out
}

var _ chatbridge.MirrorSessionLister = (*chatSpawner)(nil)
