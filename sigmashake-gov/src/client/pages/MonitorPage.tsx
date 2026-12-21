import { useDeferredValue, useEffect, useMemo, useRef, useState } from "react";
import {
	ClickSpark,
	CountUp,
	ElectricBorder,
} from "../components/bits";
import { TokenomicsEnforcementCard } from "../components/TokenomicsEnforcementCard";
import { Alert } from "../components/ui/alert";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Card, CardContent, CardHeader } from "../components/ui/card";
import { EmptyState } from "../components/ui/empty-state";
import { FieldError, Input, Label, Select } from "../components/ui/field";
import { Eyebrow } from "../components/ui/section-header";
import {
	Table,
	TableBody,
	TableCell,
	TableHead,
	TableHeader,
	TableRow,
} from "../components/ui/table";
import { TONE_COLOR, TONE_TEXT_CLASS } from "../components/ui/tone";
import { DecisionMix } from "../components/ui/decision-mix";
import { HeroMetric } from "../components/ui/hero-metric";
import { LatencyGauge } from "../components/ui/latency-gauge";
import { LatencyTrace } from "../components/ui/latency-trace";
import { MetricPanel, ProgressBar } from "../components/ui/metrics";
import { Sparkline } from "../components/ui/sparkline";
import { StreamingSparkline } from "../components/ui/streaming-sparkline";
import { TelemetryFeed } from "../components/ui/telemetry-feed";
import { useEvalBurstBuffer } from "../hooks/useEvalBurst";
import { useFetch } from "../hooks/useFetch";
import { MIN_DEBOUNCE_MS, useLiveRefetch } from "../hooks/useLiveRefetch";
import { hydrateRingNow } from "../hooks/sseStore";
import { csrfHeaders } from "../lib/csrf";
import { readJsonBody } from "../lib/utils";
import { after } from "../lib/timers";
import { roleLimit, useRoleDisabled } from "../lib/whoami";
import {
	appendMetricsSample,
	METRICS_TIMELINE_WINDOW_MS,
	type MetricsSample,
} from "../lib/metrics-timeline";
import {
	deriveDaemonState,
	type DaemonHealthState,
} from "./monitor-daemon-state";

interface DaemonMetrics {
	uptime_ms: number;
	started_at: number;
	last_eval_at: number;
	last_rule_reload_at: number;
	evals_total: number;
	decisions: {
		allow: number;
		block: number;
		log: number;
		ask: number;
		force: number;
		shadow: number;
	};
	loop_guard_blocks: number;
	rate_limit_trips: number;
	rule_reloads: number;
	connection_errors: number;
	audit_dropped?: number | null;
	audit_persist_failed?: number | null;
	engine: {
		native_evals: number;
		ts_evals: number;
		native_pct: number;
	};
	latency: {
		samples: number;
		p50_ns: number;
		p95_ns: number;
		p99_ns: number;
		max_ns: number;
	};
	native_latency: {
		samples: number;
		p50_ns: number;
		p95_ns: number;
		p99_ns: number;
		max_ns: number;
	};
	memory_rss_mb: number;
	heap_used_mb: number;
	heap_total_mb: number;
	cpu_pct: number;
	pid: number;
	history: {
		cpu_pct: number[];
		memory_rss_mb: number[];
	};
}

interface LimitsData {
	config: {
		cpuLimitPct: number;
		memoryLimitMb: number;
		breachAction: "warn" | "log";
	};
	breaches: { cpu: boolean; memory: boolean };
	current: { cpu_pct: number | null; memory_rss_mb: number | null };
}

interface AuditRow {
	id: string;
	rowid: number;
	tool: string;
	input: string | null;
	decision: string;
	rule_id: string | null;
	timestamp: number;
	duration_ns: number;
}

interface AuditTailResponse {
	rows: AuditRow[];
	maxId: number;
}

interface SupervisorSnapshot {
	name: string;
	kind: "single" | "tree-child";
	state: "idle" | "running" | "stopped" | "exhausted" | "hibernating";
	restarts: number;
	lastRestartAt: number;
	nextRetryAt: number;
	hibernateReason: string | null;
}

interface SupervisorsResponse {
	supervisors: SupervisorSnapshot[];
}

function fmtNs(ns: number): string {
	if (ns === 0) return "—";
	if (ns < 1_000) return `${ns}ns`;
	if (ns < 1_000_000) return `${(ns / 1_000).toFixed(1)}µs`;
	return `${(ns / 1_000_000).toFixed(1)}ms`;
}

function fmtUptime(ms: number): string {
	const s = Math.floor(ms / 1000);
	if (s < 60) return `${s}s`;
	const m = Math.floor(s / 60);
	if (m < 60) return `${m}m ${s % 60}s`;
	const h = Math.floor(m / 60);
	return `${h}h ${m % 60}m`;
}

function fmtTime(epochMs: number): string {
	const ms = epochMs < 1e10 ? epochMs * 1000 : epochMs;
	const d = new Date(ms);
	const hh = String(d.getHours()).padStart(2, "0");
	const mm = String(d.getMinutes()).padStart(2, "0");
	const ss = String(d.getSeconds()).padStart(2, "0");
	return `${hh}:${mm}:${ss}`;
}

function fmtRelative(epochMs: number): string {
	const diff = Math.round((Date.now() - epochMs) / 1000);
	if (diff < 5) return "just now";
	if (diff < 60) return `${diff}s ago`;
	const m = Math.floor(diff / 60);
	if (m < 60) return `${m}m ago`;
	return `${Math.floor(m / 60)}h ago`;
}

function DaemonEmptyNote({
	state,
	error,
}: {
	state: DaemonHealthState;
	error: string | null;
}) {
	const text =
		state === "loading"
			? "checking daemon status…"
			: state === "unreachable"
				? `no data — daemon unreachable (${error ?? "request failed"})`
				: "no data — daemon responded with no metrics snapshot yet";
	return (
		<p className="text-[11px] font-mono text-[var(--color-fg-4)]">{text}</p>
	);
}

const DECISION_COLOR: Record<string, string> = {
	allow: "text-[var(--ds-decision-allow)]",
	block: "text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2",
	force: "text-[var(--ds-decision-force)]",
	log: "text-[var(--ds-decision-log)]",
	ask: "text-[var(--ds-decision-ask)]",
	shadow: "text-[var(--color-fg-3)]",
};

const DECISION_ICON: Record<string, string> = {
	allow: "✓",
	block: "✗",
	force: "→",
	log: "·",
	ask: "?",
	shadow: "~",
};

