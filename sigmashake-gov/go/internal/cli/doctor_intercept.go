package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/hook"
	"github.com/sigmashakeinc/ssg-go/internal/server"
)

func init() {
	hook.SelfVersion = Version
	hook.SelfCommitUnixFn = buildCommitUnixValue
}

func buildCommitUnixValue() int64 {
	if n, err := strconv.ParseInt(BuildCommitUnix, 10, 64); err == nil && n > 0 {
		return n
	}
	if config.RunningFromTestBinary() {
		return 0
	}
	return CurrentBuildInfo().CommitUnix
}

func doctorCursorHooksWired(path, home, projectRoot string) bool {
	return server.CursorHooksFileRunsSsg(path, home, projectRoot)
}

func doctorGrokBotHooksWired(path, home, projectRoot string) bool {
	return server.GrokBotHooksFileRunsSsg(path, home, projectRoot)
}

func doctorDaemonDownCheck() doctorCheck {
	if config.FailClosed() {
		return doctorCheck{
			Name: "Daemon", Status: "fail",
			Detail: "Not running — fail-closed (calls refused, not healthy)",
			Fix:    doctorDaemonStartHint,
		}
	}
	return doctorCheck{
		Name: "Daemon", Status: "fail",
		Detail: "Not running — FAIL-OPEN (tool calls pass ungoverned)",
		Fix:    doctorDaemonStartHint,
	}
}

const doctorDaemonStartHint = "Run: ssg daemon   (or: ssg serve, which starts it)"

func doctorDaemonCheck() doctorCheck {
	p := dialDaemonMetrics()
	if p.Dialed {
		row := doctorCheck{Name: "Daemon", Status: "ok", Detail: "Socket active (no metrics)"}
		if p.Parsed {
			row.Detail = fmt.Sprintf("PID %d, uptime %s, evals %d", p.PID, fmtUptime(p.UptimeMs), p.Evals)
		}
		return doctorForeignDaemonRow(row)
	}
	if doctorPIDFileIsRegular() {
		if pid := readDaemonPID(); pid > 0 {
			if procAlive(pid) {
				return doctorForeignDaemonRow(doctorCheck{Name: "Daemon", Status: "ok", Detail: fmt.Sprintf("PID %d, socket active", pid)})
			}
			if p.Unclear != "" {
				return doctorDaemonUnclearCheck(p)
			}
			return doctorCheck{
				Name: "Daemon", Status: "fail",
				Detail: "PID file exists but process not running (stale) — not healthy",
				Fix:    doctorDaemonStartHint,
			}
		}
	}
	if p.Unclear != "" {
		return doctorDaemonUnclearCheck(p)
	}
	return doctorDaemonDownCheck()
}

func doctorDaemonUnclearCheck(p daemonMetricsProbe) doctorCheck {
	return doctorCheck{
		Name: "Daemon", Status: "fail",
		Detail: fmt.Sprintf("Not reachable — not shown to be the daemon of this user (%s: %s)", p.Sock, p.Unclear),
		Fix:    "Do not start a second daemon. Run: ssg daemon --status",
	}
}

func doctorPIDFileIsRegular() bool {
	fi, err := os.Stat(config.DaemonPIDPath())
	return err != nil || fi.Mode().IsRegular()
}

func doctorForeignDaemonRow(row doctorCheck) doctorCheck {
	exe, version, differs := hook.ForeignDaemon()
	if !differs {
		return row
	}
	start := "ssg daemon"
	if runtime.GOOS == "darwin" {
		start = "launchctl kickstart gui/$UID/com.sigmashake.daemon"
	}
	return doctorCheck{
		Name:   "Daemon",
		Status: "warn",
		Detail: fmt.Sprintf("%s — runs from %s (version %s), not from this binary (version %s)", row.Detail, exe, version, Version),
		Fix:    "Run: ssg daemon --stop, then: " + start,
	}
}

