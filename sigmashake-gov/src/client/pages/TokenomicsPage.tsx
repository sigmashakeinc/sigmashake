import { useCallback, useEffect, useRef, useState } from "react";
import { TokenomicsEnforcementCard } from "../components/TokenomicsEnforcementCard";
import { SpotlightCard } from "../components/bits";
import { Alert } from "../components/ui/alert";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { SegmentedControl } from "../components/ui/SegmentedControl";
import { Card, CardContent, CardHeader } from "../components/ui/card";
import { CodeBlock } from "../components/ui/code-block";
import { FieldError, Input, Label } from "../components/ui/field";
import { Eyebrow, SectionHeader } from "../components/ui/section-header";
import {
	Table,
	TableBody,
	TableCell,
	TableHead,
	TableHeader,
	TableRow,
} from "../components/ui/table";
import { ProgressBar } from "../components/ui/metrics";
import { TONE_FILL_CLASS, type MetricTone } from "../components/ui/tone";
import { cn } from "../lib/utils";

import { useFetch } from "../hooks/useFetch";
import {
	MIN_DEBOUNCE_MS,
	SLOW_REFETCH_GAP_MS,
	useLiveRefetch,
} from "../hooks/useLiveRefetch";
import { csrfHeaders } from "../lib/csrf";
import { roleLimit, useRoleDisabled } from "../lib/whoami";

export interface Sum {
	requests: number;
	inputTokens: number;
	outputTokens: number;
	cacheReadTokens: number;
	cacheWrite5mTokens: number;
	cacheWrite1hTokens: number;
	totalTokens: number;
	costUSD: number;
	unpricedTokens: number;
}

export type IndexState = "idle" | "indexing" | "ready" | "error";
export type ModelFamily = "opus" | "sonnet" | "haiku" | "other";

export interface IndexStatus {
	state: IndexState;
	filesDone: number;
	filesTotal: number;
	bytesDone: number;
	bytesTotal: number;
	parseErrors: number;
	lastIndexedAt: number;
	error?: string;
}

export interface ModelRow extends Sum {
	model: string;
	family: ModelFamily;
	priced: boolean;
	verified: boolean;
}
export interface HarnessRow extends Sum {
	harness: string;
}
export interface RoleRow extends Sum {
	role: string;
}
export interface DayRow extends Sum {
	day: string;
}
export interface SessionRow extends Sum {
	sessionId: string;
	harness: string;
	project: string;
	firstAt: number | string;
	lastAt: number | string;
	models: string[];
	peakContext: number;
}

export interface Target {
	opus: number;
	sonnet: number;
	haiku: number;
}
export interface Shares extends Target {
	other: number;
}
export interface Recommendation {
	id: string;
	severity: "info" | "warn";
	title: string;
	detail: string;
}

export interface UsageResponse {
	window: { days: number; start: string; end: string };
	index: IndexStatus;
	totals: Sum;
	byModel: ModelRow[];
	byHarness: HarnessRow[];
	byRole: RoleRow[];
	byDay: DayRow[];
	topSessions: SessionRow[];
	routing: { shares: Shares; target: Target };
	recommendations: Recommendation[];
	pricing: { asOf: string; sourceURL: string };
}

export type ToolCategory = "required" | "recommended" | "optional" | "monorepo";
export type ToolStatus = "installed" | "missing" | "offpath" | "unknown";
export type OsKey = "linux" | "darwin" | "windows";

export interface ToolRow {
	id: string;
	name: string;
	category: ToolCategory;
	status: ToolStatus;
	detail: string;
	why: string;
	commands: Record<OsKey, string>;
	runnable: boolean;
	docsURL: string;
}

export interface RunResult {
	ok: boolean;
	output: string;
	error?: string;
}

export const USAGE_URL = "/api/json/tokenomics/usage";
export const TARGET_URL = "/api/json/tokenomics/target";
export const TOOLS_URL = "/api/json/tokenomics/tools";
export const WINDOW_CHOICES: readonly number[] = [1, 7, 30];
export const POLL_INDEXING_MS = 5_000;
export const POLL_IDLE_MS = 60_000;
export const PEAK_CONTEXT_FLAG = 300_000;

export const EMPTY_MESSAGE =
	"No transcripts found yet. ssg reads ~/.claude/projects and ~/.codex/sessions. Run an agent session, then come back.";

type Obj = Record<string, unknown>;

function isObj(v: unknown): v is Obj {
	return typeof v === "object" && v !== null && !Array.isArray(v);
}
function asNum(v: unknown): number | undefined {
	return typeof v === "number" && Number.isFinite(v) ? v : undefined;
}
function asStr(v: unknown): string | undefined {
	return typeof v === "string" ? v : undefined;
}
function asTime(v: unknown): number | string | undefined {
	return asNum(v) ?? asStr(v);
}
function asBool(v: unknown): boolean | undefined {
	return typeof v === "boolean" ? v : undefined;
}
function asStrArray(v: unknown): string[] | undefined {
	if (!Array.isArray(v)) return undefined;
	const out: string[] = [];
	for (const item of v) {
		if (typeof item !== "string") return undefined;
		out.push(item);
	}
	return out;
}
function oneOf<T extends string>(v: unknown, allowed: readonly T[]): T | undefined {
	return typeof v === "string" && (allowed as readonly string[]).includes(v)
		? (v as T)
		: undefined;
}
function parseArray<T>(v: unknown, row: (r: unknown) => T | undefined): T[] | undefined {
	if (!Array.isArray(v)) return undefined;
	const out: T[] = [];
	for (const item of v) {
		const parsed = row(item);
		if (parsed === undefined) return undefined;
		out.push(parsed);
	}
	return out;
}

