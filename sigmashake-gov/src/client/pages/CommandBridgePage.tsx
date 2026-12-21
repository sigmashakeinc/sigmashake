import {
	lazy,
	memo,
	Suspense,
	useCallback,
	useEffect,
	useLayoutEffect,
	useMemo,
	useRef,
	useState,
} from "react";
import type { EvalBurst } from "../core/eval-burst";
import type { LivingGraphCanvasProps } from "../components/graph/living/LivingGraphCanvas";
import type { LivingNode } from "../components/graph/living/living-graph-model";
import { mergeStreamIntoFeed } from "../components/graph/living/living-peers";
import {
	mergeLivingBursts,
	useLivingFeed,
} from "../components/graph/living/useLivingFeed";
import { GridLayout } from "../components/grid-layout/GridLayout";
import { LayoutToolbar } from "../components/grid-layout/LayoutToolbar";
import type { PanelId } from "../components/grid-layout/types";
import { useLayoutManager } from "../components/grid-layout/useLayoutManager";
import { ActivationChecklist } from "../components/ActivationChecklist";
import { MaintenanceNotifications } from "../components/MaintenanceNotifications";
import { ClickSpark, CountUp, ElectricBorder } from "../components/bits";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Card, CardContent, CardHeader } from "../components/ui/card";
import { Eyebrow } from "../components/ui/section-header";
import { DecisionMix } from "../components/ui/decision-mix";
import { HeroMetric } from "../components/ui/hero-metric";
import { LatencyTrace } from "../components/ui/latency-trace";
import { StreamingSparkline } from "../components/ui/streaming-sparkline";
import { SystemPulse } from "../components/ui/system-pulse";
import { TelemetryFeed } from "../components/ui/telemetry-feed";
import { ToolUseByDecision } from "../components/ui/ToolUseByDecision";
import {
	useEvalBurst,
	useEvalBurstBuffer,
	useEvalBurstSeq,
} from "../hooks/useEvalBurst";
import { useActivationChecklist } from "../hooks/useActivationChecklist";
import { useActiveProject, withProject } from "../hooks/useActiveProject";
import { useFetch } from "../hooks/useFetch";
import {
	auditLogAtCap,
	computeLiveCounters,
	countersHydrated,
	type LiveCounters,
	type Stats,
} from "./command-bridge-counters";
import { useKeptAnswer } from "../hooks/useKeptAnswer";
import { useReveal } from "../hooks/useReveal";
import { useSseEvents } from "../hooks/useSseEvents";
import { hydrateRingNow } from "../hooks/sseStore";
import { csrfHeaders } from "../lib/csrf";
import { homeSinceMs, isHomeKicked, kickedSinceMs } from "../lib/home-kick";
import { after } from "../lib/timers";
import { createKeptAnswer } from "../lib/kept-answer";
import { loadChunk } from "../lib/load-chunk";
import { sharedGet } from "../lib/shared-get";
import { extractCommand } from "../lib/utils";
import { roleLimit, useCan } from "../lib/whoami";

const loadLivingGraphCanvas = () => import("../components/graph/living/LivingGraphCanvas");
const LivingGraphCanvas = lazy(() =>
	loadChunk(loadLivingGraphCanvas).then((m) => ({ default: m.LivingGraphCanvas })),
);

interface DaemonMetricsMini {
	cpu_pct?: number;
	memory_rss_mb?: number;
	heap_used_mb?: number;
	heap_total_mb?: number;
	uptime_ms?: number;
	evals_total?: number;
	decisions?: {
		allow: number;
		block: number;
		log: number;
		ask: number;
		force: number;
		shadow: number;
	};
	latency?: {
		samples: number;
		p50_ns: number;
		p95_ns: number;
		p99_ns: number;
		max_ns: number;
	};
	history?: {
		cpu_pct: number[];
		memory_rss_mb: number[];
	};
}

interface LimitsMini {
	config: { cpuLimitPct: number; memoryLimitMb: number };
	breaches: { cpu: boolean; memory: boolean };
}

interface PendingItem {
	id: string;
	ruleId: string;
	ruleMessage: string;
	prompt: string | null;
	toolCall: { tool: string; input: unknown };
}

interface BlockedCommand {
	tool: string;
	input: string;
	decision: string;
	rule_id: string | null;
	source_file: string | null;
	timestamp: number;
	duration_ns: number | null;
	rules_evaluated: number | null;
	repeat_count: number;
}

interface RulesStatsResponse {
	window: string;
	stats: Record<
		string,
		{ hits: number; lastSeen: number; avgDurationMs: number }
	>;
}

interface RuleWriteEnforcement {
	level: string;
	description?: string;
}

interface TopRule {
	rule_id: string;
	count: number;
	decision: string;
}

interface TopRulesResponse {
	rows: TopRule[];
}

interface SessionListEntry {
	session_key: string;
	client: string;
	started_at: number;
	evals: number;
	blocked: number;
	is_active: boolean;
}

interface SessionsListEnvelope {
	sessions: SessionListEntry[];
	total: number;
}

interface RecentAdapter {
	id: string;
	name?: string;
	detected?: boolean;
	active?: boolean;
	last_seen?: number;
}

interface RecentAdaptersResponse {
	adapters: RecentAdapter[];
}

interface ActivityTailEntry {
	id: string;
	tool: string;
	decision: string;
	timestamp: number;
	rule_id?: string | null;
}

interface ModeResponse {
	mode: string;
}

interface SetupStatusMini {
	db?: {
		audit_rows?: number;
		audit_max_rows?: number;
	};
}

function formatNs(ns: number): string {
	if (!Number.isFinite(ns) || ns <= 0) return "—";
	if (ns < 1_000) return `${ns} ns`;
	if (ns < 1_000_000) return `${(ns / 1000).toFixed(1)} µs`;
	return `${(ns / 1_000_000).toFixed(2)} ms`;
}

export async function decide(
	id: string,
	decision: "allow" | "block",
): Promise<string | null> {
	try {
		const res = await fetch(
			`/api/decide/${encodeURIComponent(id)}?decision=${decision}`,
			{ method: "POST", headers: csrfHeaders() },
		);
		if (res.ok) return null;
		if (res.status === 404 || res.status === 410) {
			return GONE_NOTE;
		}
		return `Could not ${decision} the tool call (HTTP ${res.status}).`;
	} catch (e) {
		const why = e instanceof Error ? e.message : "network error";
		return `Could not ${decision} the tool call (${why}).`;
	}
}

export const GONE_NOTE = "That approval was already decided or timed out.";

export async function settleDecision(
	id: string,
	decision: "allow" | "block",
	h: {
		onGone: (note: string) => void;
		onError: (text: string | null) => void;
		onDone: () => void;
	},
): Promise<void> {
	const result = await decide(id, decision);
	if (result === GONE_NOTE) {
		h.onError(null);
		h.onGone(result);
	} else {
		h.onError(result);
	}
	h.onDone();
}

