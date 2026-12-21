//go:build !windows

package server

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const reexecSupportedOnPlatform = true

var reexecSelfCheckTimeout = ReexecSelfCheckTimeout

var reexecExecFn = syscall.Exec

var reexecVersionRe = lazyRe(`\d+\.\d+\.\d+`)

func reexecSelfCheck(binaryPath string) error {
	if reexecIsRunningImage(binaryPath) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), reexecSelfCheckTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binaryPath, "--version")
	winhide.Hide(cmd)
	cmd.Env = reexecSelfCheckEnv()
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("server: reexec: self-check of %s failed: %w", binaryPath, err)
	}
	if !reexecVersionRe().Match(out) {
		return fmt.Errorf("server: reexec: self-check of %s printed no version", binaryPath)
	}
	return nil
}

func reexecIsRunningImage(binaryPath string) bool {
	target, err := os.Stat(binaryPath)
	if err != nil {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	cur, err := os.Stat(exe)
	return err == nil && os.SameFile(cur, target)
}

func reexecSelfCheckEnv() []string {
	return stripReexecHandoffEnv(os.Environ())
}

func (s *Server) performReexec(binaryPath string) error {
	binaryPath, err := resolveReexecTarget(binaryPath)
	if err != nil {
		return err
	}

	st := newReexecStageTimer()
	pressureBegin := sampleHostPressure()

	endStage := st.begin("selfcheck")
	err = reexecSelfCheck(binaryPath)
	endStage()
	if err != nil {
		return err
	}

	prewarm := prewarmReexecTarget(binaryPath)
	st.add("prewarm", prewarm)
	endStage = st.begin("drain")
	drainTerminalLaunches(terminalLaunchDrainWait)
	endStage()
	endStage = st.begin("ws_probe")
	wsHandoffOK := reexecWSHandoffSupportFn(binaryPath)
	endStage()

	endStage = st.begin("shrink")
	fmt.Fprint(reexecLogOut, shrinkForReexec())
	endStage()

	endStage = st.begin("listen_dup")
	fd, restoreListen, err := s.prepareListenFDDup()
	endStage()
	if err != nil {
		return err
	}
	armed := true
	defer func() {
		if armed {
			restoreListen()
		}
	}()

	env := s.reexecBaseEnv(fd, prewarm)
	env, err = s.preparePTYInherit(env, st)
	if err != nil {
		return err
	}

	endStage = st.begin("origin_stop")
	watcherRan := s.stopOriginWatchForExec()
	endStage()

	endStage = st.begin("flush_freeze")
	env = s.flushAndFreezeSockets(env)
	endStage()

	env = upsertEnv(env, envReexecBeginNS, strconv.FormatInt(time.Now().UnixNano(), 10))
	endStage = st.begin("pause_accept")
	resumeAccept := s.pauseAccept()
	endStage()
	endStage = st.begin("close_sockets")
	env, closeRes, handoff := s.closeSocketsForExec(env, wsHandoffOK)
	endStage()

	argv := reexecArgv(binaryPath, os.Args)
	fmt.Fprint(reexecLogOut, closeRes.reexecLine())
	fmt.Fprint(reexecLogOut, s.connTrack.reexecInFlightLine(time.Now()))
	stagesLine, stagesEnv := st.finish(pressureBegin, sampleHostPressure())
	fmt.Fprint(reexecLogOut, stagesLine)
	env = upsertEnv(env, envReexecStagesMS, stagesEnv)
	if nonce := s.router.armSessionHandoff(); nonce != "" {
		env = upsertEnv(env, envSessionHandoffNonce, nonce)
	} else {
		env = dropEnv(env, envSessionHandoffNonce)
	}
	env = upsertEnv(env, envReexecAtNS, strconv.FormatInt(time.Now().UnixNano(), 10))

	failed := func(err error) error {
		restoreListen()
		armed = false
		resumeAccept()
		s.rollbackReexec(handoff, watcherRan)
		return err
	}

	syscall.ForkLock.Lock()
	unlockAfterFailure := func() {
		s.setExecCloexec(fd, handoff)
		syscall.ForkLock.Unlock()
	}
	if err := s.clearExecCloexec(fd, handoff); err != nil {
		unlockAfterFailure()
		return failed(err)
	}
	armed = false
	releasePaneSignals := terminal.HoldPaneSignalsForExec()
	execErr := reexecExecFn(binaryPath, argv, env)
	releasePaneSignals()
	unlockAfterFailure()
	return failed(fmt.Errorf("server: reexec: syscall.Exec: %w", execErr))
}

func resolveReexecTarget(binaryPath string) (string, error) {
	if binaryPath == "" {
		exe, err := os.Executable()
		if err != nil {
			return "", fmt.Errorf("server: reexec: resolve executable: %w", err)
		}
		binaryPath = exe
	}
	fi, err := os.Stat(binaryPath)
	if err != nil {
		return "", fmt.Errorf("server: reexec: stat binary: %w", err)
	}
	if fi.IsDir() || fi.Mode()&0o111 == 0 {
		return "", fmt.Errorf("server: reexec: binary not executable: %s", binaryPath)
	}
	return binaryPath, nil
}

func (s *Server) reexecBaseEnv(fd int, prewarm time.Duration) []string {
	env := append([]string{}, os.Environ()...)
	env = upsertEnv(env, envListenFD, fmt.Sprintf("%d", fd))
	bootID := s.serveBootID
	if bootID == "" {
		bootID = resolveServeBootID()
		s.serveBootID = bootID
	}
	env = upsertEnv(env, envServeBootID, bootID)
	env = upsertEnv(env, envServeReexec, "1")
	env = s.reexecPluginKeyEnv(env)
	return upsertEnv(env, envReexecPrewarmNS, strconv.FormatInt(prewarm.Nanoseconds(), 10))
}

func (s *Server) reexecPluginKeyEnv(env []string) []string {
	if s.router != nil {
		if st := s.router.ownerState(); st != nil && st.cur == "" {
			if v := authOffPluginKeyForExec(); v != "" {
				return upsertEnv(env, envPluginAuthOffKey, v)
			}
		}
	}
	return dropEnv(env, envPluginAuthOffKey)
}

func (s *Server) preparePTYInherit(env []string, st *reexecStageTimer) ([]string, error) {
	if s.router == nil || s.router.termHub == nil {
		return env, nil
	}
	endStage := st.begin("pty_inherit")
	termEnv, terr := s.router.termHub.PrepareExecInheritTimed(func(stage string, d time.Duration) {
		st.add("pty_"+stage, d)
	})
	endStage()
	if terr != nil {
		return nil, fmt.Errorf("server: reexec: prepare PTY inherit: %w", terr)
	}
	for _, kv := range termEnv {
		env = upsertEnvKV(env, kv)
	}
	return env, nil
}

func (s *Server) flushAndFreezeSockets(env []string) []string {
	if s.router == nil {
		return env
	}
	s.router.reattach.flush(reattachFlushWait)
	if ids := s.router.termWS.freezeForRestart(); len(ids) > 0 {
		env = upsertEnv(env, envReexecAttached, strings.Join(ids, ","))
	}
	return env
}

func (s *Server) closeSocketsForExec(env []string, wsHandoffOK bool) ([]string, wsCloseResult, *wsHandoff) {
	if s.router == nil {
		return env, wsCloseResult{}, nil
	}
	if !wsHandoffOK {
		fmt.Fprint(reexecLogOut, "[serve] reexec: target has no ws hand-off, closing with the reply wait\n")
		return env, s.router.termWS.closeForRestartResult(terminalWSRestartWait.Get()), nil
	}
	closeRes, handoff := s.router.termWS.closeForRestartHandoff(terminalWSRestartWait.Get())
	if v := handoff.envValue(); v != "" {
		env = upsertEnv(env, envReexecWSFDs, v)
	}
	return env, closeRes, handoff
}

func (s *Server) rollbackReexec(handoff *wsHandoff, watcherRan bool) {
	if s.router != nil {
		s.router.termWS.reopen()
		if s.router.termHub != nil {
			s.router.termHub.DisarmExecInherit()
		}
		s.router.discardSessionHandoff()
	}
	handoff.abort()
	s.restartOriginWatch(watcherRan)
}

func (s *Server) setExecCloexec(fd int, handoff *wsHandoff) {
	_, _ = unix.FcntlInt(uintptr(fd), unix.F_SETFD, unix.FD_CLOEXEC)
	if s.router != nil && s.router.termHub != nil {
		_ = s.router.termHub.SetInheritCloexec()
	}
	handoff.restoreCloexec()
}

func (s *Server) clearExecCloexec(fd int, handoff *wsHandoff) error {
	if err := clearListenCloexec(fd); err != nil {
		return err
	}
	if s.router != nil && s.router.termHub != nil {
		if err := s.router.termHub.ClearInheritCloexec(); err != nil {
			return fmt.Errorf("server: reexec: %w", err)
		}
	}
	return handoff.clearCloexec()
}

func (s *Server) stopOriginWatchForExec() bool {
	s.mu.Lock()
	stop := s.originWatchStop
	s.mu.Unlock()
	if stop == nil {
		return false
	}
	stop()
	return true
}

func (s *Server) restartOriginWatch(watcherRan bool) {
	if !watcherRan {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return
	}
	s.originWatchStop = startOriginWatch(s.hub, s.opts.OriginWatch)
	if s.originWatchStop != nil {
		fmt.Fprintln(os.Stderr, "[serve] reexec failed: origin watcher restarted")
	}
}

func (s *Server) pauseAccept() (resume func()) {
	type deadliner interface{ SetDeadline(time.Time) error }
	var paused []deadliner
	pause := func(l net.Listener) {
		if dl, ok := l.(deadliner); ok && dl.SetDeadline(time.Now()) == nil {
			paused = append(paused, dl)
		}
	}
	pause(s.listener)
	s.remoteMu.Lock()
	hs := s.remoteSv
	s.remoteMu.Unlock()
	if hs != nil {
		if ln, ok := remoteListeners.Load(hs); ok {
			pause(ln.(net.Listener))
		}
	}
	return func() {
		for _, dl := range paused {
			_ = dl.SetDeadline(time.Time{})
		}
	}
}

func reexecArgv(binaryPath string, orig []string) []string {
	out := []string{binaryPath}
	if len(orig) >= 2 {
		out = append(out, orig[1:]...)
		return out
	}
	return append(out, "serve")
}

func upsertEnv(env []string, key, value string) []string {
	prefix := key + "="
	for i, kv := range env {
		if len(kv) >= len(prefix) && kv[:len(prefix)] == prefix {
			env[i] = prefix + value
			return env
		}
	}
	return append(env, prefix+value)
}

func upsertEnvKV(env []string, kv string) []string {
	for i := 0; i < len(kv); i++ {
		if kv[i] == '=' {
			return upsertEnv(env, kv[:i], kv[i+1:])
		}
	}
	return append(env, kv)
}
