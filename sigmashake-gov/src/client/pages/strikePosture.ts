export type CheckState = "pass" | "warn" | "fail" | "unknown";
export type LayerState = CheckState | "by_design";
export type RiskBand = "safe" | "suspicious" | "compromised";

export type FetchKind =
	| "pending"
	| "paused"
	| "missing"
	| "denied"
	| "error"
	| "invalid";

export type Fetched<T> = { status: "ok"; data: T } | { status: FetchKind };

export interface CheckLike {
	key: string;
	label: string;
	status: "clear" | "flagged" | "unavailable";
}

export interface VerdictLike {
	band: RiskBand;
	checks: readonly CheckLike[];
}

export interface FeedLike {
	present: boolean;
	stale: boolean;
	lastSyncAt: number | null;
	expiresAt: number | null;
}

export interface FeedStatusFeed {
	present: boolean;
	version: string | null;
	lastSyncAt: number;
	expiresAt: number;
	stale: boolean;
}

export interface FeedStatusCounts {
	checksRun: number;
	scans: number;
	verdictChanges: number;
	sinceAt: number;
}

export interface FeedStatusBody {
	at: number;
	feed: FeedStatusFeed;
	counts: FeedStatusCounts;
}

export interface Observer {
	key: string;
	label: string;
	lastRunAt: number;
	runs: number;
	status: "ok" | "stale" | "unknown";
}

export interface Containment {
	mode: "observe" | "enforce";
	reversibleFirst: boolean;
	irreversibleNeedsConfirm: boolean;
	tier0Processes: string[];
	tier0Hosts: string[];
}

export interface HistoryPoint {
	at: number;
	band: RiskBand;
	score: number;
}

export interface PosturePayload {
	at: number;
	containment: Containment | null;
	observers: Observer[] | null;
	history: HistoryPoint[] | null;
	feed: FeedLike | null;
}

export interface GovHealth {
	mode: string | null;
	rules: number | null;
}

export interface GovAdapter {
	id: string;
	detected: boolean;
	status: "ok" | "warn" | "fail" | "skip";
}

export interface GovSetup {
	adapters: GovAdapter[];
	malformed?: number;
}

export interface PostureInputs {
	now: number;
	verdict: Fetched<VerdictLike>;
	feed: Fetched<FeedLike>;
	posture: Fetched<PosturePayload>;
	health: Fetched<GovHealth>;
	setup: Fetched<GovSetup>;
}

export interface Check {
	key: "governance" | "runtime" | "intel" | "containment" | "access";
	title: string;
	state: CheckState;
	reason: string;
	evidence: string[];
}

export interface Property {
	key: "userspace" | "metadata" | "failsOpen" | "failsClosed" | "reversible";
	title: string;
	text: string;
	evidence: string[];
}

export interface Layer {
	key: "governance" | "runtime" | "defense" | "design";
	title: string;
	state: LayerState;
	checks: Check[];
	properties: Property[];
}

export type HostHook = "wired" | "not_wired" | "not_installed" | "unknown";

export interface HostRow {
	id: string;
	label: string;
	hook: HostHook;
}

export interface Timeline {
	empty: boolean;
	summary: string;
	aria: string;
	width: number;
	height: number;
	points: string;
	marks: { y: number; label: string }[];
	last: { x: number; y: number } | null;
}

export interface RingSegment {
	state: CheckState;
	count: number;
	length: number;
	offset: number;
}

export interface Ring {
	radius: number;
	circumference: number;
	total: number;
	aria: string;
	segments: RingSegment[];
}

export interface PostureModel {
	headline: { state: CheckState; text: string };
	counts: Record<CheckState, number>;
	ring: Ring;
	layers: Layer[];
	hosts: HostRow[];
	hostsNote: string | null;
	timeline: Timeline;
}

export const STATE_ICON: Record<LayerState, string> = {
	pass: "✓",
	warn: "!",
	fail: "✗",
	unknown: "?",
	by_design: "◆",
};

export const STATE_LABEL: Record<LayerState, string> = {
	pass: "Pass",
	warn: "Warning",
	fail: "Fail",
	unknown: "Unknown",
	by_design: "By design",
};

export const HOOK_LABEL: Record<HostHook, string> = {
	wired: "wired",
	not_wired: "not wired",
	not_installed: "not installed",
	unknown: "unknown",
};

export const CHECK_STATES: readonly CheckState[] = [
	"pass",
	"warn",
	"fail",
	"unknown",
];

export const POSTURE_MISSING_REASON =
	"STRIKE daemon does not expose posture yet — restart the daemon";