export function GoneNote({
	note,
	onSetNote,
}: {
	note: string | null;
	onSetNote: (note: string | null) => void;
}) {
	if (!note) return null;
	return (
		<p
			role="status"
			className="text-[11px] font-mono text-[var(--color-fg-2)] pb-2"
		>
			{note}{" "}
			<button
				type="button"
				className="underline rounded-[var(--ss-radius-sm)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)]"
				onClick={() => onSetNote(null)}
			>
				dismiss
			</button>
		</p>
	);
}

function DecideButtons({
	id,
	onDone,
	onGone,
}: {
	id: string;
	onDone: () => void;
	onGone: (note: string) => void;
}) {
	const [error, setError] = useState<string | null>(null);
	const canApprove = useCan("approve");
	const click = (decision: "allow" | "block") =>
		settleDecision(id, decision, { onGone, onError: setError, onDone });
	return (
		<div className="flex flex-col items-end gap-1 shrink-0">
			<div className="flex gap-1">
				<Button
					size="sm"
					variant="primary"
					disabled={!canApprove}
					title={roleLimit("approve")}
					onClick={() => void click("allow")}
				>
					allow
				</Button>
				<Button
					size="sm"
					variant="ghost"
					disabled={!canApprove}
					title={roleLimit("approve")}
					onClick={() => void click("block")}
				>
					block
				</Button>
			</div>
			{error ? (
				<p
					role="alert"
					className="text-[11px] font-mono text-[var(--color-fg-2)] max-w-[16rem] text-right"
				>
					{error}
				</p>
			) : null}
		</div>
	);
}

export function PendingApprovalsPanel({
	pending,
	onRefetch,
}: {
	pending: PendingItem[] | null | undefined;
	onRefetch: () => void;
}) {
	const [goneNote, setGoneNote] = useState<string | null>(null);
	const count = pending?.length ?? 0;
	return (
		<Card className="h-full">
			<CardHeader>
				<Eyebrow>pending approvals</Eyebrow>
				<Badge variant={count > 0 ? "amber" : "gray"}>
					<CountUp to={count} duration={0.6} />
				</Badge>
			</CardHeader>
			<CardContent>
				<GoneNote note={goneNote} onSetNote={setGoneNote} />
				{pending && count > 0 ? (
					<ul className="space-y-2">
						{pending.slice(0, 5).map((p) => (
							<li
								key={p.id}
								className="flex items-center justify-between gap-2 border-b border-[var(--color-line-0)] last:border-b-0 py-1.5 text-[12px] font-mono"
							>
								<div className="min-w-0 flex-1">
									<div className="text-[var(--color-fg-1)] truncate">
										{p.toolCall.tool} · {p.ruleId}
									</div>
									<div className="text-[var(--color-fg-3)] text-[11px] truncate">
										{extractCommand(
											p.toolCall.tool,
											JSON.stringify(p.toolCall.input ?? {}),
										)}
									</div>
								</div>
								<DecideButtons
									id={p.id}
									onDone={onRefetch}
									onGone={setGoneNote}
								/>
							</li>
						))}
					</ul>
				) : (
					<p className="text-[11px] font-mono text-[var(--color-fg-4)] py-3 text-center">
						— no pending approvals —
					</p>
				)}
			</CardContent>
		</Card>
	);
}

const ALL_FILTER = (_b: { decision: string }) => true;
const FILTER_ALLOW = (b: { decision: string }) => b.decision === "allow";
const FILTER_BLOCK = (b: { decision: string }) => b.decision === "block";
const FILTER_ASK = (b: { decision: string }) => b.decision === "ask";
const FILTER_FORCE = (b: { decision: string }) => b.decision === "force";
const FILTER_LOG = (b: { decision: string }) => b.decision === "log";

const LIVING_SIGNAL_EVENTS = [
	"eval-burst",
	"counters-updated",
	"activity-updated",
];
const GRAPH_INSIGHTS_MAX_ROWS = 1200;

function rolling24hSinceMs(): number {
	return homeSinceMs();
}

function goToApprovals() {
	history.pushState(null, "", "/approvals");
	window.dispatchEvent(new PopStateEvent("popstate"));
}

export function TaskStrip({ pendingCount }: { pendingCount: number }) {
	const hasWork = pendingCount > 0;
	const strip = (
		<Card
			role="status"
			aria-live="polite"
			data-motion="enter"
			className={`ss-task-strip sigma-glass flex-row items-center gap-4 p-4 ${
				hasWork
					? "border-[var(--color-brand)] !bg-[var(--color-accent-tint)]"
					: ""
			}`}
		>
			<span
				aria-hidden="true"
				className="h-2.5 w-2.5 shrink-0 rounded-full"
				style={{
					background: hasWork
						? "var(--color-brand)"
						: "var(--color-decision-allow)",
				}}
			/>
			<div className="min-w-0 flex-1">
				<div className="font-semibold text-[var(--color-fg-0)]">
					{hasWork
						? `${pendingCount} tool ${pendingCount === 1 ? "call" : "calls"} waiting for your decision`
						: "You're all caught up"}
				</div>
				<div className="text-[13px] text-[var(--color-fg-2)]">
					{hasWork
						? "Approve or block them so your agents can continue."
						: "No tool calls are waiting. New requests appear here the moment an agent asks."}
				</div>
			</div>
			<span className="shrink-0 inline-block">
				<ClickSpark sparkColor="var(--color-brand)">
					<Button
						variant={hasWork ? "primary" : "secondary"}
						onClick={goToApprovals}
					>
						{hasWork ? "Review pending →" : "View approvals"}
					</Button>
				</ClickSpark>
			</span>
		</Card>
	);
	return hasWork ? (
		<ElectricBorder color="var(--color-brand)" borderRadius={2}>
			{strip}
		</ElectricBorder>
	) : (
		strip
	);
}

function nearestScrollContainer(el: HTMLElement | null): HTMLElement | null {
	for (let node = el?.parentElement ?? null; node; node = node.parentElement) {
		const overflowY = getComputedStyle(node).overflowY;
		if ((overflowY === "auto" || overflowY === "scroll") && node.scrollHeight > node.clientHeight) {
			return node;
		}
	}
	return null;
}

type Burst = ReturnType<typeof useEvalBurst>;
type BurstBuffer = ReturnType<typeof useEvalBurstBuffer>;
type LivingFeed = ReturnType<typeof useLivingFeed>;
type LivingSelection = { node: LivingNode; burst: EvalBurst | null } | null;

