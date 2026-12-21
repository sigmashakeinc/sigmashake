import { useEffect, useMemo, useState } from "react";
import { CountUp, ElectricBorder } from "../components/bits";
import { Alert } from "../components/ui/alert";
import { Button } from "../components/ui/button";
import { SegmentedControl } from "../components/ui/SegmentedControl";
import { Card, CardContent, CardHeader } from "../components/ui/card";
import { CodeBlock } from "../components/ui/code-block";
import { Input, Label, Range } from "../components/ui/field";
import { SectionHeader } from "../components/ui/section-header";
import {
	Table,
	TableBody,
	TableCell,
	TableHead,
	TableHeader,
	TableRow,
} from "../components/ui/table";
import { Tabs } from "../components/ui/tabs";
import { useFetch } from "../hooks/useFetch";
import {
	MIN_DEBOUNCE_MS,
	SLOW_REFETCH_GAP_MS,
	useLiveRefetch,
} from "../hooks/useLiveRefetch";
import { csrfHeaders } from "../lib/csrf";
import { computeRowWindow } from "../lib/row-window";
import { roleLimit, useCan } from "../lib/whoami";

type BudgetMode = "off" | "monitor" | "warn" | "enforce";

interface UsageLimitResponse {
	sessionPct: number | null;
	weekPct: number | null;
	sessionResetMin: number | null;
	weekResetMin: number | null;
}

interface TokenUsageTotals {
	inputTokens: number;
	outputTokens: number;
	cacheReadTokens: number;
	cacheWrite5mTokens: number;
	cacheWrite1hTokens: number;
	totalTokens: number;
	costUsd: number;
}

interface TokenUsageRateWindow {
	windowSec: number;
	messages: number;
	tokens: number;
	cost: number;
	tokensPerMinute: number;
	costPerHour: number;
	activeSessions: number;
}

interface TokenUsageByModel {
	model: string;
	inputTokens: number;
	outputTokens: number;
	cacheReadTokens: number;
	cacheWrite5mTokens: number;
	cacheWrite1hTokens: number;
	totalTokens: number;
	costUsd: number;
}

interface TokenUsageResponse {
	source: "tokens.sqlite" | "unavailable";
	totals: TokenUsageTotals;
	rate: TokenUsageRateWindow[];
	byModel: TokenUsageByModel[];
}

interface BudgetCaps {
	sessionUsd: number | null;
	hourlyUsd: number | null;
	dailyUsd: number | null;
	weeklyUsd: number | null;
	monthlyUsd: number | null;
	sessionCalls: number | null;
	hourlyCalls: number | null;
	dailyCalls: number | null;
	weeklyCalls: number | null;
	monthlyCalls: number | null;
}

interface BudgetConfig {
	mode: BudgetMode;
	warnAtPct: number;
	global: BudgetCaps;
	perClient: Record<string, BudgetCaps>;
	updatedAt: number;
}

interface BudgetSpend {
	sessionUsd: number;
	hourlyUsd: number;
	dailyUsd: number;
	weeklyUsd: number;
	monthlyUsd: number;
	sessionCalls: number;
	hourlyCalls: number;
	dailyCalls: number;
	weeklyCalls: number;
	monthlyCalls: number;
}

interface ScopeSnapshot {
	scope: "global" | "client";
	client: string | null;
	caps: BudgetCaps;
	spend: BudgetSpend;
}

interface BudgetSnapshot {
	mode: BudgetMode;
	warnAtPct: number;
	generatedAt: number;
	global: ScopeSnapshot;
	clients: ScopeSnapshot[];
}

interface BudgetResponse {
	config: BudgetConfig;
	snapshot: BudgetSnapshot | null;
	error?: string;
}

const MODE_META: Record<
	BudgetMode,
	{ label: string; blurb: string }
> = {
	off: {
		label: "Off",
		blurb: "Don't track or limit spend.",
	},
	monitor: {
		label: "Just track",
		blurb: "Record spend and show it here. Never blocks anything.",
	},
	warn: {
		label: "Warn me",
		blurb: "Ask for confirmation when an agent crosses a limit.",
	},
	enforce: {
		label: "Hard stop",
		blurb: "Block agent actions once a limit is hit.",
	},
};
const MODES: BudgetMode[] = ["off", "monitor", "warn", "enforce"];

const USD_PRESETS: Array<{
	id: string;
	label: string;
	hint: string;
	hourly: number | null;
	daily: number | null;
	weekly: number | null;
	monthly: number | null;
}> = [
	{
		id: "light",
		label: "Light",
		hint: "$1/hr · $5/day · $25/wk · $75/mo",
		hourly: 1,
		daily: 5,
		weekly: 25,
		monthly: 75,
	},
	{
		id: "standard",
		label: "Standard",
		hint: "$4/hr · $20/day · $100/wk · $300/mo",
		hourly: 4,
		daily: 20,
		weekly: 100,
		monthly: 300,
	},
	{
		id: "heavy",
		label: "Heavy",
		hint: "$20/hr · $100/day · $500/wk · $1,500/mo",
		hourly: 20,
		daily: 100,
		weekly: 500,
		monthly: 1500,
	},
	{
		id: "none",
		label: "No limit",
		hint: "unlimited",
		hourly: null,
		daily: null,
		weekly: null,
		monthly: null,
	},
];

const ACTION_PRESETS: Array<{
	id: string;
	label: string;
	hint: string;
	hourly: number | null;
	daily: number | null;
	weekly: number | null;
	monthly: number | null;
}> = [
	{
		id: "light",
		label: "Light",
		hint: "25/hr · 50/day · 300/wk · 1,000/mo",
		hourly: 25,
		daily: 50,
		weekly: 300,
		monthly: 1000,
	},
	{
		id: "standard",
		label: "Standard",
		hint: "100/hr · 200/day · 1,000/wk · 4,000/mo",
		hourly: 100,
		daily: 200,
		weekly: 1000,
		monthly: 4000,
	},
	{
		id: "heavy",
		label: "Heavy",
		hint: "500/hr · 1,000/day · 5,000/wk · 20,000/mo",
		hourly: 500,
		daily: 1000,
		weekly: 5000,
		monthly: 20000,
	},
	{
		id: "none",
		label: "No limit",
		hint: "unlimited",
		hourly: null,
		daily: null,
		weekly: null,
		monthly: null,
	},
];