const HOST_LABELS: Record<string, string> = {
	"claude-code": "Claude Code",
	codex: "Codex",
	cursor: "Cursor",
	grok: "Grok Build",
	"grok-bot": "Grok Bot",
	copilot: "GitHub Copilot",
	antigravity: "Antigravity",
	pi: "Pi",
	aider: "Aider",
	opencode: "OpenCode",
	replit: "Replit",
};

const FALLBACK_HOSTS: readonly string[] = ["claude-code", "codex"];
const EVAL_MODES: ReadonlySet<string> = new Set(["on", "soft", "audit", "off"]);

export function classifyHttp(status: number, ok: boolean): FetchKind | null {
	if (status === 401 || status === 403) return "denied";
	if (status === 404 || status === 405) return "missing";
	if (!ok) return "error";
	return null;
}

export type VerdictSourceStatus =
	| "loading"
	| "ok"
	| "unavailable"
	| "paused";

export type FeedSourceStatus =
	| "loading"
	| "ok"
	| "offline"
	| "paused";

export function verdictFetched(
	status: VerdictSourceStatus,
	band: RiskBand | null,
	checks: readonly CheckLike[],
): Fetched<VerdictLike> {
	switch (status) {
		case "ok":
			return band === null
				? { status: "pending" }
				: { status: "ok", data: { band, checks } };
		case "paused":
			return { status: "paused" };
		case "unavailable":
			return { status: "error" };
		default:
			return { status: "pending" };
	}
}

export function feedFetched(
	state: FeedSourceStatus,
	feed: FeedLike | null,
): Fetched<FeedLike> {
	switch (state) {
		case "ok":
			return feed === null ? { status: "pending" } : { status: "ok", data: feed };
		case "paused":
			return { status: "paused" };
		case "offline":
			return { status: "error" };
		default:
			return { status: "pending" };
	}
}

export function posturePollPlan(
	enabled: boolean,
	verdict: VerdictSourceStatus,
): "paused" | "idle" | "poll" {
	if (!enabled) return "paused";
	if (verdict === "loading") return "idle";
	return "poll";
}

function isNum(v: unknown): v is number {
	return typeof v === "number" && Number.isFinite(v);
}

function isRec(v: unknown): v is Record<string, unknown> {
	return !!v && typeof v === "object" && !Array.isArray(v);
}

function isBand(v: unknown): v is RiskBand {
	return v === "safe" || v === "suspicious" || v === "compromised";
}

function strList(v: unknown): string[] | null {
	if (!Array.isArray(v)) return null;
	const out: string[] = [];
	for (const s of v) {
		if (typeof s !== "string") return null;
		out.push(s);
	}
	return out;
}

function parseFeedLike(v: unknown): FeedLike | null {
	if (!isRec(v)) return null;
	if (typeof v.present !== "boolean" || typeof v.stale !== "boolean")
		return null;
	if (!isNum(v.lastSyncAt) || !isNum(v.expiresAt)) return null;
	return {
		present: v.present,
		stale: v.stale,
		lastSyncAt: v.lastSyncAt,
		expiresAt: v.expiresAt,
	};
}

function parseFeedStatusFeed(v: unknown): FeedStatusFeed | null {
	if (!isRec(v)) return null;
	if (typeof v.present !== "boolean" || typeof v.stale !== "boolean")
		return null;
	if (!isNum(v.lastSyncAt) || !isNum(v.expiresAt)) return null;
	const version = v.version ?? null;
	if (version !== null && typeof version !== "string") return null;
	return {
		present: v.present,
		version,
		lastSyncAt: v.lastSyncAt,
		expiresAt: v.expiresAt,
		stale: v.stale,
	};
}

function parseFeedStatusCounts(v: unknown): FeedStatusCounts | null {
	if (!isRec(v)) return null;
	if (!isNum(v.checksRun) || !isNum(v.scans)) return null;
	if (!isNum(v.verdictChanges) || !isNum(v.sinceAt)) return null;
	return {
		checksRun: v.checksRun,
		scans: v.scans,
		verdictChanges: v.verdictChanges,
		sinceAt: v.sinceAt,
	};
}

export function parseFeedStatus(raw: unknown): FeedStatusBody | null {
	if (!isRec(raw)) return null;
	if (!isNum(raw.at)) return null;
	const feed = parseFeedStatusFeed(raw.feed);
	const counts = parseFeedStatusCounts(raw.counts);
	if (!feed || !counts) return null;
	return { at: raw.at, feed, counts };
}

function parseTier0(
	v: unknown,
): { processes: string[]; hosts: string[] } | null {
	if (!isRec(v)) return null;
	const processes = strList(v.processes);
	const hosts = strList(v.hosts);
	if (!processes || !hosts) return null;
	return { processes, hosts };
}

