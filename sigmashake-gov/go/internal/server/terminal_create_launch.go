package server

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const terminalFirstOutputWait = 2 * time.Second

const terminalCreateReadyWait = 15 * time.Second

var terminalLaunchWG sync.WaitGroup

const terminalLaunchDrainWait = 2 * time.Second

func drainTerminalLaunches(wait time.Duration) bool {
	return drainLaunchGroup(&terminalLaunchWG, wait)
}

func drainLaunchGroup(wg *sync.WaitGroup, wait time.Duration) bool {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}

var terminalLaunchGo = func(fn func()) {
	terminalLaunchWG.Add(1)
	go func() {
		defer terminalLaunchWG.Done()
		fn()
	}()
}

var terminalTypeLine = typeLineOnPty

var terminalShellReady = func(sess *terminal.Session) bool {
	tail, _ := sess.Peek(256)
	return len(tail) > 0
}

func typeLineWhenReady(sess *terminal.Session, wait time.Duration, line string) error {
	return typeLineOnPty(sess, sess.CurrentPty(), wait, line)
}

func typeLineOnPty(sess *terminal.Session, pty terminal.Pty, wait time.Duration, line string) error {
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		if sess.CurrentPty() != pty {
			return terminal.ErrSessionNotLive
		}
		if terminalShellReady(sess) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	f := terminal.RunningShellFamily(sess.ShellPref, runtime.GOOS)
	_, err := sess.WriteToPty(pty, []byte(terminal.WithTypedRunIn(f, line)))
	return err
}

type terminalCreateLaunchPlan struct {
	agent          terminal.Agent
	prompt         string
	cwd            string
	resumeID       string
	fork           bool
	permissionMode string
	model          string
	settingsPath   string
	newDefaults    terminal.ClaudeNewSessionDefaults
}

func validateTerminalCwd(dir string) error {
	return validateTerminalCwdOn(runtime.GOOS, dir)
}

func validateTerminalCwdOn(goos, dir string) error {
	if strings.ContainsFunc(dir, unicode.IsControl) {
		return errors.New("cwd contains control characters")
	}
	if isUNCOrDevicePath(goos, dir) {
		return fmt.Errorf("cwd %q is a UNC or device path (network share); use a local drive path", dir)
	}
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("cwd %q is not an absolute path", dir)
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return fmt.Errorf("cwd %q is not an existing directory", dir)
	}
	return nil
}

func validateResumeSessionID(w http.ResponseWriter, body terminalCreateRequest) (string, bool) {
	if body.ResumeSessionID == nil {
		return "", true
	}
	if body.Agent != "claude" {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, `"resumeSessionId" requires agent "claude"`)
		return "", false
	}
	id, ok := terminal.NormalizeResumeSessionID(*body.ResumeSessionID)
	if !ok {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, `"resumeSessionId" is not a UUID`)
		return "", false
	}
	return id, true
}

func validateCreateLaunch(w http.ResponseWriter, body terminalCreateRequest) (terminalCreateLaunchPlan, bool) {
	plan := terminalCreateLaunchPlan{prompt: body.Prompt, cwd: body.Cwd}
	if body.Prompt == "" && body.Cwd == "" {
		return plan, true
	}

	if body.Prompt != "" && !validateCreatePrompt(w, body, &plan) {
		return plan, false
	}

	if body.Cwd != "" {
		if err := validateTerminalCwd(body.Cwd); err != nil {
			writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidCwd, err.Error())
			return plan, false
		}
	}

	if createLaunchUngoverned(body) {
		writeTerminalError(w, http.StatusConflict, errCodeTermUngovernedLaunch,
			`refusing a "prompt" or "cwd" for an ungoverned terminal session`)
		return plan, false
	}
	return plan, true
}

func validateCreatePrompt(w http.ResponseWriter, body terminalCreateRequest, plan *terminalCreateLaunchPlan) bool {
	if body.Agent == "" {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidPrompt, `"prompt" requires an "agent"`)
		return false
	}
	ag, known := terminal.AgentByID(body.Agent)
	if !known {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidPrompt, fmt.Sprintf("unknown agent %q", body.Agent))
		return false
	}
	if !ag.PositionalPrompt {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidPrompt, fmt.Sprintf("agent %q does not support a launch prompt", body.Agent))
		return false
	}
	plan.agent = ag
	if err := terminal.ValidateLaunchPrompt(body.Prompt); err != nil {
		if errors.Is(err, terminal.ErrLaunchPromptTooLarge) {
			writeTerminalError(w, http.StatusRequestEntityTooLarge, errCodeTermPromptTooLarge, err.Error())
			return false
		}
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidPrompt, err.Error())
		return false
	}
	return true
}