function LatencyBar({
	label,
	ns,
	maxNs,
}: {
	label: string;
	ns: number;
	maxNs: number;
}) {
	const pct = maxNs > 0 ? Math.min(100, (ns / maxNs) * 100) : 0;
	const tone: "green" | "amber" | "red" =
		ns < 100_000 ? "green" : ns < 1_000_000 ? "amber" : "red";

	return (
		<div className="flex items-center gap-2 text-xs">
			<span className="text-[var(--color-fg-3)] w-8 text-right font-mono uppercase tracking-wider text-[10px]">
				{label}
			</span>
			<ProgressBar pct={pct} tone={tone} className="h-1 flex-1" />
			<span className="font-mono text-[var(--color-fg-1)] tabular-nums w-14 text-right">
				{fmtNs(ns)}
			</span>
		</div>
	);
}

function ResourceBar({
	value,
	max,
	threshold,
	breached,
}: {
	value: number;
	max: number;
	threshold: number;
	breached: boolean;
}) {
	const pct = max > 0 ? Math.min(100, (value / max) * 100) : 0;
	const thresholdPct = max > 0 ? Math.min(100, (threshold / max) * 100) : 0;
	const tone: "green" | "amber" | "red" = breached
		? "red"
		: value / max >= 0.6
			? "amber"
			: "green";

	return (
		<ProgressBar
			pct={pct}
			tone={tone}
			markerPct={thresholdPct}
			markerTitle={`limit: ${threshold}`}
			className="h-1"
		/>
	);
}

function LimitsForm({
	limitsData,
	onSaved,
}: {
	limitsData: LimitsData;
	onSaved: () => void;
}) {
	const [cpuVal, setCpuVal] = useState(String(limitsData.config.cpuLimitPct));
	const [memVal, setMemVal] = useState(String(limitsData.config.memoryLimitMb));
	const [action, setAction] = useState<"warn" | "log">(
		limitsData.config.breachAction,
	);
	const [saving, setSaving] = useState(false);
	const [error, setError] = useState<string | null>(null);
	const locked = useRoleDisabled("config_admin", saving);

	async function save() {
		setSaving(true);
		setError(null);
		try {
			const res = await fetch("/api/json/limits", {
				method: "POST",
				headers: { "Content-Type": "application/json", ...csrfHeaders() },
				body: JSON.stringify({
					cpu_limit_pct: parseFloat(cpuVal),
					memory_limit_mb: parseFloat(memVal),
					breach_action: action,
				}),
			});
			if (!res.ok) {
				const data = await readJsonBody<{ error?: string }>(res);
				setError(data?.error ?? `save failed (HTTP ${res.status})`);
			} else {
				onSaved();
			}
		} catch {
			setError("network error");
		} finally {
			setSaving(false);
		}
	}

	return (
		<div className="space-y-3">
			<div className="grid grid-cols-2 gap-3">
				<div>
					<Label htmlFor="monitor-cpu-limit">cpu limit (%)</Label>
					<Input
						id="monitor-cpu-limit"
						controlSize="sm"
						type="number"
						min={1}
						max={100}
						value={cpuVal}
						onChange={(e) => setCpuVal(e.target.value)}
						className="font-mono"
					/>
				</div>
				<div>
					<Label htmlFor="monitor-mem-limit">memory limit (mb)</Label>
					<Input
						id="monitor-mem-limit"
						controlSize="sm"
						type="number"
						min={1}
						value={memVal}
						onChange={(e) => setMemVal(e.target.value)}
						className="font-mono"
					/>
				</div>
			</div>
			<div>
				<Label htmlFor="monitor-on-breach">on breach</Label>
				<Select
					id="monitor-on-breach"
					controlSize="sm"
					value={action}
					onChange={(e) => setAction(e.target.value as "warn" | "log")}
					className="font-mono"
				>
					<option value="warn">warn in ui only</option>
					<option value="log">warn + write to audit log</option>
				</Select>
			</div>
			{error && <FieldError className="font-mono">{error}</FieldError>}
			<Button onClick={save} disabled={locked} title={roleLimit("config_admin")} variant="primary" size="sm">
				{saving ? "saving…" : "save limits"}
			</Button>
		</div>
	);
}

const SUPERVISOR_STATE_VARIANT: Record<
	SupervisorSnapshot["state"],
	"green" | "amber" | "red" | "gray"
> = {
	running: "green",
	hibernating: "amber",
	exhausted: "red",
	stopped: "gray",
	idle: "gray",
};

function fmtCountdown(targetMs: number, now: number): string {
	const delta = targetMs - now;
	if (delta <= 0) return "any moment";
	const s = Math.round(delta / 1000);
	if (s < 60) return `in ${s}s`;
	const m = Math.floor(s / 60);
	if (m < 60) return `in ${m}m ${s % 60}s`;
	return `in ${Math.floor(m / 60)}h ${m % 60}m`;
}

function SupervisorRow({ s, now }: { s: SupervisorSnapshot; now: number }) {
	return (
		<TableRow>
			<TableCell className="text-[var(--color-fg-1)]">
				{s.name}
			</TableCell>
			<TableCell className="text-[var(--color-fg-3)]">
				{s.kind === "single" ? "single" : "tree"}
			</TableCell>
			<TableCell>
				<Badge variant={SUPERVISOR_STATE_VARIANT[s.state]}>
					{s.state}
				</Badge>
			</TableCell>
			<TableCell className="text-right tabular-nums text-[var(--color-fg-1)]">
				{s.restarts}
			</TableCell>
			<TableCell className="pl-4 tabular-nums text-[var(--color-fg-3)]">
				{s.lastRestartAt > 0 ? fmtRelative(s.lastRestartAt) : "—"}
			</TableCell>
			<TableCell className="pl-4 tabular-nums text-[var(--color-fg-3)]">
				{s.nextRetryAt > 0 ? (
					<span
						title={
							s.hibernateReason
								? `reason: ${s.hibernateReason}`
								: undefined
						}
					>
						{fmtCountdown(s.nextRetryAt, now)}
					</span>
				) : (
					"—"
				)}
			</TableCell>
		</TableRow>
	);
}