function pickNumbers<K extends string>(raw: Obj, keys: readonly K[]): Record<K, number> | undefined {
	const out = {} as Record<K, number>;
	for (const key of keys) {
		const v = asNum(raw[key]);
		if (v === undefined) return undefined;
		out[key] = v;
	}
	return out;
}
function pickStrings<K extends string>(raw: Obj, keys: readonly K[]): Record<K, string> | undefined {
	const out = {} as Record<K, string>;
	for (const key of keys) {
		const v = asStr(raw[key]);
		if (v === undefined) return undefined;
		out[key] = v;
	}
	return out;
}

const SUM_KEYS = [
	"requests",
	"inputTokens",
	"outputTokens",
	"cacheReadTokens",
	"cacheWrite5mTokens",
	"cacheWrite1hTokens",
	"totalTokens",
	"costUSD",
	"unpricedTokens",
] as const;

export function parseSum(raw: unknown): Sum | undefined {
	if (!isObj(raw)) return undefined;
	return pickNumbers(raw, SUM_KEYS);
}

const FAMILIES = ["opus", "sonnet", "haiku", "other"] as const;
const INDEX_STATES = ["idle", "indexing", "ready", "error"] as const;

const INDEX_NUMBER_KEYS = [
	"filesDone",
	"filesTotal",
	"bytesDone",
	"bytesTotal",
	"parseErrors",
	"lastIndexedAt",
] as const;

function parseIndex(raw: unknown): IndexStatus | undefined {
	if (!isObj(raw)) return undefined;
	const state = oneOf(raw.state, INDEX_STATES);
	const numbers = pickNumbers(raw, INDEX_NUMBER_KEYS);
	if (state === undefined || numbers === undefined) return undefined;
	const out: IndexStatus = { state, ...numbers };
	const error = asStr(raw.error);
	if (error !== undefined && error !== "") out.error = error;
	return out;
}

function withSum<K>(raw: unknown, extra: (r: Obj) => K | undefined): (K & Sum) | undefined {
	const sum = parseSum(raw);
	if (sum === undefined || !isObj(raw)) return undefined;
	const e = extra(raw);
	return e === undefined ? undefined : { ...e, ...sum };
}

function parseModel(raw: unknown) {
	return withSum(raw, (r) => {
		const model = asStr(r.model);
		const family = oneOf(r.family, FAMILIES);
		const priced = asBool(r.priced);
		const verified = asBool(r.verified);
		if (model === undefined || family === undefined || priced === undefined || verified === undefined) {
			return undefined;
		}
		return { model, family, priced, verified };
	});
}
function parseHarness(raw: unknown) {
	return withSum(raw, (r) => {
		const harness = asStr(r.harness);
		return harness === undefined ? undefined : { harness };
	});
}
function parseRole(raw: unknown) {
	return withSum(raw, (r) => {
		const role = asStr(r.role);
		return role === undefined ? undefined : { role };
	});
}
function parseDay(raw: unknown) {
	return withSum(raw, (r) => {
		const day = asStr(r.day);
		return day === undefined ? undefined : { day };
	});
}
function parseSession(raw: unknown) {
	return withSum(raw, (r) => {
		const sessionId = asStr(r.sessionId);
		const harness = asStr(r.harness);
		const project = asStr(r.project);
		const firstAt = asTime(r.firstAt);
		const lastAt = asTime(r.lastAt);
		const models = asStrArray(r.models);
		const peakContext = asNum(r.peakContext);
		if (
			sessionId === undefined ||
			harness === undefined ||
			project === undefined ||
			firstAt === undefined ||
			lastAt === undefined ||
			models === undefined ||
			peakContext === undefined
		) {
			return undefined;
		}
		return { sessionId, harness, project, firstAt, lastAt, models, peakContext };
	});
}

export function parseTarget(raw: unknown): Target | undefined {
	if (!isObj(raw)) return undefined;
	return pickNumbers(raw, ["opus", "sonnet", "haiku"] as const);
}

function parseShares(raw: unknown): Shares | undefined {
	const t = parseTarget(raw);
	if (t === undefined || !isObj(raw)) return undefined;
	const other = asNum(raw.other);
	return other === undefined ? undefined : { ...t, other };
}

function parseRecommendation(raw: unknown): Recommendation | undefined {
	if (!isObj(raw)) return undefined;
	const id = asStr(raw.id);
	const severity = oneOf(raw.severity, ["info", "warn"] as const);
	const title = asStr(raw.title);
	const detail = asStr(raw.detail);
	if (id === undefined || severity === undefined || title === undefined || detail === undefined) {
		return undefined;
	}
	return { id, severity, title, detail };
}

function parseWindow(w: unknown): UsageResponse["window"] | undefined {
	if (!isObj(w)) return undefined;
	const days = asNum(w.days);
	const start = asStr(w.start);
	const end = asStr(w.end);
	if (days === undefined || start === undefined || end === undefined) return undefined;
	return { days, start, end };
}

function parseRouting(routing: unknown): UsageResponse["routing"] | undefined {
	if (!isObj(routing)) return undefined;
	const shares = parseShares(routing.shares);
	const target = parseTarget(routing.target);
	if (shares === undefined || target === undefined) return undefined;
	return { shares, target };
}

function parsePricing(pricing: unknown): UsageResponse["pricing"] | undefined {
	if (!isObj(pricing)) return undefined;
	const asOf = asStr(pricing.asOf);
	const sourceURL = asStr(pricing.sourceURL);
	if (asOf === undefined || sourceURL === undefined) return undefined;
	return { asOf, sourceURL };
}

interface UsageLists {
	byModel: ModelRow[];
	byHarness: HarnessRow[];
	byRole: RoleRow[];
	byDay: DayRow[];
	topSessions: SessionRow[];
	recommendations: Recommendation[];
}

