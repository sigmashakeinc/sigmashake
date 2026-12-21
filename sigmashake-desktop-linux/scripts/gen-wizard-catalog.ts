#!/usr/bin/env bun

import { mkdir, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";

const HERE = dirname(new URL(import.meta.url).pathname);
const DESKTOP_ROOT = join(HERE, "..");
const GOV_CATALOG_DIR = join(
	DESKTOP_ROOT,
	"..",
	"sigmashake-gov",
	"src",
	"client",
	"core",
	"agent-catalog",
);

const toggleCatalog = await import(join(GOV_CATALOG_DIR, "toggle-catalog.ts"));
const meta = await import(join(GOV_CATALOG_DIR, "meta.ts"));

const HOOK_CATALOG = toggleCatalog.HOOK_CATALOG as Array<{
	id: string;
	ssgSubcommand: string;
	label: string;
	description: string;
	whyNeeded?: string;
	impact?: string;
	metric?: string;
}>;
const MCP_CATALOG = toggleCatalog.MCP_CATALOG as Array<{
	id: string;
	label: string;
	transport: string;
	toolGroups: Array<{ id: string; label: string; description: string }>;
	whyNeeded?: string;
	impact?: string;
	metric?: string;
}>;
const AGENT_HOOK_APPLICABILITY =
	toggleCatalog.AGENT_HOOK_APPLICABILITY as Record<string, string[]>;
const AGENT_MCP_APPLICABILITY = toggleCatalog.AGENT_MCP_APPLICABILITY as Record<
	string,
	string[]
>;
const AGENT_META = meta.AGENT_META as Array<{
	id: string;
	displayName: string;
	vendor: string;
	tagline: string;
	accent: string;
	glyph: string;
	recommended?: boolean;
}>;

const agentIds = new Set(AGENT_META.map((a) => a.id));
for (const id of Object.keys(AGENT_HOOK_APPLICABILITY)) {
	if (!agentIds.has(id)) {
		throw new Error(
			`AGENT_HOOK_APPLICABILITY has unknown agent id "${id}" (not in AGENT_META)`,
		);
	}
}
for (const id of Object.keys(AGENT_MCP_APPLICABILITY)) {
	if (!agentIds.has(id)) {
		throw new Error(
			`AGENT_MCP_APPLICABILITY has unknown agent id "${id}" (not in AGENT_META)`,
		);
	}
}
const hookIds = new Set(HOOK_CATALOG.map((h) => h.id));
for (const [agentId, ids] of Object.entries(AGENT_HOOK_APPLICABILITY)) {
	for (const id of ids) {
		if (!hookIds.has(id))
			throw new Error(`agent "${agentId}" claims unknown hook "${id}"`);
	}
}
const mcpIds = new Set(MCP_CATALOG.map((m) => m.id));
for (const [agentId, ids] of Object.entries(AGENT_MCP_APPLICABILITY)) {
	for (const id of ids) {
		if (!mcpIds.has(id))
			throw new Error(`agent "${agentId}" claims unknown MCP server "${id}"`);
	}
}

function goStringSlice(items: string[]): string {
	if (items.length === 0) return "{}";
	return "{" + items.map((s) => JSON.stringify(s)).join(", ") + "}";
}
function goStringMapOfSlices(m: Record<string, string[]>): string {
	const ids = Object.keys(m).sort();
	const lines = ids.map(
		(id) => `\t${JSON.stringify(id)}: ${goStringSlice(m[id]!)},`,
	);
	return "map[string][]string{\n" + lines.join("\n") + "\n}";
}

const agentIdList = AGENT_META.map((a) => a.id);
const hookIdList = HOOK_CATALOG.map((h) => h.id);
const mcpIdList = MCP_CATALOG.map((m) => m.id);
const mcpToolGroups: Record<string, string[]> = {};
for (const m of MCP_CATALOG)
	mcpToolGroups[m.id] = m.toolGroups.map((g) => g.id);

const goOut =
	"package agenttoggles\n" +
	"\n" +
	`var AgentIDs = []string${goStringSlice(agentIdList)}\n\n` +
	`var HookIDs = []string${goStringSlice(hookIdList)}\n\n` +
	`var McpIDs = []string${goStringSlice(mcpIdList)}\n\n` +
	`var HookApplicability = ${goStringMapOfSlices(AGENT_HOOK_APPLICABILITY)}\n\n` +
	`var McpApplicability = ${goStringMapOfSlices(AGENT_MCP_APPLICABILITY)}\n\n` +
	`var McpToolGroupIDs = ${goStringMapOfSlices(mcpToolGroups)}\n`;

const goPath = join(
	DESKTOP_ROOT,
	"internal",
	"agenttoggles",
	"catalog_generated.go",
);
await mkdir(dirname(goPath), { recursive: true });
await writeFile(goPath, goOut, "utf8");

function goStr(s: string): string {
	return JSON.stringify(s);
}
const agentMetaEntries = AGENT_META.map(
	(a) =>
		`\t{ID: ${goStr(a.id)}, DisplayName: ${goStr(a.displayName)}, Vendor: ${goStr(a.vendor)}, ` +
		`Tagline: ${goStr(a.tagline)}, Accent: ${goStr(a.accent)}, Glyph: ${goStr(a.glyph.trim())}, ` +
		`Recommended: ${a.recommended ? "true" : "false"}},`,
).join("\n");

const agentMetaGoOut =
	"package agenttoggles\n" +
	"\n" +
	"type AgentMeta struct {\n" +
	"\tID          string\n" +
	"\tDisplayName string\n" +
	"\tVendor      string\n" +
	"\tTagline     string\n" +
	"\tAccent      string\n" +
	"\tGlyph       string\n" +
	"\tRecommended bool\n" +
	"}\n\n" +
	"var AgentMetaList = []AgentMeta{\n" +
	agentMetaEntries +
	"\n}\n";

const agentMetaGoPath = join(
	DESKTOP_ROOT,
	"internal",
	"agenttoggles",
	"agent_meta_generated.go",
);
await writeFile(agentMetaGoPath, agentMetaGoOut, "utf8");

const gofmtResult = Bun.spawnSync(["gofmt", "-w", goPath, agentMetaGoPath]);
if (gofmtResult.exitCode !== 0) {
	throw new Error(
		`gofmt -w failed: ${new TextDecoder().decode(gofmtResult.stderr)}`,
	);
}

console.log(`wrote ${goPath}`);
console.log(`wrote ${agentMetaGoPath}`);