function parseContainment(v: unknown): Containment | null {
	if (!isRec(v)) return null;
	if (v.mode !== "observe" && v.mode !== "enforce") return null;
	if (
		typeof v.reversibleFirst !== "boolean" ||
		typeof v.irreversibleNeedsConfirm !== "boolean"
	)
		return null;
	const tier0 = parseTier0(v.tier0);
	if (!tier0) return null;
	return {
		mode: v.mode,
		reversibleFirst: v.reversibleFirst,
		irreversibleNeedsConfirm: v.irreversibleNeedsConfirm,
		tier0Processes: tier0.processes,
		tier0Hosts: tier0.hosts,
	};
}

function parseObserver(o: unknown): Observer | null {
	if (!isRec(o)) return null;
	if (typeof o.key !== "string" || typeof o.label !== "string") return null;
	if (!isNum(o.lastRunAt) || !isNum(o.runs)) return null;
	if (o.status !== "ok" && o.status !== "stale" && o.status !== "unknown")
		return null;
	return {
		key: o.key,
		label: o.label,
		lastRunAt: o.lastRunAt,
		runs: o.runs,
		status: o.status,
	};
}

function parseObservers(v: unknown): Observer[] | null {
	if (!Array.isArray(v)) return null;
	const out: Observer[] = [];
	for (const o of v) {
		const parsed = parseObserver(o);
		if (!parsed) return null;
		out.push(parsed);
	}
	return out;
}

function parseHistory(v: unknown): HistoryPoint[] | null {
	if (!Array.isArray(v)) return null;
	const out: HistoryPoint[] = [];
	for (const h of v) {
		if (!isRec(h) || !isNum(h.at) || !isNum(h.score) || !isBand(h.band))
			return null;
		out.push({ at: h.at, band: h.band, score: h.score });
	}
	return out.slice(-60);
}

export function parsePosture(raw: unknown): Fetched<PosturePayload> {
	if (!isRec(raw)) return { status: "invalid" };
	return {
		status: "ok",
		data: {
			at: isNum(raw.at) ? raw.at : 0,
			containment: parseContainment(raw.containment),
			observers: parseObservers(raw.observers),
			history: parseHistory(raw.history),
			feed: parseFeedLike(raw.feed),
		},
	};
}

export function parseHealth(raw: unknown): Fetched<GovHealth> {
	if (!isRec(raw)) return { status: "invalid" };
	const mode =
		typeof raw.mode === "string" && EVAL_MODES.has(raw.mode) ? raw.mode : null;
	return {
		status: "ok",
		data: { mode, rules: isNum(raw.rules) ? raw.rules : null },
	};
}

const ADAPTER_STATUSES: ReadonlySet<unknown> = new Set([
	"ok",
	"warn",
	"fail",
	"skip",
]);

function parseAdapter(a: unknown): GovAdapter | null {
	if (!isRec(a) || typeof a.id !== "string" || typeof a.detected !== "boolean")
		return null;
	if (!ADAPTER_STATUSES.has(a.status)) return null;
	return {
		id: a.id,
		detected: a.detected,
		status: a.status as GovAdapter["status"],
	};
}

export function parseSetup(raw: unknown): Fetched<GovSetup> {
	if (!isRec(raw) || !Array.isArray(raw.adapters)) return { status: "invalid" };
	const adapters: GovAdapter[] = [];
	let malformed = 0;
	for (const a of raw.adapters) {
		const parsed = parseAdapter(a);
		if (parsed) adapters.push(parsed);
		else malformed++;
	}
	return { status: "ok", data: { adapters, malformed } };
}

function whyNot(f: Fetched<unknown>, what: string): string {
	switch (f.status) {
		case "pending":
			return `Waiting for the first ${what} reading.`;
		case "paused":
			return `${what} is paused because STRIKE monitoring is paused.`;
		case "denied":
			return `${what} was refused (access denied).`;
		case "missing":
			return `${what} is not available on this version.`;
		case "invalid":
			return `${what} sent data in an unexpected shape.`;
		default:
			return `${what} could not be reached.`;
	}
}

export function formatAgo(atMs: number | null, nowMs: number): string {
	if (atMs === null || atMs <= 0) return "never synced";
	if (!Number.isFinite(atMs) || !Number.isFinite(nowMs)) return "unknown";
	const s = Math.max(0, Math.round((nowMs - atMs) / 1000));
	if (s < 60) return `${String(s)}s ago`;
	if (s < 3600) return `${String(Math.floor(s / 60))}m ago`;
	if (s < 86400) return `${String(Math.floor(s / 3600))}h ago`;
	return `${String(Math.floor(s / 86400))}d ago`;
}

