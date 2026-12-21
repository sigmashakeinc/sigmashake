import {
	applyAndStoreTheme,
	currentThemeId,
	migrateThemeId,
	nextThemeId,
} from "../hooks/useTheme";
import { clearHomeCache } from "../pages/terminalHome/cache";
import { apiPost, navigate } from "./commands";
import { csrfToken } from "./csrf";
import { LOGOUT_UNREACHABLE, logoutFailureText } from "./logout-failure";
import { isMASWebview, isUgcGatedWebview } from "./mas";
import { assertCallAllowed, RoleGateError } from "./whoami";

export interface ExecResult {
	ok: boolean;
	say: string;
}

export interface SlotSpec {
	name: string;
	required?: boolean;
	values?: readonly string[];
	hint?: string;
}

export type ActionArgs = Record<string, unknown>;

export interface VoiceAction {
	id: string;
	title: string;
	phrases: string[];
	group: string;
	slots?: SlotSpec[];
	destructive?: boolean;
	execute(args: ActionArgs): Promise<ExecResult>;
}

function str(args: ActionArgs, key: string): string | undefined {
	const v = args[key];
	return typeof v === "string" && v.length > 0 ? v : undefined;
}

function num(args: ActionArgs, key: string): number | undefined {
	const v = args[key];
	if (typeof v === "number" && Number.isFinite(v)) return v;
	if (typeof v === "string" && v.trim() !== "") {
		const n = Number(v);
		if (Number.isFinite(n)) return n;
	}
	return undefined;
}

function bool(args: ActionArgs, key: string): boolean | undefined {
	const v = args[key];
	if (typeof v === "boolean") return v;
	if (typeof v === "string") {
		if (/^(on|true|yes|enable|enabled|1)$/i.test(v)) return true;
		if (/^(off|false|no|disable|disabled|0)$/i.test(v)) return false;
	}
	return undefined;
}

function ok(say: string): ExecResult {
	return { ok: true, say };
}

function fail(say: string): ExecResult {
	return { ok: false, say };
}

async function postLogout(): Promise<string | null> {
	const tok = csrfToken();
	const headers: Record<string, string> = {
		"Content-Type": "application/json",
		"X-SSG-Human-Confirm": "1",
	};
	if (tok) headers["X-SigmaShake-Token"] = tok;
	try {
		const res = await fetch("/api/auth/logout", {
			method: "POST",
			headers,
			credentials: "same-origin",
		});
		if (res.ok) {
			clearHomeCache();
			return null;
		}
		return await logoutFailureText(res);
	} catch {
		return LOGOUT_UNREACHABLE;
	}
}

async function apiGet<T>(path: string): Promise<T | null> {
	const tok = csrfToken();
	try {
		const res = await fetch(path, {
			headers: tok ? { "X-SigmaShake-Token": tok } : {},
			credentials: "same-origin",
		});
		if (!res.ok) return null;
		return (await res.json()) as T;
	} catch {
		return null;
	}
}

async function decidePending(
	id: string,
	decision: "allow" | "block",
): Promise<string | null> {
	const tok = csrfToken();
	const headers: Record<string, string> = {};
	if (tok) headers["X-SigmaShake-Token"] = tok;
	try {
		const path = `/api/decide/${encodeURIComponent(id)}?decision=${decision}`;
		assertCallAllowed("POST", path);
		const res = await fetch(path, {
			method: "POST",
			headers,
			credentials: "same-origin",
		});
		if (res.ok) return null;
		if (res.status === 404 || res.status === 410) return "already decided";
		return `HTTP ${res.status}`;
	} catch (e) {
		return e instanceof Error ? e.message : "network error";
	}
}

interface AutopilotRuleReply {
	written: boolean;
	alreadyPresent: boolean;
}

type AutopilotPost = AutopilotRuleReply | "legacy" | "gone" | "failed";

async function postAutopilotRule(path: string): Promise<AutopilotPost> {
	const tok = csrfToken();
	const headers: Record<string, string> = {
		Accept: "application/json",
		"X-SSG-Human-Confirm": "1",
	};
	if (tok) headers["X-SigmaShake-Token"] = tok;
	try {
		assertCallAllowed("POST", path);
		const res = await fetch(path, {
			method: "POST",
			headers,
			credentials: "same-origin",
		});
		if (res.status === 404 || res.status === 410) return "gone";
		if (!res.ok) return "failed";
		const body = (await res.json().catch(() => null)) as {
			written?: unknown;
			alreadyPresent?: unknown;
		} | null;
		if (!body || typeof body.written !== "boolean") return "legacy";
		return { written: body.written, alreadyPresent: body.alreadyPresent === true };
	} catch {
		return "failed";
	}
}

