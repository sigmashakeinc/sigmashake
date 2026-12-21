package terminal

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	claudeTrustPollEvery = 500 * time.Millisecond
	claudeTrustWindowMax = 30 * time.Second

	claudeTrustWorkspaceTag = "Accessing workspace:"
	claudeTrustDown         = "\x1b[B"
	claudeTrustEnter        = "\r"
)

var (
	claudeTrustPoll   = claudeTrustPollEvery
	claudeTrustWindow = claudeTrustWindowMax
	claudeTrustLogf   = log.Printf
	claudeTrustLaunch = func(pane claudeTrustPane, accept string, poll, window time.Duration) {
		startClaudeTrustGoroutine(pane, accept, poll, window)
	}
)

func startClaudeTrustGoroutine(pane claudeTrustPane, accept string, poll, window time.Duration) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			if r := recover(); r != nil {
				claudeTrustLogf("[terminal/claude-trust] session %s: watcher stopped by a fault: %v", pane.paneID(), r)
			}
		}()
		watchClaudeTrust(pane, accept, poll, window)
	}()
	return done
}

var ErrClaudeTrustScope = errors.New("acceptTrustFor needs agent claude and an absolute path equal to cwd")

func ValidateClaudeTrustAccept(agent, cwd, accept string) error {
	if accept == "" {
		return nil
	}
	if agent != "claude" || !filepath.IsAbs(accept) || cwd == "" || filepath.Clean(accept) != filepath.Clean(cwd) {
		return ErrClaudeTrustScope
	}
	return nil
}

type claudeTrustPane interface {
	paneID() string
	paneAccount() string
	paneScreen() (string, bool)
	paneWrite(string) error
	paneEnded() bool
}

type sessionTrustPane struct{ s *Session }

func (p sessionTrustPane) paneID() string { return p.s.ID }

func (p sessionTrustPane) paneAccount() string {
	if id := p.s.ClaudeAccountSnapshot(); id != "" {
		return id
	}
	return DefaultClaudeAccountID
}

func (p sessionTrustPane) paneScreen() (string, bool) { return claudeScreenFresh(p.s) }

func (p sessionTrustPane) paneWrite(text string) error {
	_, err := p.s.Write([]byte(text))
	return err
}

func (p sessionTrustPane) paneEnded() bool {
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	return p.s.killed || p.s.pty == nil
}

func claudeTrustWindowLeft(created, now time.Time, window time.Duration) time.Duration {
	if created.IsZero() {
		return window
	}
	if elapsed := now.Sub(created); elapsed > 0 {
		window -= elapsed
	}
	return window
}

func StartClaudeTrustWatch(s *Session, accept string) {
	accept = strings.TrimSpace(accept)
	left := claudeTrustWindowLeft(s.Created, time.Now(), claudeTrustWindow)
	if accept == "" || left <= 0 {
		return
	}
	claudeTrustLaunch(sessionTrustPane{s}, accept, claudeTrustPoll, left)
}

func squeezeSpaces(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), ""))
}

const (
	claudeTrustTagRow   = "accessingworkspace:"
	claudeTrustQuestion = "isthisaprojectyoucreatedoroneyoutrust"
	claudeTrustNo       = "no,exit"
	claudeTrustYes      = "yes,itrustthisfolder"
	claudeTrustConfirm  = "entertoconfirm"
)

type claudeTrustDialog struct {
	path      string
	shown     bool
	yesMarked bool
}

func claudeTrustRowAbove(lines []string, from int, sub string) int {
	for i := from - 1; i >= 0; i-- {
		if strings.Contains(squeezeSpaces(lines[i]), sub) {
			return i
		}
	}
	return -1
}

func readClaudeTrustDialog(screen string) claudeTrustDialog {
	var d claudeTrustDialog
	if claudeInputBox(screen) != claudeInputNoBox {
		return d
	}
	lines := strings.Split(screen, "\n")
	end := claudeTrustLastRow(lines)
	if end < 0 || !strings.Contains(squeezeSpaces(lines[end]), claudeTrustConfirm) {
		return d
	}
	tag, question, yes, ok := claudeTrustDialogRows(lines, end)
	if !ok {
		return d
	}
	d.shown = true
	if _, rest, found := strings.Cut(strings.TrimSpace(lines[tag]), claudeTrustWorkspaceTag); found {
		d.path = readClaudeTrustPath(strings.TrimSpace(rest), lines[tag+1:question+1])
	}
	d.yesMarked = strings.HasPrefix(strings.TrimSpace(lines[yes]), "❯")
	return d
}