function inTime(atMs: number, nowMs: number): string {
	if (!Number.isFinite(atMs) || !Number.isFinite(nowMs)) return "unknown";
	const s = Math.round((atMs - nowMs) / 1000);
	if (s <= 0) return "expired";
	if (s < 3600) return `in ${String(Math.max(1, Math.floor(s / 60)))}m`;
	if (s < 86400) return `in ${String(Math.floor(s / 3600))}h`;
	return `in ${String(Math.floor(s / 86400))}d`;
}

function plural(n: number, one: string, many: string): string {
	return n === 1 ? one : many;
}

function noFlagLine(unavailable: number, unconfirmed: number): string {
	const parts: string[] = [];
	if (unavailable > 0) {
		parts.push(
			`${String(unavailable)} ${plural(unavailable, "check", "checks")} degraded, failing open`,
		);
	}
	if (unconfirmed > 0) {
		parts.push(
			`${String(unconfirmed)} ${plural(unconfirmed, "check", "checks")}: status not confirmed`,
		);
	}
	return `${parts.join(". ")} — no threat detected.`;
}

export function protectionsLine(checks: readonly CheckLike[] | null): string {
	if (checks === null || checks.length === 0) {
		return "Protection status unavailable.";
	}
	const total = checks.length;
	const clear = checks.filter((c) => c.status === "clear").length;
	const flagged = checks.filter((c) => c.status === "flagged");
	const unavailable = checks.filter((c) => c.status === "unavailable").length;
	if (clear === total) {
		return `All ${String(total)} ${plural(total, "protection is", "protections are")} clear.`;
	}
	const unconfirmed = total - clear - flagged.length - unavailable;
	if (flagged.length === 0) {
		return noFlagLine(unavailable, unconfirmed);
	}
	const names = flagged.map((c) => c.label).join(", ");
	const degraded =
		unavailable > 0
			? ` ${String(unavailable)} degraded, failing open.`
			: "";
	return `${String(clear)} of ${String(total)} protections are clear. ${String(flagged.length)} ${plural(flagged.length, "needs", "need")} a look: ${names}.${degraded}`;
}

function countConnections(procs: unknown[]): number | null {
	let total = 0;
	for (const p of procs) {
		if (!isRec(p)) return null;
		const ips = p.remoteIPs ?? [];
		if (!Array.isArray(ips)) return null;
		total += ips.length;
	}
	return total;
}

export interface ActivitySummaryData {
	processCount: number;
	connectionCount: number;
	netCorrelationDegraded: boolean;
}

export function summarizeActivity(raw: unknown): ActivitySummaryData | null {
	if (!isRec(raw)) return null;
	const procs = raw.processes ?? [];
	if (!Array.isArray(procs)) return null;
	const connectionCount = countConnections(procs);
	if (connectionCount === null) return null;
	return {
		processCount: procs.length,
		connectionCount,
		netCorrelationDegraded: raw.netCorrelationDegraded === true,
	};
}

function governanceCheck(i: PostureInputs): Check {
	const title = "Agent governance";
	const health = i.health.status === "ok" ? i.health.data : null;
	const mode = health?.mode ?? null;
	const rules = health?.rules ?? null;
	const evidence: string[] = [
		rules === null ? "Rules loaded: unknown" : `Rules loaded: ${String(rules)}`,
		`Eval mode: ${mode ?? "unknown"}`,
	];

	if (i.setup.status !== "ok") {
		return {
			key: "governance",
			title,
			state: "unknown",
			reason: `Hook wiring cannot be read. ${whyNot(i.setup, "Agent setup status")}`,
			evidence,
		};
	}
	const hosts = i.setup.data.adapters.filter((a) => a.detected);
	const wired = hosts.filter((a) => a.status === "ok");
	const unwired = hosts.filter((a) => a.status !== "ok");
	const malformed = i.setup.data.malformed ?? 0;
	evidence.push(...governanceSetupEvidence(hosts, wired, unwired, malformed));

	const base = governanceVerdict(
		hosts.length,
		wired.length,
		unwired.length,
		mode,
	);
	const { state, reason } = applyMalformed(base, malformed);
	return { key: "governance", title, state, reason, evidence };
}

function governanceSetupEvidence(
	hosts: GovAdapter[],
	wired: GovAdapter[],
	unwired: GovAdapter[],
	malformed: number,
): string[] {
	const lines = [
		`Agent hosts with the hook wired: ${String(wired.length)} of ${String(hosts.length)}`,
	];
	for (const a of unwired) {
		lines.push(`Not wired: ${HOST_LABELS[a.id] ?? a.id}`);
	}
	if (malformed > 0) {
		lines.push(
			`Agent setup entries with an unexpected shape: ${String(malformed)}`,
		);
	}
	return lines;
}