function alwaysRuleResult(reply: AutopilotPost, kind: "allow" | "deny"): ExecResult {
	if (reply === "gone") return fail("That approval was already decided.");
	if (reply === "failed") return fail(`Could not save the always-${kind} rule.`);
	if (reply === "legacy") return ok(`Always-${kind} rule written for this call`);
	if (!reply.written) {
		return ok(kind === "allow" ? "Allowed once (no rule saved)" : "Denied once (no rule saved)");
	}
	if (reply.alreadyPresent) {
		return ok(`Always-${kind} rule already exists for this call`);
	}
	return ok(`Always-${kind} rule written for this call`);
}

async function decideRows(
	rows: PendingRow[],
	decision: "allow" | "block",
): Promise<ExecResult> {
	const reasons: string[] = [];
	for (const r of rows) {
		const reason = await decidePending(r.id, decision);
		if (reason) reasons.push(reason);
	}
	const verb = decision === "allow" ? "approve" : "deny";
	if (reasons.length > 0) {
		return fail(
			`Could not ${verb} ${reasons.length} of ${rows.length} pending tool calls (${[...new Set(reasons)].join(", ")}).`,
		);
	}
	const past = decision === "allow" ? "Approved" : "Denied";
	return ok(
		rows.length === 1
			? `${past} the pending tool call`
			: `${past} ${rows.length} pending tool calls`,
	);
}

interface PendingRow {
	id: string;
	toolCall?: { tool?: string };
}

function oneRow(row: PendingRow | undefined): PendingRow[] {
	return row ? [row] : [];
}

function rowForTool(rows: PendingRow[], tool: string): PendingRow | undefined {
	return rows.find((r) =>
		(r.toolCall?.tool ?? "").toLowerCase().includes(tool.toLowerCase()),
	);
}

async function resolvePending(args: ActionArgs): Promise<PendingRow[]> {
	const rows = (await apiGet<PendingRow[]>("/api/json/pending")) ?? [];
	if (rows.length === 0) return [];
	const explicitId = str(args, "id");
	if (explicitId) return oneRow(rows.find((r) => r.id === explicitId));
	const which = (str(args, "which") ?? "first").toLowerCase();
	if (which === "all") return rows;
	if (which === "last") return oneRow(rows[rows.length - 1]);
	const tool = str(args, "tool");
	const hit = tool ? rowForTool(rows, tool) : undefined;
	return hit ? [hit] : oneRow(rows[0]);
}

const FONT_KEY = "ssg:ui:font-scale:v1";
const FONT_STEPS = [0.9, 1.0, 1.15, 1.3];

function currentFontScale(): number {
	try {
		const raw = localStorage.getItem(FONT_KEY);
		const n = raw === null ? NaN : parseFloat(raw);
		const hit = FONT_STEPS.find((s) => Math.abs(s - n) < 0.001);
		return hit ?? 1.0;
	} catch {
		return 1.0;
	}
}

function applyFontScale(v: number): void {
	const root = document.documentElement;
	root.style.setProperty("--ssg-font-scale", String(v));
	root.style.fontSize = `${16 * v}px`;
	try {
		localStorage.setItem(FONT_KEY, String(v));
	} catch {
	}
}

function stepFont(dir: 1 | -1): number {
	const cur = currentFontScale();
	let idx = FONT_STEPS.indexOf(cur);
	if (idx < 0) idx = 1;
	const next = Math.min(FONT_STEPS.length - 1, Math.max(0, idx + dir));
	const value = FONT_STEPS[next] ?? 1.0;
	applyFontScale(value);
	return value;
}