const EMPTY_CAPS: BudgetCaps = {
	sessionUsd: null,
	hourlyUsd: null,
	dailyUsd: null,
	weeklyUsd: null,
	monthlyUsd: null,
	sessionCalls: null,
	hourlyCalls: null,
	dailyCalls: null,
	weeklyCalls: null,
	monthlyCalls: null,
};

const USD_WINDOWS: Array<{ key: keyof BudgetCaps; label: string }> = [
	{ key: "sessionUsd", label: "Per session" },
	{ key: "hourlyUsd", label: "Per hour" },
	{ key: "dailyUsd", label: "Per day" },
	{ key: "weeklyUsd", label: "Per 7 days" },
	{ key: "monthlyUsd", label: "Per month" },
];

const CALLS_WINDOWS: Array<{ key: keyof BudgetCaps; label: string }> = [
	{ key: "sessionCalls", label: "Per session" },
	{ key: "hourlyCalls", label: "Per hour" },
	{ key: "dailyCalls", label: "Per day" },
	{ key: "weeklyCalls", label: "Per 7 days" },
	{ key: "monthlyCalls", label: "Per month" },
];

const USD_SPEND_FOR_CAP: Partial<Record<keyof BudgetCaps, keyof BudgetSpend>> =
	{
		sessionUsd: "sessionUsd",
		hourlyUsd: "hourlyUsd",
		dailyUsd: "dailyUsd",
		weeklyUsd: "weeklyUsd",
		monthlyUsd: "monthlyUsd",
	};

const CALLS_SPEND_FOR_CAP: Partial<
	Record<keyof BudgetCaps, keyof BudgetSpend>
> = {
	sessionCalls: "sessionCalls",
	hourlyCalls: "hourlyCalls",
	dailyCalls: "dailyCalls",
	weeklyCalls: "weeklyCalls",
	monthlyCalls: "monthlyCalls",
};

function fmtUsd(n: number | null | undefined): string {
	if (n === null || n === undefined || !Number.isFinite(n)) return "—";
	if (Math.abs(n) >= 1) return `$${n.toFixed(2)}`;
	return `$${n.toFixed(4)}`;
}

function fmtCount(n: number | null | undefined): string {
	if (n === null || n === undefined || !Number.isFinite(n)) return "—";
	return Math.floor(n).toLocaleString();
}

function pctOf(spend: number, cap: number | null): number | null {
	if (cap === null || !(cap > 0)) return null;
	return spend / cap;
}

function barColor(pct: number | null, warnAtPct: number): string {
	if (pct === null) return "var(--color-line-2)";
	if (pct >= 1) return "var(--color-decision-block)";
	if (pct >= warnAtPct) return "var(--color-decision-ask)";
	return "var(--color-decision-allow)";
}

function SpendGauge({
	label,
	spend,
	cap,
	warnAtPct,
	spendLabel,
	capLabel,
}: {
	label: string;
	spend: number;
	cap: number | null;
	warnAtPct: number;
	spendLabel: React.ReactNode;
	capLabel: React.ReactNode;
}) {
	const pct = pctOf(spend, cap);
	const width = pct === null ? 0 : Math.min(100, pct * 100);
	return (
		<div className="flex flex-col gap-1">
			<div className="flex items-baseline justify-between">
				<span className="text-[11px] uppercase tracking-wider text-[var(--color-fg-3)]">
					{label}
				</span>
				<span className="font-mono text-[13px] text-[var(--color-fg-0)]">
					{spendLabel}
					<span className="text-[var(--color-fg-3)]">
						{" "}
						/ {cap === null ? "no limit" : capLabel}
					</span>
				</span>
			</div>
			<div
				className="h-2 w-full overflow-hidden rounded-full"
				style={{ background: "var(--color-surface-3)" }}
			>
				<div
					className="h-full rounded-full transition-all"
					style={{ width: `${width}%`, background: barColor(pct, warnAtPct) }}
				/>
			</div>
		</div>
	);
}

function ModePicker({
	mode,
	onPick,
	busy,
}: {
	mode: BudgetMode;
	onPick: (m: BudgetMode) => void;
	busy: boolean;
}) {
	return (
		<div className="flex flex-col gap-2">
			<SegmentedControl
				aria-label="Enforcement mode"
				value={mode}
				onChange={onPick}
				items={MODES.map((m) => ({
					value: m,
					label: MODE_META[m].label,
					disabled: busy,
					title: `${MODE_META[m].label} — ${MODE_META[m].blurb} Click to set enforcement mode to "${MODE_META[m].label}".`,
				}))}
			/>
			<p className="text-[11px] leading-snug text-[var(--color-fg-3)]">
				{MODE_META[mode].blurb}
			</p>
		</div>
	);
}

function CapInput({
	value,
	onCommit,
	disabled,
}: {
	value: number | null;
	onCommit: (next: number | null) => void;
	disabled?: boolean;
}) {
	const [draft, setDraft] = useState(value === null ? "" : String(value));
	useEffect(() => {
		setDraft(value === null ? "" : String(value));
	}, [value]);
	return (
		<div className="flex items-center gap-1">
			<span className="text-[var(--color-fg-3)]">$</span>
			<Input
				aria-label="Spend cap in US dollars"
				type="number"
				min="0"
				step="1"
				inputMode="decimal"
				disabled={disabled}
				value={draft}
				placeholder="—"
				onChange={(e) => setDraft(e.target.value)}
				onBlur={() => {
					const trimmed = draft.trim();
					if (trimmed === "") {
						onCommit(null);
						return;
					}
					const n = Number(trimmed);
					onCommit(Number.isFinite(n) && n > 0 ? n : null);
				}}
				className="w-20 font-mono"
				controlSize="sm"
			/>
		</div>
	);
}