function applyMalformed(base: StateReason, malformed: number): StateReason {
	if (malformed === 0) return base;
	if (base.state !== "pass" && base.state !== "unknown") return base;
	return {
		state: "unknown",
		reason: `${String(malformed)} agent setup ${plural(malformed, "entry", "entries")} could not be read, so hook wiring cannot be confirmed.`,
	};
}

interface StateReason {
	state: CheckState;
	reason: string;
}

function governanceVerdict(
	hostCount: number,
	wiredCount: number,
	unwiredCount: number,
	mode: string | null,
): StateReason {
	if (hostCount === 0) {
		return {
			state: "unknown",
			reason: "No agent host was detected, so there is nothing to govern yet.",
		};
	}
	if (mode === "off") {
		return { state: "fail", reason: "Governance evaluation is switched off." };
	}
	if (wiredCount === 0) {
		return {
			state: "fail",
			reason:
				"No agent host has the governance hook wired. Tool calls are not checked.",
		};
	}
	if (unwiredCount > 0) {
		return {
			state: "warn",
			reason: `${String(unwiredCount)} detected agent ${plural(unwiredCount, "host has", "hosts have")} no governance hook.`,
		};
	}
	return governanceModeVerdict(mode);
}

function governanceModeVerdict(mode: string | null): StateReason {
	if (mode === null) {
		return {
			state: "unknown",
			reason: "Hooks are wired, but the eval mode could not be read.",
		};
	}
	if (mode !== "on") {
		return {
			state: "warn",
			reason: `Hooks are wired, but the eval mode is "${mode}", not full enforcement.`,
		};
	}
	return {
		state: "pass",
		reason:
			"Every detected agent host has the governance hook wired, and evaluation is on.",
	};
}

function runtimeCheck(i: PostureInputs): Check {
	const title = "Runtime checks";
	if (i.verdict.status !== "ok") {
		return {
			key: "runtime",
			title,
			state: "unknown",
			reason: whyNot(i.verdict, "The STRIKE verdict"),
			evidence: [],
		};
	}
	const v = i.verdict.data;
	const checks = v.checks;
	const flagged = checks.filter((c) => c.status === "flagged");
	const unavailable = checks.filter((c) => c.status === "unavailable");
	const observers = i.posture.status === "ok" ? i.posture.data.observers : null;
	const evidence: string[] = [`Verdict band: ${v.band}`];
	for (const c of flagged) evidence.push(`${c.label}: flagged`);
	if (unavailable.length > 0) {
		evidence.push(`Degraded checks: ${unavailable.map((c) => c.label).join(", ")}`);
	}
	if (observers) evidence.push(observerEvidence(observers));

	const flaggedNames = flagged.map((c) => c.label);
	const byBand = runtimeBandVerdict(v.band, flaggedNames, checks.length);
	const { state, reason } =
		byBand ??
		runtimeClearVerdict(checks.length, unavailable.length, i.posture, observers);
	return { key: "runtime", title, state, reason, evidence };
}

function observerEvidence(observers: Observer[]): string {
	const ok = observers.filter((o) => o.status === "ok").length;
	return `Observers running: ${String(ok)} of ${String(observers.length)}`;
}

function runtimeBandVerdict(
	band: RiskBand,
	flaggedNames: string[],
	total: number,
): StateReason | null {
	const count = flaggedNames.length;
	const names = flaggedNames.join(", ");
	if (band === "compromised") {
		return {
			state: "fail",
			reason:
				count > 0
					? `The verdict is Compromised. ${String(count)} of ${String(total)} runtime checks flagged: ${names}.`
					: "The verdict is Compromised.",
		};
	}
	if (band !== "suspicious" && count === 0) return null;
	if (count === 0) return { state: "warn", reason: "The verdict is Suspicious." };
	const head = `${String(count)} of ${String(total)} runtime checks flagged unusual activity: ${names}.`;
	return {
		state: "warn",
		reason: band === "suspicious" ? `The verdict is Suspicious. ${head}` : head,
	};
}

function runtimeClearVerdict(
	total: number,
	unavailableCount: number,
	posture: Fetched<PosturePayload>,
	observers: Observer[] | null,
): StateReason {
	if (total === 0) {
		return {
			state: "unknown",
			reason: "The daemon sent no per-check detail, so the checks cannot be confirmed.",
		};
	}
	if (posture.status !== "ok") {
		return {
			state: "unknown",
			reason:
				posture.status === "missing"
					? POSTURE_MISSING_REASON
					: whyNot(posture, "Observer status"),
		};
	}
	if (!observers || observers.length === 0) {
		return {
			state: "unknown",
			reason: "The daemon sent no observer status, so the checks cannot be confirmed.",
		};
	}
	if (unavailableCount > 0 || observers.some((o) => o.status !== "ok")) {
		return {
			state: "warn",
			reason: "No check flagged anything, but some checks or observers are degraded.",
		};
	}
	return {
		state: "pass",
		reason: `All ${String(total)} runtime checks are clear, and every observer is running.`,
	};
}