export const VOICE_ACTIONS: VoiceAction[] = [
	{
		id: "mode.set",
		title: "Set enforcement mode",
		phrases: ["set mode", "switch to {mode} mode", "go {mode}"],
		group: "Mode",
		slots: [
			{
				name: "mode",
				required: true,
				values: ["on", "soft", "audit", "off", "allow", "deny"],
				hint: "on/soft/audit/off (= ask/allow/deny + soft/audit)",
			},
			{ name: "forMs", hint: "optional duration in ms" },
		],
		execute: async (args) => {
			const mode = str(args, "mode");
			if (!mode) return fail("Which mode? On, soft, audit, off, allow, or deny.");
			const forMs = num(args, "forMs");
			const body: Record<string, unknown> = { mode };
			if (typeof forMs === "number" && forMs > 0) body.forMs = forMs;
			await apiPost("/api/json/mode", body);
			return ok(`Mode set to ${mode}`);
		},
	},
	{
		id: "mode.panic",
		title: "Panic — deny every tool call",
		phrases: ["panic", "lockdown", "deny everything", "block everything"],
		group: "Mode",
		destructive: true,
		execute: async () => {
			await apiPost("/api/json/mode", { mode: "deny" });
			return ok("Panic mode on — every tool call is now denied");
		},
	},
	{
		id: "mode.resume",
		title: "Resume protection (mode on)",
		phrases: ["resume", "turn protection on", "back to normal", "mode on"],
		group: "Mode",
		execute: async () => {
			await apiPost("/api/json/mode", { mode: "on" });
			return ok("Protection resumed — mode is on");
		},
	},

	{
		id: "guard.config.enable",
		title: "Enable Config Guard",
		phrases: ["enable config guard", "turn on config guard"],
		group: "Guards",
		execute: async () => {
			await apiPost("/api/config-guard/enabled", { enabled: true });
			return ok("Config Guard enabled");
		},
	},
	{
		id: "guard.config.disable",
		title: "Disable Config Guard",
		phrases: ["disable config guard", "turn off config guard"],
		group: "Guards",
		destructive: true,
		execute: async () => {
			await apiPost("/api/config-guard/enabled", { enabled: false });
			return ok("Config Guard disabled");
		},
	},
	{
		id: "guard.config.mode.set",
		title: "Set Config Guard mode",
		phrases: ["config guard detect", "config guard prevent"],
		group: "Guards",
		slots: [
			{ name: "mode", required: true, values: ["detect", "prevent"] },
		],
		execute: async (args) => {
			const mode = str(args, "mode");
			if (mode !== "detect" && mode !== "prevent")
				return fail("Config Guard mode is detect or prevent.");
			await apiPost("/api/config-guard/mode", { mode });
			return ok(`Config Guard set to ${mode}`);
		},
	},
	{
		id: "guard.memory.enable",
		title: "Enable Memory Guard",
		phrases: ["enable memory guard", "turn on memory guard"],
		group: "Guards",
		execute: async () => {
			await apiPost("/api/memory-guard/enabled", { enabled: true });
			return ok("Memory Guard enabled");
		},
	},
	{
		id: "guard.memory.disable",
		title: "Disable Memory Guard",
		phrases: ["disable memory guard", "turn off memory guard"],
		group: "Guards",
		destructive: true,
		execute: async () => {
			await apiPost("/api/memory-guard/enabled", { enabled: false });
			return ok("Memory Guard disabled");
		},
	},
	{
		id: "guard.memory.mode.set",
		title: "Set Memory Guard mode",
		phrases: ["memory guard detect", "memory guard prevent"],
		group: "Guards",
		slots: [
			{ name: "mode", required: true, values: ["detect", "prevent"] },
		],
		execute: async (args) => {
			const mode = str(args, "mode");
			if (mode !== "detect" && mode !== "prevent")
				return fail("Memory Guard mode is detect or prevent.");
			await apiPost("/api/memory-guard/mode", { mode });
			return ok(`Memory Guard set to ${mode}`);
		},
	},

	{
		id: "posture.selfprotect.set",
		title: "Toggle self-protection",
		phrases: ["self protection on", "self protection off", "protect ssg"],
		group: "Posture",
		slots: [{ name: "on", required: true, values: ["on", "off"] }],
		destructive: true,
		execute: async (args) => {
			const on = bool(args, "on");
			if (on === undefined) return fail("Self-protection on or off?");
			await apiPost("/api/json/self-protection", { enabled: on });
			return ok(`Self-protection ${on ? "on" : "off"}`);
		},
	},
	{
		id: "posture.sleepmode.set",
		title: "Toggle Sleep at Night mode",
		phrases: ["sleep mode on", "sleep at night", "sleep mode off"],
		group: "Posture",
		slots: [
			{ name: "on", required: true, values: ["on", "off"] },
			{ name: "forMs", hint: "optional duration in ms" },
		],
		execute: async (args) => {
			const on = bool(args, "on");
			if (on === undefined) return fail("Sleep mode on or off?");
			const forMs = num(args, "forMs");
			const body: Record<string, unknown> = { enabled: on };
			if (typeof forMs === "number" && forMs > 0) body.forMs = forMs;
			await apiPost("/api/json/sleep-mode", body);
			return ok(`Sleep at Night ${on ? "on" : "off"}`);
		},
	},
	{
		id: "posture.rulewrite.set",
		title: "Toggle rule-write protection",
		phrases: [
			"rule write protection on",
			"rule write protection off",
			"lock the rules",
		],
		group: "Posture",
		slots: [{ name: "on", required: true, values: ["on", "off"] }],
		execute: async (args) => {
			const on = bool(args, "on");
			if (on === undefined) return fail("Rule-write protection on or off?");
			await apiPost("/api/json/rule-write-enforcement", { enforced: on });
			return ok(`Rule-write protection ${on ? "on" : "off"}`);
		},
	},
	{
		id: "posture.autostart.set",
		title: "Toggle persistence / autostart",
		phrases: ["enable autostart", "disable autostart", "launch on startup"],
		group: "Posture",
		slots: [{ name: "on", required: true, values: ["on", "off"] }],
		execute: async (args) => {
			const on = bool(args, "on");
			if (on === undefined) return fail("Autostart on or off?");
			await apiPost("/api/json/autostart", {
				action: on ? "enable" : "disable",
			});
			return ok(
				`Requested autostart ${on ? "enable" : "disable"} — confirm to apply`,
			);
		},
	},
	{
		id: "posture.askmode.set",
		title: "Set ask-mode routing",
		phrases: ["ask mode native", "ask mode dashboard", "route asks to dashboard"],
		group: "Posture",
		slots: [
			{ name: "mode", required: true, values: ["native", "dashboard"] },
		],
		execute: async (args) => {
			const mode = str(args, "mode");
			if (mode !== "native" && mode !== "dashboard")
				return fail("Ask-mode is native or dashboard.");
			await apiPost("/api/json/ask-mode", { mode });
			return ok(`Ask decisions route to ${mode}`);
		},
	},
	{
		id: "posture.sessionbanner.set",
		title: "Toggle SessionStart banner",
		phrases: ["session banner on", "session banner off", "hide the banner"],
		group: "Posture",
		slots: [{ name: "on", required: true, values: ["on", "off"] }],
		execute: async (args) => {
			const on = bool(args, "on");
			if (on === undefined) return fail("Session banner on or off?");
			await apiPost("/api/json/session-banner", { enabled: on });
			return ok(`SessionStart banner ${on ? "on" : "off"}`);
		},
	},

	{
		id: "approval.approve",
		title: "Approve a pending tool call",
		phrases: ["approve", "approve the pending", "approve all", "approve first"],
		group: "Approvals",
		slots: [
			{ name: "which", values: ["first", "last", "all"] },
			{ name: "id" },
			{ name: "tool" },
		],
		execute: async (args) => {
			const rows = await resolvePending(args);
			if (rows.length === 0) return fail("No matching pending approval.");
			return decideRows(rows, "allow");
		},
	},
	{
		id: "approval.deny",
		title: "Deny a pending tool call",
		phrases: ["deny", "deny the pending", "deny all", "block the pending"],
		group: "Approvals",
		slots: [
			{ name: "which", values: ["first", "last", "all"] },
			{ name: "id" },
			{ name: "tool" },
		],
		execute: async (args) => {
			const rows = await resolvePending(args);
			if (rows.length === 0) return fail("No matching pending approval.");
			return decideRows(rows, "block");
		},
	},
	{
		id: "approval.alwaysAllow",
		title: "Always allow this kind of call",
		phrases: ["always allow this", "allow these from now on"],
		group: "Approvals",
		slots: [{ name: "which", values: ["first", "last"] }, { name: "id" }],
		execute: async (args) => {
			const rows = await resolvePending(args);
			const target = rows[0];
			if (!target) return fail("No matching pending approval.");
			return alwaysRuleResult(
				await postAutopilotRule(`/api/autopilot/always-allow/${encodeURIComponent(target.id)}`),
				"allow",
			);
		},
	},
	{
		id: "approval.alwaysDeny",
		title: "Always deny this kind of call",
		phrases: ["always deny this", "block these from now on"],
		group: "Approvals",
		slots: [{ name: "which", values: ["first", "last"] }, { name: "id" }],
		execute: async (args) => {
			const rows = await resolvePending(args);
			const target = rows[0];
			if (!target) return fail("No matching pending approval.");
			return alwaysRuleResult(
				await postAutopilotRule(`/api/autopilot/always-deny/${encodeURIComponent(target.id)}`),
				"deny",
			);
		},
	},

	{
		id: "rule.delete",
		title: "Delete a rule",
		phrases: ["delete the {id} rule", "remove rule {id}"],
		group: "Rules",
		slots: [{ name: "id", required: true }],
		destructive: true,
		execute: async (args) => {
			const id = str(args, "id");
			if (!id) return fail("Which rule should I delete?");
			await apiPost("/api/rules/customize", { ruleId: id, delete: true });
			return ok(`Deleted rule ${id}`);
		},
	},
	{
		id: "rule.disable",
		title: "Disable a rule",
		phrases: ["disable the {id} rule", "turn off rule {id}"],
		group: "Rules",
		slots: [{ name: "id", required: true }],
		execute: async (args) => {
			const id = str(args, "id");
			if (!id) return fail("Which rule should I disable?");
			await apiPost("/api/rules/set-enabled", { ruleId: id, enabled: false });
			return ok(`Disabled rule ${id}`);
		},
	},
	{
		id: "rule.enable",
		title: "Enable a rule",
		phrases: ["enable the {id} rule", "turn on rule {id}"],
		group: "Rules",
		slots: [{ name: "id", required: true }],
		execute: async (args) => {
			const id = str(args, "id");
			if (!id) return fail("Which rule should I enable?");
			await apiPost("/api/rules/set-enabled", { ruleId: id, enabled: true });
			return ok(`Enabled rule ${id}`);
		},
	},
	{
		id: "rule.setDecision",
		title: "Change a rule's decision",
		phrases: ["change rule {id} to {decision}", "set rule {id} decision"],
		group: "Rules",
		slots: [
			{ name: "id", required: true },
			{
				name: "decision",
				required: true,
				values: ["allow", "deny", "ask", "log"],
			},
		],
		execute: async (args) => {
			const id = str(args, "id");
			const decision = str(args, "decision");
			if (!id || !decision) return fail("Which rule and which decision?");
			await apiPost("/api/rules/customize", { ruleId: id, decision });
			return ok(`Rule ${id} set to ${decision}`);
		},
	},
	{
		id: "rule.setSeverity",
		title: "Change a rule's severity",
		phrases: ["set rule {id} severity to {severity}"],
		group: "Rules",
		slots: [
			{ name: "id", required: true },
			{
				name: "severity",
				required: true,
				values: ["info", "warning", "error"],
			},
		],
		execute: async (args) => {
			const id = str(args, "id");
			const severity = str(args, "severity");
			if (!id || !severity) return fail("Which rule and which severity?");
			await apiPost("/api/rules/customize", { ruleId: id, severity });
			return ok(`Rule ${id} severity set to ${severity}`);
		},
	},
	{
		id: "rule.setPriority",
		title: "Change a rule's priority",
		phrases: ["set rule {id} priority to {priority}"],
		group: "Rules",
		slots: [
			{ name: "id", required: true },
			{ name: "priority", required: true, hint: "0–100" },
		],
		execute: async (args) => {
			const id = str(args, "id");
			const priority = num(args, "priority");
			if (!id || priority === undefined)
				return fail("Which rule and what priority (0 to 100)?");
			await apiPost("/api/rules/customize", { ruleId: id, priority });
			return ok(`Rule ${id} priority set to ${priority}`);
		},
	},
	{
		id: "rule.addException",
		title: "Add an exception to a rule",
		phrases: ["add an exception to rule {id}", "make rule {id} skip {value}"],
		group: "Rules",
		slots: [
			{ name: "id", required: true },
			{ name: "value", required: true },
			{ name: "field" },
			{ name: "operator" },
		],
		execute: async (args) => {
			const id = str(args, "id");
			const value = str(args, "value");
			if (!id || !value) return fail("Which rule and what should it skip?");
			await apiPost("/api/rules/customize", {
				ruleId: id,
				addExceptions: [value],
				exceptionField: str(args, "field") ?? "command",
				exceptionOperator: str(args, "operator") ?? "CONTAINS",
			});
			return ok(`Added an exception to rule ${id}`);
		},
	},
	{
		id: "rule.focus",
		title: "Focus a rule on the Rules page",
		phrases: ["focus the {id} rule", "show me rule {id}"],
		group: "Rules",
		slots: [{ name: "id", required: true }],
		execute: async (args) => {
			const id = str(args, "id");
			if (!id) return fail("Which rule should I focus?");
			navigate(`/rules?focus=${encodeURIComponent(id)}`);
			return ok(`Focused rule ${id}`);
		},
	},
	{
		id: "rule.bulk.enableAll",
		title: "Enable all rules",
		phrases: ["enable all rules", "turn every rule on"],
		group: "Rules",
		execute: async () => {
			await apiPost("/api/rules/enable-all");
			return ok("Enabled all rules");
		},
	},
	{
		id: "rule.bulk.disableAll",
		title: "Disable all rules",
		phrases: ["disable all rules", "turn every rule off"],
		group: "Rules",
		destructive: true,
		execute: async () => {
			await apiPost("/api/rules/disable-all");
			return ok("Disabled all rules");
		},
	},
	{
		id: "rule.bulk.uninstallAll",
		title: "Uninstall all rules",
		phrases: ["uninstall all rules", "remove every rule"],
		group: "Rules",
		destructive: true,
		execute: async () => {
			await apiPost("/api/rules/uninstall-all");
			return ok("Uninstalled all rules");
		},
	},
	{
		id: "rule.sync",
		title: "Sync rule files to the database",
		phrases: ["sync rules", "sync rule files to db"],
		group: "Rules",
		execute: async () => {
			await apiPost("/api/rules/sync-to-db");
			return ok("Synced rule files to the database");
		},
	},
	{
		id: "rule.reload",
		title: "Force-reload rules from disk",
		phrases: ["reload rules", "force reload rules"],
		group: "Rules",
		execute: async () => {
			await apiPost("/api/rules/force-reload");
			return ok("Reloaded rules from disk");
		},
	},

	{
		id: "hub.install",
		title: "Install a hub ruleset",
		phrases: ["install the {id} ruleset", "add ruleset {id} from the hub"],
		group: "Hub",
		slots: [{ name: "id", required: true }],
		execute: async (args) => {
			const id = str(args, "id");
			if (!id) return fail("Which ruleset should I install?");
			await apiPost("/api/hub/install", { id });
			return ok(`Installing ruleset ${id}`);
		},
	},
	{
		id: "hub.uninstall",
		title: "Uninstall a hub ruleset",
		phrases: ["uninstall the {id} ruleset", "remove ruleset {id}"],
		group: "Hub",
		slots: [{ name: "id", required: true }, { name: "path" }],
		destructive: true,
		execute: async (args) => {
			const id = str(args, "id");
			if (!id) return fail("Which ruleset should I uninstall?");
			const body: Record<string, unknown> = { id };
			const path = str(args, "path");
			if (path) body.path = path;
			await apiPost("/api/hub/uninstall", body);
			return ok(`Uninstalling ruleset ${id}`);
		},
	},
	{
		id: "plugin.install",
		title: "Install a plugin",
		phrases: ["install the {id} plugin", "add plugin {id}"],
		group: "Plugins",
		slots: [{ name: "id", required: true, hint: "plugin pack id" }],
		execute: async (args) => {
			const id = str(args, "id");
			if (!id) return fail("Which plugin should I install?");
			await apiPost("/api/json/plugins/install", { packId: id });
			return ok(`Installing plugin ${id}`);
		},
	},
	{
		id: "plugin.uninstall",
		title: "Uninstall a plugin",
		phrases: ["uninstall the {id} plugin", "remove plugin {id}"],
		group: "Plugins",
		slots: [{ name: "id", required: true }],
		destructive: true,
		execute: async (args) => {
			const id = str(args, "id");
			if (!id) return fail("Which plugin should I uninstall?");
			await apiPost("/api/json/plugins/uninstall", { id });
			return ok(`Uninstalling plugin ${id}`);
		},
	},
	{
		id: "plugin.enable",
		title: "Enable a plugin",
		phrases: ["enable the {id} plugin", "turn on plugin {id}"],
		group: "Plugins",
		slots: [{ name: "id", required: true }],
		execute: async (args) => {
			const id = str(args, "id");
			if (!id) return fail("Which plugin should I enable?");
			await apiPost("/api/json/plugins/enable", { id });
			return ok(`Enabled plugin ${id}`);
		},
	},
	{
		id: "plugin.disable",
		title: "Disable a plugin",
		phrases: ["disable the {id} plugin", "turn off plugin {id}"],
		group: "Plugins",
		slots: [{ name: "id", required: true }],
		execute: async (args) => {
			const id = str(args, "id");
			if (!id) return fail("Which plugin should I disable?");
			await apiPost("/api/json/plugins/disable", { id });
			return ok(`Disabled plugin ${id}`);
		},
	},
	{
		id: "plugin.update",
		title: "Update a plugin",
		phrases: ["update the {id} plugin", "upgrade plugin {id}"],
		group: "Plugins",
		slots: [{ name: "id", required: true, hint: "plugin pack id" }],
		execute: async (args) => {
			const id = str(args, "id");
			if (!id) return fail("Which plugin should I update?");
			await apiPost("/api/json/plugins/update", { packId: id });
			return ok(`Updating plugin ${id}`);
		},
	},
	{
		id: "plugin.reload",
		title: "Reload the plugin registry",
		phrases: ["reload plugins", "refresh the plugin registry"],
		group: "Plugins",
		execute: async () => {
			await apiPost("/api/json/plugins/reload");
			return ok("Reloaded the plugin registry");
		},
	},
	{
		id: "adapter.install",
		title: "Install a client adapter",
		phrases: ["install the {id} adapter", "set up {id} in {projectDir}"],
		group: "Adapters",
		slots: [
			{ name: "id", required: true, hint: "adapter id" },
			{ name: "projectDir", required: true },
		],
		execute: async (args) => {
			const id = str(args, "id");
			const projectDir = str(args, "projectDir");
			if (!id || !projectDir)
				return fail("Which adapter and which project directory?");
			await apiPost("/api/json/adapters/install", { adapter: id, projectDir });
			return ok(`Installing the ${id} adapter`);
		},
	},
	{
		id: "adapter.setActive",
		title: "Set the active client adapter",
		phrases: ["pin the {id} adapter", "make {id} the active agent"],
		group: "Adapters",
		slots: [{ name: "id", required: true }],
		execute: async (args) => {
			const id = str(args, "id");
			if (!id) return fail("Which adapter should I make active?");
			await apiPost("/api/json/adapters/active", { adapter: id });
			return ok(`Pinned the ${id} adapter`);
		},
	},

	{
		id: "audit.filter",
		title: "Filter the audit log",
		phrases: [
			"filter the audit log by {tool}",
			"show {decision} decisions",
			"audit for rule {rule}",
		],
		group: "Audit",
		slots: [{ name: "tool" }, { name: "decision" }, { name: "rule" }],
		execute: async (args) => {
			const params = new URLSearchParams();
			const tool = str(args, "tool");
			const decision = str(args, "decision");
			const rule = str(args, "rule");
			if (tool) params.set("tool", tool);
			if (decision) params.set("decision", decision);
			if (rule) params.set("rule", rule);
			const qs = params.toString();
			navigate(qs ? `/audit?${qs}` : "/audit");
			return ok("Filtered the audit log");
		},
	},
	{
		id: "audit.prune",
		title: "Prune old audit rows",
		phrases: ["prune the audit log", "clear old audit entries"],
		group: "Audit",
		slots: [{ name: "olderThanDays", hint: "default 30" }],
		destructive: true,
		execute: async (args) => {
			const days = num(args, "olderThanDays") ?? 30;
			await apiPost("/api/json/audit/prune", { older_than_days: days });
			return ok(`Pruned audit rows older than ${days} days`);
		},
	},
	{
		id: "sandbox.open",
		title: "Open the sandbox / playground",
		phrases: ["open the sandbox", "go to the playground", "try a tool call"],
		group: "Sandbox",
		execute: async () => {
			navigate("/try");
			return ok("Opened the sandbox");
		},
	},
	{
		id: "sandbox.dryRun",
		title: "Dry-run a tool call in the sandbox",
		phrases: ["dry run a {tool} that {input}", "test a {tool} call"],
		group: "Sandbox",
		slots: [
			{ name: "tool", required: true },
			{ name: "input", required: true },
		],
		execute: async (args) => {
			const tool = str(args, "tool");
			const input = str(args, "input");
			if (!tool || !input) return fail("Which tool and what input?");
			await apiPost("/api/json/eval-dry-run", { tool, input });
			return ok(`Dry-ran a ${tool} call`);
		},
	},

	{
		id: "account.signOut",
		title: "Sign out",
		phrases: ["sign out", "log out"],
		group: "Account",
		execute: async () => {
			assertCallAllowed("POST", "/api/auth/logout");
			const failure = await postLogout();
			if (failure !== null) return fail(failure);
			window.dispatchEvent(new Event("auth-changed"));
			return ok("Signed out");
		},
	},
	{
		id: "update.check",
		title: "Check for updates",
		phrases: ["check for updates", "is there a new version"],
		group: "Updates",
		execute: async () => {
			if (isMASWebview()) {
				return fail("Updates are managed by the App Store on this build.");
			}
			await apiPost("/api/update/check", {});
			return ok("Checking for updates");
		},
	},
	{
		id: "update.apply",
		title: "Apply the available update",
		phrases: ["update now", "apply the update", "install the update"],
		group: "Updates",
		destructive: true,
		execute: async () => {
			if (isMASWebview()) {
				return fail("Updates are managed by the App Store on this build.");
			}
			await apiPost("/api/update/apply", {});
			return ok("Applying the update — the daemon will restart");
		},
	},
	{
		id: "app.theme.toggle",
		title: "Toggle theme (next preset)",
		phrases: ["toggle the theme", "switch theme", "dark mode", "light mode"],
		group: "App",
		execute: async () => {
			const next = nextThemeId(currentThemeId());
			applyAndStoreTheme(next);
			return ok(`Theme set to ${next}`);
		},
	},
	{
		id: "app.theme.set",
		title: "Set a specific theme",
		phrases: ["set theme to {theme}", "use the {theme} theme"],
		group: "App",
		slots: [{ name: "theme", required: true, hint: "dark, light, or contrast" }],
		execute: async (args) => {
			const theme = str(args, "theme");
			if (!theme) return fail("Which theme?");
			const id = migrateThemeId(theme.toLowerCase());
			if (!id) return fail(`Unknown theme: ${theme}. Use dark, light, or contrast.`);
			applyAndStoreTheme(id);
			return ok(`Theme set to ${id}`);
		},
	},
	{
		id: "app.font.increase",
		title: "Increase font size",
		phrases: ["increase the font size", "bigger text", "zoom in the text"],
		group: "App",
		execute: async () => {
			const v = stepFont(1);
			return ok(`Font scale set to ${v}`);
		},
	},
	{
		id: "app.font.decrease",
		title: "Decrease font size",
		phrases: ["decrease the font size", "smaller text", "zoom out the text"],
		group: "App",
		execute: async () => {
			const v = stepFont(-1);
			return ok(`Font scale set to ${v}`);
		},
	},
	{
		id: "app.copyUrl",
		title: "Copy the current page URL",
		phrases: ["copy the url", "copy this link"],
		group: "App",
		execute: async () => {
			try {
				await navigator.clipboard?.writeText(location.href);
			} catch {
			}
			return ok("Copied the page URL");
		},
	},
	{
		id: "app.hardReload",
		title: "Hard reload the dashboard",
		phrases: ["hard reload", "reload the dashboard", "refresh the page"],
		group: "App",
		execute: async () => {
			window.location.reload();
			return ok("Reloading the dashboard");
		},
	},
	{
		id: "app.openDocs",
		title: "Open the SigmaShake docs",
		phrases: ["open the docs", "show the documentation"],
		group: "App",
		execute: async () => {
			window.open("https://docs.sigmashake.com", "_blank");
			return ok("Opened the docs");
		},
	},
	{
		id: "app.openHub",
		title: "Open the SigmaShake repository",
		phrases: ["open the hub website", "browse rulesets online"],
		group: "App",
		execute: async () => {
			window.open("https://github.com/sigmashakeinc/sigmashake", "_blank");
			return ok("Opened the repository");
		},
	},

	{
		id: "app.uninstall",
		title: "Uninstall everything (factory reset)",
		phrases: ["uninstall everything", "factory reset", "wipe ssg"],
		group: "Factory",
		destructive: true,
		execute: async () => {
			await apiPost("/api/json/uninstall-everything", { keepData: true });
			return ok("Uninstalling SigmaShake — factory reset under way");
		},
	},
];