function SupervisorTable({ supervisors, now }: { supervisors: SupervisorSnapshot[]; now: number }) {
	return (
		<div className="overflow-x-auto">
			<Table className="text-xs font-mono">
				<TableHeader>
					<TableRow>
						<TableHead>name</TableHead>
						<TableHead>kind</TableHead>
						<TableHead>state</TableHead>
						<TableHead className="text-right">restarts</TableHead>
						<TableHead className="pl-4">
							last restart
						</TableHead>
						<TableHead className="pl-4">
							next retry
						</TableHead>
					</TableRow>
				</TableHeader>
				<TableBody>
					{supervisors.map((s) => (
						<SupervisorRow key={s.name} s={s} now={now} />
					))}
				</TableBody>
			</Table>
		</div>
	);
}

function SupervisorHealthCard({
	supervisors,
}: {
	supervisors: SupervisorSnapshot[];
}) {
	const [now, setNow] = useState(Date.now());
	useEffect(() => {
		const t = setInterval(() => setNow(Date.now()), 1000);
		return () => clearInterval(t);
	}, []);

	const degraded = supervisors.some(
		(s) => s.state === "hibernating" || s.state === "exhausted",
	);

	return (
		<Card>
			<CardHeader className="flex items-center justify-between">
				<Eyebrow className="flex items-center gap-2">
					supervisor health
					{degraded && <Badge variant="amber">degraded</Badge>}
				</Eyebrow>
				<span className="text-[10px] font-mono tabular-nums text-[var(--color-fg-4)]">
					{supervisors.length} supervisor{supervisors.length === 1 ? "" : "s"}
				</span>
			</CardHeader>
			<CardContent>
				{supervisors.length === 0 ? (
					<p className="text-[11px] font-mono text-[var(--color-fg-4)]">
						no supervisors registered yet
					</p>
				) : (
					<SupervisorTable supervisors={supervisors} now={now} />
				)}
			</CardContent>
		</Card>
	);
}

export function AuditLossRows({
	dropped,
	persistFailed,
}: {
	dropped: number | null | undefined;
	persistFailed: number | null | undefined;
}) {
	const rows: Array<[string, number | null | undefined]> = [
		["audit dropped", dropped],
		["audit persist failed", persistFailed],
	];
	return (
		<>
			{rows.map(([label, value]) => {
				const unknown = value === null || value === undefined;
				const lost = !unknown && value > 0;
				return (
					<div
						key={label}
						data-audit-loss={unknown ? "unknown" : lost ? "warn" : "ok"}
						className="flex justify-between py-0.5 border-b border-[var(--color-line-0)] last:border-0"
					>
						<span className="text-[var(--color-fg-3)]">{label}</span>
						<span
							className={`tabular-nums ${lost ? TONE_TEXT_CLASS.amber : "text-[var(--color-fg-1)]"}`}
							aria-label={unknown ? "unknown" : undefined}
						>
							{unknown ? "n/a" : value}
							{lost ? " lost" : null}
						</span>
					</div>
				);
			})}
		</>
	);
}

type Metrics = DaemonMetrics | null;

function useAuditTail(activityTick: number) {
	const [auditRows, setAuditRows] = useState<AuditRow[]>([]);
	const afterRef = useRef(0);
	// biome-ignore lint/correctness/useExhaustiveDependencies: the tick is the trigger. The URL reads the ref at that tick.
	const tailUrl = useMemo(
		() => `/api/state/activity-tail?after=${afterRef.current}&limit=50`,
		[activityTick],
	);

	const { data: tailData } = useFetch<AuditTailResponse>(tailUrl, [
		activityTick,
	]);

	useEffect(() => {
		if (tailData && tailData.rows.length > 0) {
			afterRef.current = Math.max(afterRef.current, tailData.maxId);
			setAuditRows((prev) => {
				const existingIds = new Set(prev.map((r) => r.id));
				const newRows = tailData.rows.filter((r) => !existingIds.has(r.id));
				return [...newRows, ...prev].slice(0, 100);
			});
		}
	}, [tailData]);

	return auditRows;
}

function useRestartCount(daemonState: DaemonHealthState): number {
	const [restartCount, setRestartCount] = useState(0);
	const prevStateRef = useRef<DaemonHealthState | null>(null);

	useEffect(() => {
		if (prevStateRef.current === "unreachable" && daemonState === "up") {
			setRestartCount((c) => c + 1);
		}
		prevStateRef.current = daemonState;
	}, [daemonState]);

	return restartCount;
}

function sampleOf(metrics: DaemonMetrics): MetricsSample {
	return {
		ts: Date.now(),
		cpuPct: metrics.cpu_pct,
		memMb: metrics.memory_rss_mb,
		p50Ms: metrics.latency.p50_ns / 1_000_000,
		p95Ms: metrics.latency.p95_ns / 1_000_000,
	};
}

function useMetricsTimeline(metrics: Metrics) {
	const [timeline, setTimeline] = useState<MetricsSample[]>([]);
	const [timelineGapNoticeAt, setTimelineGapNoticeAt] = useState<number | null>(
		null,
	);
	useEffect(() => {
		if (!metrics) return;
		const sample = sampleOf(metrics);
		setTimeline((prev) => {
			const { samples, gapDetected } = appendMetricsSample(prev, sample);
			if (gapDetected) setTimelineGapNoticeAt(sample.ts);
			return samples;
		});
	}, [metrics]);
	useEffect(() => {
		if (timelineGapNoticeAt === null) return;
		return after(10_000, () => setTimelineGapNoticeAt(null));
	}, [timelineGapNoticeAt]);

	return { timeline, timelineGapNoticeAt };
}

function useMonitorData() {
	const runtimeTick = useLiveRefetch(["runtime-tick"]);
	const limitsTick = useLiveRefetch(["limits-breach"]);
	const activityTick = useLiveRefetch(
		["activity-updated"],
		MIN_DEBOUNCE_MS,
		0,
		{ whileHidden: true },
	);
	const supervisorTick = useLiveRefetch(["supervisor-changed", "runtime-tick"]);

	const {
		data: metrics,
		loading: metricsLoading,
		error: metricsError,
	} = useFetch<DaemonMetrics>("/api/state/runtime", [runtimeTick]);

	const daemonState = deriveDaemonState(metrics, metricsLoading, metricsError);

	const { data: limitsData, refetch: refetchLimits } = useFetch<LimitsData>(
		"/api/json/limits",
		[limitsTick],
	);

	const auditRows = useAuditTail(activityTick);

	const { data: supervisorsData } = useFetch<SupervisorsResponse>(
		"/api/json/supervisors",
		[supervisorTick],
	);

	const restartCount = useRestartCount(daemonState);
	const { timeline, timelineGapNoticeAt } = useMetricsTimeline(metrics);

	return {
		metrics,
		metricsError,
		daemonState,
		limitsData,
		refetchLimits,
		supervisorsData,
		auditRows,
		restartCount,
		timeline,
		timelineGapNoticeAt,
	};
}