function pickFeed(i: PostureInputs): FeedLike | null {
	if (i.feed.status === "ok") return i.feed.data;
	if (i.posture.status === "ok") return i.posture.data.feed;
	return null;
}

function feedTimesReadable(feed: FeedLike): boolean {
	const readable = (t: number | null) => t === null || Number.isFinite(t);
	return readable(feed.lastSyncAt) && readable(feed.expiresAt);
}

function intelEvidence(feed: FeedLike, now: number): string[] {
	const evidence = [`Last sync: ${formatAgo(feed.lastSyncAt, now)}`];
	if (feed.present && feed.expiresAt !== null && feed.expiresAt > 0) {
		evidence.push(`Feed expires: ${inTime(feed.expiresAt, now)}`);
	}
	return evidence;
}

function intelCheck(i: PostureInputs): Check {
	const title = "Threat intel";
	const feed = pickFeed(i);
	if (!feed) {
		return {
			key: "intel",
			title,
			state: "unknown",
			reason:
				i.posture.status === "missing" && i.feed.status !== "ok"
					? POSTURE_MISSING_REASON
					: whyNot(i.feed, "Threat feed status"),
			evidence: [],
		};
	}
	if (!feedTimesReadable(feed)) {
		return {
			key: "intel",
			title,
			state: "unknown",
			reason: "Threat feed status sent a time in an unexpected shape.",
			evidence: ["Last sync: unknown"],
		};
	}
	const evidence = intelEvidence(feed, i.now);
	if (!feed.present) {
		return {
			key: "intel",
			title,
			state: "warn",
			reason: "No threat feed synced. STRIKE is monitoring with local checks only.",
			evidence,
		};
	}
	if (feed.stale) {
		return {
			key: "intel",
			title,
			state: "warn",
			reason:
				"The threat feed is out of date. STRIKE is monitoring with the last known feed.",
			evidence,
		};
	}
	return {
		key: "intel",
		title,
		state: "pass",
		reason: "The threat feed is current.",
		evidence,
	};
}

function containmentEvidence(c: Containment): string[] {
	return [
		`Mode: ${c.mode}`,
		`Reversible actions first: ${c.reversibleFirst ? "yes" : "no"}`,
		`Irreversible actions need your confirmation: ${c.irreversibleNeedsConfirm ? "yes" : "no"}`,
		`Always-protected processes: ${c.tier0Processes.length > 0 ? c.tier0Processes.join(", ") : "none listed"}`,
		`Always-protected hosts: ${c.tier0Hosts.length > 0 ? c.tier0Hosts.join(", ") : "none listed"}`,
	];
}

function containmentCheck(i: PostureInputs): Check {
	const title = "Containment";
	if (i.posture.status !== "ok" || !i.posture.data.containment) {
		return {
			key: "containment",
			title,
			state: "unknown",
			reason:
				i.posture.status === "missing"
					? POSTURE_MISSING_REASON
					: i.posture.status === "ok"
						? "Containment settings sent data in an unexpected shape."
						: whyNot(i.posture, "Containment settings"),
			evidence: [],
		};
	}
	const c = i.posture.data.containment;
	const evidence = containmentEvidence(c);
	if (!c.reversibleFirst || !c.irreversibleNeedsConfirm) {
		return {
			key: "containment",
			title,
			state: "warn",
			reason:
				"A containment safety guard is off: reversible-first or human confirmation is not required.",
			evidence,
		};
	}
	const reason =
		c.mode === "observe"
			? "Observe mode: STRIKE records and recommends containment. It takes no action by itself."
			: "Enforce mode: reversible actions run first. Irreversible actions wait for your confirmation.";
	return { key: "containment", title, state: "pass", reason, evidence };
}

function accessCheck(i: PostureInputs): Check {
	const title = "Access";
	if (i.verdict.status !== "ok") {
		return {
			key: "access",
			title,
			state: "unknown",
			reason: whyNot(i.verdict, "The STRIKE daemon"),
			evidence: [],
		};
	}
	return {
		key: "access",
		title,
		state: "pass",
		reason: "The STRIKE daemon answered. STRIKE data is available.",
		evidence: [],
	};
}