const ACTION_BY_ID: Map<string, VoiceAction> = new Map(
	VOICE_ACTIONS.map((a) => [a.id, a]),
);

export const UGC_HIDDEN_ACTION_IDS: ReadonlySet<string> = new Set([
	"hub.install",
	"hub.uninstall",
	"app.openHub",
]);

function actionHiddenHere(id: string): boolean {
	return isUgcGatedWebview() && UGC_HIDDEN_ACTION_IDS.has(id);
}

export function visibleVoiceActions(): VoiceAction[] {
	return VOICE_ACTIONS.filter((a) => !actionHiddenHere(a.id));
}

export function getAction(id: string): VoiceAction | undefined {
	return actionHiddenHere(id) ? undefined : ACTION_BY_ID.get(id);
}

export function isActionId(id: string): boolean {
	return !actionHiddenHere(id) && ACTION_BY_ID.has(id);
}

export async function executeAction(
	id: string,
	slots: ActionArgs = {},
): Promise<ExecResult> {
	const action = getAction(id);
	if (!action) return fail(`Unknown action: ${id}`);
	try {
		return await action.execute(slots);
	} catch (e) {
		if (e instanceof RoleGateError) return fail(e.message);
		return fail(
			`Action ${id} failed: ${e instanceof Error ? e.message : String(e)}`,
		);
	}
}
