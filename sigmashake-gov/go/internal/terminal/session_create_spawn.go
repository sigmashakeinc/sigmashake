package terminal

import (
	"fmt"
	"log"
)

func checkCreateDir(dir string) error {
	if dir != "" && !usableDir(dir) {
		return ErrCreateDir
	}
	return nil
}

func createLaunchEnv(artifacts *launchArtifacts, id, agent string, createEnv map[string]string) ([]string, inferenceShell, error) {
	forgetClaudeHookState(id)
	env := buildSessionEnv(withPaneEnv(artifacts.env, id))
	ssgBin, err := resolveSsgBin()
	if err != nil {
		removeLaunchArtifacts(artifacts)
		return nil, inferenceShell{}, fmt.Errorf("terminal hub: resolve ssg binary: %w", err)
	}
	env = append(env, "SSG_BIN="+ssgBin)
	env, shell, err := applyInferenceEnvFor(overlayCreateEnv(env, createEnv, id), agent, false)
	if err != nil {
		removeLaunchArtifacts(artifacts)
		return nil, inferenceShell{}, err
	}
	return env, shell, nil
}

func spawnCreatePty(artifacts *launchArtifacts, env []string, cols, rows uint16, dir string) (Pty, string, error) {
	startDir := startCwd(dir)
	env = append(env, "PWD="+startDir)
	pty, err := createPtyInDir(artifacts.shell, artifacts.args, env, cols, rows, startDir)
	if err == nil {
		return pty, startDir, nil
	}
	removeLaunchArtifacts(artifacts)
	if checkCreateDir(dir) != nil {
		return nil, "", ErrCreateDir
	}
	return nil, "", fmt.Errorf("terminal hub: new pty: %w", err)
}

func warnUngovernedCreate(id string, governed, requestOptOut bool) {
	if governed {
		return
	}
	if requestOptOut {
		log.Printf("[terminal] WARNING: Create %s: UNGOVERNED by operator request — commands in this pane are not evaluated", id)
		return
	}
	log.Printf("[terminal] WARNING: Create %s: [terminal].govern = false — spawning an UNGOVERNED shell (no SSG evaluation) for this dashboard terminal pane", id)
}

func mintCreateAgentSessionID(agent, resumeID string) string {
	if resumeID != "" {
		return resumeID
	}
	ag, ok := AgentByID(agent)
	if !ok || ag.ResumeStrategy != ResumePreset {
		return ""
	}
	sid, err := NewAgentSessionID()
	if err != nil {
		log.Printf("[terminal] Create: mint agent session id for %q: %v — resume will fall back to a fresh launch", agent, err)
		return ""
	}
	return sid
}

func newCreateRing(governed, requestOptOut bool) *ring {
	r := newRing(scrollbackCap)
	if governed {
		return r
	}
	banner := terminalUngovernedBanner
	if requestOptOut {
		banner = terminalOperatorOptOutBanner
	}
	r.write([]byte(banner))
	return r
}