const BAD_TEXT =
	"text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2";

function cpuColorOf(metrics: Metrics, breached: boolean): string {
	if (!metrics) return "text-[var(--color-fg-1)]";
	if (breached) return BAD_TEXT;
	return (metrics.cpu_pct ?? 0) >= 60
		? "text-[var(--ds-decision-ask)]"
		: "text-[var(--ds-decision-allow)]";
}

function MonitorHeader({ restartCount, now }: { restartCount: number; now: number }) {
	return (
		<div className="flex items-center justify-between">
			<div>
				<h1 className="text-xl font-medium tracking-tight text-[var(--color-fg-0)]">
					Daemon Monitor
				</h1>
				<p className="text-[12px] font-mono text-[var(--color-fg-3)] mt-0.5">
					live metrics · audit tail · resource limits
				</p>
			</div>
			<div className="flex items-center gap-3">
				{restartCount > 0 && (
					<Badge variant="amber">
						<CountUp to={restartCount} duration={0.6} /> restart
						{restartCount !== 1 ? "s" : ""}
					</Badge>
				)}
				<span className="text-[11px] font-mono tabular-nums text-[var(--color-fg-3)]">
					{fmtTime(now)}
				</span>
			</div>
		</div>
	);
}

interface BreachBannerProps {
	limitsData: LimitsData | null;
	metrics: Metrics;
	cpuBreached: boolean;
	memBreached: boolean;
}

function LimitBreachBanner({ limitsData, metrics, cpuBreached, memBreached }: BreachBannerProps) {
	if (!limitsData || !(cpuBreached || memBreached)) return null;
	return (
		<ElectricBorder color="var(--color-decision-block)" borderRadius={2}>
			<Alert tone="critical">
				<div className="space-y-0.5 text-xs font-mono">
					{cpuBreached && (
						<div className="text-[var(--ds-text-primary)] border-l-2 border-l-[var(--ds-decision-block)] pl-2">
							cpu limit exceeded: {metrics?.cpu_pct ?? "?"}% &gt;{" "}
							{limitsData.config.cpuLimitPct}%
						</div>
					)}
					{memBreached && (
						<div className="text-[var(--ds-text-primary)] border-l-2 border-l-[var(--ds-decision-block)] pl-2">
							memory limit exceeded: {metrics?.memory_rss_mb ?? "?"}mb &gt;{" "}
							{limitsData.config.memoryLimitMb}mb
						</div>
					)}
				</div>
			</Alert>
		</ElectricBorder>
	);
}

function StatLine({ label, children }: { label: string; children: React.ReactNode }) {
	return (
		<span className="text-[var(--color-fg-3)]">
			{label}{" "}
			{children}
		</span>
	);
}

function DaemonUp({ metrics, cpuColor }: { metrics: DaemonMetrics; cpuColor: string }) {
	const uptime = fmtUptime(metrics.uptime_ms);
	const lastEval = metrics.last_eval_at > 0 ? fmtRelative(metrics.last_eval_at) : null;
	return (
		<div className="flex items-center gap-5 flex-wrap text-xs font-mono">
			<div className="flex items-center gap-2">
				<span className="inline-block w-1.5 h-1.5 rounded-full bg-[var(--ds-decision-allow)] pulse-soft shrink-0" />
				<span className="text-[var(--ds-decision-allow)] uppercase tracking-wider">
					up
				</span>
			</div>
			<StatLine label="pid">
				<span className="text-[var(--color-fg-1)] tabular-nums">{metrics.pid}</span>
			</StatLine>
			<StatLine label="uptime">
				<span className="text-[var(--color-fg-1)] tabular-nums">{uptime}</span>
			</StatLine>
			<StatLine label="mem">
				<span className="text-[var(--color-fg-1)] tabular-nums">
					{metrics.memory_rss_mb}MB
				</span>
			</StatLine>
			<StatLine label="cpu">
				<span className={`${cpuColor} tabular-nums`}>{metrics.cpu_pct}%</span>
			</StatLine>
			<StatLine label="last eval">
				<span className="text-[var(--color-fg-1)] tabular-nums">{lastEval ?? "—"}</span>
			</StatLine>
		</div>
	);
}

function DaemonDownState({ daemonState, error }: { daemonState: DaemonHealthState; error: string | null }) {
	if (daemonState === "loading") {
		return (
			<div className="flex items-center gap-2 text-sm">
				<span className="inline-block w-1.5 h-1.5 rounded-full bg-[var(--color-fg-4)] shrink-0" />
				<span className="text-[var(--color-fg-3)] font-mono uppercase tracking-wider text-xs">
					checking…
				</span>
			</div>
		);
	}
	if (daemonState === "unreachable") {
		return (
			<div className="flex items-center gap-2 text-sm">
				<span className="inline-block w-1.5 h-1.5 rounded-full bg-[var(--ds-decision-block)] shrink-0" />
				<span className={`${BAD_TEXT} font-mono uppercase tracking-wider text-xs`}>
					down
				</span>
				<span className="text-[var(--color-fg-3)] text-xs font-mono">
					— {error ?? "request failed"}
				</span>
			</div>
		);
	}
	return (
		<div className="flex items-center gap-2 text-sm">
			<span className="inline-block w-1.5 h-1.5 rounded-full bg-[var(--ds-decision-ask)] shrink-0" />
			<span className="text-[var(--ds-decision-ask)] font-mono uppercase tracking-wider text-xs">
				metrics unavailable
			</span>
			<span className="text-[var(--color-fg-3)] text-xs font-mono">
				— daemon responded with no metrics snapshot yet
			</span>
		</div>
	);
}

function DaemonStatusCard({ metrics, daemonState, error, cpuColor }: { metrics: Metrics; daemonState: DaemonHealthState; error: string | null; cpuColor: string }) {
	return (
		<Card>
			<CardHeader>
				<Eyebrow>daemon status</Eyebrow>
			</CardHeader>
			<CardContent>
				{metrics !== null ? (
					<DaemonUp metrics={metrics} cpuColor={cpuColor} />
				) : (
					<DaemonDownState daemonState={daemonState} error={error} />
				)}
			</CardContent>
		</Card>
	);
}

interface ResourceRowProps {
	label: string;
	history: number[];
	color: string;
	threshold: number | undefined;
	maxValue?: number;
	valueText: string;
	valueClass: string;
	valueWidth: string;
	bar: React.ReactNode;
	limitText: string | null;
}