function CountCapInput({
	value,
	onCommit,
	disabled,
}: {
	value: number | null;
	onCommit: (next: number | null) => void;
	disabled?: boolean;
}) {
	const [draft, setDraft] = useState(value === null ? "" : String(value));
	useEffect(() => {
		setDraft(value === null ? "" : String(value));
	}, [value]);
	return (
		<div className="flex items-center gap-1">
			<span className="text-[var(--color-fg-3)]">#</span>
			<Input
				aria-label="Action count cap"
				type="number"
				min="1"
				step="1"
				inputMode="numeric"
				disabled={disabled}
				value={draft}
				placeholder="—"
				onChange={(e) => setDraft(e.target.value)}
				onBlur={() => {
					const trimmed = draft.trim();
					if (trimmed === "") {
						onCommit(null);
						return;
					}
					const n = Math.floor(Number(trimmed));
					onCommit(Number.isFinite(n) && n > 0 ? n : null);
				}}
				className="w-20 font-mono"
				controlSize="sm"
			/>
		</div>
	);
}

function fmtCcReset(mins: number | null | undefined): string {
	if (mins == null || mins <= 0) return "";
	if (mins < 60) return `${mins}m`;
	const h = Math.floor(mins / 60);
	const m = mins % 60;
	if (h < 24) return `${h}h ${m}m`;
	const d = Math.floor(h / 24);
	const rh = h % 24;
	return `${d}d ${rh}h`;
}

function usageFillColor(used: number | null): string {
	if (used === null) return "var(--color-line-2)";
	if (used >= 85) return "var(--color-decision-block)";
	return used >= 60
		? "var(--color-decision-ask)"
		: "var(--color-decision-allow)";
}

function UsageLimitRow({
	label,
	pct,
	resetMin,
}: {
	label: string;
	pct: number | null;
	resetMin: number | null;
}) {
	const used = pct === null ? null : Math.max(0, Math.min(100, pct));
	const critical = used !== null && used >= 85;
	const fillColor = usageFillColor(used);
	const row = (
		<div className="flex flex-col gap-1">
			<div className="flex items-baseline justify-between gap-2">
				<span className="text-[11px] uppercase tracking-wider text-[var(--color-fg-3)]">
					{label}
				</span>
				<div className="flex items-baseline gap-2">
					<span className="font-mono text-[13px] text-[var(--color-fg-0)]">
						{used === null ? (
							"—"
						) : (
							<>
								<CountUp to={Math.round(used)} duration={0.6} />%
							</>
						)}
					</span>
					{resetMin !== null && resetMin > 0 && (
						<span className="font-mono text-[11px] text-[var(--color-fg-3)]">
							resets in {fmtCcReset(resetMin)}
						</span>
					)}
				</div>
			</div>
			<div
				className="h-2 w-full overflow-hidden rounded-full"
				style={{ background: "var(--color-surface-3)" }}
			>
				<div
					className="h-full rounded-full transition-all"
					style={{ width: `${used ?? 0}%`, background: fillColor }}
				/>
			</div>
		</div>
	);
	return critical ? (
		<ElectricBorder borderRadius={6} color="var(--color-decision-block)">
			{row}
		</ElectricBorder>
	) : (
		row
	);
}

function UsageLimitCard({
	data,
}: {
	data: UsageLimitResponse | null;
}) {
	return (
		<Card>
			<CardHeader>
				<span className="text-[13px] font-semibold text-[var(--color-fg-0)]">
					Usage limit
				</span>
				<span className="text-[11px] text-[var(--color-fg-3)]">
					Your Claude usage limit, as reported by Anthropic
				</span>
			</CardHeader>
			<CardContent className="flex flex-col gap-4 overflow-visible">
				<UsageLimitRow
					label="This session (5h)"
					pct={data?.sessionPct ?? null}
					resetMin={data?.sessionResetMin ?? null}
				/>
				<UsageLimitRow
					label="This week (7d)"
					pct={data?.weekPct ?? null}
					resetMin={data?.weekResetMin ?? null}
				/>
			</CardContent>
		</Card>
	);
}

const RATE_WINDOW_LABELS: Record<number, string> = {
	60: "1 min",
	300: "5 min",
	900: "15 min",
	3600: "1 hr",
};