func doctorRulesetSignature(rulesDir string) doctorCheck {
	entries, err := os.ReadDir(rulesDir)
	if err != nil {
		return doctorCheck{
			Name: "Ruleset signature", Status: "skip", Detail: "No local rules directory",
			Fix: "Run: ssg init to scaffold a rule set",
		}
	}
	h := sha256.New()
	n := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".rules") {
			continue
		}
		body, rerr := os.ReadFile(filepath.Join(rulesDir, name))
		if rerr != nil {
			continue
		}
		h.Write([]byte(name))
		h.Write([]byte{0})
		h.Write(body)
		h.Write([]byte{0})
		n++
	}
	if n == 0 {
		return doctorCheck{
			Name: "Ruleset signature", Status: "skip", Detail: "No .rules files to hash",
			Fix: "Run: ssg init to scaffold a rule set",
		}
	}
	sig := hex.EncodeToString(h.Sum(nil))
	if len(sig) > 16 {
		sig = sig[:16]
	}
	return doctorCheck{
		Name: "Ruleset signature", Status: "ok",
		Detail: fmt.Sprintf("sha256:%s (%d %s)", sig, n, doctorPlural("file", n)),
	}
}

type doctorAgentHooks struct {
	AnyWired bool
	Checks   []doctorCheck
}

func doctorCollectAgentHooks(cwd, detectedRoot string) doctorAgentHooks {
	root := doctorHookRoot(cwd, detectedRoot)
	home := config.Home()
	var out doctorAgentHooks

	wiring := config.CheckHookWiring(cwd)
	claudeWired := doctorClaudeWired(wiring)
	if doctorClaudeCodePresent() {
		out.Checks = append(out.Checks, doctorClaudeHookCheck(wiring, claudeWired))
	}

	cursorPresent := doctorCursorPresent(home, root)
	cursorWired, grokBotWired := doctorCursorWiredState(cwd, root, home)
	out.AnyWired = claudeWired || cursorWired || grokBotWired
	if cursorPresent {
		out.Checks = append(out.Checks, doctorCursorHookChecks(cursorWired, grokBotWired)...)
	}

	if !out.AnyWired && !doctorClaudeCodePresent() && !cursorPresent {
		out.Checks = append(out.Checks, doctorCheck{
			Name: "Per-agent hook", Status: "fail",
			Detail: "No intercepting hook wired for any agent",
			Fix:    "Run: ssg init",
		})
	}
	out.AnyWired = doctorHooksArmed(out.Checks)
	return out
}

func doctorClaudeWired(wiring config.HookWiring) bool {
	return wiring.Global || wiring.Project || wiring.ProjectLocal
}

func doctorCursorPresent(home, root string) bool {
	return doctorExists(filepath.Join(home, ".cursor")) || doctorExists(filepath.Join(root, ".cursor"))
}

func doctorHooksArmed(checks []doctorCheck) bool {
	hookOk, hookFail := doctorCountHookRows(checks)
	return hookFail == 0 && hookOk > 0
}

func doctorHookRoot(cwd, detectedRoot string) string {
	if detectedRoot == "" {
		return cwd
	}
	return detectedRoot
}

func doctorClaudeHookCheck(wiring config.HookWiring, claudeWired bool) doctorCheck {
	detail := "Claude Code installed but PreToolUse hook is NOT wired"
	status := "fail"
	fix := "Run: ssg doctor --fix  (or ssg init --client=claude-code)"
	if claudeWired {
		status, fix = "ok", ""
		if wiring.Global {
			detail = "Wired globally (~/.claude/settings.json)"
		} else {
			file := wiring.ProjectFile
			if wiring.ProjectLocal && !wiring.Project && wiring.ProjectLocalFile != "" {
				file = wiring.ProjectLocalFile
			}
			detail = fmt.Sprintf("Wired for this project (%s)", file)
		}
	}
	return doctorCheck{Name: "Hook: claude-code", Status: status, Detail: detail, Fix: fix}
}

func doctorCursorWiredState(cwd, root, home string) (cursorWired, grokBotWired bool) {
	cursorFiles := []struct{ path, root string }{
		{filepath.Join(root, ".cursor", "hooks.json"), root},
		{filepath.Join(cwd, ".cursor", "hooks.json"), cwd},
		{filepath.Join(home, ".cursor", "hooks.json"), ""},
	}
	for _, f := range cursorFiles {
		cursorWired = cursorWired || doctorCursorHooksWired(f.path, home, f.root)
		grokBotWired = grokBotWired || doctorGrokBotHooksWired(f.path, home, f.root)
	}
	return cursorWired, grokBotWired
}

