export const TERMINAL_HOME_ENDPOINT = "/api/terminal/home";
export const MAX_HOME_CARDS = 8;

const DAY_MS = 86_400_000;
const MINUTE_MS = 60_000;

export interface HomeSession {
	id: string;
	title: string;
	project: string;
	branch: string;
	agent: string;
	created: string;
	updated: string;
	toolCalls: number;
	tokens: number;
}

export interface HomeDay {
	date: string;
	sessions: number;
	tokens: number;
	lands: number;
}

export interface HomeTotals {
	sessions: number;
	tokens: number;
	lands: number;
	tokensAllTime: number;
}

export type SourceState = "ok" | "pending" | "unavailable";

export interface HomeSources {
	sessions: SourceState;
	tokens: SourceState;
	lands: SourceState;
	tokensAllTime: SourceState | null;
}

export interface TerminalHome {
	sessions: HomeSession[];
	days: HomeDay[];
	totals: HomeTotals;
	sources: HomeSources;
	sessionsSince: string;
	allTimeSince: string;
	generatedAt: string;
	stale: boolean;
}

export type HeatMetric = "sessions" | "tokens";

export interface HeatCell {
	date: string;
	value: number;
	level: 0 | 1 | 2 | 3 | 4;
}

export interface Trend {
	current: number;
	previous: number;
	deltaPct: number | null;
}

type CountKey = "sessions" | "tokens" | "lands";

function isRecord(v: unknown): v is Record<string, unknown> {
	return typeof v === "object" && v !== null && !Array.isArray(v);
}

function clampCount(v: unknown): number {
	return typeof v === "number" && Number.isFinite(v) && v > 0 ? Math.floor(v) : 0;
}

function textOf(v: unknown): string {
	return typeof v === "string" ? v : "";
}

function sourceStateOf(v: unknown): SourceState {
	if (v === "ok" || v === "pending") return v;
	return "unavailable";
}

function optionalSourceStateOf(v: unknown): SourceState | null {
	return v === undefined || v === null ? null : sourceStateOf(v);
}

function dateMs(s: string): number | null {
	const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(s);
	if (!m) return null;
	const [, y, mo, d] = m;
	const year = Number(y);
	const month = Number(mo) - 1;
	const day = Number(d);
	const ms = Date.UTC(year, month, day);
	const check = new Date(ms);
	if (check.getUTCFullYear() !== year || check.getUTCMonth() !== month || check.getUTCDate() !== day) {
		return null;
	}
	return ms;
}

function isoDateOf(ms: number): string {
	return new Date(ms).toISOString().slice(0, 10);
}

function parseSession(v: unknown): HomeSession | null {
	if (!isRecord(v)) return null;
	const id = textOf(v.id);
	if (id === "") return null;
	return {
		id,
		title: textOf(v.title),
		project: textOf(v.project),
		branch: textOf(v.branch),
		agent: textOf(v.agent),
		created: textOf(v.created),
		updated: textOf(v.updated),
		toolCalls: clampCount(v.toolCalls),
		tokens: clampCount(v.tokens),
	};
}

function parseDay(v: unknown): HomeDay | null {
	if (!isRecord(v)) return null;
	const date = textOf(v.date);
	if (dateMs(date) === null) return null;
	return {
		date,
		sessions: clampCount(v.sessions),
		tokens: clampCount(v.tokens),
		lands: clampCount(v.lands),
	};
}

export function parseTerminalHome(raw: unknown): TerminalHome | null {
	if (!isRecord(raw)) return null;
	if (!Array.isArray(raw.sessions) || !Array.isArray(raw.days)) return null;

	const sessions = raw.sessions
		.map(parseSession)
		.filter((s): s is HomeSession => s !== null)
		.slice(0, MAX_HOME_CARDS);
	const days = raw.days.map(parseDay).filter((d): d is HomeDay => d !== null);

	const totalsRaw = isRecord(raw.totals) ? raw.totals : {};
	const sourcesRaw = isRecord(raw.sources) ? raw.sources : {};

	return {
		sessions,
		days,
		totals: {
			sessions: clampCount(totalsRaw.sessions),
			tokens: clampCount(totalsRaw.tokens),
			lands: clampCount(totalsRaw.lands),
			tokensAllTime: clampCount(totalsRaw.tokensAllTime),
		},
		sources: {
			sessions: sourceStateOf(sourcesRaw.sessions),
			tokens: sourceStateOf(sourcesRaw.tokens),
			lands: sourceStateOf(sourcesRaw.lands),
			tokensAllTime: optionalSourceStateOf(sourcesRaw.tokensAllTime),
		},
		sessionsSince: dateMs(textOf(raw.sessionsSince)) === null ? "" : textOf(raw.sessionsSince),
		allTimeSince: dateMs(textOf(raw.allTimeSince)) === null ? "" : textOf(raw.allTimeSince),
		generatedAt: textOf(raw.generatedAt),
		stale: raw.stale === true,
	};
}

