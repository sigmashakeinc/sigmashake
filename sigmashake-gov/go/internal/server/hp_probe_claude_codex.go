package server

import (
	"fmt"
	"path/filepath"
)

func init() {
	hpRegisterProbe("S2", func(c *hpCtx) {
		for _, hid := range []string{"claude-code", "codex"} {
			if col := c.Cols[hid]; col != nil {
				hpEmitColumn(c, col)
			}
		}
	})
	hpRegisterEnhancer("claude-code", hpEnhanceClaude)
	hpRegisterEnhancer("codex", hpEnhanceCodex)
}

func hpEnhanceClaude(c *hpCtx, col *hpColumn) {
	path, label := hpClaudeSettingsPath(c.Env.Home)
	doc, ok := hpJSONObject(hpReadFile(path))
	if !ok {
		return
	}
	if perms := hpMapAt(doc, "permissions"); perms != nil {
		if mode, _ := perms["defaultMode"].(string); mode != "" {
			col.extra["approval-modes"] = fmt.Sprintf("%s sets permissions.defaultMode=%s.", label, mode)
		}
		if mode, _ := perms["defaultMode"].(string); mode == "bypassPermissions" {
			col.extra["bypass-mode-guard"] = fmt.Sprintf("%s sets permissions.defaultMode=bypassPermissions; SSG flags it.", label)
		}
	}
}

func hpTomlValue(tables []hpTomlTable, key string) string {
	for _, t := range tables {
		if v, ok := t.Values[key]; ok && v != "" {
			return v
		}
		if raw, ok := t.Values["\x00raw:"+key]; ok {
			return raw
		}
	}
	return ""
}

func hpCodexValueExtras(col *hpColumn, tables []hpTomlTable) {
	top := tables[0].Values
	notes := []struct{ capID, text, value string }{
		{"approval-modes", "approval_policy=%s in ~/.codex/config.toml.", top["approval_policy"]},
		{"filesystem-sandbox", "sandbox_mode=%s in ~/.codex/config.toml.", top["sandbox_mode"]},
		{"writable-root-scoping", "writable_roots=%s in ~/.codex/config.toml.", hpClip(hpTomlValue(tables, "writable_roots"), 120)},
		{"network-egress-control", "network_access=%s in ~/.codex/config.toml.", hpTomlValue(tables, "network_access")},
	}
	for _, n := range notes {
		if n.value != "" {
			col.extra[n.capID] = fmt.Sprintf(n.text, n.value)
		}
	}
}

func hpEnhanceCodex(c *hpCtx, col *hpColumn) {
	if body := hpReadFile(hpCodexConfigPath(c.Env.Home)); body != "" {
		hpCodexValueExtras(col, hpTomlTables(body))
	}
	if !c.attrFor("codex").S {
		col.extra["session-scoping"] = "Codex hook session id not observed as a rollout id, or as a session id in a row of the codex hook adapter, on this host in 7 d."
	}
	col.extra["agent-attribution"] = "One client id (codex-desktop) labels both the Codex CLI and an IDE surface that reads the same config.toml."
}

func hpCodexConfigPath(home string) string {
	return filepath.Join(home, ".codex", "config.toml")
}

func hpClip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
