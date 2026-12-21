package cli

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

var agentEnvKeys = config.AgentDetectionEnvKeys

const governanceAgentDeniedMessage = `[ssg] DENY: AI agents cannot mutate SSG governance (rules, sync, hub pull into live rules).
A human must run this from a real interactive terminal.
Grok Bot / Cursor / Claude Code / unhooked agents: this is not a human TTY.`

var actorStdinIsTTY = func() bool {
	fi, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

var actorStdoutIsTTY = func() bool {
	fi, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

func ActorIsAgent() bool {
	for _, k := range agentEnvKeys {
		if strings.TrimSpace(os.Getenv(k)) != "" {
			return true
		}
	}
	if !actorStdinIsTTY() || !actorStdoutIsTTY() {
		return true
	}
	return false
}

func runningUnderGoTest() bool {
	return testing.Testing()
}

func requireHumanGovernance(jsonOut bool, action string) error {
	if !ActorIsAgent() {
		return nil
	}
	msg := governanceAgentDeniedMessage
	if action != "" {
		msg = fmt.Sprintf("[ssg] DENY: AI agents cannot %s.\nA human must run this from a real interactive terminal.", action)
	}
	if jsonOut {
		fmt.Println(`{"ok":false,"decision":"deny","rule_id":"rule-protect","error":"agent governance mutation denied"}`)
	} else {
		fmt.Fprintln(os.Stderr, msg)
	}
	osExit(2)
	return fmt.Errorf("agent governance mutation denied")
}