function decisionVariant(d: string): "red" | "amber" | "green" | "gray" {
	if (d === "block" || d === "force") return "red";
	if (d === "ask") return "amber";
	return d === "allow" ? "green" : "gray";
}

function ruleDecisionVariant(d: string): "red" | "amber" | "gray" {
	if (d === "block" || d === "force") return "red";
	return d === "ask" ? "amber" : "gray";
}

function EmptyNote({ children }: { children: string }) {
	return (
		<p className="text-[11px] font-mono text-[var(--color-fg-4)] py-3 text-center">
			{children}
		</p>
	);
}

function formatCappedTotal(n: number): string {
	return `≥${Math.max(0, Math.round(n)).toLocaleString()}`;
}

function totalSub(auditAtCap: boolean, burst: Burst): string | undefined {
	if (auditAtCap) return "retention cap hit";
	return burst && burst.counters.total > 0 ? formatNs(burst.duration_ns) : undefined;
}

interface HeroMetricsPanelProps {
	liveCounters: LiveCounters;
	countersReady: boolean;
	countersBusy: boolean;
	auditAtCap: boolean;
	burst: Burst;
	buffer: BurstBuffer;
}

function HeroMetricsPanel({ liveCounters, countersReady, countersBusy, auditAtCap, burst, buffer }: HeroMetricsPanelProps) {
	return (
		<div className="sigma-glass grid-bleed rounded-sm border border-[var(--color-line-1)] p-3 h-full">
			<div
				className="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-6 gap-3 h-full"
				role={countersBusy ? "status" : undefined}
				aria-busy={countersBusy ? "true" : undefined}
			>
				<HeroMetric
					label="Total · 24h"
					value={liveCounters.total}
					pending={!countersReady}
					href="/monitor"
					tone="amber"
					title={
						auditAtCap
							? "Last 24 hours — audit log retention cap reached; true total may be higher"
							: "Last 24 hours"
					}
					format={auditAtCap ? formatCappedTotal : undefined}
					sub={totalSub(auditAtCap, burst)}
					burstRing={buffer}
					filter={ALL_FILTER}
				/>
				<HeroMetric
					label="Allow"
					value={liveCounters.allow}
					pending={!countersReady}
					href="/monitor"
					tone="green"
					title="Last 24 hours"
					burstRing={buffer}
					filter={FILTER_ALLOW}
				/>
				<HeroMetric
					label="Block"
					value={liveCounters.block}
					pending={!countersReady}
					href="/monitor"
					tone="red"
					title="Last 24 hours"
					burstRing={buffer}
					filter={FILTER_BLOCK}
				/>
				<HeroMetric
					label="Ask"
					value={liveCounters.ask}
					pending={!countersReady}
					href="/monitor"
					tone="amber"
					title="Last 24 hours"
					burstRing={buffer}
					filter={FILTER_ASK}
				/>
				<HeroMetric
					label="Force"
					value={liveCounters.force}
					pending={!countersReady}
					href="/monitor"
					tone="blue"
					title="Last 24 hours"
					burstRing={buffer}
					filter={FILTER_FORCE}
				/>
				<HeroMetric
					label="Log"
					value={liveCounters.log}
					pending={!countersReady}
					href="/monitor"
					tone="purple"
					title="Last 24 hours"
					burstRing={buffer}
					filter={FILTER_LOG}
				/>
			</div>
		</div>
	);
}

function LivingGraphStatus({ livingFeed, count }: { livingFeed: LivingFeed; count: number }) {
	if (livingFeed.status === "locked") return <Badge variant="amber">locked</Badge>;
	return (
		<span className="flex items-center gap-1 text-[10px] font-mono text-[var(--color-fg-4)]">
			<span aria-hidden="true" className="size-2 rounded-full bg-[var(--ds-decision-allow)] motion-safe:animate-pulse" />
			{count}
		</span>
	);
}

function LockedGraph({ livingFeed }: { livingFeed: LivingFeed }) {
	return (
		<div
			role="status"
			className="flex-1 min-w-[220px] flex flex-col items-center justify-center text-center px-4"
			style={{ minHeight: 160 }}
		>
			<Eyebrow className="mb-1.5">
				living graph · locked
			</Eyebrow>
			<p className="text-[11px] font-mono text-[var(--color-fg-3)] max-w-[280px]">
				{livingFeed.message ?? "The live graph feed is not available. Check that you are signed in."}
			</p>
		</div>
	);
}

function SelectionDetail({ selection }: { selection: NonNullable<LivingSelection> }) {
	const { node } = selection;
	return (
		<div className="space-y-2">
			<div className="flex items-center gap-2 flex-wrap">
				<span className="font-mono text-[11px] font-semibold text-[var(--color-fg-0)] truncate">
					{node.label}
				</span>
				<Badge variant="gray">{node.kind}</Badge>
				{node.lastDecision && (
					<Badge variant={decisionVariant(node.lastDecision)}>
						{node.lastDecision}
					</Badge>
				)}
			</div>
			<p className="text-[10.5px] font-mono text-[var(--color-fg-3)]">
				{node.count.toLocaleString()} touch
				{node.count === 1 ? "" : "es"}
				{node.sessionKey ? ` · ${node.sessionKey}` : ""}
			</p>
			<p className="text-[10.5px] text-[var(--color-fg-4)] leading-relaxed border-t border-[var(--color-line-0)] pt-2">
				Rule-trace detail isn&apos;t available on the live
				stream for this node yet — this panel shows what the
				graph feed itself knows.
			</p>
		</div>
	);
}

function GraphInspectorDock({ selection }: { selection: LivingSelection }) {
	return (
		<section
			aria-label="Graph inspector"
			className="flex-1 basis-[200px] min-w-[180px] min-h-[160px] flex flex-col rounded-sm border border-[var(--color-line-0)] bg-[var(--color-surface-0)]/60 overflow-y-auto p-2.5"
		>
			{selection ? (
				<SelectionDetail selection={selection} />
			) : (
				<p className="text-[11px] font-mono text-[var(--color-fg-4)] text-center py-4">
					Select a node to inspect its decision.
				</p>
			)}
		</section>
	);
}

interface GraphPanelProps {
	livingFeed: LivingFeed;
	burstCount: number;
	selection: LivingSelection;
	canvasProps: LivingGraphCanvasProps;
	canvasReady: boolean;
}

function GraphPanelBody({ livingFeed, selection, canvasProps, canvasReady }: Omit<GraphPanelProps, "burstCount">) {
	if (livingFeed.status === "locked") return <LockedGraph livingFeed={livingFeed} />;
	return (
		<>
			<div className="flex-[3] basis-[320px] min-w-[220px] min-h-[200px] relative rounded-sm border border-[var(--color-line-0)] overflow-hidden">
				{canvasReady ? (
					<Suspense fallback={null}>
						<LivingGraphCanvas {...canvasProps} />
					</Suspense>
				) : null}
			</div>
			<GraphInspectorDock selection={selection} />
		</>
	);
}