const NO_LIVE_CHECK = "No live check applies. This is a build property.";

function feedWord(feed: FeedLike | null): string {
	if (!feed) return "unknown";
	if (!feed.present) return "not synced";
	return feed.stale ? "out of date" : "current";
}

function buildProperties(i: PostureInputs): Property[] {
	const verdictOk = i.verdict.status === "ok";
	const band = i.verdict.status === "ok" ? i.verdict.data.band : null;
	const containment =
		i.posture.status === "ok" ? i.posture.data.containment : null;
	return [
		{
			key: "userspace",
			title: "Userspace only",
			text: "No kernel driver is installed.",
			evidence: [NO_LIVE_CHECK],
		},
		{
			key: "metadata",
			title: "Metadata-only observers",
			text: "Observers read metadata only. File contents are never read.",
			evidence: [NO_LIVE_CHECK],
		},
		{
			key: "failsOpen",
			title: "Verdict fails open",
			text: "A stale or missing threat feed never raises a false Compromised verdict.",
			evidence: [
				`Right now: threat feed ${feedWord(pickFeed(i))}, verdict ${band ?? "unknown"}.`,
			],
		},
		{
			key: "failsClosed",
			title: "A refused request shows no data",
			text: "When the STRIKE daemon refuses a request, this section does not render.",
			evidence: [
				verdictOk
					? "The STRIKE daemon answered the last verdict request."
					: "The last verdict request got no answer.",
			],
		},
		{
			key: "reversible",
			title: "Reversible containment first",
			text: "Irreversible containment steps wait for your confirmation.",
			evidence: containment
				? [
						`Containment mode: ${containment.mode}`,
						`Reversible actions first: ${containment.reversibleFirst ? "yes" : "no"}`,
						`Confirmation for irreversible actions: ${containment.irreversibleNeedsConfirm ? "yes" : "no"}`,
					]
				: ["Containment settings are not available right now."],
		},
	];
}

const STATE_RANK: Record<CheckState, number> = {
	fail: 3,
	warn: 2,
	unknown: 1,
	pass: 0,
};

export function worstState(states: readonly CheckState[]): CheckState {
	let worst: CheckState = "pass";
	for (const s of states) {
		if (STATE_RANK[s] > STATE_RANK[worst]) worst = s;
	}
	return worst;
}

function layerOf(
	key: Layer["key"],
	title: string,
	checks: Check[],
): Layer {
	return {
		key,
		title,
		state: worstState(checks.map((c) => c.state)),
		checks,
		properties: [],
	};
}

function buildHosts(i: PostureInputs): { rows: HostRow[]; note: string | null } {
	if (i.setup.status !== "ok") {
		return {
			rows: FALLBACK_HOSTS.map((id) => ({
				id,
				label: HOST_LABELS[id] ?? id,
				hook: "unknown" as const,
			})),
			note: `Hook wiring cannot be read. ${whyNot(i.setup, "Agent setup status")}`,
		};
	}
	const rows: HostRow[] = i.setup.data.adapters
		.filter((a) => a.id !== "generic" && a.status !== "skip")
		.map((a) => ({
			id: a.id,
			label: HOST_LABELS[a.id] ?? a.id,
			hook:
				a.status === "ok"
					? ("wired" as const)
					: a.detected
						? ("not_wired" as const)
						: ("not_installed" as const),
		}));
	return {
		rows,
		note: rows.length === 0 ? "No agent host was detected." : null,
	};
}

const TL_W = 300;
const TL_H = 64;

export function bandSummaryText(history: readonly HistoryPoint[]): string {
	const bands: readonly RiskBand[] = ["safe", "suspicious", "compromised"];
	const parts = bands
		.map((b) => ({ b, n: history.filter((h) => h.band === b).length }))
		.filter((p) => p.n > 0)
		.map((p) => `${String(p.n)} ${p.b}`);
	return `Last ${String(history.length)} ${plural(history.length, "verdict", "verdicts")}: ${parts.join(", ")}.`;
}

export function bandSummaryAria(history: readonly HistoryPoint[]): string {
	const n = (band: RiskBand) => history.filter((h) => h.band === band).length;
	return `Last ${String(history.length)} ${plural(history.length, "verdict", "verdicts")}: ${String(n("safe"))} safe, ${String(n("suspicious"))} suspicious, ${String(n("compromised"))} compromised.`;
}

