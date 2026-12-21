package terminal

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/ccusage"
)

const claudeAgentBudgetEnv = "CLAUDE_CODE_WORKFLOW_MAX_CONCURRENT_AGENTS"

const (
	agentBudgetDefaultHigh    = 8
	agentBudgetDefaultMid     = 4
	agentBudgetDefaultLow     = 2
	agentBudgetDefaultHighPct = 60
	agentBudgetDefaultLowPct  = 30
	agentBudgetMinCount       = 1
	agentBudgetMaxCount       = 16
)

type ClaudeAgentBudgetSettings struct {
	Enabled *bool `json:"enabled"`
	High    int   `json:"high"`
	Mid     int   `json:"mid"`
	Low     int   `json:"low"`
	HighPct int   `json:"highPct"`
	LowPct  int   `json:"lowPct"`
}

func (b ClaudeAgentBudgetSettings) On() bool { return b.Enabled == nil || *b.Enabled }

func (b ClaudeAgentBudgetSettings) normalized() ClaudeAgentBudgetSettings {
	on := b.On()
	b.Enabled = &on
	count := func(v, def int) int {
		if v == 0 {
			return def
		}
		return min(max(v, agentBudgetMinCount), agentBudgetMaxCount)
	}
	b.High = count(b.High, agentBudgetDefaultHigh)
	b.Mid = count(b.Mid, agentBudgetDefaultMid)
	b.Low = count(b.Low, agentBudgetDefaultLow)
	if b.HighPct == 0 {
		b.HighPct, b.LowPct = agentBudgetDefaultHighPct, agentBudgetDefaultLowPct
	}
	b.HighPct = min(max(b.HighPct, 1), 100)
	b.LowPct = min(max(b.LowPct, 0), b.HighPct-1)
	return b
}

func (b ClaudeAgentBudgetSettings) validate() error {
	if b == (ClaudeAgentBudgetSettings{}) {
		return nil
	}
	for _, n := range []int{b.High, b.Mid, b.Low} {
		if n < agentBudgetMinCount || n > agentBudgetMaxCount {
			return fmt.Errorf("%w: agentBudget high, mid and low must be %d-%d", ErrClaudeAccountInvalid, agentBudgetMinCount, agentBudgetMaxCount)
		}
	}
	if b.HighPct < 1 || b.HighPct > 100 || b.LowPct < 0 || b.LowPct >= b.HighPct {
		return fmt.Errorf("%w: agentBudget needs 0 <= lowPct < highPct <= 100", ErrClaudeAccountInvalid)
	}
	return nil
}

func (b ClaudeAgentBudgetSettings) count(d ccusage.Detail) int {
	score, known := claudeUsageScore(d)
	if !known {
		return b.Mid
	}
	switch left := 100 - score; {
	case left >= float64(b.HighPct):
		return b.High
	case left >= float64(b.LowPct):
		return b.Mid
	}
	return b.Low
}

func (s *ClaudeAccountStore) AgentBudget(a ClaudeAccount) int {
	st, err := s.Settings()
	if err != nil || !st.AgentBudget.On() {
		return 0
	}
	return st.AgentBudget.count(s.UsageCached(a))
}

func claudeEnvCommand(f ShellFamily, name, value, cmd string) string {
	if f == ShellPowerShell {
		return "$env:" + name + "=" + value + "; " + cmd
	}
	return name + "=" + value + " " + cmd
}

func claudeScopedEnvCommand(f ShellFamily, name, value, cmd string) string {
	if f != ShellPowerShell {
		return claudeEnvCommand(f, name, value, cmd)
	}
	return "$ssgPrevEnv = $env:" + name + "; $env:" + name + " = '" + value + "'; try { " + cmd +
		" } finally { if ($null -eq $ssgPrevEnv) { Remove-Item Env:" + name +
		" -ErrorAction SilentlyContinue } else { $env:" + name + " = $ssgPrevEnv } }"
}

func claudeAgentBudgetCommand(f ShellFamily, n int, cmd string) string {
	if n <= 0 {
		return cmd
	}
	return claudeEnvCommand(f, claudeAgentBudgetEnv, strconv.Itoa(n), stripAgentBudgetPrefix(f, cmd))
}

func stripAgentBudgetPrefix(f ShellFamily, cmd string) string {
	head, sep := claudeAgentBudgetEnv+"=", " "
	if f == ShellPowerShell {
		head, sep = "$env:"+claudeAgentBudgetEnv+"=", "; "
	}
	rest, ok := strings.CutPrefix(cmd, head)
	if !ok {
		return cmd
	}
	val, after, ok := strings.Cut(rest, sep)
	if !ok || val == "" || strings.Trim(val, "0123456789") != "" {
		return cmd
	}
	return after
}

func (s *ClaudeAccountStore) ClaudeLaunchCommand(f ShellFamily, a ClaudeAccount, cmd string) string {
	return s.ClaudeLaunchCommandWindow(f, a, cmd, 0)
}

func (s *ClaudeAccountStore) ClaudeLaunchCommandWindow(f ShellFamily, a ClaudeAccount, cmd string, window int) string {
	n := s.AgentBudget(a)
	if window > 0 {
		n = window
	}
	return ClaudeAccountCommand(f, a.ConfigDir, claudeAgentBudgetCommand(f, n, cmd))
}