func doctorCursorHookChecks(cursorWired, grokBotWired bool) []doctorCheck {
	cStatus, cDetail, cFix := "fail", "Cursor/Grok Bot present but .cursor/hooks.json has no SSG intercept", "Run: ssg init --client=cursor"
	if cursorWired {
		cStatus, cDetail, cFix = "ok", "Wired (.cursor/hooks.json mentions ssg hook)", ""
	}
	cursorRow := doctorCheck{Name: "Hook: cursor", Status: cStatus, Detail: cDetail, Fix: cFix}

	gStatus, gDetail, gFix := "fail", "Grok Bot / unhooked agent has no intercept — tool calls are NOT governed (an instruction file or an MCP entry is advice, not an intercept)", "Run: ssg init --client=grok-bot"
	if cursorWired || grokBotWired {
		gStatus, gFix = "ok", ""
		if grokBotWired {
			gDetail = "Wired (.cursor/hooks.json runs ssg hook grok-bot)"
		} else {
			gDetail = "Wired via .cursor/hooks.json"
		}
	}
	return []doctorCheck{cursorRow, {Name: "Hook: grok-bot", Status: gStatus, Detail: gDetail, Fix: gFix}}
}

func doctorCountHookRows(checks []doctorCheck) (hookOk, hookFail int) {
	for _, c := range checks {
		if c.Status == "fail" && (strings.HasPrefix(c.Name, "Hook:") || c.Name == "Per-agent hook") {
			hookFail++
		}
		if c.Status == "ok" && strings.HasPrefix(c.Name, "Hook:") {
			hookOk++
		}
	}
	return hookOk, hookFail
}

func doctorAuditAndLastEval() []doctorCheck {
	database, err := db.Open(config.DBPath())
	if err != nil {
		return []doctorCheck{
			{
				Name: "Audit log", Status: "fail", Detail: fmt.Sprintf("Cannot open: %v", err),
				Fix: fmt.Sprintf("Check that %s is readable and writable by this user, then run: ssg doctor", config.DBPath()),
			},
			{
				Name: "Last eval", Status: "fail", Detail: "Unavailable (audit log unreadable)",
				Fix: "Fix the Audit log row above, then run: ssg doctor",
			},
		}
	}
	defer database.Close()
	var count int64
	_ = database.SQLDB().QueryRowContext(context.Background(), `SELECT COUNT(*) FROM audit_log`).Scan(&count)
	checks := []doctorCheck{{
		Name: "Audit log", Status: "ok",
		Detail: fmt.Sprintf("%d entries", count),
	}}
	var tool, decision string
	var ts int64
	qerr := database.SQLDB().QueryRowContext(context.Background(),
		`SELECT tool, decision, timestamp FROM audit_log ORDER BY timestamp DESC LIMIT 1`,
	).Scan(&tool, &decision, &ts)
	if qerr != nil {
		checks = append(checks, doctorCheck{
			Name: "Last eval", Status: "skip",
			Detail: "No evaluations recorded yet — run: ssg demo",
			Fix:    "Run: ssg demo",
		})
		return checks
	}
	when := time.Unix(ts, 0).UTC().Format(time.RFC3339)
	checks = append(checks, doctorCheck{
		Name: "Last eval", Status: "ok",
		Detail: fmt.Sprintf("%s %s at %s", decision, tool, when),
	})
	return checks
}

func doctorPolicyCheck(lintErrFiles int, dbRuleCount int64, starterBroken bool) (policyInvalid, lastKnownGood bool, check doctorCheck) {
	lastKnownGood = dbRuleCount > 0
	fix := "Run: ssg lint"
	if starterBroken {
		fix = "Run: ssg init --force (it backs up the starter files, then resets them). For your own files, run: ssg lint"
	}
	if lintErrFiles > 0 {
		policyInvalid = true
		if lastKnownGood {
			return true, true, doctorCheck{
				Name: "Policy", Status: "warn",
				Detail: fmt.Sprintf("%d %s failed to parse — enforcing last-known-good (%d DB rules)",
					lintErrFiles, doctorPlural("file", lintErrFiles), dbRuleCount),
				Fix: fix,
			}
		}
		return true, false, doctorCheck{
			Name: "Policy", Status: "fail",
			Detail: fmt.Sprintf("%d %s failed to parse — no last-known-good, fail closed",
				lintErrFiles, doctorPlural("file", lintErrFiles)),
			Fix: fix,
		}
	}
	if lastKnownGood {
		return false, true, doctorCheck{
			Name: "Policy", Status: "ok",
			Detail: fmt.Sprintf("Valid — last-known-good DB has %d %s", dbRuleCount, doctorPlural("rule", int(dbRuleCount))),
		}
	}
	return false, false, doctorCheck{
		Name: "Policy", Status: "warn",
		Detail: "No parsed rules and empty DB",
		Fix:    "Run: ssg init",
	}
}
