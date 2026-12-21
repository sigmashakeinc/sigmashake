export type SandboxProviderId =
	| "claude-code"
	| "codex"
	| "antigravity"
	| "cursor"
	| "copilot";

export type SandboxProviderStatus =
	| "configured"
	| "not-configured"
	| "not-installed"
	| "unsupported"
	| "unknown"
	| "error";

export type SandboxMechanism =
	| "claude-settings"
	| "codex-config"
	| "agy-settings"
	| "cursor-gui"
	| "vendor-managed";

export interface SandboxProvider {
	id: SandboxProviderId;
	label: string;
	installed: boolean;
	status: SandboxProviderStatus;
	mechanism: SandboxMechanism;
	path: string;
	key: string;
	detail: string;
	how_to: string[];
	os_support: string;
	docs_url: string;
}

export interface SandboxMaster {
	enabled: boolean;
	updated_at: string;
	applied: number;
	total: number;
}

export interface SandboxGetPayload {
	ok: boolean;
	master: SandboxMaster;
	providers: SandboxProvider[];
}

export type SandboxApplyResultStatus =
	| "applied"
	| "reverted"
	| "already"
	| "unsupported"
	| "skipped-not-installed"
	| "error";

export interface SandboxApplyResult {
	id: string;
	label: string;
	status: SandboxApplyResultStatus;
	path: string;
	detail: string;
}

export interface SandboxApplyPayload {
	ok: boolean;
	master: SandboxMaster;
	results: SandboxApplyResult[];
}

const PROVIDER_STATUSES: readonly SandboxProviderStatus[] = [
	"configured",
	"not-configured",
	"not-installed",
	"unsupported",
	"unknown",
	"error",
];

const MECHANISMS: readonly SandboxMechanism[] = [
	"claude-settings",
	"codex-config",
	"agy-settings",
	"cursor-gui",
	"vendor-managed",
];

const APPLY_STATUSES: readonly SandboxApplyResultStatus[] = [
	"applied",
	"reverted",
	"already",
	"unsupported",
	"skipped-not-installed",
	"error",
];

function str(v: unknown, fallback = ""): string {
	return typeof v === "string" ? v : fallback;
}

function num(v: unknown, fallback = 0): number {
	return typeof v === "number" && Number.isFinite(v) ? v : fallback;
}

function bool(v: unknown, fallback = false): boolean {
	return typeof v === "boolean" ? v : fallback;
}

function strArray(v: unknown): string[] {
	return Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : [];
}

function parseMaster(v: unknown): SandboxMaster {
	const o = v !== null && typeof v === "object" ? (v as Record<string, unknown>) : {};
	return {
		enabled: bool(o.enabled),
		updated_at: str(o.updated_at),
		applied: num(o.applied),
		total: num(o.total),
	};
}

function parseProvider(v: unknown): SandboxProvider | null {
	if (v === null || typeof v !== "object") return null;
	const o = v as Record<string, unknown>;
	const id = str(o.id);
	if (!id) return null;
	const status = PROVIDER_STATUSES.includes(o.status as SandboxProviderStatus)
		? (o.status as SandboxProviderStatus)
		: "unknown";
	const mechanism = MECHANISMS.includes(o.mechanism as SandboxMechanism)
		? (o.mechanism as SandboxMechanism)
		: "vendor-managed";
	return {
		id: id as SandboxProviderId,
		label: str(o.label, id),
		installed: bool(o.installed),
		status,
		mechanism,
		path: str(o.path),
		key: str(o.key),
		detail: str(o.detail),
		how_to: strArray(o.how_to),
		os_support: str(o.os_support),
		docs_url: str(o.docs_url),
	};
}

export function parseSandboxGetPayload(body: unknown): SandboxGetPayload | null {
	if (body === null || typeof body !== "object") return null;
	const o = body as Record<string, unknown>;
	const providers = Array.isArray(o.providers)
		? o.providers.map(parseProvider).filter((p): p is SandboxProvider => p !== null)
		: [];
	return {
		ok: bool(o.ok),
		master: parseMaster(o.master),
		providers,
	};
}

function parseApplyResult(v: unknown): SandboxApplyResult | null {
	if (v === null || typeof v !== "object") return null;
	const o = v as Record<string, unknown>;
	const id = str(o.id);
	if (!id) return null;
	const status = APPLY_STATUSES.includes(o.status as SandboxApplyResultStatus)
		? (o.status as SandboxApplyResultStatus)
		: "error";
	return {
		id,
		label: str(o.label, id),
		status,
		path: str(o.path),
		detail: str(o.detail),
	};
}

export function parseSandboxApplyPayload(body: unknown): SandboxApplyPayload | null {
	if (body === null || typeof body !== "object") return null;
	const o = body as Record<string, unknown>;
	const results = Array.isArray(o.results)
		? o.results.map(parseApplyResult).filter((r): r is SandboxApplyResult => r !== null)
		: [];
	return {
		ok: bool(o.ok),
		master: parseMaster(o.master),
		results,
	};
}

export function masterSummary(master: SandboxMaster): string {
	return `${String(master.applied)} of ${String(master.total)} providers sandboxed`;
}

export function formatUpdatedAt(updatedAt: string): string {
	if (!updatedAt) return "Never applied";
	const d = new Date(updatedAt);
	if (Number.isNaN(d.getTime())) return updatedAt;
	return d.toLocaleString();
}

export interface Badge {
	label: string;
	colorVar: string;
}

const PROVIDER_STATUS_BADGE: Record<SandboxProviderStatus, Badge> = {
	configured: { label: "Configured", colorVar: "var(--color-decision-allow)" },
	"not-configured": {
		label: "Not configured",
		colorVar: "var(--color-decision-ask)",
	},
	"not-installed": { label: "Not installed", colorVar: "var(--color-fg-4)" },
	unsupported: { label: "Unsupported", colorVar: "var(--color-fg-4)" },
	unknown: { label: "Unknown", colorVar: "var(--color-fg-4)" },
	error: { label: "Error", colorVar: "var(--color-decision-block)" },
};

export function providerStatusBadge(status: SandboxProviderStatus): Badge {
	return PROVIDER_STATUS_BADGE[status];
}

const APPLY_RESULT_BADGE: Record<SandboxApplyResultStatus, Badge> = {
	applied: { label: "Applied", colorVar: "var(--color-decision-allow)" },
	reverted: { label: "Reverted", colorVar: "var(--color-decision-allow)" },
	already: { label: "Already set", colorVar: "var(--color-fg-4)" },
	unsupported: { label: "Unsupported", colorVar: "var(--color-fg-4)" },
	"skipped-not-installed": {
		label: "Not installed — skipped",
		colorVar: "var(--color-fg-4)",
	},
	error: { label: "Error", colorVar: "var(--color-decision-block)" },
};

export function applyResultBadge(status: SandboxApplyResultStatus): Badge {
	return APPLY_RESULT_BADGE[status];
}

const PROVIDER_LABEL: Record<SandboxProviderId, string> = {
	"claude-code": "Claude Code",
	codex: "Codex",
	antigravity: "Antigravity",
	cursor: "Cursor",
	copilot: "GitHub Copilot",
};

export function providerLabel(p: Pick<SandboxProvider, "id" | "label">): string {
	return p.label || PROVIDER_LABEL[p.id] || p.id;
}

export function sandboxCommand(enabled: boolean, providerId?: string): string {
	const verb = enabled ? "enable" : "disable";
	return providerId ? `ssg sandbox ${verb} --provider ${providerId}` : `ssg sandbox ${verb}`;
}