function GraphPanel({ livingFeed, burstCount, selection, canvasProps, canvasReady }: GraphPanelProps) {
	return (
		<Card className="h-full">
			<CardHeader className="justify-start py-1.5">
				<Eyebrow>
					graph · live
				</Eyebrow>
				<LivingGraphStatus livingFeed={livingFeed} count={burstCount} />
				<span className="flex-1" />
				<a
					href="/graph"
					className="text-[10px] font-mono uppercase tracking-wider text-[var(--ds-link)] underline-offset-2 hover:underline"
					title="Open full /graph page"
				>
					expand ↗
				</a>
			</CardHeader>
			<div className="flex-1 min-h-0 flex flex-wrap gap-2 p-1.5">
				<GraphPanelBody
					livingFeed={livingFeed}
					selection={selection}
					canvasProps={canvasProps}
					canvasReady={canvasReady}
				/>
			</div>
		</Card>
	);
}

function ThroughputPanel({ evalsPerSec }: { evalsPerSec: number }) {
	return (
		<Card className="h-full">
			<CardHeader>
				<Eyebrow>throughput · evals/s</Eyebrow>
				<Badge variant="blue">{evalsPerSec.toFixed(1)}/s</Badge>
			</CardHeader>
			<CardContent>
				<StreamingSparkline
					value={evalsPerSec}
					width={360}
					height={96}
					windowMs={60_000}
					className="w-full"
				/>
				<Eyebrow className="mt-2 text-center">
					60-second rolling window
				</Eyebrow>
			</CardContent>
		</Card>
	);
}

function DecisionMixPanel({ liveCounters, countersReady, checklistDismissed }: { liveCounters: LiveCounters; countersReady: boolean; checklistDismissed: boolean }) {
	return (
		<Card className="h-full">
			<CardHeader>
				<Eyebrow>decision mix</Eyebrow>
				<Badge variant="gray">
					{countersReady ? liveCounters.total.toLocaleString() : "—"}
				</Badge>
			</CardHeader>
			<CardContent>
				<DecisionMix
					counters={{
						allow: liveCounters.allow,
						block: liveCounters.block,
						ask: liveCounters.ask,
						log: liveCounters.log,
						force: liveCounters.force,
						shadow: liveCounters.shadow,
					}}
				/>
				{countersReady && liveCounters.total === 0 && (
					<p className="text-[12px] text-[var(--color-fg-2)] mt-2 leading-relaxed">
						SigmaShake governs what your AI agents are allowed to do —
						nothing has been evaluated yet.
						{!checklistDismissed && (
							<>
								{" "}
								<a
									href="#activation-checklist"
									className="text-[var(--color-brand-text)] hover:underline"
								>
									Follow the checklist above
								</a>{" "}
								to see your first decision.
							</>
						)}
					</p>
				)}
			</CardContent>
		</Card>
	);
}

function ToolDecisionPanel({ buffer }: { buffer: BurstBuffer }) {
	return (
		<Card className="h-full">
			<CardHeader>
				<Eyebrow>tool use · by decision</Eyebrow>
				<Badge variant="gray">{buffer.length.toLocaleString()}</Badge>
			</CardHeader>
			<CardContent>
				<ToolUseByDecision bursts={buffer} limit={8} />
			</CardContent>
		</Card>
	);
}

function TelemetryPanel({ buffer }: { buffer: BurstBuffer }) {
	return (
		<Card variant="flush" className="h-full flex flex-col">
			<CardHeader>
				<Eyebrow>telemetry · live · newest first</Eyebrow>
				<span className="text-[10px] font-mono text-[var(--color-fg-3)]">
					hover to pause · scroll for history · {buffer.length} events
					buffered
				</span>
			</CardHeader>
			<CardContent
				className="p-0 flex-1 min-h-0"
				tabIndex={0}
				role="region"
				aria-label="Telemetry panel"
			>
				<TelemetryFeed
					variant="decision"
					bursts={buffer}
					windowSize={80}
					height={360}
					className="border-0 rounded-none"
				/>
			</CardContent>
		</Card>
	);
}

interface SystemPulsePanelProps {
	metrics: DaemonMetricsMini | null | undefined;
	limits: LimitsMini | null | undefined;
	cpuSeries: number[];
	memSeries: number[];
	heapSeries: number[];
}

function pulseValues(metrics: DaemonMetricsMini | null | undefined) {
	const m: DaemonMetricsMini = metrics ?? {};
	return {
		cpuPct: m.cpu_pct ?? 0,
		memMb: m.memory_rss_mb ?? 0,
		heapUsedMb: m.heap_used_mb ?? 0,
		heapTotalMb: m.heap_total_mb ?? 0,
		uptimeSec: (m.uptime_ms ?? 0) / 1000,
	};
}

function SystemPulsePanel({ metrics, limits, cpuSeries, memSeries, heapSeries }: SystemPulsePanelProps) {
	const v = pulseValues(metrics);
	return (
		<SystemPulse
			cpuPct={v.cpuPct}
			cpuSeries={cpuSeries}
			cpuLimit={limits?.config.cpuLimitPct}
			memMb={v.memMb}
			memSeries={memSeries}
			memLimit={limits?.config.memoryLimitMb}
			heapUsedMb={v.heapUsedMb}
			heapTotalMb={v.heapTotalMb}
			heapSeries={heapSeries}
			uptimeSec={v.uptimeSec}
		/>
	);
}

function BlockedRows({ blocked }: { blocked: BlockedCommand[] }) {
	return (
		<ul className="space-y-1.5">
			{blocked.slice(0, 6).map((b, i) => (
				<li
					key={`${b.timestamp}-${i}`}
					className="flex items-center gap-2 text-[12px] font-mono border-b border-[var(--color-line-0)] last:border-b-0 py-1.5"
				>
					<Badge variant={b.decision === "force" ? "amber" : "red"}>
						{b.decision}
					</Badge>
					<span className="text-[var(--color-fg-1)] truncate flex-1">
						{extractCommand(b.tool, b.input)}
					</span>
					<span className="text-[var(--color-fg-3)] truncate text-[11px] max-w-[120px]">
						{b.rule_id ?? "—"}
					</span>
				</li>
			))}
		</ul>
	);
}

