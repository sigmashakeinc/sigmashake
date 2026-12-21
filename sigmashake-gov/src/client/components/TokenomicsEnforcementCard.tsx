import { useFetch } from "../hooks/useFetch";
import {
	MIN_DEBOUNCE_MS,
	SLOW_REFETCH_GAP_MS,
	useLiveRefetch,
} from "../hooks/useLiveRefetch";
import { relativeTime } from "../lib/utils";
import { Badge } from "./ui/badge";
import { Card, CardContent, CardHeader } from "./ui/card";
import { Eyebrow } from "./ui/section-header";
import {
	Table,
	TableBody,
	TableCell,
	TableHead,
	TableHeader,
	TableRow,
} from "./ui/table";

export type TokenomicsVerdict = "enforced" | "degraded" | "not_enforced";
export type HarnessWireState = "wired" | "unwired" | "n/a";
export type HookWireState = "wired" | "unwired" | "unknown";

export interface TokenomicsProbe {
	tool: string;
	input: string;
	actual: string;
	ruleId: string | null;
	pass: boolean;
	ms: number;
	error: string | null;
}

export interface TokenomicsTechniqueLive {
	count: number;
	lastSeen: number | null;
}

export interface TokenomicsTechnique {
	id: string;
	label: string;
	ruleId: string;
	expected: string;
	probe: TokenomicsProbe;
	live: TokenomicsTechniqueLive;
}

export interface TokenomicsHarness {
	id: string;
	observed: boolean;
	sessions: number;
	preToolHook: HookWireState;
	postToolHook: HookWireState;
	state: HarnessWireState;
	note?: string;
}

export interface TokenomicsSummary {
	probesPassed: number;
	probesTotal: number;
	rulesWithLiveHits: number;
	observedHarnesses: number;
	wiredHarnesses: number;
}

export interface TokenomicsEnforcementResponse {
	generatedAt: number;
	windowSec: number;
	daemon: { up: boolean; rulesLoaded: number; source: string };
	verdict: TokenomicsVerdict;
	reasons: string[];
	techniques: TokenomicsTechnique[];
	harnesses: TokenomicsHarness[];
	summary: TokenomicsSummary;
}

export const TOKENOMICS_ENFORCEMENT_URL = "/api/json/tokenomics/enforcement";