func claudeTrustLastRow(lines []string) int {
	end := len(lines) - 1
	for end >= 0 && strings.TrimSpace(lines[end]) == "" {
		end--
	}
	return end
}

func claudeTrustDialogRows(lines []string, end int) (tag, question, yes int, ok bool) {
	yes = claudeTrustRowAbove(lines, end, claudeTrustYes)
	if yes < 0 {
		return 0, 0, 0, false
	}
	no := claudeTrustRowAbove(lines, yes, claudeTrustNo)
	if no < 0 {
		return 0, 0, 0, false
	}
	question = claudeTrustRowAbove(lines, no, claudeTrustQuestion)
	if question < 0 {
		return 0, 0, 0, false
	}
	tag = claudeTrustRowAbove(lines, question, claudeTrustTagRow)
	if tag < 0 {
		return 0, 0, 0, false
	}
	return tag, question, yes, true
}

var claudeTrustStops = []string{
	"quicksafetycheck", claudeTrustQuestion, claudeTrustYes, claudeTrustNo, claudeTrustConfirm,
}

func readClaudeTrustPath(first string, below []string) string {
	path := first
	for _, l := range below {
		t := strings.TrimSpace(l)
		if t == "" {
			if path != "" {
				break
			}
			continue
		}
		if strings.HasPrefix(t, "❯") || containsAnyOf(squeezeSpaces(t), claudeTrustStops) {
			break
		}
		path += t
	}
	return path
}

func claudeTrustBoxClosed(screen string) bool {
	if claudeInputBox(screen) == claudeInputNoBox {
		return false
	}
	lines := strings.Split(screen, "\n")
	for i := len(lines) - 1; i >= 1; i-- {
		if _, prompt := claudePromptText(lines[i]); !prompt || !isClaudeRule(lines[i-1]) {
			continue
		}
		for _, l := range lines[i+1:] {
			if isClaudeRule(l) {
				return true
			}
		}
		return false
	}
	return false
}