function ResourceRow(p: ResourceRowProps) {
	return (
		<div className="space-y-1.5">
			<div className="flex items-center justify-between text-xs">
				<Eyebrow>{p.label}</Eyebrow>
				<div className="flex items-center gap-3">
					{(p.history.length ?? 0) > 1 && (
						<Sparkline
							data={p.history}
							width={80}
							height={20}
							color={p.color}
							threshold={p.threshold}
							{...(p.maxValue !== undefined ? { maxValue: p.maxValue } : {})}
						/>
					)}
					<span
						className={`font-mono font-medium ${p.valueWidth} text-right tabular-nums ${p.valueClass}`}
					>
						{p.valueText}
					</span>
				</div>
			</div>
			{p.bar}
			{p.limitText !== null && (
				<div className="text-[10px] font-mono text-[var(--color-fg-4)]">
					{p.limitText}
				</div>
			)}
		</div>
	);
}

function HeapRow({ metrics }: { metrics: DaemonMetrics }) {
	const pct =
		metrics.heap_total_mb > 0
			? Math.min(100, (metrics.heap_used_mb / metrics.heap_total_mb) * 100)
			: 0;
	return (
		<div className="space-y-1.5">
			<div className="flex items-center justify-between text-xs">
				<Eyebrow>heap</Eyebrow>
				<span className="font-mono text-[var(--color-fg-1)] tabular-nums">
					{metrics.heap_used_mb}MB / {metrics.heap_total_mb}MB
				</span>
			</div>
			<ProgressBar pct={pct} tone="blue" className="h-1" />
		</div>
	);
}

interface ResourceBodyProps {
	metrics: DaemonMetrics;
	limitsData: LimitsData | null;
	cpuBreached: boolean;
	memBreached: boolean;
	cpuColor: string;
	memColor: string;
}

function limitFacts(limitsData: LimitsData | null) {
	const cfg = limitsData?.config;
	return {
		cpuLimit: cfg?.cpuLimitPct,
		memLimit: cfg?.memoryLimitMb,
		cpuNote: limitsData ? `limit: ${limitsData.config.cpuLimitPct}%` : null,
		memNote: cfg ? `limit: ${cfg.memoryLimitMb}MB` : null,
	};
}

function ResourceBody({ metrics, limitsData, cpuBreached, memBreached, cpuColor, memColor }: ResourceBodyProps) {
	const { cpuLimit, memLimit, cpuNote, memNote } = limitFacts(limitsData);
	return (
		<div className="space-y-5">
			<ResourceRow
				label="cpu"
				history={metrics.history.cpu_pct}
				color={cpuBreached ? TONE_COLOR.red : TONE_COLOR.green}
				threshold={cpuLimit}
				maxValue={100}
				valueText={`${metrics.cpu_pct}%`}
				valueClass={cpuColor}
				valueWidth="w-12"
				bar={
					<ResourceBar
						value={metrics.cpu_pct}
						max={100}
						threshold={cpuLimit ?? 90}
						breached={cpuBreached}
					/>
				}
				limitText={cpuNote}
			/>

			<ResourceRow
				label="memory rss"
				history={metrics.history.memory_rss_mb}
				color={memBreached ? TONE_COLOR.red : TONE_COLOR.blue}
				threshold={memLimit}
				valueText={`${metrics.memory_rss_mb}MB`}
				valueClass={memColor}
				valueWidth="w-16"
				bar={
					<ResourceBar
						value={metrics.memory_rss_mb}
						max={Math.max(metrics.memory_rss_mb * 1.5, memLimit ?? 512)}
						threshold={memLimit ?? 512}
						breached={memBreached}
					/>
				}
				limitText={memNote}
			/>

			<HeapRow metrics={metrics} />
		</div>
	);
}

interface ResourcesCardProps extends Omit<ResourceBodyProps, "metrics"> {
	metrics: Metrics;
	daemonState: DaemonHealthState;
	metricsError: string | null;
	onSaved: () => void;
}

function ResourcesCard(p: ResourcesCardProps) {
	const [showLimitsForm, setShowLimitsForm] = useState(false);
	const { metrics, limitsData } = p;
	return (
		<Card data-tutorial="monitor-resources">
			<CardHeader className="flex items-center justify-between">
				<Eyebrow className="flex items-center gap-2">
					system resources
					{limitsData && (p.cpuBreached || p.memBreached) && (
						<Badge variant="red">limit exceeded</Badge>
					)}
				</Eyebrow>
				<span className="inline-block shrink-0">
					<ClickSpark sparkColor="var(--color-brand)" sparkRadius={10}>
						<Button
							variant="ghost"
							size="sm"
							onClick={() => setShowLimitsForm((v) => !v)}
							className="font-mono text-[10px] uppercase tracking-wider"
							title={showLimitsForm ? "Hide the CPU and memory limit configuration form" : "Open the CPU and memory limit configuration form"}
						>
							{showLimitsForm ? "hide limits" : "configure limits"}
						</Button>
					</ClickSpark>
				</span>
			</CardHeader>
			<CardContent>
				{metrics === null ? (
					<DaemonEmptyNote state={p.daemonState} error={p.metricsError} />
				) : (
					<ResourceBody
						metrics={metrics}
						limitsData={limitsData}
						cpuBreached={p.cpuBreached}
						memBreached={p.memBreached}
						cpuColor={p.cpuColor}
						memColor={p.memColor}
					/>
				)}

				{showLimitsForm && limitsData && (
					<div className="mt-5 pt-4 border-t border-[var(--color-line-0)]">
						<p className="text-[11px] font-mono text-[var(--color-fg-3)] mb-3 leading-relaxed">
							thresholds trigger ui warnings. values are persisted to{" "}
							<code className="text-[var(--color-fg-1)]">
								.sigmashake/config.toml
							</code>
							.
						</p>
						<LimitsForm
							limitsData={limitsData}
							onSaved={() => {
								p.onSaved();
								setShowLimitsForm(false);
							}}
						/>
					</div>
				)}
			</CardContent>
		</Card>
	);
}