function parseUsageLists(raw: Obj): UsageLists | undefined {
	const byModel = parseArray(raw.byModel, parseModel);
	const byHarness = parseArray(raw.byHarness, parseHarness);
	const byRole = parseArray(raw.byRole, parseRole);
	const byDay = parseArray(raw.byDay, parseDay);
	const topSessions = parseArray(raw.topSessions, parseSession);
	const recommendations = parseArray(raw.recommendations, parseRecommendation);
	if (
		byModel === undefined ||
		byHarness === undefined ||
		byRole === undefined ||
		byDay === undefined ||
		topSessions === undefined ||
		recommendations === undefined
	) {
		return undefined;
	}
	return { byModel, byHarness, byRole, byDay, topSessions, recommendations };
}

export function parseUsageResponse(raw: unknown): UsageResponse | null {
	if (!isObj(raw)) return null;
	const win = parseWindow(raw.window);
	const index = parseIndex(raw.index);
	const totals = parseSum(raw.totals);
	const lists = parseUsageLists(raw);
	const routing = parseRouting(raw.routing);
	const pricing = parsePricing(raw.pricing);
	if (
		win === undefined ||
		index === undefined ||
		totals === undefined ||
		lists === undefined ||
		routing === undefined ||
		pricing === undefined
	) {
		return null;
	}
	return { window: win, index, totals, ...lists, routing, pricing };
}

const CATEGORIES = ["required", "recommended", "optional", "monorepo"] as const;
const TOOL_STATUSES = ["installed", "missing", "offpath", "unknown"] as const;

function parseToolCommands(c: unknown): ToolRow["commands"] | undefined {
	if (!isObj(c)) return undefined;
	return pickStrings(c, ["linux", "darwin", "windows"] as const);
}

function parseTool(raw: unknown): ToolRow | undefined {
	if (!isObj(raw)) return undefined;
	const text = pickStrings(raw, ["id", "name", "detail", "why", "docsURL"] as const);
	const category = oneOf(raw.category, CATEGORIES);
	const status = oneOf(raw.status, TOOL_STATUSES);
	const runnable = asBool(raw.runnable);
	const commands = parseToolCommands(raw.commands);
	if (
		text === undefined ||
		category === undefined ||
		status === undefined ||
		runnable === undefined ||
		commands === undefined
	) {
		return undefined;
	}
	return {
		id: text.id,
		name: text.name,
		category,
		status,
		detail: text.detail,
		why: text.why,
		commands,
		runnable,
		docsURL: text.docsURL,
	};
}

export function parseToolsResponse(raw: unknown): ToolRow[] | null {
	if (!isObj(raw)) return null;
	return parseArray(raw.tools, parseTool) ?? null;
}

export function parseRunResult(raw: unknown): RunResult | null {
	if (!isObj(raw)) return null;
	const ok = asBool(raw.ok);
	if (ok === undefined) return null;
	const out: RunResult = { ok, output: asStr(raw.output) ?? "" };
	const error = asStr(raw.error);
	if (error !== undefined) out.error = error;
	return out;
}

export type RemoteState<T> =
	| { kind: "loading" }
	| { kind: "error"; message: string }
	| { kind: "ready"; data: T };

export function deriveRemote<T>(
	raw: unknown,
	loading: boolean,
	error: string | null,
	parse: (r: unknown) => T | null,
): RemoteState<T> {
	if (raw !== null && raw !== undefined) {
		const data = parse(raw);
		if (data === null) {
			return { kind: "error", message: "The daemon returned an unexpected response." };
		}
		return { kind: "ready", data };
	}
	if (error) return { kind: "error", message: `Could not load: ${error}` };
	return loading
		? { kind: "loading" }
		: { kind: "error", message: "No response from the daemon." };
}

export function fmtUsd(n: number): string {
	if (n > 0 && n < 0.01) return "<$0.01";
	return `$${n.toLocaleString("en-US", { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`;
}