function isObj(v: unknown): v is Record<string, unknown> {
	return typeof v === "object" && v !== null;
}
function asStr(v: unknown): string | undefined {
	return typeof v === "string" ? v : undefined;
}
function asStrOrNull(v: unknown): string | null | undefined {
	if (v === null) return null;
	return typeof v === "string" ? v : undefined;
}
function asNum(v: unknown): number | undefined {
	return typeof v === "number" && Number.isFinite(v) ? v : undefined;
}
function asNumOrNull(v: unknown): number | null | undefined {
	if (v === null) return null;
	return typeof v === "number" && Number.isFinite(v) ? v : undefined;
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

const VALID_VERDICTS: ReadonlySet<string> = new Set([
	"enforced",
	"degraded",
	"not_enforced",
]);
const VALID_HARNESS_STATES: ReadonlySet<string> = new Set([
	"wired",
	"unwired",
	"n/a",
]);

const VALID_HOOK_STATES: ReadonlySet<string> = new Set([
	"wired",
	"unwired",
	"unknown",
]);

function asProbeInput(v: unknown): string | undefined {
	if (typeof v === "string") return v;
	if (isObj(v) && !Array.isArray(v)) {
		try {
			return JSON.stringify(v);
		} catch {
			return undefined;
		}
	}
	return undefined;
}

function asHookState(v: unknown): HookWireState | undefined {
	if (typeof v === "boolean") return v ? "wired" : "unwired";
	if (typeof v === "string" && VALID_HOOK_STATES.has(v)) {
		return v as HookWireState;
	}
	return undefined;
}

function allDefined<T extends object>(
	o: T,
): o is { [K in keyof T]-?: Exclude<T[K], undefined> } {
	return Object.values(o).every((v) => v !== undefined);
}

function parseProbe(raw: unknown): TokenomicsProbe | undefined {
	if (!isObj(raw)) return undefined;
	const f = {
		tool: asStr(raw.tool),
		input: asProbeInput(raw.input),
		actual: asStr(raw.actual),
		ruleId: asStrOrNull(raw.ruleId),
		pass: asBool(raw.pass),
		ms: asNum(raw.ms),
		error: asStrOrNull(raw.error),
	};
	if (!allDefined(f)) return undefined;
	return f;
}

function parseTechnique(raw: unknown): TokenomicsTechnique | undefined {
	if (!isObj(raw)) return undefined;
	const f = {
		id: asStr(raw.id),
		label: asStr(raw.label),
		ruleId: asStr(raw.ruleId),
		expected: asStr(raw.expected),
		probe: parseProbe(raw.probe),
	};
	if (!allDefined(f) || !isObj(raw.live)) return undefined;
	const count = asNum(raw.live.count);
	const lastSeen = asNumOrNull(raw.live.lastSeen);
	if (count === undefined || lastSeen === undefined) return undefined;
	return { ...f, live: { count, lastSeen } };
}

function parseHarness(raw: unknown): TokenomicsHarness | undefined {
	if (!isObj(raw)) return undefined;
	const f = {
		id: asStr(raw.id),
		observed: asBool(raw.observed),
		sessions: asNum(raw.sessions),
		preToolHook: asHookState(raw.preToolHook),
		postToolHook: asHookState(raw.postToolHook),
		state: asStr(raw.state),
	};
	if (raw.note !== undefined && asStr(raw.note) === undefined) return undefined;
	const note = asStr(raw.note);
	if (!allDefined(f) || !VALID_HARNESS_STATES.has(f.state)) return undefined;
	return {
		...f,
		state: f.state as HarnessWireState,
		...(note === undefined ? {} : { note }),
	};
}

function parseList<T>(
	raw: unknown,
	parse: (item: unknown) => T | undefined,
): T[] | null {
	if (!Array.isArray(raw)) return null;
	const out: T[] = [];
	for (const item of raw) {
		const parsed = parse(item);
		if (!parsed) return null;
		out.push(parsed);
	}
	return out;
}

function parseDaemon(raw: unknown): TokenomicsEnforcementResponse["daemon"] | null {
	if (!isObj(raw)) return null;
	const f = {
		up: asBool(raw.up),
		rulesLoaded: asNum(raw.rulesLoaded),
		source: asStr(raw.source),
	};
	return allDefined(f) ? f : null;
}

function parseSummary(raw: unknown): TokenomicsSummary | null {
	if (!isObj(raw)) return null;
	const f = {
		probesPassed: asNum(raw.probesPassed),
		probesTotal: asNum(raw.probesTotal),
		rulesWithLiveHits: asNum(raw.rulesWithLiveHits),
		observedHarnesses: asNum(raw.observedHarnesses),
		wiredHarnesses: asNum(raw.wiredHarnesses),
	};
	return allDefined(f) ? f : null;
}

export function parseEnforcementResponse(
	raw: unknown,
): TokenomicsEnforcementResponse | null {
	if (!isObj(raw)) return null;
	const head = {
		generatedAt: asNum(raw.generatedAt),
		windowSec: asNum(raw.windowSec),
		verdict: asStr(raw.verdict),
		reasons: asStrArray(raw.reasons),
	};
	if (!allDefined(head) || !VALID_VERDICTS.has(head.verdict)) return null;

	const daemon = parseDaemon(raw.daemon);
	const techniques = parseList(raw.techniques, parseTechnique);
	const harnesses = parseList(raw.harnesses, parseHarness);
	const summary = parseSummary(raw.summary);
	if (!daemon || !techniques || !harnesses || !summary) return null;

	return {
		generatedAt: head.generatedAt,
		windowSec: head.windowSec,
		daemon,
		verdict: head.verdict as TokenomicsVerdict,
		reasons: head.reasons,
		techniques,
		harnesses,
		summary,
	};
}

export type CardStatus =
	| { kind: "loading" }
	| { kind: "unavailable"; message: string }
	| { kind: "unauthorized"; message: string }
	| { kind: "unknown"; message: string }
	| { kind: "ready"; data: TokenomicsEnforcementResponse };

const MSG_UNAVAILABLE =
	"endpoint not available on this daemon — rebuild/restart ssg";
const MSG_UNAUTHORIZED = "dashboard token rejected";

export function deriveCardStatus(
	raw: unknown,
	loading: boolean,
	error: string | null,
): CardStatus {
	if (error) {
		if (error === "HTTP 404") {
			return { kind: "unavailable", message: MSG_UNAVAILABLE };
		}
		if (error === "HTTP 401") {
			return { kind: "unauthorized", message: MSG_UNAUTHORIZED };
		}
		return { kind: "unknown", message: `unknown — ${error}` };
	}
	if (raw === null || raw === undefined) {
		return loading
			? { kind: "loading" }
			: { kind: "unknown", message: "unknown — no response" };
	}
	const data = parseEnforcementResponse(raw);
	if (!data) {
		return { kind: "unknown", message: "unknown — malformed response" };
	}
	return { kind: "ready", data };
}

function fmtWindowSec(sec: number): string {
	if (sec > 0 && sec % 86400 === 0) return `${sec / 86400}d`;
	if (sec > 0 && sec % 3600 === 0) return `${sec / 3600}h`;
	if (sec > 0 && sec % 60 === 0) return `${sec / 60}m`;
	return `${sec}s`;
}

function fmtLastSeen(epochSec: number | null): string {
	return epochSec === null || epochSec <= 0 ? "never" : relativeTime(epochSec);
}

const VERDICT_BADGE_VARIANT: Record<TokenomicsVerdict, "green" | "amber" | "red"> = {
	enforced: "green",
	degraded: "amber",
	not_enforced: "red",
};

const HARNESS_BADGE_VARIANT: Record<HarnessWireState, "green" | "amber" | "gray"> = {
	wired: "green",
	unwired: "amber",
	"n/a": "gray",
};

export function TokenomicsEnforcementCardView({ status }: { status: CardStatus }) {
	return (
		<Card data-tutorial="tokenomics-enforcement">
			<CardHeader className="flex items-center justify-between">
				<Eyebrow as="span">tokenomics enforcement</Eyebrow>
				{status.kind === "ready" && (
					<span className="text-[10px] font-mono text-[var(--ds-text-muted)] tabular-nums">
						as of {relativeTime(status.data.generatedAt)} · window{" "}
						{fmtWindowSec(status.data.windowSec)}
					</span>
				)}
			</CardHeader>
			<CardContent>
				{status.kind === "loading" && (
					<p className="text-[11px] font-mono text-[var(--ds-text-muted)]">
						checking tokenomics enforcement…
					</p>
				)}
				{(status.kind === "unavailable" ||
					status.kind === "unauthorized" ||
					status.kind === "unknown") && (
					<div className="flex items-center gap-2">
						<Badge
							variant="gray"
							aria-label={`tokenomics enforcement status: ${status.kind}`}
						>
							{status.kind}
						</Badge>
						<p className="text-[11px] font-mono text-[var(--ds-text-muted)]">
							{status.message}
						</p>
					</div>
				)}
				{status.kind === "ready" && <TokenomicsReady data={status.data} />}
			</CardContent>
		</Card>
	);
}

function ReadyHeader({ data }: { data: TokenomicsEnforcementResponse }) {
	const verdictLabel = data.verdict.replace("_", " ");
	return (
		<div className="flex items-center gap-3 flex-wrap text-xs font-mono">
			<Badge
				variant={VERDICT_BADGE_VARIANT[data.verdict]}
				aria-label={`tokenomics enforcement verdict: ${verdictLabel}`}
			>
				{verdictLabel}
			</Badge>
			<span className="text-[var(--ds-text-muted)]">
				daemon{" "}
				<span className={data.daemon.up ? "text-[var(--ds-decision-allow)]" : "text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2"}>
					{data.daemon.up ? "up" : "down"}
				</span>
			</span>
			<span className="text-[var(--ds-text-muted)]">
				rules loaded{" "}
				<span className="text-[var(--ds-text-primary)] tabular-nums">
					{data.daemon.rulesLoaded}
				</span>
			</span>
			<span className="text-[var(--ds-text-muted)]">
				source{" "}
				<span className="text-[var(--ds-text-primary)]">{data.daemon.source}</span>
			</span>
		</div>
	);
}

function TechniqueRow({ t }: { t: TokenomicsTechnique }) {
	return (
		<TableRow>
			<TableCell className="text-[var(--ds-text-primary)]">{t.label}</TableCell>
			<TableCell className="font-mono text-[10px] text-[var(--ds-text-muted)]">
				{t.ruleId}
			</TableCell>
			<TableCell className="font-mono text-[10px] text-[var(--ds-text-muted)]">
				{t.expected} → {t.probe.actual}
			</TableCell>
			<TableCell>
				<Badge
					variant={t.probe.pass ? "green" : "red"}
					title={!t.probe.pass && t.probe.error ? t.probe.error : undefined}
				>
					{t.probe.pass ? "pass" : "fail"}
				</Badge>
			</TableCell>
			<TableCell className="text-right tabular-nums text-[var(--ds-text-primary)]">
				{t.live.count}
			</TableCell>
			<TableCell className="text-[var(--ds-text-muted)]">
				{fmtLastSeen(t.live.lastSeen)}
			</TableCell>
		</TableRow>
	);
}

function TechniquesTable({ data }: { data: TokenomicsEnforcementResponse }) {
	if (data.techniques.length === 0) {
		return (
			<p className="text-[11px] font-mono text-[var(--ds-text-muted)]">
				no techniques reported
			</p>
		);
	}
	return (
		<Table>
			<TableHeader>
				<TableRow>
					<TableHead>technique</TableHead>
					<TableHead>rule id</TableHead>
					<TableHead>expected → actual</TableHead>
					<TableHead>probe</TableHead>
					<TableHead>live hits ({fmtWindowSec(data.windowSec)})</TableHead>
					<TableHead>last seen</TableHead>
				</TableRow>
			</TableHeader>
			<TableBody>
				{data.techniques.map((t) => (
					<TechniqueRow key={t.id} t={t} />
				))}
			</TableBody>
		</Table>
	);
}

function HarnessBadges({ harnesses }: { harnesses: TokenomicsHarness[] }) {
	if (harnesses.length === 0) {
		return (
			<p className="text-[11px] font-mono text-[var(--ds-text-muted)]">
				no harnesses observed
			</p>
		);
	}
	return (
		<div className="flex items-center gap-2 flex-wrap">
			{harnesses.map((h) => (
				<Badge
					key={h.id}
					variant={HARNESS_BADGE_VARIANT[h.state]}
					title={`sessions: ${h.sessions} · preToolHook: ${h.preToolHook} · postToolHook: ${h.postToolHook}${h.note ? ` · ${h.note}` : ""}`}
				>
					{h.id} · {h.state}
				</Badge>
			))}
		</div>
	);
}

function TokenomicsReady({ data }: { data: TokenomicsEnforcementResponse }) {
	return (
		<div className="space-y-3">
			<ReadyHeader data={data} />

			{data.reasons.length > 0 && (
				<ul className="list-disc pl-4 space-y-0.5 text-[11px] font-mono text-[var(--ds-text-muted)]">
					{data.reasons.map((reason, i) => (
						// biome-ignore lint/suspicious/noArrayIndexKey: reasons are an unordered diagnostic list with no stable key
						<li key={`reason-${i}`}>{reason}</li>
					))}
				</ul>
			)}

			<p className="text-[11px] font-mono text-[var(--ds-text-muted)]">
				{data.summary.probesPassed}/{data.summary.probesTotal} probes passed ·{" "}
				{data.summary.rulesWithLiveHits} rules with live hits ·{" "}
				{data.summary.wiredHarnesses}/{data.summary.observedHarnesses} harnesses
				wired
			</p>

			<TechniquesTable data={data} />

			<HarnessBadges harnesses={data.harnesses} />
		</div>
	);
}

export function TokenomicsEnforcementCard() {
	const tick = useLiveRefetch(
		["runtime-tick", "activity-updated"],
		MIN_DEBOUNCE_MS,
		SLOW_REFETCH_GAP_MS,
	);
	const { data, loading, error } = useFetch<unknown>(TOKENOMICS_ENFORCEMENT_URL, [
		tick,
	]);
	const status = deriveCardStatus(data, loading, error);
	return <TokenomicsEnforcementCardView status={status} />;
}