const TIMELINE_SERIES = [
	{ label: "cpu", color: TONE_COLOR.green, maxValue: 100, text: (s: MetricsSample) => `${s.cpuPct.toFixed(1)}%`, pick: (s: MetricsSample) => s.cpuPct },
	{ label: "memory", color: TONE_COLOR.blue, maxValue: undefined, text: (s: MetricsSample) => `${s.memMb.toFixed(0)}MB`, pick: (s: MetricsSample) => s.memMb },
	{ label: "p50 latency", color: TONE_COLOR.purple, maxValue: undefined, text: (s: MetricsSample) => `${s.p50Ms.toFixed(2)}ms`, pick: (s: MetricsSample) => s.p50Ms },
	{ label: "p95 latency", color: TONE_COLOR.amber, maxValue: undefined, text: (s: MetricsSample) => `${s.p95Ms.toFixed(2)}ms`, pick: (s: MetricsSample) => s.p95Ms },
] as const;

function TimelineSeries({ series, timeline }: { series: (typeof TIMELINE_SERIES)[number]; timeline: MetricsSample[] }) {
	const last = timeline[timeline.length - 1];
	return (
		<div className="space-y-1">
			<div className="flex items-center justify-between text-[10px] font-mono text-[var(--color-fg-3)]">
				<Eyebrow>{series.label}</Eyebrow>
				<span className="tabular-nums text-[var(--color-fg-1)]">
					{last ? series.text(last) : undefined}
				</span>
			</div>
			<Sparkline
				data={timeline.map(series.pick)}
				width={140}
				height={32}
				color={series.color}
				{...(series.maxValue !== undefined ? { maxValue: series.maxValue } : {})}
			/>
		</div>
	);
}

function TimelineCard({ timeline, gapNoticeAt }: { timeline: MetricsSample[]; gapNoticeAt: number | null }) {
	return (
		<Card data-tutorial="monitor-timeline">
			<CardHeader className="flex items-center justify-between">
				<Eyebrow>metrics timeline</Eyebrow>
				<span className="text-[10px] font-mono text-[var(--color-fg-4)]">
					last {Math.round(METRICS_TIMELINE_WINDOW_MS / 60_000)} min · this
					session only
				</span>
			</CardHeader>
			<CardContent>
				{gapNoticeAt !== null && (
					<p className="mb-2 text-[10px] font-mono text-[var(--ds-decision-ask)]">
						timeline restarted — a gap since the last sample (reconnect or
						backgrounded tab) means the line before this point isn't shown.
					</p>
				)}
				{timeline.length < 2 ? (
					<p className="text-[11px] font-mono text-[var(--color-fg-4)]">
						not enough samples yet this session — the timeline fills in as
						runtime snapshots arrive.
					</p>
				) : (
					<div className="grid grid-cols-2 lg:grid-cols-4 gap-4">
						{TIMELINE_SERIES.map((series) => (
							<TimelineSeries key={series.label} series={series} timeline={timeline} />
						))}
					</div>
				)}
			</CardContent>
		</Card>
	);
}

const DECISION_COUNTERS = [
	{ label: "allow", key: "allow", cls: "text-[var(--ds-decision-allow)]" },
	{ label: "block", key: "block", cls: BAD_TEXT },
	{ label: "force", key: "force", cls: "text-[var(--ds-decision-force)]" },
	{ label: "log", key: "log", cls: "text-[var(--ds-decision-log)]" },
	{ label: "ask", key: "ask", cls: "text-[var(--ds-decision-ask)]" },
] as const;

function EvalCounters({ metrics }: { metrics: Metrics }) {
	return (
		<div
			data-tutorial="monitor-counters"
			className="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-6 gap-2"
		>
			<MetricPanel
				labelPlacement="above"
				label="total evals"
				value={metrics?.evals_total ?? "—"}
				valueClassName="text-xl font-medium tabular-nums text-[var(--color-fg-0)]"
			/>
			{DECISION_COUNTERS.map((c) => (
				<MetricPanel
					key={c.key}
					labelPlacement="above"
					label={c.label}
					value={metrics?.decisions?.[c.key] ?? "—"}
					valueClassName={`text-xl font-medium tabular-nums ${c.cls}`}
				/>
			))}
		</div>
	);
}

function LatencyCard({ metrics, daemonState, metricsError }: { metrics: Metrics; daemonState: DaemonHealthState; metricsError: string | null }) {
	return (
		<Card>
			<CardHeader className="flex items-center justify-between">
				<Eyebrow>eval latency</Eyebrow>
				{metrics && (
					<span className="text-[10px] font-mono text-[var(--color-fg-3)] tabular-nums">
						{metrics.latency.samples} samples
					</span>
				)}
			</CardHeader>
			<CardContent>
				{metrics === null ? (
					<DaemonEmptyNote state={daemonState} error={metricsError} />
				) : (
					<div className="space-y-2">
						{(["p50", "p95", "p99", "max"] as const).map((label) => (
							<LatencyBar
								key={label}
								label={label}
								ns={metrics.latency[`${label}_ns`]}
								maxNs={metrics.latency.max_ns}
							/>
						))}
					</div>
				)}
			</CardContent>
		</Card>
	);
}

function EngineCard({ metrics, daemonState, metricsError }: { metrics: Metrics; daemonState: DaemonHealthState; metricsError: string | null }) {
	return (
		<Card>
			<CardHeader>
				<Eyebrow>engine</Eyebrow>
			</CardHeader>
			<CardContent>
				{metrics === null ? (
					<DaemonEmptyNote state={daemonState} error={metricsError} />
				) : (
					<div className="space-y-1.5 text-xs font-mono">
						{[
							["native evals", metrics.engine.native_evals],
							["ts evals", metrics.engine.ts_evals],
							["native %", `${metrics.engine.native_pct}%`],
							["rule reloads", metrics.rule_reloads],
							["rate limit trips", metrics.rate_limit_trips],
							["loop guard blocks", metrics.loop_guard_blocks],
							["connection errors", metrics.connection_errors],
						].map(([label, value]) => (
							<div
								key={label}
								className="flex justify-between py-0.5 border-b border-[var(--color-line-0)] last:border-0"
							>
								<span className="text-[var(--color-fg-3)]">{label}</span>
								<span className="text-[var(--color-fg-1)] tabular-nums">
									{value}
								</span>
							</div>
						))}
						<AuditLossRows
							dropped={metrics.audit_dropped}
							persistFailed={metrics.audit_persist_failed}
						/>
					</div>
				)}
			</CardContent>
		</Card>
	);
}

function daemonEventText(row: AuditRow): string {
	try {
		const p = JSON.parse(row.input ?? "{}") as {
			event?: string;
			detail?: string;
		};
		return `${p.event ?? row.decision}${p.detail ? ` (${p.detail})` : ""}`;
	} catch {
		return row.decision;
	}
}