function RecentBlocksPanel({ blocked }: { blocked: BlockedCommand[] | null | undefined }) {
	const hasBlocks = !!blocked && blocked.length > 0;
	const card = (
		<Card className="h-full">
			<CardHeader>
				<Eyebrow>recent blocks &amp; forces</Eyebrow>
				<Badge variant={hasBlocks ? "red" : "gray"}>
					<CountUp to={blocked?.length ?? 0} duration={0.6} />
				</Badge>
			</CardHeader>
			<CardContent>
				{blocked && hasBlocks ? (
					<BlockedRows blocked={blocked} />
				) : (
					<EmptyNote>— no recent blocks —</EmptyNote>
				)}
			</CardContent>
		</Card>
	);
	return hasBlocks ? (
		<ElectricBorder
			className="h-full"
			color="var(--color-decision-block)"
			borderRadius={6}
		>
			{card}
		</ElectricBorder>
	) : (
		card
	);
}

function RuleRow({ r }: { r: TopRule }) {
	return (
		<li className="flex items-center gap-2 text-[12px] font-mono border-b border-[var(--color-line-0)] last:border-b-0 py-1">
			<Badge variant={ruleDecisionVariant(r.decision)}>{r.decision}</Badge>
			<span className="truncate flex-1 text-[var(--color-fg-1)]">
				{r.rule_id}
			</span>
			<span className="text-[var(--color-fg-3)] shrink-0">
				{r.count.toLocaleString()}
			</span>
		</li>
	);
}

interface RulesSummaryPanelProps {
	rulesStats: RulesStatsResponse | null | undefined;
	ruleWriteEnforcement: RuleWriteEnforcement | null | undefined;
	topRules: TopRulesResponse | null | undefined;
}

function RulesSummaryPanel({ rulesStats, ruleWriteEnforcement, topRules }: RulesSummaryPanelProps) {
	const statsEntries = Object.entries(rulesStats?.stats ?? {});
	const totalRules = statsEntries.length;
	const hitRules = statsEntries.filter(([, s]) => s.hits > 0).length;
	const topRuleRows = (topRules?.rows ?? []).slice(0, 5);
	const enfLevel = ruleWriteEnforcement?.level ?? "—";
	return (
		<Card className="h-full">
			<CardHeader>
				<Eyebrow>rules &amp; enforcement</Eyebrow>
				<Badge variant="gray">{totalRules} rules</Badge>
			</CardHeader>
			<CardContent>
				<div className="flex gap-4 mb-3 text-[11px] font-mono text-[var(--color-fg-2)]">
					<span>
						<span className="text-[var(--color-fg-0)] font-semibold">
							{hitRules}
						</span>{" "}
						triggered
					</span>
					<span>
						write:{" "}
						<span className="text-[var(--color-fg-0)]">{enfLevel}</span>
					</span>
				</div>
				{topRuleRows.length > 0 ? (
					<ul className="space-y-1">
						{topRuleRows.map((r) => (
							<RuleRow key={r.rule_id} r={r} />
						))}
					</ul>
				) : (
					<EmptyNote>— no triggered rules —</EmptyNote>
				)}
			</CardContent>
		</Card>
	);
}

function ActiveDot() {
	return (
		<span
			className="h-1.5 w-1.5 rounded-full bg-[var(--color-decision-allow)] shrink-0"
			title="active"
		/>
	);
}

function SessionRow({ s }: { s: SessionListEntry }) {
	return (
		<li className="flex items-center gap-2 text-[12px] font-mono border-b border-[var(--color-line-0)] last:border-b-0 py-1">
			{s.is_active && <ActiveDot />}
			<span className="truncate flex-1 text-[var(--color-fg-1)]">
				{s.client}
			</span>
			<span className="text-[var(--color-fg-3)] shrink-0">
				{s.evals.toLocaleString()} evals
			</span>
			{s.blocked > 0 && <Badge variant="red">{s.blocked}</Badge>}
		</li>
	);
}

function SessionsPanel({ sessionsList }: { sessionsList: SessionsListEnvelope | null | undefined }) {
	const rows = (sessionsList?.sessions ?? []).slice(0, 6);
	const total = sessionsList?.total ?? 0;
	return (
		<Card className="h-full">
			<CardHeader>
				<Eyebrow>recent sessions</Eyebrow>
				<Badge variant="gray">{total}</Badge>
			</CardHeader>
			<CardContent>
				{rows.length > 0 ? (
					<ul className="space-y-1">
						{rows.map((s) => (
							<SessionRow key={s.session_key} s={s} />
						))}
					</ul>
				) : (
					<EmptyNote>— no sessions recorded —</EmptyNote>
				)}
			</CardContent>
		</Card>
	);
}

function AdapterRow({ a }: { a: RecentAdapter }) {
	return (
		<li className="flex items-center gap-2 text-[12px] font-mono border-b border-[var(--color-line-0)] last:border-b-0 py-1">
			{a.active && <ActiveDot />}
			<span className="truncate flex-1 text-[var(--color-fg-1)]">
				{a.name ?? a.id}
			</span>
			{a.detected && <Badge variant="blue">detected</Badge>}
		</li>
	);
}

function AdaptersPanel({ recentAdapters }: { recentAdapters: RecentAdaptersResponse | null | undefined }) {
	const adapterList = (recentAdapters?.adapters ?? []).slice(0, 6);
	return (
		<Card className="h-full">
			<CardHeader>
				<Eyebrow>connected adapters</Eyebrow>
				<Badge variant="gray">{adapterList.length}</Badge>
			</CardHeader>
			<CardContent>
				{adapterList.length > 0 ? (
					<ul className="space-y-1">
						{adapterList.map((a) => (
							<AdapterRow key={a.id} a={a} />
						))}
					</ul>
				) : (
					<EmptyNote>— no adapters seen —</EmptyNote>
				)}
			</CardContent>
		</Card>
	);
}

function AuditTailRow({ e }: { e: ActivityTailEntry }) {
	return (
		<li className="flex items-center gap-2 px-3 py-1.5 text-[11px] font-mono">
			<Badge variant={decisionVariant(e.decision)}>{e.decision}</Badge>
			<span className="truncate flex-1 text-[var(--color-fg-1)]">
				{e.tool}
			</span>
			<span className="text-[var(--color-fg-3)] shrink-0 truncate max-w-[100px]">
				{e.rule_id ?? "—"}
			</span>
		</li>
	);
}

function AuditFeedPanel({ activityTail }: { activityTail: ActivityTailEntry[] | null | undefined }) {
	const tail = (Array.isArray(activityTail) ? activityTail : []).slice(0, 12);
	return (
		<Card variant="flush" className="h-full flex flex-col">
			<CardHeader>
				<Eyebrow>audit activity · newest first</Eyebrow>
				<span className="text-[10px] font-mono text-[var(--color-fg-3)]">
					{tail.length} entries
				</span>
			</CardHeader>
			<CardContent
				className="flex-1 min-h-0 overflow-auto p-0"
				tabIndex={0}
				role="region"
				aria-label="Audit activity"
			>
				{tail.length > 0 ? (
					<ul className="divide-y divide-[var(--color-line-0)]">
						{tail.map((e) => (
							<AuditTailRow key={e.id} e={e} />
						))}
					</ul>
				) : (
					<EmptyNote>— no audit entries —</EmptyNote>
				)}
			</CardContent>
		</Card>
	);
}