export function isBeforeCoverage(date: string, since: string): boolean {
	if (since === "" || dateMs(since) === null || dateMs(date) === null) return false;
	return date < since;
}

function sortedByDate(days: readonly HomeDay[]): HomeDay[] {
	return [...days].sort((a, b) => (a.date < b.date ? -1 : a.date > b.date ? 1 : 0));
}

function sumOf(days: readonly HomeDay[], key: CountKey): number {
	return days.reduce((sum, d) => sum + clampCount(d[key]), 0);
}

function quartileThresholds(sorted: readonly number[]): [number, number, number] {
	const last = sorted.length - 1;
	return [
		sorted[Math.floor(0.25 * last)],
		sorted[Math.floor(0.5 * last)],
		sorted[Math.floor(0.75 * last)],
	];
}

type Thresholds = [number, number, number];

interface YearData {
	values: Map<string, number>;
	minMs: number;
	maxMs: number;
}

function collectDayValues(days: readonly HomeDay[], metric: HeatMetric): YearData {
	const values = new Map<string, number>();
	let minMs = Infinity;
	let maxMs = -Infinity;
	for (const day of days) {
		const ms = dateMs(day.date);
		if (ms === null) continue;
		values.set(day.date, clampCount(day[metric]));
		minMs = Math.min(minMs, ms);
		maxMs = Math.max(maxMs, ms);
	}
	return { values, minMs, maxMs };
}

function levelThresholds(values: ReadonlyMap<string, number>): Thresholds {
	const nonZero = [...values.values()].filter(v => v > 0).sort((a, b) => a - b);
	return nonZero.length > 0 ? quartileThresholds(nonZero) : [0, 0, 0];
}

function levelOf(value: number, thresholds: Thresholds): 0 | 1 | 2 | 3 | 4 {
	if (value <= 0) return 0;
	if (value <= thresholds[0]) return 1;
	if (value <= thresholds[1]) return 2;
	if (value <= thresholds[2]) return 3;
	return 4;
}

function cellAt(ms: number, data: YearData, thresholds: Thresholds): HeatCell | null {
	if (ms < data.minMs || ms > data.maxMs) return null;
	const date = isoDateOf(ms);
	const value = data.values.get(date) ?? 0;
	return { date, value, level: levelOf(value, thresholds) };
}

export function buildYearGrid(
	days: readonly HomeDay[],
	metric: HeatMetric,
): (HeatCell | null)[][] {
	const data = collectDayValues(days, metric);
	if (data.values.size === 0) return [];

	const thresholds = levelThresholds(data.values);
	const startMs = data.minMs - new Date(data.minMs).getUTCDay() * DAY_MS;
	const endMs = data.maxMs + (6 - new Date(data.maxMs).getUTCDay()) * DAY_MS;
	const weeks = ((endMs - startMs) / DAY_MS + 1) / 7;

	const grid: (HeatCell | null)[][] = [];
	for (let w = 0; w < weeks; w++) {
		const column: (HeatCell | null)[] = [];
		for (let d = 0; d < 7; d++) {
			column.push(cellAt(startMs + (w * 7 + d) * DAY_MS, data, thresholds));
		}
		grid.push(column);
	}
	return grid;
}

export interface HeatSummary {
	counted: number;
	activeDays: number;
	total: number;
	average: number;
	busiest: { date: string; value: number } | null;
}

export function heatSummary(
	days: readonly HomeDay[],
	metric: HeatMetric,
	sessionsSince = "",
): HeatSummary {
	const counted = days.filter(
		d => dateMs(d.date) !== null && !(metric === "sessions" && isBeforeCoverage(d.date, sessionsSince)),
	);
	let total = 0;
	let activeDays = 0;
	let busiest: { date: string; value: number } | null = null;
	for (const day of counted) {
		const value = clampCount(day[metric]);
		total += value;
		if (value > 0) activeDays += 1;
		if (value > 0 && (busiest === null || value > busiest.value)) busiest = { date: day.date, value };
	}
	const average = counted.length === 0 ? 0 : Math.round(total / counted.length);
	return { counted: counted.length, activeDays, total, average, busiest };
}

export function trend(days: readonly HomeDay[], key: CountKey, window = 30): Trend {
	const size = Number.isFinite(window) ? Math.max(0, Math.floor(window)) : 0;
	const sorted = sortedByDate(days);
	const n = sorted.length;
	const current = sumOf(sorted.slice(Math.max(0, n - size)), key);
	const previous = sumOf(sorted.slice(Math.max(0, n - 2 * size), Math.max(0, n - size)), key);
	if (previous === 0) return { current, previous, deltaPct: null };
	const pct = Math.round(((current - previous) / previous) * 100);
	return { current, previous, deltaPct: pct === 0 ? 0 : pct };
}

