package goengine

import (
	"path"
	"runtime"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

const (
	HookConfigWriteRuleID = "hook-config-write"
	HookConfigWriteReason = "Confirm: this command writes an AI agent hook config (.claude/settings.json, .claude/settings.local.json, " +
		".codex/config.toml, .codex/hooks.json, .gemini/settings.json, .cursor/hooks.json, .windsurf/hooks.json, managed-settings.json) " +
		"or the npm platform binary of ssg. A forged or empty hook config switches the governance hook " +
		"off for the next session (ATT&CK T1562.001)."
)

var hookConfigFileNeedles = hookConfigFiles

var hookConfigDirNames = agentConfigDirs

func hookFileHit(t string) bool {
	t = path.Clean(t)
	for _, f := range hookConfigFileNeedles {
		if t == f || strings.HasSuffix(t, "/"+f) {
			return true
		}
	}
	return globNamesHookFile(t) || npmSsgBinHit(t)
}

func containsHookNeedle(t string) bool {
	for _, f := range hookConfigFileNeedles {
		if strings.Contains(t, f) {
			return true
		}
	}
	return false
}

func (c *swCtx) textHit(t string) bool {
	if c.hookCfg {
		return containsHookNeedle(t)
	}
	return c.fileHit(t)
}

func (c *swCtx) hookDirHit(t string) bool {
	d := path.Clean(t)
	if (c.cwd == cwdAgentConfig || c.cwd == cwdNpmBin) && d == "." {
		return true
	}
	if npmSsgBinDirHit(d) || managedSettingsDirHit(d) {
		return true
	}
	for _, n := range hookConfigDirNames {
		if dirEnds(d, n) {
			return true
		}
	}
	return false
}

func (c *swCtx) hookBareHit(t string) bool {
	if c.cwd == cwdNpmBin {
		return npmSsgBinName(path.Clean(t))
	}
	if c.cwd != cwdAgentConfig {
		return false
	}
	b := path.Clean(t)
	for _, n := range bareHookConfigNames {
		if b == n {
			return true
		}
	}
	return false
}

func hookNameBase(t string) bool {
	b := path.Base(path.Clean(t))
	for _, n := range bareHookConfigNames {
		if b == n {
			return true
		}
	}
	return false
}

func (c *swCtx) hookMoveCopy(rest []swWord, moving bool) bool {
	ops := operands(rest)
	if len(ops) == 0 {
		return false
	}
	dests := targetDirs(rest)
	srcs := dropValues(ops, dests)
	if len(dests) == 0 {
		dests = []string{srcs[len(srcs)-1]}
		srcs = srcs[:len(srcs)-1]
	}
	for _, d := range dests {
		if c.hit(d) || npmSsgBinDirHit(path.Clean(d)) || (c.hookDirHit(d) && hookMoveCopyNames(srcs)) {
			return true
		}
	}
	return moving && c.hookMoveCopySources(srcs)
}

func hookMoveCopyNames(srcs []string) bool {
	for _, s := range srcs {
		if hookNameBase(s) {
			return true
		}
	}
	return false
}

func (c *swCtx) hookMoveCopySources(srcs []string) bool {
	for _, s := range srcs {
		if c.hit(s) || c.hookDirHit(s) {
			return true
		}
	}
	return false
}

func mayNameHookConfig(folded string) bool {
	return namesAgentConfigDir(folded) || strings.Contains(folded, "settings") || strings.Contains(folded, "managed") ||
		strings.Contains(folded, "config.toml") || strings.Contains(folded, "hooks.json") ||
		(strings.Contains(folded, "node_modules") && strings.Contains(folded, "ssg"))
}

func hookConfigWrites(tool, cmd string) bool {
	if !isShellTool(tool) {
		return false
	}
	if lt := strings.ToLower(tool); (lt == "powershell" || lt == "pwsh") && psHookVarWrites(cmd) {
		return true
	}
	forms := shellForms(tool, cmd)
	if alt, ok := npmRootText(cmd); ok {
		forms = append(forms, shellForms(tool, alt)...)
	}
	for _, fc := range forms {
		if !mayNameHookConfig(stripQuotes(fc)) {
			continue
		}
		c := newSwCtx(nil)
		c.hookCfg = true
		if c.shellHit(fc) {
			return true
		}
	}
	return false
}

func hookConfigWriteCall(tool, cmd string, symCmds, symPaths []string) bool {
	if hookConfigWrites(tool, cmd) {
		return true
	}
	if isWriteTool(tool) {
		for _, p := range symPaths {
			if hookFileHit(symPathText(p)) {
				return true
			}
		}
	}
	for _, c := range symCmds {
		if hookConfigWrites(tool, c) {
			return true
		}
	}
	return false
}

func symPathText(p string) string {
	if runtime.GOOS != "windows" {
		return p
	}
	return foldPath(p)
}

func withHookConfigAsk(resp EvalResponse, ask bool) EvalResponse {
	if !ask {
		return resp
	}
	if resp.Result != nil {
		switch resp.Result.Decision {
		case wire.Block, wire.Force, wire.Ask:
			return resp
		}
	}
	resp.Matched = true
	resp.Result = &wire.EvalResult{Decision: wire.Ask, RuleID: HookConfigWriteRuleID, Reason: HookConfigWriteReason}
	return resp
}