function limitValueClass(breach: boolean | undefined): string {
	return breach
		? "text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2 font-semibold"
		: "text-[var(--color-fg-0)]";
}

function modeVariant(m: string): "amber" | "red" | "green" {
	if (m === "ask") return "amber";
	return m === "deny" ? "red" : "green";
}

function LimitRow({ label, text, breach }: { label: string; text: string; breach: boolean | undefined }) {
	return (
		<li className="flex items-center justify-between gap-2 border-b border-[var(--color-line-0)] pb-1.5">
			<span className="text-[var(--color-fg-2)]">{label}</span>
			<span className={limitValueClass(breach)}>
				{text}
				{breach ? " !" : ""}
			</span>
		</li>
	);
}

interface GuardsLimitsPanelProps {
	limits: LimitsMini | null | undefined;
	mode: ModeResponse | null | undefined;
}

function limitTexts(limits: LimitsMini | null | undefined) {
	const cfg = limits?.config;
	return {
		cpu: cfg?.cpuLimitPct != null ? `${cfg.cpuLimitPct}%` : "—",
		memory: cfg?.memoryLimitMb != null ? `${cfg.memoryLimitMb} MB` : "—",
	};
}

function GuardsLimitsPanel({ limits, mode }: GuardsLimitsPanelProps) {
	const limBreaches = limits?.breaches;
	const currentMode = mode?.mode ?? "—";
	const texts = limitTexts(limits);
	return (
		<Card className="h-full">
			<CardHeader>
				<Eyebrow>guards &amp; limits</Eyebrow>
				<Badge variant={modeVariant(currentMode)}>{currentMode}</Badge>
			</CardHeader>
			<CardContent>
				<ul className="space-y-2 text-[12px] font-mono">
					<LimitRow
						label="CPU limit"
						text={texts.cpu}
						breach={limBreaches?.cpu}
					/>
					<LimitRow
						label="Memory limit"
						text={texts.memory}
						breach={limBreaches?.memory}
					/>
				</ul>
			</CardContent>
		</Card>
	);
}

function useRolling24hSince(): number {
	const [sinceMs, setSinceMs] = useState<number>(
		() => kickedSinceMs() ?? rolling24hSinceMs(),
	);
	useEffect(() => {
		const recompute = () => {
			const next = rolling24hSinceMs();
			setSinceMs((prev) => (next !== prev ? next : prev));
		};
		const handler = () => {
			if (document.visibilityState !== "visible") return;
			recompute();
		};
		document.addEventListener("visibilitychange", handler);
		const interval = window.setInterval(() => {
			if (document.visibilityState !== "visible") return;
			recompute();
		}, 5 * 60 * 1000);
		return () => {
			document.removeEventListener("visibilitychange", handler);
			window.clearInterval(interval);
		};
	}, []);
	return sinceMs;
}

const KEPT_STATS = createKeptAnswer<Stats>();

function useBridgeFirstWave(
	counters: ReturnType<typeof useSseEvents>,
	sinceMs: number,
	activeProject: string,
) {
	const countersUrl = withProject(`/api/state/counters?since_ms=${sinceMs}`, activeProject);
	useState(() => {
		for (const url of [countersUrl, "/api/json/pending"]) {
			if (isHomeKicked(url)) continue;
			void sharedGet(url, "kick").catch(() => {});
		}
		return null;
	});
	const { data: freshStats, error: statsError } = useFetch<Stats>(
		countersUrl,
		[
			counters["counters-updated"],
			counters["activity-updated"],
			sinceMs,
			activeProject,
		],
		true,
		{ cache: false },
	);
	const stats = useKeptAnswer(
		KEPT_STATS,
		activeProject,
		freshStats,
		Boolean(statsError),
	);
	const { data: pending, refetch: refetchPending } = useFetch<PendingItem[]>(
		"/api/json/pending",
		[counters["pending-changed"]],
	);
	return { stats, statsError, pending, refetchPending };
}

export const SECOND_WAVE_CAP_MS = 400;
export const SECOND_WAVE_HIDDEN_MS = 250;
export const SECOND_WAVE_FRAMES = 4;

function afterFrames(frames: number, run: () => void): () => void {
	if (typeof requestAnimationFrame !== "function") return () => {};
	let id = 0;
	let left = frames;
	const step = () => {
		left -= 1;
		if (left <= 0) {
			run();
			return;
		}
		id = requestAnimationFrame(step);
	};
	id = requestAnimationFrame(step);
	return () => cancelAnimationFrame(id);
}

export function useSecondWave(firstContentReady: boolean): boolean {
	const [on, setOn] = useState(false);
	useEffect(() => {
		if (on) return undefined;
		const go = () => setOn(true);
		if (!firstContentReady) {
			return after(SECOND_WAVE_CAP_MS, go);
		}
		const cancelPaint = afterFrames(SECOND_WAVE_FRAMES, go);
		const cancelHidden = after(SECOND_WAVE_HIDDEN_MS, go);
		return () => {
			cancelPaint();
			cancelHidden();
		};
	}, [on, firstContentReady]);
	return on;
}

function useBridgeLateData(
	counters: ReturnType<typeof useSseEvents>,
	sinceMs: number,
	enabled: boolean,
) {
	const { data: metrics } = useFetch<DaemonMetricsMini>(
		"/api/state/runtime",
		[counters["runtime-tick"]],
		enabled,
	);
	const { data: limits } = useFetch<LimitsMini>(
		"/api/json/limits",
		[counters["runtime-tick"]],
		enabled,
	);
	const { data: blocked } = useFetch<BlockedCommand[]>(
		"/api/json/blocked",
		[counters["activity-updated"]],
		enabled,
	);

	const { data: rulesStats } = useFetch<RulesStatsResponse>(
		"/api/json/rules-stats",
		[counters["rules-changed"]],
		enabled,
	);
	const { data: ruleWriteEnforcement } = useFetch<RuleWriteEnforcement>(
		"/api/json/rule-write-enforcement",
		[counters["rules-changed"]],
		enabled,
	);
	const { data: topRules } = useFetch<TopRulesResponse>(
		"/api/json/audit/top-rules",
		[counters["activity-updated"]],
		enabled,
	);
	const { data: sessionsList } = useFetch<SessionsListEnvelope>(
		"/api/json/sessions/list?limit=6",
		[counters["activity-updated"]],
		enabled,
	);
	const { data: recentAdapters } = useFetch<RecentAdaptersResponse>(
		"/api/json/adapters/recent",
		[counters["activity-updated"]],
		enabled,
	);
	const { data: activityTail } = useFetch<ActivityTailEntry[]>(
		"/api/state/activity-tail?n=20",
		[counters["activity-updated"]],
		enabled,
	);
	const { data: mode } = useFetch<ModeResponse>(
		"/api/json/mode",
		[counters["runtime-tick"]],
		enabled,
	);
	const { data: setupStatus } = useFetch<SetupStatusMini>(
		"/api/json/setup-status",
		[sinceMs],
		enabled,
	);
	return {
		metrics,
		limits,
		blocked,
		rulesStats,
		ruleWriteEnforcement,
		topRules,
		sessionsList,
		recentAdapters,
		activityTail,
		mode,
		setupStatus,
	};
}