export function sparkline(days: readonly HomeDay[], key: CountKey, buckets = 12): number[] {
	const count = Number.isFinite(buckets) ? Math.max(0, Math.floor(buckets)) : 0;
	if (count === 0) return [];
	const span = count * 7;
	const sorted = sortedByDate(days);
	const recent = sorted.slice(Math.max(0, sorted.length - span));
	const values = [
		...new Array<number>(span - recent.length).fill(0),
		...recent.map(d => clampCount(d[key])),
	];
	const out: number[] = [];
	for (let b = 0; b < count; b++) {
		out.push(values.slice(b * 7, b * 7 + 7).reduce((sum, v) => sum + v, 0));
	}
	return out;
}

export function formatDuration(createdIso: string, nowMs: number): string {
	const created = Date.parse(createdIso);
	const diff = nowMs - created;
	if (!Number.isFinite(diff)) return "—";
	const minutes = Math.floor(Math.max(0, diff) / MINUTE_MS);
	if (minutes < 1) return "<1m";
	if (minutes < 60) return `${minutes}m`;
	const hours = Math.floor(minutes / 60);
	const remMinutes = minutes % 60;
	if (hours < 24) return remMinutes === 0 ? `${hours}h` : `${hours}h ${remMinutes}m`;
	const days = Math.floor(hours / 24);
	const remHours = hours % 24;
	return remHours === 0 ? `${days}d` : `${days}d ${remHours}h`;
}

export function formatTokens(n: number): string {
	const v = clampCount(n);
	if (v < 1000) return String(v);
	if (v < 999_950) return `${(v / 1_000).toFixed(1)}K`;
	if (v < 999_950_000) return `${(v / 1_000_000).toFixed(1)}M`;
	return `${(v / 1_000_000_000).toFixed(1)}B`;
}

export const COMPACT_COUNT_FROM = 100_000;

export function formatCompactCount(n: number): string {
	const v = clampCount(n);
	if (v < COMPACT_COUNT_FROM) return v.toLocaleString("en-US");
	if (v < 999_500) return `${Math.round(v / 1_000)}K`;
	if (v < 999_950_000) return `${(v / 1_000_000).toFixed(1)}M`;
	return `${(v / 1_000_000_000).toFixed(1)}B`;
}

const ACTIVE_WINDOW_MS = 5 * MINUTE_MS;
const DEFAULT_TITLE = "terminal";

export type SessionStatus = "active" | "idle";

export function sessionStatus(updatedIso: string, nowMs: number): SessionStatus {
	const diff = nowMs - Date.parse(updatedIso);
	if (!Number.isFinite(diff)) return "idle";
	return diff <= ACTIVE_WINDOW_MS ? "active" : "idle";
}

export function formatRelative(iso: string, nowMs: number): string {
	const diff = nowMs - Date.parse(iso);
	if (!Number.isFinite(diff)) return "—";
	const minutes = Math.floor(Math.max(0, diff) / MINUTE_MS);
	if (minutes < 1) return "just now";
	if (minutes < 60) return `${minutes}m ago`;
	const hours = Math.floor(minutes / 60);
	if (hours < 24) return `${hours}h ago`;
	return `${Math.floor(hours / 24)}d ago`;
}

export function tokenShare(tokens: number, maxTokens: number): number {
	const max = clampCount(maxTokens);
	if (max === 0) return 0;
	return Math.min(1, clampCount(tokens) / max);
}

export function sessionSubtitle(session: Pick<HomeSession, "project" | "branch">): string {
	return [session.project, session.branch].filter(part => part !== "").join(" · ");
}

export function sessionTitle(
	session: Pick<HomeSession, "id" | "title" | "project" | "branch">,
	agentLabel: string,
): string {
	const title = session.title.trim();
	if (title !== "" && title.toLowerCase() !== DEFAULT_TITLE) return title;
	const subtitle = sessionSubtitle(session);
	if (subtitle !== "") return subtitle;
	if (agentLabel !== "") return `${agentLabel} session`;
	return session.id;
}

const SHORT_MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

export function formatSince(iso: string): string {
	if (dateMs(iso) === null) return "";
	return `${SHORT_MONTHS[Number(iso.slice(5, 7)) - 1] ?? ""} ${iso.slice(0, 4)}`;
}

export function periodNoun(days: readonly HomeDay[]): string {
	if (days.length >= 360) return "last 12 months";
	return `last ${days.length} days`;
}

export function periodCaption(days: readonly HomeDay[]): string {
	if (days.length === 0) return "No data";
	if (days.length >= 360) return "Last 12 months";
	return `Last ${days.length} days`;
}

const AGENT_CATALOG_IDS: ReadonlyMap<string, string> = new Map([
	["claude", "claude-code"],
	["claude-code", "claude-code"],
	["claude_code", "claude-code"],
	["codex", "codex"],
	["antigravity", "antigravity"],
	["grok", "grok"],
	["opencode", "opencode"],
	["gemini", "gemini"],
	["gemini-cli", "gemini"],
	["aider", "aider"],
	["pi", "pi"],
	["cursor", "cursor"],
	["cursor-agent", "cursor"],
]);

export function agentCatalogId(agent: string): string {
	return AGENT_CATALOG_IDS.get(agent.toLowerCase()) ?? "generic";
}