function EventRow({ row }: { row: AuditRow }) {
	return (
		<div className="flex items-center gap-2 py-1">
			<span className="text-[var(--color-fg-4)] shrink-0 w-16 tabular-nums">
				{fmtTime(row.timestamp)}
			</span>
			{row.tool === "__daemon" ? (
				<span className="text-[var(--ds-decision-force)]">
					daemon {daemonEventText(row)}
				</span>
			) : (
				<>
					<span
						className={`shrink-0 w-16 uppercase tracking-wider text-[10px] ${
							DECISION_COLOR[row.decision] ??
							"text-[var(--color-fg-3)]"
						}`}
					>
						{DECISION_ICON[row.decision] ?? "·"} {row.decision}
					</span>
					<span className="text-[var(--color-fg-1)] shrink-0 w-24 truncate">
						{row.tool}
					</span>
					<span className="text-[var(--color-fg-4)] shrink-0 w-14 text-right tabular-nums">
						{fmtNs(row.duration_ns)}
					</span>
					{row.rule_id && (
						<a
							href={`/rules?highlight=${encodeURIComponent(row.rule_id)}`}
							className="text-[var(--color-brand-text)]/80 hover:text-[var(--color-brand-text)] truncate transition-colors"
							title={row.rule_id}
						>
							{row.rule_id}
						</a>
					)}
				</>
			)}
		</div>
	);
}

function EventTailCard({ auditRows }: { auditRows: AuditRow[] }) {
	return (
		<Card data-tutorial="monitor-tail">
			<CardHeader className="flex items-center justify-between">
				<Eyebrow>live event tail</Eyebrow>
				<span className="text-[10px] font-mono text-[var(--color-fg-4)]">
					newest first · auto-updating
				</span>
			</CardHeader>
			<CardContent>
				{auditRows.length === 0 ? (
					<EmptyState className="py-6" title="no events yet" />
				) : (
					<div className="font-mono text-[11px] max-h-96 overflow-y-auto divide-y divide-[var(--color-line-0)]">
						{auditRows.map((row) => (
							<EventRow key={row.id} row={row} />
						))}
					</div>
				)}
			</CardContent>
		</Card>
	);
}

const DEBUG_ENDPOINTS: Array<[string, string]> = [
	["/api/state/runtime", "full metrics snapshot (cpu, memory, history, latency)"],
	["/api/json/limits", "resource limits config + breach state"],
	["/api/state/activity-tail?after=0&limit=20", "recent eval events"],
	["/api/json/daemon-status", "status, pid, log tail"],
	["/healthz", "process uptime"],
];

function DebugEndpointsCard() {
	return (
		<Card>
			<CardHeader>
				<Eyebrow>ai agent debug endpoints</Eyebrow>
			</CardHeader>
			<CardContent>
				<p className="text-[11px] font-mono text-[var(--color-fg-3)] mb-2.5">
					agents can query these endpoints directly for automated triage:
				</p>
				<div className="space-y-1 font-mono text-[11px]">
					{DEBUG_ENDPOINTS.map(([path, desc]) => (
						<div key={path} className="flex items-center gap-2">
							<span className="text-[var(--color-fg-4)]">GET</span>
							<a
								href={path}
								target="_blank"
								rel="noreferrer"
								className="text-[var(--color-brand-text)]/80 hover:text-[var(--color-brand-text)] transition-colors"
							>
								{path}
							</a>
							<span className="text-[var(--color-fg-4)]">— {desc}</span>
						</div>
					))}
				</div>
			</CardContent>
		</Card>
	);
}

function breachLook(metrics: Metrics, limitsData: LimitsData | null) {
	const cpuBreached = limitsData?.breaches?.cpu ?? false;
	const memBreached = limitsData?.breaches?.memory ?? false;
	return {
		cpuBreached,
		memBreached,
		cpuColor: cpuColorOf(metrics, cpuBreached),
		memColor: memBreached ? BAD_TEXT : "text-[var(--color-fg-1)]",
	};
}

function stripProps(
	metrics: Metrics,
	limitsData: LimitsData | null,
	burstBuffer: TelemetryStripProps["burstBuffer"],
): TelemetryStripProps {
	const m: Partial<DaemonMetrics> = metrics ?? {};
	const cfg = limitsData?.config;
	return {
		cpuPct: m.cpu_pct ?? 0,
		cpuLimit: cfg?.cpuLimitPct,
		memMb: m.memory_rss_mb ?? 0,
		memLimit: cfg?.memoryLimitMb,
		decisions: m.decisions,
		latency: m.latency,
		burstBuffer,
		evalsTotal: m.evals_total ?? 0,
	};
}

export function MonitorPage() {
	const burstBuffer = useEvalBurstBuffer();

	useEffect(() => {
		hydrateRingNow();
	}, []);
	const [now, setNow] = useState(Date.now());

	useEffect(() => {
		const t = setInterval(() => setNow(Date.now()), 1000);
		return () => clearInterval(t);
	}, []);

	const d = useMonitorData();
	const { metrics, limitsData } = d;
	const { cpuBreached, memBreached, cpuColor, memColor } = breachLook(metrics, limitsData);

	return (
		<div className="space-y-5">
			<MonitorHeader restartCount={d.restartCount} now={now} />

			<TelemetryConsoleStrip {...stripProps(metrics, limitsData, burstBuffer)} />

			<LimitBreachBanner
				limitsData={limitsData}
				metrics={metrics}
				cpuBreached={cpuBreached}
				memBreached={memBreached}
			/>

			<DaemonStatusCard
				metrics={metrics}
				daemonState={d.daemonState}
				error={d.metricsError}
				cpuColor={cpuColor}
			/>

			<SupervisorHealthCard supervisors={d.supervisorsData?.supervisors ?? []} />

			<ResourcesCard
				metrics={metrics}
				limitsData={limitsData}
				daemonState={d.daemonState}
				metricsError={d.metricsError}
				cpuBreached={cpuBreached}
				memBreached={memBreached}
				cpuColor={cpuColor}
				memColor={memColor}
				onSaved={d.refetchLimits}
			/>

			<TimelineCard timeline={d.timeline} gapNoticeAt={d.timelineGapNoticeAt} />

			<EvalCounters metrics={metrics} />

			<div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
				<LatencyCard metrics={metrics} daemonState={d.daemonState} metricsError={d.metricsError} />
				<EngineCard metrics={metrics} daemonState={d.daemonState} metricsError={d.metricsError} />
			</div>

			<EventTailCard auditRows={d.auditRows} />

			<TokenomicsEnforcementCard />

			<DebugEndpointsCard />
		</div>
	);
}