function useEditingScrollFix() {
	const [isEditing, setIsEditing] = useState(false);
	const gridRef = useRef<HTMLDivElement | null>(null);
	const pendingScrollFixRef = useRef<number | null>(null);
	const toggleEditing = useCallback((next: boolean) => {
		const top = gridRef.current?.getBoundingClientRect().top ?? null;
		pendingScrollFixRef.current = top;
		setIsEditing(next);
	}, []);
	useLayoutEffect(() => {
		const prevTop = pendingScrollFixRef.current;
		pendingScrollFixRef.current = null;
		if (prevTop === null || !gridRef.current) return;
		const nextTop = gridRef.current.getBoundingClientRect().top;
		const delta = nextTop - prevTop;
		if (delta !== 0) {
			const scroller = nearestScrollContainer(gridRef.current);
			if (scroller) scroller.scrollBy(0, delta);
			else window.scrollBy(0, delta);
		}
		// eslint-disable-next-line react-hooks/exhaustive-deps
	}, [isEditing]);
	return { isEditing, gridRef, toggleEditing };
}

function useEvalsPerSec(buffer: BurstBuffer): number {
	return useMemo(() => {
		if (buffer.length === 0) return 0;
		const cutoff = Date.now() - 10_000;
		const recent = buffer.filter((b) => b.ts_ms >= cutoff);
		return recent.length / 10;
	}, [buffer]);
}

function useLivingPanel(buffer: BurstBuffer, graphPanelVisible: boolean) {
	const livingSignals = useSseEvents(LIVING_SIGNAL_EVENTS);
	const livingSignal =
		(livingSignals["counters-updated"] ?? 0) +
		(livingSignals["activity-updated"] ?? 0);
	const livingFeed = useLivingFeed({
		enabled: graphPanelVisible,
		signal: livingSignal,
	});
	const livingBursts = useMemo(
		() =>
			mergeStreamIntoFeed(
				buffer,
				livingFeed.bursts,
				{ host: livingFeed.host, os: livingFeed.os ?? undefined, arch: livingFeed.arch ?? undefined },
				mergeLivingBursts,
				{ maxRows: GRAPH_INSIGHTS_MAX_ROWS },
			),
		[buffer, livingFeed.bursts, livingFeed.host, livingFeed.os, livingFeed.arch],
	);
	const [livingSelection, setLivingSelection] = useState<LivingSelection>(null);
	const handleLivingSelect = useCallback(
		(node: LivingNode | null, latestBurst: EvalBurst | null) => {
			setLivingSelection(node ? { node, burst: latestBurst } : null);
		},
		[],
	);
	const livingCanvasProps: LivingGraphCanvasProps = {
		bursts: livingBursts,
		selectedNodeId: livingSelection?.node.id ?? null,
		onSelect: handleLivingSelect,
		paused: false,
		trees: livingFeed.trees,
		runPanel: true,
	};
	return {
		livingFeed,
		livingBursts,
		livingSelection,
		handleLivingSelect,
		livingCanvasProps,
	};
}

const EMPTY_SERIES: number[] = [];

function metricSeries(metrics: DaemonMetricsMini | null | undefined) {
	const cpuSeries = metrics?.history?.cpu_pct ?? EMPTY_SERIES;
	const memSeries = metrics?.history?.memory_rss_mb ?? EMPTY_SERIES;
	const heapSeries = EMPTY_SERIES;
	return { cpuSeries, memSeries, heapSeries };
}

function LatencyTracePanel(props: React.ComponentProps<typeof LatencyTrace>) {
	return <LatencyTrace {...props} />;
}

function MaintenancePanel() {
	return (
		<div className="h-full overflow-auto">
			<MaintenanceNotifications showEmptyState />
		</div>
	);
}

const THIN_PANEL_TITLES: Readonly<Partial<Record<PanelId, string>>> = {
	throughput: "throughput · evals/s",
	"tool-decision-breakdown": "tool use · by decision",
	"telemetry-feed": "telemetry · live · newest first",
	"recent-blocks": "recent blocks & forces",
	"rules-summary": "rules & enforcement",
	sessions: "recent sessions",
	adapters: "connected adapters",
	"audit-feed": "audit activity · newest first",
	"guards-limits": "guards & limits",
};

const THIN_FLUSH_PANELS: ReadonlySet<PanelId> = new Set(["telemetry-feed", "audit-feed"]);

function ThinPanel({ id }: { id: PanelId }) {
	const title = THIN_PANEL_TITLES[id];
	if (title === undefined) return <div className="h-full" data-thin-panel={id} />;
	const flush = THIN_FLUSH_PANELS.has(id);
	return (
		<Card
			variant={flush ? "flush" : "default"}
			className={flush ? "h-full flex flex-col" : "h-full"}
			data-thin-panel={id}
		>
			<CardHeader>
				<Eyebrow>{title}</Eyebrow>
			</CardHeader>
			<CardContent className="flex-1 min-h-0" />
		</Card>
	);
}

function thinUntil(
	ready: boolean,
	id: PanelId,
	full: () => React.ReactNode,
): () => React.ReactNode {
	return ready ? full : () => <ThinPanel id={id} />;
}

const MemoLatencyTracePanel = memo(LatencyTracePanel);
const MemoMaintenancePanel = memo(MaintenancePanel);
const MemoThroughputPanel = memo(ThroughputPanel);
const MemoToolDecisionPanel = memo(ToolDecisionPanel);
const MemoTelemetryPanel = memo(TelemetryPanel);
const MemoSystemPulsePanel = memo(SystemPulsePanel);
const MemoPendingApprovalsPanel = memo(PendingApprovalsPanel);
const MemoRecentBlocksPanel = memo(RecentBlocksPanel);
const MemoRulesSummaryPanel = memo(RulesSummaryPanel);
const MemoSessionsPanel = memo(SessionsPanel);
const MemoAdaptersPanel = memo(AdaptersPanel);
const MemoAuditFeedPanel = memo(AuditFeedPanel);
const MemoGuardsLimitsPanel = memo(GuardsLimitsPanel);

