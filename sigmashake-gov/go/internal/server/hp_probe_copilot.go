package server

import (
	"path/filepath"
	"strings"
)

func init() {
	hpRegisterProbe("S9", func(c *hpCtx) {
		if col := c.Cols["copilot"]; col != nil {
			hpEmitColumn(c, col)
		}
	})
	hpRegisterEnhancer("copilot", hpEnhanceCopilot)
}

func hpVSCodeUserSettingsPaths(e hpLocEnv) []string {
	mcp := hpVSCodeUserMcpPaths(e)
	out := make([]string, 0, len(mcp))
	for _, p := range mcp {
		out = append(out, filepath.Join(filepath.Dir(p), "settings.json"))
	}
	return out
}

func hpEnhanceCopilot(c *hpCtx, col *hpColumn) {
	col.rKind["approval-surface"] = "mcp"

	if !col.rMCP.OK {
		for _, p := range hpVSCodeUserSettingsPaths(c.Env) {
			doc, ok := hpJSONCObject(hpReadFile(p))
			if !ok {
				continue
			}
			if cmds := hpMcpEntryCommands(hpMapAt(doc, "mcp"), "servers"); len(cmds) > 0 {
				info := hpMcpWiring("Copilot", cmds, p, "")
				col.rMCP = info
				if info.OK {
					col.baseC = hpFactInfo{OK: true, Text: strings.TrimSpace(col.baseC.Text + " " + p)}
				}
				break
			}
		}
	}
	if col.loc.Kind != "cli" {
		col.extra["generic-hooks"] = "Only the editor extension is installed (" + col.loc.Reason + "): the hook file is read by the Copilot CLI, which is not installed."
	}
	if ib, p := c.projectFile(col, ".github", "copilot-instructions.md"); strings.Contains(ib, "SSG") {
		col.extra["native-policy-file"] = "The instructions file " + p + " carries the SSG block."
	}
}
