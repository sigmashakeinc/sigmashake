package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/guardrails"
	"github.com/spf13/cobra"
)

func levelTriggerDaemonReload() {
	now := time.Now()
	_ = os.Chtimes(config.DBPath(), now, now)
}

func writeGuardrailsLevel(configPath, level string) error {
	newLine := fmt.Sprintf("level = %q", level)

	data, err := os.ReadFile(configPath)
	if err != nil {
		if mkErr := os.MkdirAll(filepath.Dir(configPath), 0o755); mkErr != nil {
			return mkErr
		}
		return atomicWrite(configPath, fmt.Sprintf("[guardrails]\n%s\n", newLine))
	}
	existing := string(data)
	lines := strings.Split(existing, "\n")
	secStart, secEnd := levelFindGuardrailsSection(lines)
	if secStart == -1 {
		base := strings.TrimRight(existing, " \t\r\n")
		block := fmt.Sprintf("[guardrails]\n%s\n", newLine)
		if base != "" {
			return atomicWrite(configPath, base+"\n\n"+block)
		}
		return atomicWrite(configPath, block)
	}
	lines = levelSetLine(lines, secStart, secEnd, newLine)
	return atomicWrite(configPath, strings.Join(lines, "\n"))
}

func levelFindGuardrailsSection(lines []string) (secStart, secEnd int) {
	secStart = -1
	secEnd = len(lines)
	for i := 0; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if t == "[guardrails]" {
			secStart = i
		} else if secStart != -1 && i > secStart && strings.HasPrefix(t, "[") {
			secEnd = i
			break
		}
	}
	return secStart, secEnd
}

func levelSetLine(lines []string, secStart, secEnd int, newLine string) []string {
	for i := secStart + 1; i < secEnd; i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "level") {
			lines[i] = newLine
			return lines
		}
	}
	out := make([]string, 0, len(lines)+1)
	out = append(out, lines[:secStart+1]...)
	out = append(out, newLine)
	out = append(out, lines[secStart+1:]...)
	return out
}

func levelFromConfigFile(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return "balanced"
	}
	cur := ""
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if name, ok := tomlSectionName(line); ok {
			cur = name
			continue
		}
		if cur != "guardrails" {
			continue
		}
		if val, ok := levelAssignment(line); ok {
			return levelOrDefault(val)
		}
	}
	return "balanced"
}

func tomlSectionName(line string) (string, bool) {
	if !strings.HasPrefix(line, "[") || !strings.HasSuffix(line, "]") {
		return "", false
	}
	return strings.TrimSpace(line[1 : len(line)-1]), true
}

func levelAssignment(line string) (string, bool) {
	eq := strings.IndexByte(line, '=')
	if eq < 0 || strings.TrimSpace(line[:eq]) != "level" {
		return "", false
	}
	val := line[eq+1:]
	if i := strings.IndexByte(val, '#'); i >= 0 {
		val = val[:i]
	}
	return strings.Trim(strings.TrimSpace(val), `"'`), true
}

func levelOrDefault(val string) string {
	if levelValidate(val) {
		return val
	}
	return "balanced"
}

var levelDescriptions = map[string]string{
	"monitor":  "observe only — every guardrail records to the audit log, nothing is blocked or asked",
	"minimal":  "catastrophic only — DENY disk-wipe / ransomware / key-theft etc.; no ASK prompts",
	"balanced": "recommended default — DENY catastrophic, ASK on dual-use danger, normal coding untouched",
	"strict":   "balanced + every dual-use ASK becomes a DENY (more blocking, fewer prompts)",
	"lockdown": "strict + extra coverage incl. confirming outbound network calls",
}

func levelValidate(name string) bool {
	for _, l := range config.GuardrailsLevels {
		if l == name {
			return true
		}
	}
	return false
}

func levelList() {
	cur := config.GuardrailsLevel()
	fmt.Println("Guardrails strictness levels (least → most strict):")
	for _, name := range config.GuardrailsLevels {
		marker := "  "
		if name == cur {
			marker = "* "
		}
		fmt.Printf("%s%-9s %s\n", marker, name, levelDescriptions[name])
	}
	fmt.Printf("\nCurrent: %s   (set with: ssg level <name>)\n", cur)
}

func levelPrintPosture(level string) {
	if rules := evalRulesFromFiles(false); len(rules) > 0 {
		deny, ask, logd, off := guardrails.ActiveCounts(level, rules)
		if deny+ask+logd+off > 0 {
			fmt.Printf("  baseline pack at this level: %d DENY · %d ASK · %d LOG · %d off\n", deny, ask, logd, off)
		}
	}
}

func levelShow() error {
	cur := config.GuardrailsLevel()
	fmt.Printf("Guardrails level: %s — %s\n", cur, levelDescriptions[cur])
	levelPrintPosture(cur)
	return nil
}

func newLevelCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "level [monitor|minimal|balanced|strict|lockdown]",
		Short: "Show or set the guardrails strictness level",
		Long: `ssg level — one dial for how strict the default guardrails are.

  monitor   observe only (audit, never blocks/asks)
  minimal   catastrophic DENYs only
  balanced  recommended default (DENY catastrophic + ASK dual-use)
  strict    balanced + dual-use ASK → DENY
  lockdown  strict + extra coverage (e.g. confirm outbound network)

Bare 'ssg level' shows the current level. 'ssg level list' lists them.
The level is stored in config.toml [guardrails].level and applied to the
agent-safety-baseline pack only — your own rules are never touched. It is
ORTHOGONAL to eval-mode (on/soft/audit/off).`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 {
				return levelShow()
			}
			name := strings.ToLower(strings.TrimSpace(args[0]))
			switch name {
			case "list", "ls":
				levelList()
				return nil
			case "show", "status":
				return levelShow()
			}
			if !levelValidate(name) {
				return fmt.Errorf("unknown level %q — choose one of: %s",
					name, strings.Join(config.GuardrailsLevels, ", "))
			}
			cfgPath := bannerConfigPath()
			if levelIsLowering(name, levelFromConfigFile(cfgPath)) {
				if err := requireHumanForLowering(false, "lower the SSG guardrails level to "+name); err != nil {
					return err
				}
			}
			if err := writeGuardrailsLevel(cfgPath, name); err != nil {
				return fmt.Errorf("write config: %w", err)
			}
			levelTriggerDaemonReload()
			fmt.Printf("Guardrails level → %s — %s\n", name, levelDescriptions[name])
			fmt.Printf("  saved to %s; applies to the agent-safety-baseline pack on the next eval.\n", cfgPath)
			levelPrintPosture(name)
			return nil
		},
	}
	return cmd
}