func createLaunchUngoverned(body terminalCreateRequest) bool {
	return (body.Govern != nil && !*body.Govern) || !config.TerminalGoverned()
}

func buildCreatePromptLine(sess *terminal.Session, plan terminalCreateLaunchPlan, acct *terminal.ClaudeAccount) (string, bool) {
	f, err := sess.PromptShellFamily(plan.prompt)
	if err != nil {
		return "", false
	}
	build := func(f terminal.ShellFamily, id, prompt, mode string) (string, bool) {
		return plan.agent.BuildLaunchWithPromptModeWith(f, id, prompt, mode, plan.newDefaults)
	}
	if plan.resumeID != "" {
		build = plan.agent.BuildResumeLaunchWithPromptMode
	}
	if plan.fork {
		build = func(f terminal.ShellFamily, newID, prompt, mode string) (string, bool) {
			return plan.agent.BuildForkLaunchWithPromptMode(f, plan.resumeID, newID, prompt, mode)
		}
	}
	launch, ok := build(f, sess.AgentSessionIDSnapshot(), plan.prompt, plan.permissionMode)
	if !ok {
		return "", false
	}
	return terminalWrapLaunchFamily(f, sess, acct, launch), true
}

func terminalWrapLaunchFamily(f terminal.ShellFamily, sess *terminal.Session, acct *terminal.ClaudeAccount, launch string) string {
	if acct != nil {
		return claudeAccountStoreFunc().ClaudeLaunchCommandWindow(f, *acct, launch, sess.WindowAgentBudget())
	}
	return sess.WithWindowAgentBudget(f, launch)
}

const (
	errCodeTermLaunchBlocked = "SSG-TERM-0020"
	errMsgTermLaunchBlocked  = "launch line blocked by tamper protect"
)

func createLaunchTamperBlocked(line string) bool {
	return terminal.LaunchLineTamperBlocked(line)
}

func (r *Router) endTamperBlockedLaunch(w http.ResponseWriter, sess *terminal.Session) {
	r.termHub.Kill(sess.ID)
	log.Printf("[terminal/create] session %s: launch line blocked by tamper protect; nothing typed, session ended", sess.ID)
	writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
		"error":    errMsgTermLaunchBlocked,
		"code":     errCodeTermLaunchBlocked,
		"launched": false,
	})
}

func noteCreateLaunchPrompt(sess *terminal.Session, plan terminalCreateLaunchPlan) {
	if plan.resumeID == "" && !plan.fork {
		sess.NoteAgentLaunchPrompt(plan.prompt, plan.permissionMode)
	}
}

func (r *Router) typeCreateLaunch(w http.ResponseWriter, sess *terminal.Session, plan terminalCreateLaunchPlan, acct *terminal.ClaudeAccount, afterTyped func()) bool {
	if plan.prompt == "" {
		if afterTyped != nil {
			afterTyped()
		}
		return true
	}
	if _, err := sess.PromptShellFamily(plan.prompt); err != nil {
		r.termHub.Kill(sess.ID)
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidPrompt, err.Error())
		return false
	}
	launch, ok := buildCreatePromptLine(sess, plan, acct)
	if !ok {
		r.termHub.Kill(sess.ID)
		writeTerminalError(w, http.StatusInternalServerError, errCodeTermCreateFailed, "could not build the agent launch line")
		return false
	}
	if createLaunchTamperBlocked(launch) {
		r.endTamperBlockedLaunch(w, sess)
		return false
	}
	r.emergencyRT().Ledger().NoteSpawn(sess.ID, plan.prompt)
	line := launch + "\r"
	pty := sess.SpawnedPty()
	sess.NoteAgentLaunchPending()
	noteCreateLaunchPrompt(sess, plan)
	terminalLaunchGo(func() {
		if err := terminalTypeLine(sess, pty, terminalCreateReadyWait, line); err != nil {
			log.Printf("[terminal/create] session %s: launch line not typed: %v", sess.ID, err)
			return
		}
		if acct != nil {
			sess.NoteClaudeServeLaunch(acct.ID)
		}
		if afterTyped != nil {
			afterTyped()
		}
	})
	return true
}