export function CommandBridgePage() {
	const counters = useSseEvents([
		"counters-updated",
		"activity-updated",
		"pending-changed",
		"runtime-tick",
	]);
	const burst = useEvalBurst();
	useEvalBurstSeq();
	const buffer = useEvalBurstBuffer();

	const sinceMs = useRolling24hSince();

	const { activeProject } = useActiveProject();
	const { stats, statsError, pending, refetchPending } = useBridgeFirstWave(
		counters,
		sinceMs,
		activeProject,
	);

	const layoutManager = useLayoutManager();
	const { isEditing, gridRef, toggleEditing } = useEditingScrollFix();

	const liveCounters = useMemo(
		() => computeLiveCounters(stats, burst),
		[burst, stats],
	);
	const countersReady = useMemo(
		() => countersHydrated(stats, burst),
		[burst, stats],
	);
	const countersBusy = !countersReady && !statsError;

	const secondWave = useSecondWave(countersReady || Boolean(statsError));
	const {
		metrics,
		limits,
		blocked,
		rulesStats,
		ruleWriteEnforcement,
		topRules,
		sessionsList,
		recentAdapters,
		activityTail,
		mode,
		setupStatus,
	} = useBridgeLateData(counters, sinceMs, secondWave);
	const auditAtCap = useMemo(
		() => auditLogAtCap(setupStatus?.db),
		[setupStatus],
	);

	useEffect(() => {
		if (secondWave) hydrateRingNow();
	}, [secondWave]);

	const activation = useActivationChecklist(secondWave);

	const evalsPerSec = useEvalsPerSec(buffer);

	const { cpuSeries, memSeries, heapSeries } = metricSeries(metrics);
	const lat = metrics?.latency;

	const graphPanelVisible = layoutManager.activeLayout.panels.some(
		(p) => p.id === "graph",
	);
	const {
		livingFeed,
		livingBursts,
		livingSelection,
		handleLivingSelect,
		livingCanvasProps,
	} = useLivingPanel(buffer, graphPanelVisible && secondWave);

	const renderers: Partial<Record<PanelId, () => React.ReactNode>> = useMemo(
		() => ({
			"hero-metrics": () => (
				<HeroMetricsPanel
					liveCounters={liveCounters}
					countersReady={countersReady}
					countersBusy={countersBusy}
					auditAtCap={auditAtCap}
					burst={burst}
					buffer={buffer}
				/>
			),
			graph: () => (
				<GraphPanel
					livingFeed={livingFeed}
					burstCount={livingBursts.length}
					selection={livingSelection}
					canvasProps={livingCanvasProps}
					canvasReady={secondWave}
				/>
			),
			"latency-trace": thinUntil(secondWave, "latency-trace", () => (
				<MemoLatencyTracePanel
					latency={lat}
					bursts={buffer}
					gaugeMaxMs={10}
					windowMs={30_000}
					trendWindowSec={60}
					gaugeSize={200}
				/>
			)),
			throughput: thinUntil(secondWave, "throughput", () => (
				<MemoThroughputPanel evalsPerSec={evalsPerSec} />
			)),
			"decision-mix": () => (
				<DecisionMixPanel
					liveCounters={liveCounters}
					countersReady={countersReady}
					checklistDismissed={activation.dismissed}
				/>
			),
			"tool-decision-breakdown": thinUntil(secondWave, "tool-decision-breakdown", () => (
				<MemoToolDecisionPanel buffer={buffer} />
			)),
			"telemetry-feed": thinUntil(secondWave, "telemetry-feed", () => (
				<MemoTelemetryPanel buffer={buffer} />
			)),
			"system-pulse": thinUntil(secondWave, "system-pulse", () => (
				<MemoSystemPulsePanel
					metrics={metrics}
					limits={limits}
					cpuSeries={cpuSeries}
					memSeries={memSeries}
					heapSeries={heapSeries}
				/>
			)),
			"pending-approvals": () => (
				<MemoPendingApprovalsPanel pending={pending} onRefetch={refetchPending} />
			),
			"recent-blocks": thinUntil(secondWave, "recent-blocks", () => (
				<MemoRecentBlocksPanel blocked={blocked} />
			)),
			maintenance: thinUntil(secondWave, "maintenance", () => <MemoMaintenancePanel />),
			"rules-summary": thinUntil(secondWave, "rules-summary", () => (
				<MemoRulesSummaryPanel
					rulesStats={rulesStats}
					ruleWriteEnforcement={ruleWriteEnforcement}
					topRules={topRules}
				/>
			)),
			sessions: thinUntil(secondWave, "sessions", () => (
				<MemoSessionsPanel sessionsList={sessionsList} />
			)),
			adapters: thinUntil(secondWave, "adapters", () => (
				<MemoAdaptersPanel recentAdapters={recentAdapters} />
			)),
			"audit-feed": thinUntil(secondWave, "audit-feed", () => (
				<MemoAuditFeedPanel activityTail={activityTail} />
			)),
			"guards-limits": thinUntil(secondWave, "guards-limits", () => (
				<MemoGuardsLimitsPanel limits={limits} mode={mode} />
			)),
		}),
		[
			liveCounters,
			countersReady,
			countersBusy,
			auditAtCap,
			burst,
			buffer,
			lat,
			evalsPerSec,
			livingBursts,
			livingFeed.status,
			livingFeed.message,
			livingFeed.trees,
			secondWave,
			livingSelection,
			handleLivingSelect,
			metrics,
			cpuSeries,
			memSeries,
			heapSeries,
			limits,
			pending,
			blocked,
			refetchPending,
			rulesStats,
			ruleWriteEnforcement,
			topRules,
			sessionsList,
			recentAdapters,
			activityTail,
			mode,
			activation.dismissed,
		],
	);

	const revealRef = useReveal<HTMLDivElement>({
		from: "first",
		translateY: 22,
		durationMs: 640,
		staggerMs: 80,
		maxStaggerMs: 520,
	});

	return (
		<div ref={isEditing ? undefined : revealRef} className="space-y-5">
			<ActivationChecklist state={activation} />
			<TaskStrip pendingCount={pending?.length ?? 0} />
			<div className="flex items-center gap-3" data-motion="enter">
				<div className="flex-1 min-w-0" data-tutorial="cb-layout">
					<LayoutToolbar
						manager={layoutManager}
						isEditing={isEditing}
						onToggleEditing={toggleEditing}
					/>
				</div>
			</div>
			<div data-tutorial="cb-grid" ref={gridRef}>
				<GridLayout
					panels={layoutManager.activeLayout.panels}
					isEditing={isEditing}
					renderers={renderers}
					onPanelsChange={layoutManager.updateActivePanels}
					onRemovePanel={layoutManager.removePanel}
				/>
			</div>
		</div>
	);
}