export function buildTimeline(history: HistoryPoint[] | null): Timeline {
	const base = { width: TL_W, height: TL_H, points: "", marks: [], last: null };
	if (!history) {
		return {
			...base,
			empty: true,
			summary: "History is not available.",
			aria: "Verdict history is not available.",
		};
	}
	const last = history[history.length - 1];
	if (last === undefined) {
		return {
			...base,
			empty: true,
			summary: "No history yet",
			aria: "Verdict history: no history yet.",
		};
	}
	const scores = history.map((h) => h.score);
	const hi = Math.max(...scores);
	const top = Math.max(60, hi);
	const pad = 4;
	const y = (s: number) =>
		+(pad + (TL_H - pad * 2) * (1 - Math.max(0, s) / top)).toFixed(1);
	const x = (n: number) =>
		+(history.length === 1
			? TL_W / 2
			: pad + ((TL_W - pad * 2) * n) / (history.length - 1)
		).toFixed(1);
	const points = history
		.map((h, n) => `${String(x(n))},${String(y(h.score))}`)
		.join(" ");
	const summary = bandSummaryText(history);
	return {
		empty: false,
		summary,
		aria: bandSummaryAria(history),
		width: TL_W,
		height: TL_H,
		points,
		marks: [
			{ y: y(20), label: "20" },
			{ y: y(50), label: "50" },
		],
		last: { x: x(history.length - 1), y: y(last.score) },
	};
}

export function buildRing(
	counts: Record<CheckState, number>,
	radius = 40,
): Ring {
	const circumference = +(2 * Math.PI * radius).toFixed(3);
	const total = CHECK_STATES.reduce((n, s) => n + counts[s], 0);
	const aria = `Checks: ${CHECK_STATES.map((s) => `${String(counts[s])} ${STATE_LABEL[s].toLowerCase()}`).join(", ")}. ${String(total)} in total.`;
	const segments: RingSegment[] = [];
	let used = 0;
	if (total > 0) {
		for (const state of CHECK_STATES) {
			const count = counts[state];
			if (count === 0) continue;
			const length = +((count / total) * circumference).toFixed(3);
			segments.push({ state, count, length, offset: -used });
			used = +(used + length).toFixed(3);
		}
	}
	return { radius, circumference, total, aria, segments };
}

function buildHeadline(
	i: PostureInputs,
	checks: readonly Check[],
): { state: CheckState; text: string } {
	if (i.verdict.status !== "ok") {
		return { state: "unknown", text: "The STRIKE verdict is not available yet." };
	}
	const v = i.verdict.data;
	const flagged = v.checks.filter((c) => c.status === "flagged").length;
	if (v.band === "compromised") {
		return {
			state: "fail",
			text: `Something needs attention now: STRIKE flagged ${flagged > 0 ? `${String(flagged)} ${plural(flagged, "check", "checks")}` : "your environment"} as compromised.`,
		};
	}
	if (v.band === "suspicious") {
		return {
			state: "warn",
			text: "Something needs attention: STRIKE saw unusual activity in your environment.",
		};
	}
	const open = checks.filter((c) => c.state !== "pass").length;
	if (open === 0) {
		return {
			state: "pass",
			text: "No signs of compromise, and every defense check passed.",
		};
	}
	return {
		state: "warn",
		text: `No signs of compromise, but ${String(open)} defense ${plural(open, "check needs", "checks need")} attention.`,
	};
}

export function sectionTitle(state: CheckState): string {
	if (state === "pass") return "Why this agent setup is secure";
	if (state === "unknown") return "Defense stack: status not confirmed";
	return "Defense stack: what needs attention";
}

export function buildPosture(i: PostureInputs): PostureModel {
	const governance = governanceCheck(i);
	const runtime = runtimeCheck(i);
	const intel = intelCheck(i);
	const containment = containmentCheck(i);
	const access = accessCheck(i);
	const checks = [governance, runtime, intel, containment, access];
	const counts: Record<CheckState, number> = {
		pass: 0,
		warn: 0,
		fail: 0,
		unknown: 0,
	};
	for (const c of checks) counts[c.state]++;
	const layers: Layer[] = [
		layerOf("governance", "Agent governance", [governance]),
		layerOf("runtime", "Runtime checks and risk timeline", [runtime]),
		layerOf("defense", "Threat intel, containment, and access", [
			intel,
			containment,
			access,
		]),
		{
			key: "design",
			title: "Built-in design properties",
			state: "by_design",
			checks: [],
			properties: buildProperties(i),
		},
	];
	const hosts = buildHosts(i);
	const history = i.posture.status === "ok" ? i.posture.data.history : null;
	return {
		headline: buildHeadline(i, checks),
		counts,
		ring: buildRing(counts),
		layers,
		hosts: hosts.rows,
		hostsNote: hosts.note,
		timeline: buildTimeline(history),
	};
}

export function checkAria(c: Check): string {
	return `${c.title}: ${STATE_LABEL[c.state]}. ${c.reason}`;
}