interface TelemetryStripProps {
	cpuPct: number;
	cpuLimit?: number | undefined;
	memMb: number;
	memLimit?: number | undefined;
	decisions?:
		| {
				allow: number;
				block: number;
				log: number;
				ask: number;
				force: number;
				shadow: number;
		  }
		| undefined;
	latency?:
		| {
				samples: number;
				p50_ns: number;
				p95_ns: number;
				p99_ns: number;
				max_ns: number;
		  }
		| undefined;
	evalsTotal: number;
	burstBuffer: ReadonlyArray<import("../core/eval-burst").EvalBurst>;
}

const NO_BURSTS: ReadonlyArray<import("../core/eval-burst").EvalBurst> =
	Object.freeze([]);

const FEED_HEIGHT = 260;
const FEED_BORDER = 2;

function useStripEvalsPerSec(burstBuffer: TelemetryStripProps["burstBuffer"]): number {
	return useMemo(() => {
		if (burstBuffer.length === 0) return 0;
		const cutoff = Date.now() - 10_000;
		return burstBuffer.filter((b) => b.ts_ms >= cutoff).length / 10;
	}, [burstBuffer]);
}

function CpuGauge({ cpuPct, cpuLimit }: { cpuPct: number; cpuLimit: number | undefined }) {
	return (
		<div className="lg:col-span-3 flex flex-col items-center justify-start gap-2 lg:max-h-[320px]">
			<LatencyGauge
				mode="ring"
				value={cpuPct}
				max={100}
				warnAt={((cpuLimit ?? 90) / 100) * 0.7}
				critAt={(cpuLimit ?? 90) / 100}
				display={`${cpuPct.toFixed(1)}%`}
				label="cpu"
				size={220}
				className="max-h-[240px]"
			/>
			<StreamingSparkline
				value={cpuPct}
				width={260}
				height={56}
				windowMs={60_000}
				color={TONE_COLOR.green}
				fillColor="color-mix(in srgb, var(--ds-decision-allow) 14%, transparent)"
				maxValue={100}
				className="w-full"
			/>
		</div>
	);
}

function MemoryGauge({ memMb, memLimit }: { memMb: number; memLimit: number | undefined }) {
	return (
		<div className="lg:col-span-3 flex flex-col items-center justify-start gap-2 lg:max-h-[320px]">
			<LatencyGauge
				mode="ring"
				value={memMb}
				max={memLimit ?? 1024}
				warnAt={0.7}
				critAt={0.9}
				display={`${memMb.toFixed(0)} MB`}
				label="memory"
				size={220}
				className="max-h-[240px]"
			/>
			<StreamingSparkline
				value={memMb}
				width={260}
				height={56}
				windowMs={60_000}
				color={TONE_COLOR.blue}
				fillColor="color-mix(in srgb, var(--ds-decision-force) 14%, transparent)"
				maxValue={memLimit ? memLimit * 1.1 : undefined}
				className="w-full"
			/>
		</div>
	);
}

function ThroughputRow({ evalsTotal, evalsPerSec, burstBuffer }: { evalsTotal: number; evalsPerSec: number; burstBuffer: TelemetryStripProps["burstBuffer"] }) {
	return (
		<div className="mt-4 grid grid-cols-1 lg:grid-cols-2 gap-3">
			<HeroMetric
				label="Total Evals"
				value={evalsTotal}
				tone="amber"
				sub={`${evalsPerSec.toFixed(1)}/s`}
				burstRing={burstBuffer}
			/>
			<Card className="gap-2 px-4 py-3">
				<div className="flex items-baseline justify-between">
					<Eyebrow>throughput · 60 s</Eyebrow>
					<span className="text-[10px] font-mono text-[var(--color-fg-3)] tabular-nums">
						{evalsPerSec.toFixed(1)}/s
					</span>
				</div>
				<StreamingSparkline
					value={evalsPerSec}
					width={420}
					height={56}
					windowMs={60_000}
					className="w-full"
				/>
			</Card>
		</div>
	);
}

function DecisionMixRow({ decisions }: { decisions: TelemetryStripProps["decisions"] }) {
	if (!decisions) return null;
	return (
		<div className="mt-4 pt-3 border-t border-[var(--color-line-0)]">
			<DecisionMix
				counters={{
					allow: decisions.allow,
					block: decisions.block,
					ask: decisions.ask,
					log: decisions.log,
					force: decisions.force,
					shadow: decisions.shadow,
				}}
			/>
		</div>
	);
}

function TelemetryConsoleStrip({
	cpuPct,
	cpuLimit,
	memMb,
	memLimit,
	decisions,
	latency,
	evalsTotal,
	burstBuffer,
}: TelemetryStripProps) {
	const evalsPerSec = useStripEvalsPerSec(burstBuffer);
	const ring = useDeferredValue(burstBuffer, NO_BURSTS);
	const feedPending = ring === NO_BURSTS && burstBuffer.length > 0;

	return (
		<Card
			className="grid-bleed p-3"
			style={{ contain: "layout paint" }}
		>
			<div className="grid grid-cols-1 lg:grid-cols-12 gap-4 lg:min-h-[320px]">
				<CpuGauge cpuPct={cpuPct} cpuLimit={cpuLimit} />
				<MemoryGauge memMb={memMb} memLimit={memLimit} />
				<div className="lg:col-span-6 lg:max-h-[320px]">
					<LatencyTrace
						latency={latency}
						bursts={ring}
						gaugeMaxMs={10}
						windowMs={30_000}
						trendWindowSec={60}
						gaugeSize={200}
					/>
				</div>
			</div>

			<ThroughputRow evalsTotal={evalsTotal} evalsPerSec={evalsPerSec} burstBuffer={ring} />

			<DecisionMixRow decisions={decisions} />
			<div className="mt-4 pt-3 border-t border-[var(--color-line-0)]">
				<div className="flex items-center justify-between mb-2">
					<Eyebrow>live event stream · newest first</Eyebrow>
					<span className="text-[10px] font-mono text-[var(--color-fg-3)]">
						{burstBuffer.length} buffered · hover to pause
					</span>
				</div>
				{feedPending ? (
					<div
						aria-hidden="true"
						data-feed-placeholder=""
						style={{ height: FEED_HEIGHT + FEED_BORDER }}
					/>
				) : (
					<TelemetryFeed
						variant="decision"
						bursts={ring}
						windowSize={100}
						height={FEED_HEIGHT}
					/>
				)}
			</div>
		</Card>
	);
}