func containsAnyOf(s string, subs []string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func watchClaudeTrust(pane claudeTrustPane, accept string, poll, window time.Duration) {
	watchClaudeTrustReport(pane, accept, nil, poll, window)
}

func watchClaudeTrustReport(pane claudeTrustPane, accept string, report func(open bool), poll, window time.Duration) {
	w := &claudeTrustWatch{pane: pane, deadline: time.Now().Add(window), report: report}
	if accept == "" && report == nil {
		return
	}
	if accept != "" {
		w.accept = filepath.Clean(accept)
	}
	for w.open() {
		time.Sleep(poll)
		if !w.open() {
			return
		}
		screen, ok := pane.paneScreen()
		if !ok {
			continue
		}
		if w.act(w.decide(screen)) {
			return
		}
	}
}

type claudeTrustStep int

const (
	claudeTrustWait claudeTrustStep = iota
	claudeTrustStop
	claudeTrustPressDown
	claudeTrustPressEnter
)

type claudeTrustWatch struct {
	deadline   time.Time
	pane       claudeTrustPane
	accept     string
	report     func(open bool)
	skipLogged bool
	down       bool
	shown      bool
}

func (w *claudeTrustWatch) open() bool {
	return time.Now().Before(w.deadline) && !w.pane.paneEnded()
}

func (w *claudeTrustWatch) decide(screen string) claudeTrustStep {
	d := readClaudeTrustDialog(screen)
	if d.shown {
		w.noteDialog(true)
	}
	if !d.shown {
		if claudeTrustBoxClosed(screen) {
			w.noteDialog(false)
			return claudeTrustStop
		}
		return claudeTrustWait
	}
	if w.accept == "" || d.path != w.accept {
		w.logOtherFolder()
		return claudeTrustWait
	}
	if !w.down {
		return claudeTrustPressDown
	}
	if !d.yesMarked {
		return claudeTrustWait
	}
	return claudeTrustPressEnter
}

func (w *claudeTrustWatch) noteDialog(shown bool) {
	if w.report == nil || shown == w.shown {
		return
	}
	w.shown = shown
	w.report(shown)
}

func (w *claudeTrustWatch) logOtherFolder() {
	if w.skipLogged {
		return
	}
	w.skipLogged = true
	if w.accept == "" {
		claudeTrustLogf("[terminal/claude-trust] session %s account %s: trust dialog open after relaunch, the folder is not trusted on the earlier account, no key sent: answer it in the pane",
			w.pane.paneID(), w.pane.paneAccount())
		return
	}
	claudeTrustLogf("[terminal/claude-trust] session %s account %s: trust dialog for another folder than %s, no key sent",
		w.pane.paneID(), w.pane.paneAccount(), w.accept)
}

func (w *claudeTrustWatch) act(step claudeTrustStep) bool {
	switch step {
	case claudeTrustStop:
		return true
	case claudeTrustPressDown:
		return w.pressDown()
	case claudeTrustPressEnter:
		w.pressEnter()
		return true
	}
	return false
}

func (w *claudeTrustWatch) pressDown() bool {
	if !w.open() || w.pane.paneWrite(claudeTrustDown) != nil {
		return true
	}
	w.down = true
	return false
}

func (w *claudeTrustWatch) pressEnter() {
	if !w.open() {
		return
	}
	if w.pane.paneWrite(claudeTrustEnter) == nil {
		claudeTrustLogf("[terminal/claude-trust] session %s account %s: accepted folder trust for %s",
			w.pane.paneID(), w.pane.paneAccount(), w.accept)
		w.noteDialog(false)
	}
}

var claudeRelaunchTrustLaunch = func(pane claudeTrustPane, accept string, report func(open bool), poll, window time.Duration) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				claudeTrustLogf("[terminal/claude-trust] session %s: watcher stopped by a fault: %v", pane.paneID(), r)
			}
		}()
		watchClaudeTrustReport(pane, accept, report, poll, window)
	}()
}

type relaunchTrustPane struct {
	sessionTrustPane
	account string
}

func (p relaunchTrustPane) paneAccount() string { return p.account }

func claudeFolderTrustedOn(store *ClaudeAccountStore, account, folder string) bool {
	if store == nil || folder == "" {
		return false
	}
	path, ok := claudeTrustJSONPath(store, account)
	if !ok {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var doc claudeTrustProjectsDoc
	if json.Unmarshal(data, &doc) != nil {
		return false
	}
	return doc.folderTrusted(folder)
}

type claudeTrustProjectsDoc struct {
	Projects map[string]struct {
		HasTrustDialogAccepted bool `json:"hasTrustDialogAccepted"`
	} `json:"projects"`
}

func (d claudeTrustProjectsDoc) folderTrusted(folder string) bool {
	for dir := filepath.Clean(folder); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if d.Projects[dir].HasTrustDialogAccepted {
			return true
		}
	}
	return false
}

func claudeTrustJSONPath(store *ClaudeAccountStore, account string) (string, bool) {
	path := store.homeClaudeJSON
	if account != "" && account != DefaultClaudeAccountID {
		a, err := store.Get(account)
		if err != nil || a.ConfigDir == "" {
			return "", false
		}
		path = filepath.Join(a.ConfigDir, ".claude.json")
	}
	return path, path != ""
}

func (s *Session) startClaudeRelaunchTrustWatch(from, to string) (answers bool) {
	s.noteClaudeTrustOpen(false, to)
	accept := ""
	if cwd := strings.TrimSpace(s.capturedCwd()); cwd != "" && filepath.IsAbs(cwd) {
		if folder := filepath.Clean(cwd); claudeFolderTrustedOn(ActiveClaudeAccountStore(), from, folder) {
			accept = folder
		}
	}
	report := func(open bool) { s.noteClaudeTrustOpen(open, to) }
	claudeRelaunchTrustLaunch(relaunchTrustPane{sessionTrustPane{s}, to}, accept, report, claudeTrustPoll, claudeTrustWindow)
	return accept != ""
}