function fmtTokens(n: number): string {
	if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`;
	if (n >= 1_000) return `${(n / 1_000).toFixed(1)}k`;
	return String(n);
}

const BY_MODEL_ROW_HEIGHT_PX = 22;
const BY_MODEL_VIEWPORT_ROWS = 8;
const BY_MODEL_VIEWPORT_HEIGHT_PX =
	BY_MODEL_ROW_HEIGHT_PX * BY_MODEL_VIEWPORT_ROWS;

function ByModelList({ byModel }: { byModel: TokenUsageByModel[] }) {
	const [scrollTop, setScrollTop] = useState(0);

	const { startIndex, endIndex, offsetTop, totalHeight } = computeRowWindow(
		scrollTop,
		BY_MODEL_VIEWPORT_HEIGHT_PX,
		BY_MODEL_ROW_HEIGHT_PX,
		byModel.length,
	);
	const visible = byModel.slice(startIndex, endIndex);

	return (
		<div
			onScroll={(e) => setScrollTop(e.currentTarget.scrollTop)}
			className="overflow-y-auto"
			style={{ maxHeight: BY_MODEL_VIEWPORT_HEIGHT_PX }}
		>
			<div style={{ height: totalHeight, position: "relative" }}>
				<div
					style={{ position: "absolute", top: offsetTop, left: 0, right: 0 }}
					className="flex flex-col"
				>
					{visible.map((m) => (
						<div
							key={m.model}
							className="flex items-baseline justify-between gap-2"
							style={{ height: BY_MODEL_ROW_HEIGHT_PX }}
						>
							<span className="font-mono text-[11px] text-[var(--color-fg-2)] truncate max-w-[60%]">
								{m.model}
							</span>
							<span className="font-mono text-[11px] text-[var(--color-fg-1)] shrink-0">
								{fmtTokens(m.totalTokens)} · {fmtUsd(m.costUsd)}
							</span>
						</div>
					))}
				</div>
			</div>
		</div>
	);
}

function TokenUsageCard({ data }: { data: TokenUsageResponse | null }) {
	if (!data || data.source === "unavailable" || !data.totals) {
		return (
			<Card>
				<CardHeader>
					<span className="text-[13px] font-semibold text-[var(--color-fg-0)]">
						Token usage
					</span>
				</CardHeader>
				<CardContent className="overflow-visible">
					<p className="text-(length:--text-xs) text-[var(--color-fg-3)]">
						Start the SigmaShake Tokens service (127.0.0.1:7913) for live token
						tracking.
					</p>
				</CardContent>
			</Card>
		);
	}

	const { totals, rate = [], byModel = [] } = data;

	return (
		<Card>
			<CardHeader>
				<span className="text-[13px] font-semibold text-[var(--color-fg-0)]">
					Token usage
				</span>
				<span className="text-[11px] text-[var(--color-fg-3)]">
					Estimated from your local Claude session logs.{" "}
					<a
						href="http://127.0.0.1:7913"
						target="_blank"
						rel="noreferrer"
						className="underline text-[var(--color-fg-2)]"
					>
						Open full dashboard
					</a>
				</span>
			</CardHeader>
			<CardContent className="flex flex-col gap-4 overflow-visible">
				<div className="flex flex-wrap gap-4">
					<div className="flex flex-col gap-0.5">
						<span className="text-[10px] uppercase tracking-wider text-[var(--color-fg-3)]">
							Total tokens
						</span>
						<span className="font-mono text-[15px] font-semibold text-[var(--color-fg-0)]">
							{fmtTokens(totals.totalTokens)}
						</span>
					</div>
					<div className="flex flex-col gap-0.5">
						<span className="text-[10px] uppercase tracking-wider text-[var(--color-fg-3)]">
							Total cost
						</span>
						<span className="font-mono text-[15px] font-semibold text-[var(--color-fg-0)]">
							{fmtUsd(totals.costUsd)}
						</span>
					</div>
				</div>

				<div className="grid grid-cols-2 gap-x-4 gap-y-1 sm:grid-cols-4">
					{(
						[
							["Input", totals.inputTokens],
							["Output", totals.outputTokens],
							["Cache read", totals.cacheReadTokens],
							["Cache write", totals.cacheWrite5mTokens + totals.cacheWrite1hTokens],
						] as [string, number][]
					).map(([lbl, val]) => (
						<div key={lbl} className="flex flex-col gap-0.5">
							<span className="text-[10px] uppercase tracking-wider text-[var(--color-fg-3)]">
								{lbl}
							</span>
							<span className="font-mono text-(length:--text-xs) text-[var(--color-fg-1)]">
								{fmtTokens(val)}
							</span>
						</div>
					))}
				</div>

				{rate.length > 0 && (
					<div>
						<p className="mb-1.5 text-[10px] uppercase tracking-wider text-[var(--color-fg-3)]">
							Rolling burn rate
						</p>
						<div className="overflow-auto">
							<Table className="text-[11px]">
								<TableHeader>
									<TableRow>
										{["Window", "Tokens", "Cost", "tok/min", "$/hr", "Sessions"].map(
											(h) => (
												<TableHead
													key={h}
													className="text-[10px] uppercase tracking-wider"
												>
													{h}
												</TableHead>
											),
										)}
									</TableRow>
								</TableHeader>
								<TableBody>
									{rate.map((w) => (
										<TableRow
											key={w.windowSec}
											className="border-t border-[var(--color-line-0)]"
										>
											<TableCell className="font-mono text-[var(--color-fg-2)]">
												{RATE_WINDOW_LABELS[w.windowSec] ?? `${w.windowSec}s`}
											</TableCell>
											<TableCell className="font-mono text-[var(--color-fg-1)]">
												{fmtTokens(w.tokens)}
											</TableCell>
											<TableCell className="font-mono text-[var(--color-fg-1)]">
												{fmtUsd(w.cost)}
											</TableCell>
											<TableCell className="font-mono text-[var(--color-fg-2)]">
												{w.tokensPerMinute.toFixed(0)}
											</TableCell>
											<TableCell className="font-mono text-[var(--color-fg-2)]">
												{fmtUsd(w.costPerHour)}
											</TableCell>
											<TableCell className="font-mono text-[var(--color-fg-2)]">
												{w.activeSessions}
											</TableCell>
										</TableRow>
									))}
								</TableBody>
							</Table>
						</div>
					</div>
				)}

				{byModel.length > 0 && (
					<div>
						<p className="mb-1.5 text-[10px] uppercase tracking-wider text-[var(--color-fg-3)]">
							By model
						</p>
						<ByModelList byModel={byModel} />
					</div>
				)}
			</CardContent>
		</Card>
	);
}

function useIntervalTick(ms: number): number {
	const [tick, setTick] = useState(0);
	useEffect(() => {
		const id = setInterval(() => setTick((t) => t + 1), ms);
		return () => clearInterval(id);
	}, [ms]);
	return tick;
}

async function postBudget(next: BudgetConfig): Promise<BudgetConfig> {
	const res = await fetch("/api/json/budget", {
		method: "POST",
		headers: {
			"Content-Type": "application/json",
			Accept: "application/json",
			...csrfHeaders(),
		},
		body: JSON.stringify({
			mode: next.mode,
			warnAtPct: next.warnAtPct,
			global: next.global,
			perClient: next.perClient,
		}),
	});
	if (!res.ok) throw new Error(`HTTP ${res.status}`);
	const body = (await res.json()) as BudgetResponse;
	return body.config;
}

function isDirty(draft: BudgetConfig | null, serverConfig: BudgetConfig | null): boolean {
	if (!draft || !serverConfig) return false;
	return JSON.stringify(draft) !== JSON.stringify(serverConfig);
}

function errorText(e: unknown): string {
	return e instanceof Error ? e.message : String(e);
}

function earlyView(
	loading: boolean,
	error: string | null,
	data: BudgetResponse | null,
): React.ReactElement | null {
	if (loading && !data) {
		return (
			<div
				role="status"
				aria-busy="true"
				aria-label="Loading spending limits"
				className="p-6 text-[var(--color-fg-3)]"
			>
				Loading…
			</div>
		);
	}
	if (error && !data) {
		return (
			<div className="p-6 text-[var(--ds-text-primary)] border-l-2 border-l-[var(--color-decision-block)]">
				Failed to load spend limits: {error}
			</div>
		);
	}
	return null;
}

function useBudgetEditor(data: BudgetResponse | null, refetch: () => void) {
	const [draft, setDraft] = useState<BudgetConfig | null>(null);
	const [saving, setSaving] = useState(false);
	const [saveErr, setSaveErr] = useState<string | null>(null);

	const serverConfig = data?.config ?? null;
	useEffect(() => {
		if (serverConfig && draft === null) setDraft(serverConfig);
	}, [serverConfig, draft]);

	const cfg = draft ?? serverConfig;

	const dirty = useMemo(() => isDirty(draft, serverConfig), [draft, serverConfig]);

	async function persist(next: BudgetConfig) {
		setSaving(true);
		setSaveErr(null);
		try {
			setDraft(await postBudget(next));
			refetch();
		} catch (e) {
			setSaveErr(errorText(e));
		} finally {
			setSaving(false);
		}
	}

	function applyNow(mutate: (c: BudgetConfig) => BudgetConfig) {
		if (!cfg) return;
		const next = mutate(structuredCloneSafe(cfg));
		setDraft(next);
		void persist(next);
	}

	function editDraft(mutate: (c: BudgetConfig) => BudgetConfig) {
		if (!cfg) return;
		setDraft(mutate(structuredCloneSafe(cfg)));
	}

	return {
		cfg,
		serverConfig,
		setDraft,
		dirty,
		saving,
		saveErr,
		persist,
		applyNow,
		editDraft,
	};
}

function withUsdPreset(
	c: BudgetConfig,
	hourly: number | null,
	daily: number | null,
	weekly: number | null,
	monthly: number | null,
): BudgetConfig {
	return {
		...c,
		global: {
			...c.global,
			hourlyUsd: hourly,
			dailyUsd: daily,
			weeklyUsd: weekly,
			monthlyUsd: monthly,
		},
	};
}

function withActionPreset(
	c: BudgetConfig,
	hourly: number | null,
	daily: number | null,
	weekly: number | null,
	monthly: number | null,
): BudgetConfig {
	return {
		...c,
		global: {
			...c.global,
			hourlyCalls: hourly,
			dailyCalls: daily,
			weeklyCalls: weekly,
			monthlyCalls: monthly,
		},
	};
}

type ViewName = "simple" | "technical";

function SpendingHeader({ view, setView }: { view: ViewName; setView: (v: ViewName) => void }) {
	return (
		<div className="flex flex-wrap items-center justify-between gap-3">
			<div>
				<SectionHeader level={1} title="Spending & Usage Limits" />
				<p className="max-w-2xl text-(length:--text-xs) leading-snug text-[var(--color-fg-3)]">
					Cap what your AI agents (Claude Code, Codex, and others) can
					spend per hour, day, week, or month — and how many governed tool
					calls (actions) they can fire — so a runaway loop or an un-metered
					seat can't quietly run up a giant bill or exhaust your action budget.
				</p>
			</div>
			<Tabs<ViewName>
				aria-label="Limits view"
				items={[
					{
						value: "simple",
						label: "simple",
						title:
							"Switch to Simple view — plain-language mode picker, dollar presets, action presets, and spend gauges.",
					},
					{
						value: "technical",
						label: "technical",
						title:
							"Switch to Technical view — per-agent cap table with per-window USD and action-count limits.",
					},
				]}
				value={view}
				onChange={setView}
			/>
		</div>
	);
}

interface ModeCardProps {
	mode: BudgetMode;
	saving: boolean;
	locked: boolean;
	saveErr: string | null;
	onPick: (m: BudgetMode) => void;
}

function ModeCard({ mode, saving, locked, saveErr, onPick }: ModeCardProps) {
	return (
		<Card>
			<CardHeader>
				<span className="text-[13px] font-semibold text-[var(--color-fg-0)]">
					Enforcement mode
				</span>
				{saving && (
					<span className="text-[11px] text-[var(--color-fg-3)]">
						saving…
					</span>
				)}
			</CardHeader>
			<CardContent className="overflow-visible">
				<ModePicker mode={mode} busy={saving || locked} onPick={onPick} />
				{saveErr && (
					<p className="mt-2 text-[11px] text-[var(--ds-text-primary)] border-l-2 border-l-[var(--color-decision-block)] pl-2">
						{saveErr}
					</p>
				)}
			</CardContent>
		</Card>
	);
}

function RoleLockedNote({ locked }: { locked: boolean }) {
	const note = roleLimit("config_admin");
	if (!locked || !note) return null;
	return <Alert tone="info">{note}</Alert>;
}

export function SpendingLimitsPage() {
	const sseTick = useLiveRefetch(
		["budget-changed", "eval-burst"],
		MIN_DEBOUNCE_MS,
		SLOW_REFETCH_GAP_MS,
	);
	const { data, loading, error, refetch } = useFetch<BudgetResponse>(
		"/api/json/budget",
		[sseTick],
	);

	const usageLimitTick = useIntervalTick(30_000);
	const { data: usageLimitData } = useFetch<UsageLimitResponse>(
		"/api/json/usage-limit",
		[usageLimitTick],
	);

	const tokenUsageTick = useIntervalTick(30_000);
	const { data: tokenUsageData } = useFetch<TokenUsageResponse>(
		"/api/json/token-usage",
		[tokenUsageTick],
	);

	const [view, setView] = useState<ViewName>("simple");
	const editor = useBudgetEditor(data, refetch);
	const { cfg, serverConfig, saving } = editor;
	const locked = !useCan("config_admin");
	const busy = saving || locked;

	const snapshot = data?.snapshot ?? null;

	const early = earlyView(loading, error, data);
	if (early) return early;
	if (!cfg) return null;

	const agentRows: ScopeSnapshot[] = snapshot
		? [snapshot.global, ...snapshot.clients]
		: [];

	return (
		<div className="flex flex-col gap-4 p-4 sm:p-6">
			<SpendingHeader view={view} setView={setView} />

			<RoleLockedNote locked={locked} />

			{snapshot === null && (
				<Alert tone="warn">
					Live spend is unavailable (the eval daemon may be starting). You can
					still set limits — they apply as soon as the daemon is up.
				</Alert>
			)}

			<ModeCard
				mode={cfg.mode}
				saving={saving}
				locked={locked}
				saveErr={editor.saveErr}
				onPick={(m) => editor.applyNow((c) => ({ ...c, mode: m }))}
			/>

			{view === "simple" ? (
				<SimpleView
					cfg={cfg}
					usageLimitData={usageLimitData}
					tokenUsageData={tokenUsageData}
					agentRows={agentRows}
					busy={busy}
					onUsdPreset={(hourly, daily, weekly, monthly) =>
						editor.applyNow((c) => withUsdPreset(c, hourly, daily, weekly, monthly))
					}
					onActionPreset={(hourly, daily, weekly, monthly) =>
						editor.applyNow((c) => withActionPreset(c, hourly, daily, weekly, monthly))
					}
					onWarnAt={(pct) => editor.applyNow((c) => ({ ...c, warnAtPct: pct }))}
				/>
			) : (
				<TechnicalView
					cfg={cfg}
					snapshot={snapshot}
					dirty={editor.dirty}
					busy={busy}
					onEdit={editor.editDraft}
					onSave={() => cfg && editor.persist(cfg)}
					onReset={() => serverConfig && editor.setDraft(serverConfig)}
				/>
			)}
		</div>
	);
}

function structuredCloneSafe<T>(v: T): T {
	if (typeof structuredClone === "function") return structuredClone(v);
	return JSON.parse(JSON.stringify(v)) as T;
}

type Preset = (typeof USD_PRESETS)[number];
type PresetApply = (
	hourly: number | null,
	daily: number | null,
	weekly: number | null,
	monthly: number | null,
) => void;

function presetMatches(
	p: Preset,
	hourly: number | null,
	daily: number | null,
	weekly: number | null,
	monthly: number | null,
): boolean {
	return (
		p.hourly === hourly &&
		p.daily === daily &&
		p.weekly === weekly &&
		p.monthly === monthly
	);
}

interface PresetGridProps {
	presets: Preset[];
	activeId: string | undefined;
	busy: boolean;
	onApply: PresetApply;
	titleFor: (p: Preset) => string;
}

function PresetGrid({ presets, activeId, busy, onApply, titleFor }: PresetGridProps) {
	return (
		<div className="flex flex-col gap-2">
			<SegmentedControl
				aria-label="Spending limit preset"
				value={activeId ?? ""}
				onChange={(id) => {
					const p = presets.find((x) => x.id === id);
					if (p) onApply(p.hourly, p.daily, p.weekly, p.monthly);
				}}
				items={presets.map((p) => ({
					value: p.id,
					label: p.label,
					disabled: busy,
					title: titleFor(p),
				}))}
			/>
			<p className="text-[11px] text-[var(--color-fg-3)]">
				{presets.find((p) => p.id === activeId)?.hint ?? "Pick a preset or set the limits below."}
			</p>
		</div>
	);
}

function WarnRange({ warnAtPct, busy, onWarnAt }: { warnAtPct: number; busy: boolean; onWarnAt: (pct: number) => void }) {
	return (
		<div className="mt-4 flex flex-col gap-1">
			<Label
				htmlFor="ssg-warn-range"
				className="text-[11px] uppercase tracking-wider text-[var(--color-fg-3)]"
			>
				Warn me at {Math.round(warnAtPct * 100)}% of a limit
			</Label>
			<Range
				id="ssg-warn-range"
				min="50"
				max="95"
				step="5"
				disabled={busy}
				value={Math.round(warnAtPct * 100)}
				valueText={`${Math.round(warnAtPct * 100)}% of a limit`}
				onChange={(e) => onWarnAt(Number(e.target.value) / 100)}
				className="max-w-sm"
			/>
		</div>
	);
}

function monthlySpendLabel(monthlyUsd: number) {
	if (!Number.isFinite(monthlyUsd)) return fmtUsd(monthlyUsd);
	return (
		<>
			$
			<CountUp
				to={
					Math.abs(monthlyUsd) >= 1
						? Math.round(monthlyUsd * 100) / 100
						: Math.round(monthlyUsd * 10_000) / 10_000
				}
				separator=","
				duration={0.6}
			/>
		</>
	);
}

function AgentMonthCard({ cfg, agentRows }: { cfg: BudgetConfig; agentRows: ScopeSnapshot[] }) {
	if (agentRows.length <= 1) return null;
	return (
		<Card>
			<CardHeader>
				<span className="text-[13px] font-semibold text-[var(--color-fg-0)]">
					This month, by agent
				</span>
			</CardHeader>
			<CardContent className="flex flex-col gap-3 overflow-visible">
				{agentRows
					.filter((r) => r.scope === "client")
					.map((r) => (
						<SpendGauge
							key={r.client ?? "?"}
							label={r.client ?? "(unknown)"}
							spend={r.spend.monthlyUsd}
							cap={r.caps.monthlyUsd ?? cfg.global.monthlyUsd}
							warnAtPct={cfg.warnAtPct}
							spendLabel={monthlySpendLabel(r.spend.monthlyUsd)}
							capLabel={fmtUsd(r.caps.monthlyUsd ?? cfg.global.monthlyUsd)}
						/>
					))}
				<p className="text-[11px] text-[var(--color-fg-3)]">
					Need a tighter cap on one agent? Switch to the technical view.
				</p>
			</CardContent>
		</Card>
	);
}

interface SimpleViewProps {
	cfg: BudgetConfig;
	usageLimitData: UsageLimitResponse | null;
	tokenUsageData: TokenUsageResponse | null;
	agentRows: ScopeSnapshot[];
	busy: boolean;
	onUsdPreset: PresetApply;
	onActionPreset: PresetApply;
	onWarnAt: (pct: number) => void;
}

function SimpleView({
	cfg,
	usageLimitData,
	tokenUsageData,
	agentRows,
	busy,
	onUsdPreset,
	onActionPreset,
	onWarnAt,
}: SimpleViewProps) {
	const g = cfg.global;
	const activeUsdPreset = USD_PRESETS.find((p) =>
		presetMatches(p, g.hourlyUsd, g.dailyUsd, g.weeklyUsd, g.monthlyUsd),
	);
	const activeActionPreset = ACTION_PRESETS.find((p) =>
		presetMatches(p, g.hourlyCalls, g.dailyCalls, g.weeklyCalls, g.monthlyCalls),
	);
	return (
		<>
			<UsageLimitCard data={usageLimitData} />

			<TokenUsageCard data={tokenUsageData} />

			<Card>
				<CardHeader>
					<span className="text-[13px] font-semibold text-[var(--color-fg-0)]">
						Pick a spending limit
					</span>
				</CardHeader>
				<CardContent className="overflow-visible">
					<PresetGrid
						presets={USD_PRESETS}
						activeId={activeUsdPreset?.id}
						busy={busy}
						onApply={onUsdPreset}
						titleFor={(p) => `Apply the "${p.label}" dollar spend preset: ${p.hint}.`}
					/>
					<WarnRange warnAtPct={cfg.warnAtPct} busy={busy} onWarnAt={onWarnAt} />
				</CardContent>
			</Card>

			<Card>
				<CardHeader>
					<span className="text-[13px] font-semibold text-[var(--color-fg-0)]">
						Pick a usage limit
					</span>
					<span className="text-[11px] text-[var(--color-fg-3)]">
						max governed tool calls (actions) per window
					</span>
				</CardHeader>
				<CardContent className="overflow-visible">
					<PresetGrid
						presets={ACTION_PRESETS}
						activeId={activeActionPreset?.id}
						busy={busy}
						onApply={onActionPreset}
						titleFor={(p) =>
							`Apply the "${p.label}" action (governed tool call) count preset: ${p.hint}.`
						}
					/>
				</CardContent>
			</Card>

			<AgentMonthCard cfg={cfg} agentRows={agentRows} />
		</>
	);
}

type MetricToggle = "usd" | "calls";

function TechnicalView({
	cfg,
	snapshot,
	dirty,
	busy,
	onEdit,
	onSave,
	onReset,
}: {
	cfg: BudgetConfig;
	snapshot: BudgetSnapshot | null;
	dirty: boolean;
	busy: boolean;
	onEdit: (mutate: (c: BudgetConfig) => BudgetConfig) => void;
	onSave: () => void;
	onReset: () => void;
}) {
	const [newAgent, setNewAgent] = useState("");
	const [metric, setMetric] = useState<MetricToggle>("usd");

	const clientIds = Object.keys(cfg.perClient);

	function setCap(
		client: string | null,
		key: keyof BudgetCaps,
		next: number | null,
	) {
		onEdit((c) => withCap(c, client, key, next));
	}

	function addAgent() {
		const id = newAgent.trim().toLowerCase();
		if (!/^[a-z0-9._:-]{1,64}$/.test(id) || cfg.perClient[id]) return;
		onEdit((c) => ({
			...c,
			perClient: { ...c.perClient, [id]: { ...EMPTY_CAPS } },
		}));
		setNewAgent("");
	}

	function removeAgent(id: string) {
		onEdit((c) => {
			const next = { ...c.perClient };
			delete next[id];
			return { ...c, perClient: next };
		});
	}

	const renderRow = (client: string | null, label: string) => (
		<CapRow
			key={client ?? "__global"}
			client={client}
			label={label}
			caps={client === null ? cfg.global : (cfg.perClient[client] ?? EMPTY_CAPS)}
			spend={spendForClient(snapshot, client)}
			metric={metric}
			busy={busy}
			onSetCap={setCap}
			onRemove={removeAgent}
		/>
	);

	return (
		<>
			<CapsCard
				metric={metric}
				setMetric={setMetric}
				dirty={dirty}
				busy={busy}
				onSave={onSave}
				onReset={onReset}
				clientIds={clientIds}
				renderRow={renderRow}
				newAgent={newAgent}
				setNewAgent={setNewAgent}
				onAddAgent={addAgent}
			/>
			<PolicyCard cfg={cfg} busy={busy} onEdit={onEdit} />
		</>
	);
}

function spendForClient(snapshot: BudgetSnapshot | null, client: string | null): BudgetSpend | null {
	if (!snapshot) return null;
	if (client === null) return snapshot.global.spend;
	return snapshot.clients.find((c) => c.client === client)?.spend ?? null;
}

function withCap(
	c: BudgetConfig,
	client: string | null,
	key: keyof BudgetCaps,
	next: number | null,
): BudgetConfig {
	if (client === null) {
		return { ...c, global: { ...c.global, [key]: next } };
	}
	const caps = c.perClient[client] ?? { ...EMPTY_CAPS };
	return {
		...c,
		perClient: { ...c.perClient, [client]: { ...caps, [key]: next } },
	};
}

interface CapRowProps {
	client: string | null;
	label: string;
	caps: BudgetCaps;
	spend: BudgetSpend | null;
	metric: MetricToggle;
	busy: boolean;
	onSetCap: (client: string | null, key: keyof BudgetCaps, next: number | null) => void;
	onRemove: (id: string) => void;
}

function CapCell({ w, row }: { w: { key: keyof BudgetCaps }; row: CapRowProps }) {
	const { client, caps, spend, metric, busy } = row;
	const activeSpendForCap =
		metric === "usd" ? USD_SPEND_FOR_CAP : CALLS_SPEND_FOR_CAP;
	const spendKey = activeSpendForCap[w.key];
	const sval = spend && spendKey !== undefined ? spend[spendKey] : null;
	const CapField = metric === "usd" ? CapInput : CountCapInput;
	return (
		<TableCell className="align-top">
			<CapField
				value={caps[w.key]}
				disabled={busy}
				onCommit={(n) => row.onSetCap(client, w.key, n)}
			/>
			{sval !== null && sval !== undefined && (
				<div className="mt-1 font-mono text-[10px] text-[var(--color-fg-3)]">
					{metric === "usd" ? `now ${fmtUsd(sval)}` : `now ${fmtCount(sval)}`}
				</div>
			)}
		</TableCell>
	);
}

function CapRow(props: CapRowProps) {
	const { client, label, metric } = props;
	const activeWindows = metric === "usd" ? USD_WINDOWS : CALLS_WINDOWS;
	return (
		<TableRow>
			<TableCell className="align-top">
				<div className="flex items-center gap-2">
					<span className="font-mono text-(length:--text-xs) text-[var(--color-fg-0)]">
						{label}
					</span>
					{client !== null && (
						<Button
							variant="ghost"
							size="sm"
							onClick={() => props.onRemove(client)}
							title={`Remove per-agent cap row for "${client}".`}
							className="text-[11px]"
						>
							remove
						</Button>
					)}
				</div>
			</TableCell>
			{activeWindows.map((w) => (
				<CapCell key={w.key} w={w} row={props} />
			))}
		</TableRow>
	);
}

interface CapsCardProps {
	metric: MetricToggle;
	setMetric: (m: MetricToggle) => void;
	dirty: boolean;
	busy: boolean;
	onSave: () => void;
	onReset: () => void;
	clientIds: string[];
	renderRow: (client: string | null, label: string) => React.ReactNode;
	newAgent: string;
	setNewAgent: (v: string) => void;
	onAddAgent: () => void;
}

function CapsCardHeader({ dirty, busy, onSave, onReset }: Pick<CapsCardProps, "dirty" | "busy" | "onSave" | "onReset">) {
	return (
		<CardHeader>
			<span className="text-[13px] font-semibold text-[var(--color-fg-0)]">
				Caps by agent and window
			</span>
			<div className="flex items-center gap-2">
				{dirty && (
					<Button
						variant="ghost"
						size="sm"
						disabled={busy}
						onClick={onReset}
					>
						Discard
					</Button>
				)}
				<Button
					variant="primary"
					size="sm"
					disabled={busy || !dirty}
					onClick={onSave}
				>
					{busy ? "Saving…" : "Save limits"}
				</Button>
			</div>
		</CardHeader>
	);
}

function CapsCard(p: CapsCardProps) {
	const activeWindows = p.metric === "usd" ? USD_WINDOWS : CALLS_WINDOWS;
	return (
		<Card>
			<CapsCardHeader dirty={p.dirty} busy={p.busy} onSave={p.onSave} onReset={p.onReset} />
			<CardContent className="overflow-auto">
				<div className="mb-3 w-fit">
					<Tabs<MetricToggle>
						aria-label="Cap metric"
						items={[
							{
								value: "usd",
								label: "$ Spend",
								title: "Show dollar spend caps (USD) in the cap table.",
							},
							{
								value: "calls",
								label: "# Actions",
								title: "Show governed tool call (action) count caps in the cap table.",
							},
						]}
						value={p.metric}
						onChange={p.setMetric}
					/>
				</div>

				<Table className="text-left text-(length:--text-xs)">
					<TableHeader>
						<TableRow>
							<TableHead className="text-[10px] uppercase tracking-wider">
								Scope
							</TableHead>
							{activeWindows.map((w) => (
								<TableHead
									key={w.key}
									className="text-[10px] uppercase tracking-wider"
								>
									{w.label}
								</TableHead>
							))}
						</TableRow>
					</TableHeader>
					<TableBody>
						{p.renderRow(null, "global (all agents)")}
						{p.clientIds.map((id) => p.renderRow(id, id))}
					</TableBody>
				</Table>

				<div className="mt-3 flex items-center gap-2">
					<Input
						aria-label="New agent id"
						controlSize="sm"
						type="text"
						value={p.newAgent}
						placeholder="agent id (e.g. codex)"
						onChange={(e) => p.setNewAgent(e.target.value)}
						onKeyDown={(e) => {
							if (e.key === "Enter") p.onAddAgent();
						}}
						className="w-44 font-mono"
					/>
					<Button variant="secondary" size="sm" onClick={p.onAddAgent}>
						Add agent cap
					</Button>
					<span className="text-[11px] text-[var(--color-fg-3)]">
						Known ids: claude-code · codex · cursor
					</span>
				</div>
			</CardContent>
		</Card>
	);
}

function warnFromInput(raw: string): number {
	return Math.min(1, Math.max(0.01, Number(raw) / 100));
}

function PolicyCard({ cfg, busy, onEdit }: { cfg: BudgetConfig; busy: boolean; onEdit: (mutate: (c: BudgetConfig) => BudgetConfig) => void }) {
	return (
		<Card>
			<CardHeader>
				<span className="text-[13px] font-semibold text-[var(--color-fg-0)]">
					Warn threshold &amp; policy
				</span>
			</CardHeader>
			<CardContent className="flex flex-col gap-3 overflow-visible">
				<div className="flex items-center gap-2 text-(length:--text-xs) text-[var(--color-fg-2)]">
					<span>Warn at</span>
					<Input
						aria-label="Warn threshold percent"
						controlSize="sm"
						type="number"
						min="1"
						max="100"
						step="1"
						disabled={busy}
						value={Math.round(cfg.warnAtPct * 100)}
						onChange={(e) =>
							onEdit((c) => ({ ...c, warnAtPct: warnFromInput(e.target.value) }))
						}
						className="w-16 font-mono"
					/>
					<span>% of any cap.</span>
				</div>
				<p className="text-[11px] leading-snug text-[var(--color-fg-3)]">
					Enforcement runs at the eval gate after the normal rule pass: over a
					cap → blocked (enforce) or asked (warn); past the warn threshold →
					asked. Spend is the directional estimate from{" "}
					<code className="font-mono">ssg cost summary</code>; action counts
					are the raw eval-call totals from the cost ledger. The daemon
					re-reads this policy within ~2s of a save.
				</p>
				<CodeBlock className="text-[10px]">
					{JSON.stringify(
						{
							mode: cfg.mode,
							warnAtPct: cfg.warnAtPct,
							global: cfg.global,
							perClient: cfg.perClient,
						},
						null,
						2,
					)}
				</CodeBlock>
			</CardContent>
		</Card>
	);
}