export function fmtTokens(n: number): string {
	const abs = Math.abs(n);
	if (abs >= 1_000_000_000) return `${(n / 1_000_000_000).toFixed(2)}B`;
	if (abs >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`;
	if (abs >= 1_000) return `${(n / 1_000).toFixed(1)}k`;
	return String(Math.round(n));
}

export function fmtPct(n: number): string {
	return `${n.toFixed(1)}%`;
}

export function fmtBytes(n: number): string {
	if (n >= 1_073_741_824) return `${(n / 1_073_741_824).toFixed(1)} GB`;
	if (n >= 1_048_576) return `${(n / 1_048_576).toFixed(1)} MB`;
	if (n >= 1024) return `${(n / 1024).toFixed(1)} KB`;
	return `${n} B`;
}

export function fmtUnix(sec: number): string {
	if (sec <= 0) return "never";
	return `${new Date(sec * 1000).toISOString().slice(0, 16).replace("T", " ")} UTC`;
}

export function cacheReadShare(s: Sum): number {
	const inputClass =
		s.inputTokens + s.cacheReadTokens + s.cacheWrite5mTokens + s.cacheWrite1hTokens;
	return inputClass > 0 ? (s.cacheReadTokens / inputClass) * 100 : 0;
}

export function isCostEstimated(models: readonly ModelRow[]): boolean {
	return models.some((m) => m.priced && !m.verified && m.requests > 0);
}

export function detectOs(userAgent: string): OsKey {
	if (/windows/i.test(userAgent)) return "windows";
	if (/mac|darwin/i.test(userAgent)) return "darwin";
	return "linux";
}

export function validateTarget(t: Target): string | null {
	for (const [name, v] of [
		["Opus", t.opus],
		["Sonnet", t.sonnet],
		["Haiku", t.haiku],
	] as const) {
		if (!Number.isInteger(v) || v < 0 || v > 100) {
			return `${name} must be a whole number from 0 to 100.`;
		}
	}
	const sum = t.opus + t.sonnet + t.haiku;
	return sum === 100 ? null : `The three values must add up to 100 (now ${sum}).`;
}

export function parseIntInput(text: string): number {
	return /^\d{1,3}$/.test(text.trim()) ? Number(text.trim()) : Number.NaN;
}

type FetchFn = typeof fetch;

async function errorFromResponse(res: Response): Promise<string> {
	try {
		const body: unknown = await res.json();
		if (isObj(body)) {
			const msg = asStr(body.error) ?? asStr(body.message);
			if (msg !== undefined && msg !== "") return msg;
		}
	} catch {
	}
	return `The daemon rejected the request (HTTP ${res.status}).`;
}

export async function saveTarget(
	t: Target,
	fetchFn: FetchFn = fetch,
): Promise<string | null> {
	try {
		const res = await fetchFn(TARGET_URL, {
			method: "PUT",
			headers: { "Content-Type": "application/json", ...csrfHeaders() },
			body: JSON.stringify(t),
		});
		return res.ok ? null : await errorFromResponse(res);
	} catch {
		return "Could not reach the daemon.";
	}
}

export async function runTool(id: string, fetchFn: FetchFn = fetch): Promise<RunResult> {
	try {
		const res = await fetchFn(`${TOOLS_URL}/${encodeURIComponent(id)}/run`, {
			method: "POST",
			headers: { "Content-Type": "application/json", ...csrfHeaders() },
			body: "{}",
		});
		let body: unknown = null;
		try {
			body = await res.json();
		} catch {
			body = null;
		}
		const parsed = parseRunResult(body);
		if (parsed === null) {
			return { ok: false, output: "", error: `The daemon returned an unexpected response (HTTP ${res.status}).` };
		}
		if (!res.ok && !parsed.ok && parsed.error === undefined && parsed.output === "") {
			parsed.error = `Run failed (HTTP ${res.status}).`;
		}
		return parsed;
	} catch {
		return { ok: false, output: "", error: "Could not reach the daemon." };
	}
}

export interface ClipboardLike {
	writeText(text: string): Promise<void>;
}

export async function copyText(
	text: string,
	clipboard: ClipboardLike | undefined = typeof navigator === "undefined"
		? undefined
		: navigator.clipboard,
): Promise<boolean> {
	if (clipboard !== undefined) {
		try {
			await clipboard.writeText(text);
			return true;
		} catch {
		}
	}
	if (typeof document === "undefined") return false;
	const area = document.createElement("textarea");
	area.value = text;
	area.setAttribute("readonly", "");
	area.setAttribute("aria-hidden", "true");
	area.style.position = "fixed";
	area.style.opacity = "0";
	document.body.appendChild(area);
	try {
		area.select();
		return document.execCommand("copy");
	} catch {
		return false;
	} finally {
		document.body.removeChild(area);
	}
}

const MUTED = "text-xs text-[var(--ds-text-muted)]";
const NUM = "text-right tabular-nums";
const ROW_TH = "h-11 px-2 text-left align-middle text-sm font-normal";
const WRAP_ROW = "flex flex-wrap items-center gap-2";


function Section({
	title,
	children,
	label,
}: {
	title: string;
	children: React.ReactNode;
	label?: string;
}) {
	return (
		<Card>
			<CardHeader>
									<Eyebrow as="h2" id={label}>
						{title}
					</Eyebrow>
			</CardHeader>
			<CardContent>{children}</CardContent>
		</Card>
	);
}

function Notice({
	kind,
	children,
}: {
	kind: "info" | "error";
	children: React.ReactNode;
}) {
	const tone = kind === "error" ? "critical" : "info";
	return <Alert tone={tone} role={kind === "error" ? "alert" : "status"}>{children}</Alert>;
}

export function IndexStatusView({ index }: { index: IndexStatus }) {
	const pct =
		index.filesTotal > 0 ? Math.min(100, (index.filesDone / index.filesTotal) * 100) : 0;
	return (
		<Section title="Index status">
			<div className={cn(WRAP_ROW, "gap-3")} aria-live="polite">
				<Badge
					variant={
						index.state === "error"
							? "error"
							: index.state === "indexing"
								? "info"
								: "success"
					}
				>
					{index.state}
				</Badge>
				{index.state === "indexing" ? (
					<>
						<progress
								className="accent-[var(--ds-color-primary)]"
								value={index.filesDone}
							max={Math.max(1, index.filesTotal)}
							aria-label="Indexing progress"
						/>
						<span className={MUTED}>
							{index.filesDone} of {index.filesTotal} files ({fmtPct(pct)}),{" "}
							{fmtBytes(index.bytesDone)} of {fmtBytes(index.bytesTotal)}
						</span>
					</>
				) : null}
				<span className={MUTED}>
					Last indexed: {fmtUnix(index.lastIndexedAt)}
				</span>
				{index.parseErrors > 0 ? (
					<span className={MUTED}>
						{index.parseErrors} unreadable lines skipped
					</span>
				) : null}
			</div>
			{index.error ? <Notice kind="error">{index.error}</Notice> : null}
		</Section>
	);
}

export function WindowSwitch({
	days,
	onChange,
}: {
	days: number;
	onChange: (d: number) => void;
}) {
	return (
		<SegmentedControl
			className="mb-2"
			aria-label="Time window"
			value={String(days)}
			onChange={(v) => onChange(Number(v))}
			items={WINDOW_CHOICES.map((d) => ({
				value: String(d),
				label: d === 1 ? "1 day" : `${d} days`,
			}))}
		/>
	);
}

function Kpi({ label, value, note }: { label: string; value: string; note?: string }) {
	return (
		<SpotlightCard bare>
			<Card className="p-3">
				<div className={MUTED}>{label}</div>
				<div className="text-[22px] tabular-nums text-[var(--ds-text-primary)]">{value}</div>
				{note ? <div className={MUTED}>{note}</div> : null}
			</Card>
		</SpotlightCard>
	);
}

export function KpiTiles({ data }: { data: UsageResponse }) {
	const est = isCostEstimated(data.byModel);
	const costNote = est
		? "Includes models with unverified pricing."
		: data.totals.unpricedTokens > 0
			? `${fmtTokens(data.totals.unpricedTokens)} unpriced tokens not counted`
			: undefined;
	return (
		<div
			className="grid grid-cols-[repeat(auto-fit,minmax(180px,1fr))] gap-3"
			role="group"
			aria-label="Key figures"
		>
			<Kpi
				label="Total cost"
				value={`${fmtUsd(data.totals.costUSD)}${est ? " est." : ""}`}
				{...(costNote !== undefined ? { note: costNote } : {})}
			/>
			<Kpi label="Total tokens" value={fmtTokens(data.totals.totalTokens)} />
			<Kpi label="Cache-read share" value={fmtPct(cacheReadShare(data.totals))} note="of input-class tokens" />
			<Kpi label="Opus cost share" value={fmtPct(data.routing.shares.opus)} note="of priced cost" />
		</div>
	);
}

const SEGMENTS: ReadonlyArray<{ key: keyof Shares; label: string; tone: MetricTone }> = [
	{ key: "opus", label: "Opus", tone: "amber" },
	{ key: "sonnet", label: "Sonnet", tone: "blue" },
	{ key: "haiku", label: "Haiku", tone: "green" },
	{ key: "other", label: "Other", tone: "gray" },
];

export function RoutingBar({ shares, target }: { shares: Shares; target: Target }) {
	const marks = [target.opus, target.opus + target.sonnet];
	return (
		<div>
			<div
				className="relative flex h-5 rounded-sm bg-[var(--ds-bg-subtle)] border border-[var(--ds-border-subtle)]"
				role="img"
				aria-label={`Cost share: ${SEGMENTS.map((s) => `${s.label} ${fmtPct(shares[s.key])}`).join(", ")}. Target: Opus ${target.opus}, Sonnet ${target.sonnet}, Haiku ${target.haiku}.`}
			>
				{SEGMENTS.map((s) => (
					<span
						key={s.key}
						className={cn("block h-full", TONE_FILL_CLASS[s.tone])}
						style={{ width: `${Math.max(0, shares[s.key])}%` }}
						title={`${s.label} ${fmtPct(shares[s.key])}`}
					/>
				))}
				{marks.map((m, i) => (
					<span
						key={i === 0 ? "t-opus" : "t-sonnet"}
						className="absolute -top-1 -bottom-1 w-0.5 bg-[var(--ds-text-primary)]"
						style={{ left: `${m}%` }}
						title={i === 0 ? `Target: Opus up to ${m}%` : `Target: Sonnet up to ${m}%`}
					/>
				))}
			</div>
			<ul className="m-0 my-2 flex list-none flex-wrap gap-3 p-0 text-xs text-[var(--ds-text-primary)]">
				{SEGMENTS.map((s) => (
					<li key={s.key}>
						<span
							className={cn("mr-1 inline-block size-2.5 rounded-sm", TONE_FILL_CLASS[s.tone])}
							aria-hidden="true"
						/>
						{s.label} {fmtPct(shares[s.key])}
						{s.key !== "other" ? ` (target ${target[s.key]}%)` : ""}
					</li>
				))}
			</ul>
		</div>
	);
}

export function TargetEditor({
	target,
	onSave,
}: {
	target: Target;
	onSave: (t: Target) => Promise<string | null>;
}) {
	const [text, setText] = useState({
		opus: String(target.opus),
		sonnet: String(target.sonnet),
		haiku: String(target.haiku),
	});
	const [error, setError] = useState<string | null>(null);
	const [saved, setSaved] = useState(false);
	const [busy, setBusy] = useState(false);
	const field = (key: keyof Target, label: string) => (
				<div className="flex flex-col gap-0.5">
			<Label className="mb-0 text-xs font-normal" htmlFor={`tokenomics-target-${key}`}>
				{label} %
			</Label>
			<Input
				id={`tokenomics-target-${key}`}
				className="w-20"
				controlSize="sm"
				type="number"
				inputMode="numeric"
				min={0}
				max={100}
				value={text[key]}
				onChange={(e) => {
					setSaved(false);
					setText({ ...text, [key]: e.target.value });
								}}
			/>
		</div>
	);
	const submit = async () => {
		const next: Target = {
			opus: parseIntInput(text.opus),
			sonnet: parseIntInput(text.sonnet),
			haiku: parseIntInput(text.haiku),
		};
		const problem = validateTarget(next);
		if (problem !== null) {
			setError(problem);
			setSaved(false);
			return;
		}
		setBusy(true);
		const failure = await onSave(next);
		setBusy(false);
		setError(failure);
		setSaved(failure === null);
	};
	return (
		<form
			className="flex flex-wrap items-end gap-3"
			onSubmit={(e) => {
				e.preventDefault();
				void submit();
			}}
		>
			{field("opus", "Opus")}
			{field("sonnet", "Sonnet")}
			{field("haiku", "Haiku")}
			<Button type="submit" size="sm" disabled={busy}>
				Save target
			</Button>
			<span aria-live="polite" className="text-xs text-[var(--ds-text-primary)]">
				{error !== null ? (
					<FieldError className="m-0 text-xs">{error}</FieldError>
				) : saved ? (
					"Target saved."
				) : (
					""
				)}
			</span>
		</form>
	);
}

function SumCells({ s, unpriced }: { s: Sum; unpriced?: boolean }) {
	return (
		<>
			<TableCell className={NUM}>{s.requests.toLocaleString("en-US")}</TableCell>
			<TableCell className={NUM}>{fmtTokens(s.inputTokens)}</TableCell>
			<TableCell className={NUM}>{fmtTokens(s.outputTokens)}</TableCell>
			<TableCell className={NUM}>{fmtTokens(s.cacheReadTokens)}</TableCell>
			<TableCell className={NUM}>{fmtTokens(s.totalTokens)}</TableCell>
			<TableCell className={NUM}>
				{unpriced ? (
					<em>unpriced</em>
				) : (
					<>
						{fmtUsd(s.costUSD)}
						{s.unpricedTokens > 0 ? (
							<span className={MUTED}> + {fmtTokens(s.unpricedTokens)} unpriced</span>
						) : null}
					</>
				)}
			</TableCell>
		</>
	);
}

function SumHead({ first }: { first: string }) {
	return (
		<TableRow>
			<TableHead scope="col">{first}</TableHead>
			<TableHead scope="col" className="text-right">Requests</TableHead>
			<TableHead scope="col" className="text-right">Input</TableHead>
			<TableHead scope="col" className="text-right">Output</TableHead>
			<TableHead scope="col" className="text-right">Cache read</TableHead>
			<TableHead scope="col" className="text-right">Total</TableHead>
			<TableHead scope="col" className="text-right">Cost</TableHead>
		</TableRow>
	);
}

function SumTable<T extends Sum>({
	caption,
	first,
	rows,
	keyOf,
	nameOf,
	unpricedOf,
}: {
	caption: string;
	first: string;
	rows: readonly T[];
	keyOf: (r: T) => string;
	nameOf: (r: T) => React.ReactNode;
	unpricedOf?: (r: T) => boolean;
}) {
	return (
		<Table className="caption-top">
			<caption className="py-1 text-left text-sm text-[var(--ds-text-secondary)]">{caption}</caption>
			<TableHeader>
				<SumHead first={first} />
			</TableHeader>
			<TableBody>
				{rows.length === 0 ? (
					<TableRow>
						<TableCell colSpan={7}>No data in this window.</TableCell>
					</TableRow>
				) : (
					rows.map((r) => (
						<TableRow key={keyOf(r)}>
							<th scope="row" className={ROW_TH}>{nameOf(r)}</th>
							<SumCells s={r} unpriced={unpricedOf?.(r) ?? false} />
						</TableRow>
					))
				)}
			</TableBody>
		</Table>
	);
}

export function BreakdownTables({ data }: { data: UsageResponse }) {
	const maxCost = Math.max(0, ...data.byDay.map((d) => d.costUSD));
	const maxTok = Math.max(0, ...data.byDay.map((d) => d.totalTokens));
	return (
		<div className="flex flex-col gap-4">
			<SumTable
				caption="By model"
				first="Model"
				rows={data.byModel}
				keyOf={(r) => r.model}
				nameOf={(r) => (
					<>
						{r.model} <Badge variant="outline">{r.family}</Badge>
						{r.priced && !r.verified ? <span className={MUTED}> est.</span> : null}
					</>
				)}
				unpricedOf={(r) => !r.priced}
			/>
			<SumTable
				caption="By harness"
				first="Harness"
				rows={data.byHarness}
				keyOf={(r) => r.harness}
				nameOf={(r) => r.harness}
			/>
			<SumTable
				caption="By role"
				first="Role"
				rows={data.byRole}
				keyOf={(r) => r.role}
				nameOf={(r) => r.role}
			/>
			<Table className="caption-top">
				<caption className="py-1 text-left text-sm text-[var(--ds-text-secondary)]">By day</caption>
				<TableHeader>
					<TableRow>
						<TableHead scope="col">Day</TableHead>
						<TableHead scope="col">Share of the busiest day</TableHead>
						<TableHead scope="col" className="text-right">Tokens</TableHead>
						<TableHead scope="col" className="text-right">Cost</TableHead>
					</TableRow>
				</TableHeader>
				<TableBody>
					{data.byDay.length === 0 ? (
						<TableRow>
							<TableCell colSpan={4}>No data in this window.</TableCell>
						</TableRow>
					) : (
						data.byDay.map((d) => {
							const w = maxCost > 0 ? (d.costUSD / maxCost) * 100 : maxTok > 0 ? (d.totalTokens / maxTok) * 100 : 0;
							return (
								<TableRow key={d.day}>
									<th scope="row" className={ROW_TH}>{d.day}</th>
									<TableCell>
										<span className="block min-w-[120px]" aria-hidden="true">
											<ProgressBar pct={w} tone="neutral" className="h-2" />
										</span>
									</TableCell>
									<TableCell className={NUM}>{fmtTokens(d.totalTokens)}</TableCell>
									<TableCell className={NUM}>
										{fmtUsd(d.costUSD)}
										{d.unpricedTokens > 0 ? (
											<span className={MUTED}> + {fmtTokens(d.unpricedTokens)} unpriced</span>
										) : null}
									</TableCell>
								</TableRow>
							);
						})
					)}
				</TableBody>
			</Table>
		</div>
	);
}

export function SessionsTable({ sessions }: { sessions: readonly SessionRow[] }) {
	return (
		<Table className="caption-top">
			<caption className="py-1 text-left text-sm text-[var(--ds-text-secondary)]">Top sessions by cost</caption>
			<TableHeader>
				<TableRow>
					<TableHead scope="col">Session</TableHead>
					<TableHead scope="col">Harness</TableHead>
					<TableHead scope="col">Project</TableHead>
					<TableHead scope="col">Models</TableHead>
					<TableHead scope="col" className="text-right">Peak context</TableHead>
					<TableHead scope="col" className="text-right">Total</TableHead>
					<TableHead scope="col" className="text-right">Cost</TableHead>
				</TableRow>
			</TableHeader>
			<TableBody>
				{sessions.length === 0 ? (
					<TableRow>
						<TableCell colSpan={7}>No sessions in this window.</TableCell>
					</TableRow>
				) : (
					sessions.map((s) => (
						<TableRow key={`${s.harness}:${s.sessionId}`}>
							<th scope="row" className={ROW_TH} title={s.sessionId}>{s.sessionId.slice(0, 8)}</th>
							<TableCell>{s.harness}</TableCell>
							<TableCell>{s.project}</TableCell>
							<TableCell>{s.models.join(", ")}</TableCell>
							<TableCell className={NUM}>
								{fmtTokens(s.peakContext)}
								{s.peakContext > PEAK_CONTEXT_FLAG ? (
									<Badge variant="warning"> over {fmtTokens(PEAK_CONTEXT_FLAG)}</Badge>
								) : null}
							</TableCell>
							<TableCell className={NUM}>{fmtTokens(s.totalTokens)}</TableCell>
							<TableCell className={NUM}>
								{fmtUsd(s.costUSD)}
								{s.unpricedTokens > 0 ? <span className={MUTED}> + unpriced</span> : null}
							</TableCell>
						</TableRow>
					))
				)}
			</TableBody>
		</Table>
	);
}

export function RecommendationsList({ items }: { items: readonly Recommendation[] }) {
	if (items.length === 0) return <p className={MUTED}>No recommendations. Routing looks fine.</p>;
	return (
		<ul className="m-0 flex list-none flex-col gap-2.5 p-0">
			{items.map((r) => (
				<li key={r.id}>
					<Badge variant={r.severity === "warn" ? "warning" : "info"}>{r.severity}</Badge>{" "}
					<strong>{r.title}</strong>
					<div className={MUTED}>{r.detail}</div>
				</li>
			))}
		</ul>
	);
}

const STATUS_VARIANT: Record<ToolStatus, "success" | "error" | "warning" | "info"> = {
	installed: "success",
	missing: "error",
	offpath: "warning",
	unknown: "info",
};

export interface ToolRowProps {
	tool: ToolRow;
	os: OsKey;
	copy: (text: string) => Promise<boolean>;
	run: (id: string) => Promise<RunResult>;
	onRan: () => void;
}

function copyStatusText(copied: "idle" | "ok" | "fail"): string {
	if (copied === "ok") return "Copied.";
	return copied === "fail" ? "Copy failed. Select the command and copy it by hand." : "";
}

function ToolSummary({ tool, command }: { tool: ToolRow; command: string }) {
	return (
		<>
			<div className={cn(WRAP_ROW, "mt-1.5")}>
				<strong>{tool.name}</strong>
				<Badge variant="outline">{tool.category}</Badge>
				<Badge variant={STATUS_VARIANT[tool.status]}>{tool.status}</Badge>
				{tool.detail ? <span className={MUTED}>{tool.detail}</span> : null}
			</div>
			<p className={MUTED}>{tool.why}</p>
			{command ? (
				<code className="mt-1.5 block select-text whitespace-pre-wrap break-all rounded-[var(--ss-radius-md)] bg-[var(--ds-bg-subtle)] p-2 font-mono text-xs text-[var(--ds-text-secondary)]">
					{command}
				</code>
			) : (
				<span className={MUTED}>No command for this OS.</span>
			)}
		</>
	);
}

interface ToolActionsProps {
	tool: ToolRow;
	command: string;
	copied: "idle" | "ok" | "fail";
	running: boolean;
	confirming: boolean;
	onCopy: () => void;
	onAskRun: () => void;
}

function ToolActions({ tool, command, copied, running, confirming, onCopy, onAskRun }: ToolActionsProps) {
	const runLocked = useRoleDisabled("exec", running || confirming);
	return (
		<div className={cn(WRAP_ROW, "mt-1.5")}>
			<Button
				size="sm"
				variant="secondary"
				disabled={!command}
				aria-label={`Copy command for ${tool.name}`}
				onClick={onCopy}
			>
				Copy
			</Button>
			{tool.runnable ? (
				<Button
					size="sm"
					disabled={runLocked}
					title={roleLimit("exec")}
					aria-label={`Run ${tool.name}`}
					onClick={onAskRun}
				>
					{running ? "Running" : "Run"}
				</Button>
			) : null}
			{tool.docsURL ? (
				<a
					className="text-sm text-[var(--ds-link)] underline underline-offset-2 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)]"
					href={tool.docsURL}
					target="_blank"
					rel="noreferrer noopener"
				>
					Docs
				</a>
			) : null}
			<span aria-live="polite" className={MUTED}>
				{copyStatusText(copied)}
			</span>
		</div>
	);
}

function ConfirmRun({ tool, command, onConfirm, onCancel }: { tool: ToolRow; command: string; onConfirm: () => void; onCancel: () => void }) {
	return (
		<div className={cn(WRAP_ROW, "mt-1.5")} role="alertdialog" aria-label={`Confirm run ${tool.name}`}>
			<span>Run this command on this machine now?</span>
			<code className="font-mono text-xs">{command}</code>
			<Button size="sm" variant="danger" onClick={onConfirm}>
				Confirm run
			</Button>
			<Button size="sm" variant="ghost" onClick={onCancel}>
				Cancel
			</Button>
		</div>
	);
}

function RunOutput({ result }: { result: RunResult | null }) {
	if (result === null) return null;
	return (
		<CodeBlock className="mt-1.5 select-text p-2">
			{result.ok ? "Done.\n" : "Failed.\n"}
			{result.error ?? ""}
			{result.error && result.output ? "\n" : ""}
			{result.output}
		</CodeBlock>
	);
}

export function ToolRowView({ tool, os, copy, run, onRan }: ToolRowProps) {
	const command = tool.commands[os];
	const [copied, setCopied] = useState<"idle" | "ok" | "fail">("idle");
	const [confirming, setConfirming] = useState(false);
	const [running, setRunning] = useState(false);
	const [result, setResult] = useState<RunResult | null>(null);
	const doCopy = async () => setCopied((await copy(command)) ? "ok" : "fail");
	const doRun = async () => {
		setConfirming(false);
		setRunning(true);
		const r = await run(tool.id);
		setRunning(false);
		setResult(r);
		onRan();
	};
	return (
		<li className="rounded-[var(--ss-radius-md)] border border-[var(--ds-border-subtle)] px-3 py-2.5">
			<ToolSummary tool={tool} command={command} />
			<ToolActions
				tool={tool}
				command={command}
				copied={copied}
				running={running}
				confirming={confirming}
				onCopy={() => void doCopy()}
				onAskRun={() => setConfirming(true)}
			/>
			{confirming ? (
				<ConfirmRun
					tool={tool}
					command={command}
					onConfirm={() => void doRun()}
					onCancel={() => setConfirming(false)}
				/>
			) : null}
			<div aria-live="polite">
				<RunOutput result={result} />
			</div>
		</li>
	);
}

export function ToolsChecklist({
	tools,
	os,
	onOs,
	copy,
	run,
	onRan,
}: {
	tools: readonly ToolRow[];
	os: OsKey;
	onOs: (o: OsKey) => void;
	copy: (text: string) => Promise<boolean>;
	run: (id: string) => Promise<RunResult>;
	onRan: () => void;
}) {
	return (
		<div>
			<SegmentedControl
				className="mb-2"
				aria-label="Operating system for commands"
				value={os}
				onChange={onOs}
				items={(["linux", "darwin", "windows"] as const).map((o) => ({
					value: o,
					label: o === "darwin" ? "macOS" : o === "linux" ? "Linux" : "Windows",
				}))}
			/>
			{tools.length === 0 ? (
				<p className={MUTED}>No tools listed.</p>
			) : (
				<ul className="m-0 flex list-none flex-col gap-2.5 p-0">
					{tools.map((t) => (
						<ToolRowView key={t.id} tool={t} os={os} copy={copy} run={run} onRan={onRan} />
					))}
				</ul>
			)}
		</div>
	);
}

function RemoteNotice({ state }: { state: RemoteState<unknown> }) {
	if (state.kind === "loading") {
		return (
			<Alert tone="info" role="status" aria-busy="true">
				Loading
			</Alert>
		);
	}
	if (state.kind === "error") return <Notice kind="error">{state.message}</Notice>;
	return null;
}

export interface TokenomicsViewProps {
	usage: RemoteState<UsageResponse>;
	tools: RemoteState<ToolRow[]>;
	days: number;
	onDays: (d: number) => void;
	os: OsKey;
	onOs: (o: OsKey) => void;
	onSaveTarget: (t: Target) => Promise<string | null>;
	copy: (text: string) => Promise<boolean>;
	run: (id: string) => Promise<RunResult>;
	onToolsChanged: () => void;
}

export function TokenomicsView(p: TokenomicsViewProps) {
	const u = p.usage.kind === "ready" ? p.usage.data : null;
	const empty = u !== null && u.totals.requests === 0 && u.index.state !== "indexing";
	return (
		<div className="flex flex-col gap-4">
			{u === null ? (
				<Section title="Usage">
					<RemoteNotice state={p.usage} />
				</Section>
			) : (
				<>
					<IndexStatusView index={u.index} />
					<WindowSwitch days={p.days} onChange={p.onDays} />
					{empty ? (
						<Notice kind="info">{EMPTY_MESSAGE}</Notice>
					) : (
						<>
							<KpiTiles data={u} />
							<Section title="Model routing">
								<RoutingBar shares={u.routing.shares} target={u.routing.target} />
								<TargetEditor
									key={`${u.routing.target.opus}/${u.routing.target.sonnet}/${u.routing.target.haiku}`}
									target={u.routing.target}
									onSave={p.onSaveTarget}
								/>
							</Section>
							<Section title="Recommendations">
								<RecommendationsList items={u.recommendations} />
							</Section>
							<Section title="Breakdown">
								<BreakdownTables data={u} />
								<p className={MUTED}>
									Prices as of {u.pricing.asOf}. Source: {u.pricing.sourceURL}
								</p>
							</Section>
							<Section title="Top sessions">
								<SessionsTable sessions={u.topSessions} />
							</Section>
						</>
					)}
				</>
			)}
			<Section title="Tools checklist">
				{p.tools.kind === "ready" ? (
					<ToolsChecklist
						tools={p.tools.data}
						os={p.os}
						onOs={p.onOs}
						copy={p.copy}
						run={p.run}
						onRan={p.onToolsChanged}
					/>
				) : (
					<RemoteNotice state={p.tools} />
				)}
			</Section>
		</div>
	);
}

export function TokenomicsPage() {
	const [days, setDays] = useState(7);
	const [os, setOs] = useState<OsKey>(() =>
		detectOs(typeof navigator === "undefined" ? "" : navigator.userAgent),
	);
	const [poll, setPoll] = useState(0);
	const live = useLiveRefetch(
		["activity-updated"],
		MIN_DEBOUNCE_MS,
		SLOW_REFETCH_GAP_MS,
	);
	const usageFetch = useFetch<unknown>(`${USAGE_URL}?days=${days}`, [poll, live]);
	const toolsFetch = useFetch<unknown>(TOOLS_URL, []);
	const usage = deriveRemote(usageFetch.data, usageFetch.loading, usageFetch.error, parseUsageResponse);
	const tools = deriveRemote(toolsFetch.data, toolsFetch.loading, toolsFetch.error, parseToolsResponse);

	const indexing = usage.kind === "ready" && usage.data.index.state === "indexing";
	useEffect(() => {
		const id = setInterval(() => setPoll((n) => n + 1), indexing ? POLL_INDEXING_MS : POLL_IDLE_MS);
		return () => clearInterval(id);
	}, [indexing]);

	const refetchUsage = useRef(usageFetch.refetch);
	refetchUsage.current = usageFetch.refetch;
	const onSaveTarget = useCallback(async (t: Target) => {
		const failure = await saveTarget(t);
		if (failure === null) refetchUsage.current();
		return failure;
	}, []);

	return (
		<div className="space-y-4">
			<SectionHeader level={1} title="Tokenomics" />
			<TokenomicsView
				usage={usage}
				tools={tools}
				days={days}
				onDays={setDays}
				os={os}
				onOs={setOs}
				onSaveTarget={onSaveTarget}
				copy={(text) => copyText(text)}
				run={(id) => runTool(id)}
				onToolsChanged={toolsFetch.refetch}
			/>
			<TokenomicsEnforcementCard />
		</div>
	);
}
