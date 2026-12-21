import { useCallback, useEffect, useRef, useState } from "react";
import type { CdpProfile } from "../components/FlameChart";
import { FlameChart } from "../components/FlameChart";
import { CountUp, ElectricBorder } from "../components/bits";
import { Badge, StatusPill } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Card, CardContent, CardHeader } from "../components/ui/card";
import { EmptyState } from "../components/ui/empty-state";
import { Eyebrow } from "../components/ui/section-header";
import { Tabs } from "../components/ui/tabs";
import { DECISION_TEXT_CLASS } from "../components/ui/tone";
import {
	InspectorMemoryGrid,
	MetricCard,
	ProfilerSummary,
	ProgressBar,
} from "../components/ui/metrics";
import { useAuth } from "../hooks/useAuth";
import { useFetch } from "../hooks/useFetch";
import { useInspector } from "../hooks/useInspector";

interface PhaseStat {
	name: string;
	median_ns: number;
	p95_ns: number;
	pct_of_total: number;
}

interface Anomaly {
	type: string;
	count: number;
	max_ms: number;
	likely_cause: string;
}

interface Recommendation {
	severity: "critical" | "high" | "medium" | "low";
	type: string;
	message: string;
	fix_command: string;
}

interface Diagnosis {
	analyzed_evals: number;
	evals_with_phases: number;
	median_eval_ns: number;
	p99_eval_ns: number;
	bottleneck: string | null;
	phases: PhaseStat[];
	anomalies: Anomaly[];
	recommendations: Recommendation[];
}

interface Session {
	index: number;
	start_ts: number;
	end_ts: number;
	duration_s: number;
	evals: number;
	allowed: number;
	blocked: number;
	asked: number;
	forced: number;
	avg_ns: number;
	block_rate_pct: number;
	top_rule: string | null;
	is_current: boolean;
}

interface ProfileData {
	diagnosis: Diagnosis | null;
	sessions: Session[];
}

function fmtNs(ns: number): string {
	if (ns < 1_000_000) return `${(ns / 1_000).toFixed(0)}µs`;
	if (ns < 1_000_000_000) return `${(ns / 1_000_000).toFixed(1)}ms`;
	return `${(ns / 1_000_000_000).toFixed(2)}s`;
}

function fmtDate(epochSec: number): string {
	return new Date(epochSec * 1000).toLocaleString();
}

const SEV_VARIANT: Record<string, "red" | "amber" | "blue" | "gray"> = {
	critical: "red",
	high: "red",
	medium: "amber",
	low: "blue",
};

const SEV_BORDER: Record<string, string> = {
	critical: "border-l-[color-mix(in_srgb,var(--ds-decision-block)_70%,transparent)]",
	high: "border-l-[color-mix(in_srgb,var(--ds-decision-block)_50%,transparent)]",
	medium: "border-l-[color-mix(in_srgb,var(--ds-decision-ask)_60%,transparent)]",
	low: "border-l-[color-mix(in_srgb,var(--ds-decision-force)_50%,transparent)]",
};

function ProfileMetricCards({ diagnosis }: { diagnosis: Diagnosis }) {
	return (
		<div
			data-tutorial="profile-metrics"
			className="grid grid-cols-2 lg:grid-cols-4 gap-2"
		>
			{[
				{
					label: "evals analyzed",
					value: <CountUp to={diagnosis.analyzed_evals} separator="," />,
				},
				{ label: "median (inside)", value: fmtNs(diagnosis.median_eval_ns) },
				{ label: "p99 (inside)", value: fmtNs(diagnosis.p99_eval_ns) },
				{ label: "bottleneck", value: diagnosis.bottleneck ?? "—" },
			].map((s) => (
				<MetricCard
					key={s.label}
					label={s.label}
					value={s.value}
					labelPlacement="above"
					valueClassName="text-xl font-medium tabular-nums text-[var(--color-fg-0)]"
				/>
			))}
		</div>
	);
}

function PhaseRow({ p, isBottleneck }: { p: PhaseStat; isBottleneck: boolean }) {
	return (
		<div className="flex items-center gap-3 text-xs">
			<span
				className={`w-28 font-mono truncate ${
					isBottleneck
						? "text-[var(--color-brand-text)] font-medium"
						: "text-[var(--color-fg-2)]"
				}`}
				title={isBottleneck ? "bottleneck" : undefined}
			>
				{p.name}
			</span>
			<ProgressBar
				pct={Math.min(p.pct_of_total, 100)}
				tone={isBottleneck ? "amber" : "gray"}
				className="h-1 flex-1"
			/>
			<span className="w-16 text-right text-[var(--color-fg-1)] tabular-nums font-mono">
				{fmtNs(p.median_ns)}
			</span>
			<span className="w-10 text-right text-[var(--color-fg-3)] tabular-nums font-mono">
				{p.pct_of_total}%
			</span>
			<span className="w-20 text-right text-[var(--color-fg-4)] tabular-nums font-mono text-[10px]">
				p95 {fmtNs(p.p95_ns)}
			</span>
		</div>
	);
}

function PhaseBreakdown({ diagnosis }: { diagnosis: Diagnosis }) {
	if (diagnosis.phases.length === 0) return null;
	return (
		<Card>
			<CardHeader>
				<Eyebrow>phase breakdown</Eyebrow>
			</CardHeader>
			<CardContent>
				<div className="space-y-2">
					{diagnosis.phases
						.filter((p) => p.median_ns > 0)
						.map((p) => (
							<PhaseRow
								key={p.name}
								p={p}
								isBottleneck={p.name === diagnosis.bottleneck}
							/>
						))}
				</div>
			</CardContent>
		</Card>
	);
}

function RecommendationBody({ r }: { r: Recommendation }) {
	return (
		<div
			className={`border border-[var(--color-line-1)] bg-[var(--color-surface-0)] rounded-sm px-3 py-2.5 border-l-2 ${
				SEV_BORDER[r.severity] ?? "border-l-[var(--color-line-2)]"
			}`}
		>
			<div className="flex items-center gap-2 mb-1.5">
				<Badge variant={SEV_VARIANT[r.severity] ?? "gray"}>
					{r.severity}
				</Badge>
				<span className="text-[10px] font-mono uppercase tracking-wider text-[var(--color-fg-3)]">
					{r.type}
				</span>
			</div>
			<p className="text-sm text-[var(--color-fg-1)] leading-relaxed">
				{r.message}
			</p>
			{r.fix_command && (
				<code className="text-[11px] text-[var(--color-brand-text)] font-mono mt-1.5 block">
					$ {r.fix_command}
				</code>
			)}
		</div>
	);
}

function RecommendationsCard({ recommendations }: { recommendations: Recommendation[] }) {
	if (recommendations.length === 0) return null;
	return (
		<Card>
			<CardHeader>
				<Eyebrow>recommendations · {recommendations.length}</Eyebrow>
			</CardHeader>
			<CardContent className="space-y-2">
				{recommendations.map((r, i) => {
					const body = <RecommendationBody r={r} />;
					return r.severity === "critical" ? (
						<ElectricBorder
							key={i}
							borderRadius={2}
							color="var(--color-decision-block)"
						>
							{body}
						</ElectricBorder>
					) : (
						<div key={i}>{body}</div>
					);
				})}
			</CardContent>
		</Card>
	);
}

function AnomaliesCard({ anomalies }: { anomalies: Anomaly[] }) {
	if (anomalies.length === 0) return null;
	return (
		<Card>
			<CardHeader>
				<Eyebrow>anomalies · {anomalies.length}</Eyebrow>
			</CardHeader>
			<CardContent>
				<div className="divide-y divide-[var(--color-line-0)]">
					{anomalies.map((a, i) => (
						<div
							key={i}
							className="py-2 flex items-center gap-4 text-xs font-mono"
						>
							<span className="w-24 text-[var(--color-brand-text)] uppercase tracking-wider text-[10px]">
								{a.type}
							</span>
							<span className="w-10 tabular-nums text-[var(--color-fg-1)]">
								{a.count}×
							</span>
							<span className="w-20 tabular-nums text-[var(--color-fg-1)]">
								{a.max_ms}ms max
							</span>
							<span className="text-[var(--color-fg-3)]">
								{a.likely_cause}
							</span>
						</div>
					))}
				</div>
			</CardContent>
		</Card>
	);
}

function SessionCounts({ s }: { s: Session }) {
	return (
		<>
			<span className="text-[var(--ds-decision-allow)] tabular-nums font-mono">
				{s.allowed} allow
			</span>
			{s.blocked > 0 && (
				<span className="text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2 tabular-nums font-mono">
					{s.blocked} block ({s.block_rate_pct}%)
				</span>
			)}
			{s.asked > 0 && (
				<span className="text-[var(--ds-decision-ask)] tabular-nums font-mono">
					{s.asked} ask
				</span>
			)}
			{s.forced > 0 && (
				<span className="text-[var(--ds-decision-force)] tabular-nums font-mono">
					{s.forced} force
				</span>
			)}
		</>
	);
}

function SessionLine({ s }: { s: Session }) {
	return (
		<div
			className={`px-4 py-2.5 flex flex-wrap items-center gap-x-5 gap-y-1 text-xs ${
				s.is_current
					? "bg-[var(--ds-bg-subtle)] border-l-2 border-l-[var(--ds-decision-ask)]"
					: ""
			}`}
		>
			<div className="flex items-center gap-2 w-48 shrink-0">
				<span className="text-[var(--color-fg-3)] tabular-nums font-mono">
					{fmtDate(s.start_ts)}
				</span>
				{s.is_current && <Badge variant="amber">current</Badge>}
			</div>

			<span className="text-[var(--color-fg-2)] tabular-nums font-mono w-20">
				{s.evals} eval{s.evals !== 1 ? "s" : ""}
			</span>

			<SessionCounts s={s} />

			{s.avg_ns > 0 && (
				<span className="text-[var(--color-fg-3)] tabular-nums ml-auto font-mono">
					avg {fmtNs(s.avg_ns)}
				</span>
			)}
			{s.top_rule && (
				<a
					href={`/rules?highlight=${encodeURIComponent(s.top_rule)}`}
					className="text-[var(--color-fg-4)] hover:text-[var(--color-brand-text)] font-mono truncate max-w-xs transition-colors w-full pl-48"
					title={`most blocked rule: ${s.top_rule}`}
				>
					top block: {s.top_rule}
				</a>
			)}
		</div>
	);
}

function SessionHistory({ sessions }: { sessions: Session[] }) {
	if (sessions.length === 0) return null;
	return (
		<Card>
			<CardHeader className="flex items-center justify-between">
				<Eyebrow>session history</Eyebrow>
				<span className="text-[10px] font-mono text-[var(--color-fg-3)] tabular-nums">
					{sessions.length} session{sessions.length !== 1 ? "s" : ""}
				</span>
			</CardHeader>
			<CardContent className="p-0">
				<div className="divide-y divide-[var(--color-line-0)]">
					{[...sessions].reverse().map((s, i) => (
						<SessionLine key={i} s={s} />
					))}
				</div>
			</CardContent>
		</Card>
	);
}

function EvalProfileTab() {
	const { data } = useFetch<ProfileData>("/api/json/profile");

	if (!data) {
		return (
			<p className="text-[11px] font-mono uppercase tracking-wider text-[var(--color-fg-3)]">
				loading profile…
			</p>
		);
	}

	const { diagnosis, sessions } = data;

	if (!diagnosis || diagnosis.analyzed_evals === 0) {
		return (
			<EmptyState
				title={
					<span className="font-mono text-[12px]">
						no eval data yet — run{" "}
						<code className="text-[var(--color-brand-text)]">ssg eval</code> to
						start recording
					</span>
				}
			/>
		);
	}

	return (
		<div className="space-y-5">
			<ProfileMetricCards diagnosis={diagnosis} />
			<PhaseBreakdown diagnosis={diagnosis} />
			<RecommendationsCard recommendations={diagnosis.recommendations} />
			<AnomaliesCard anomalies={diagnosis.anomalies} />
			<SessionHistory sessions={sessions} />
		</div>
	);
}

interface ConsoleEntry {
	id: number;
	type: string;
	args: Array<{ type: string; value?: unknown; description?: string }>;
	timestamp: number;
}

interface MemoryUsage {
	rss: number;
	heapTotal: number;
	heapUsed: number;
	external: number;
}

interface RuntimeEvalResult {
	result: { type: string; value?: unknown; description?: string };
}

const CONSOLE_TYPE_COLOR: Record<string, string> = {
	log: "text-[var(--color-fg-1)]",
	info: DECISION_TEXT_CLASS.force,
	warn: DECISION_TEXT_CLASS.ask,
	error: DECISION_TEXT_CLASS.block,
	debug: "text-[var(--color-fg-3)]",
};

function argToString(arg: {
	type: string;
	value?: unknown;
	description?: string;
}): string {
	if (arg.value != null) return String(arg.value);
	if (arg.description) return arg.description;
	return `[${arg.type}]`;
}

type Inspector = ReturnType<typeof useInspector>;

function fmtBytes(b: number): string {
	if (b < 1024) return `${b}B`;
	if (b < 1024 * 1024) return `${(b / 1024).toFixed(1)}KB`;
	return `${(b / 1024 / 1024).toFixed(1)}MB`;
}

function inspectorStatusText(inspector: Inspector): string {
	if (inspector.connected) {
		return `connected${inspector.bunVersion ? ` · bun v${inspector.bunVersion}` : ""}`;
	}
	if (inspector.connecting) return "connecting…";
	return inspector.active
		? "inspector active, connecting…"
		: "inspector not available";
}

function inspectorStatusTone(inspector: Inspector): "ok" | "warn" | "info" | "idle" {
	if (inspector.connected) return "ok";
	if (inspector.connecting) return "warn";
	return inspector.active ? "info" : "idle";
}

function useInspectorConsole(inspector: Inspector) {
	const [console_, setConsole] = useState<ConsoleEntry[]>([]);
	const consoleEndRef = useRef<HTMLDivElement>(null);
	const entryIdRef = useRef(0);

	useEffect(() => {
		consoleEndRef.current?.scrollIntoView({ behavior: "smooth" });
	}, []);

	useEffect(() => {
		if (!inspector.connected) return;

		inspector.sendCommand("Runtime.enable").catch(() => {
		});

		const off = inspector.onEvent("Runtime.consoleAPICalled", (params) => {
			const p = params as {
				type: string;
				args: ConsoleEntry["args"];
				timestamp: number;
			};
			setConsole((prev) => {
				const next = [
					...prev,
					{
						id: entryIdRef.current++,
						type: p.type ?? "log",
						args: p.args ?? [],
						timestamp: p.timestamp ?? Date.now(),
					},
				];
				return next.length > 500 ? next.slice(-500) : next;
			});
		});

		return off;
	}, [inspector.connected, inspector.sendCommand, inspector.onEvent]); // eslint-disable-line react-hooks/exhaustive-deps

	return { console_, setConsole, consoleEndRef };
}

function useCpuProfiler(inspector: Inspector) {
	const [profiling, setProfiling] = useState(false);
	const [profile, setProfile] = useState<CdpProfile | null>(null);

	const handleStartProfile = useCallback(async () => {
		try {
			await inspector.sendCommand("Profiler.enable");
			await inspector.sendCommand("Profiler.start");
			setProfiling(true);
			setProfile(null);
		} catch (e) {
			console.error("Profiler.start failed:", e);
		}
	}, [inspector]);

	const handleStopProfile = useCallback(async () => {
		try {
			const result = await inspector.sendCommand<{ profile: CdpProfile }>(
				"Profiler.stop",
			);
			setProfiling(false);
			setProfile(result.profile);
		} catch (e) {
			console.error("Profiler.stop failed:", e);
			setProfiling(false);
		}
	}, [inspector]);

	return { profiling, profile, handleStartProfile, handleStopProfile };
}

function useMemoryUsage(inspector: Inspector) {
	const [memory, setMemory] = useState<MemoryUsage | null>(null);
	const [memLoading, setMemLoading] = useState(false);

	const handleRefreshMemory = useCallback(async () => {
		setMemLoading(true);
		try {
			const result = await inspector.sendCommand<RuntimeEvalResult>(
				"Runtime.evaluate",
				{
					expression: "JSON.stringify(process.memoryUsage())",
					returnByValue: true,
				},
			);
			const mem = JSON.parse(result.result.value as string) as MemoryUsage;
			setMemory(mem);
		} catch {
		} finally {
			setMemLoading(false);
		}
	}, [inspector]);

	return { memory, memLoading, handleRefreshMemory };
}

function InspectorConnectionCard({ inspector }: { inspector: Inspector }) {
	const handleReconnect = useCallback(() => {
		if (inspector.preconfiguredTarget) {
			inspector.connect(inspector.preconfiguredTarget.id);
		}
	}, [inspector]);

	const statusTone = inspectorStatusTone(inspector);

	return (
		<Card>
			<CardHeader className="flex items-center justify-between">
				<Eyebrow>runtime inspector</Eyebrow>
				<div className="flex items-center gap-3">
					<StatusPill
						tone={statusTone}
						pulse={statusTone === "warn"}
						className="font-mono"
					>
						{inspectorStatusText(inspector)}
					</StatusPill>
					{inspector.connected ? (
						<Button variant="ghost" size="sm" onClick={inspector.disconnect}>
							disconnect
						</Button>
					) : (
						<Button
							variant="ghost"
							size="sm"
							onClick={
								inspector.preconfiguredTarget
									? handleReconnect
									: inspector.refetch
							}
							disabled={inspector.connecting}
						>
							{inspector.preconfiguredTarget ? "reconnect" : "refresh"}
						</Button>
					)}
				</div>
			</CardHeader>
			{inspector.error && (
				<CardContent>
					<p className="text-xs text-[var(--ds-text-primary)] border-l-2 border-l-[var(--ds-decision-block)] pl-2 font-mono">{inspector.error}</p>
				</CardContent>
			)}
		</Card>
	);
}

type CpuProfiler = ReturnType<typeof useCpuProfiler>;

function CpuProfilerCard({ prof }: { prof: CpuProfiler }) {
	const { profiling, profile } = prof;
	return (
		<Card>
			<CardHeader className="flex items-center justify-between">
				<Eyebrow>cpu profiler</Eyebrow>
				<div className="flex items-center gap-2">
					{profiling && (
						<StatusPill tone="bad" pulse className="uppercase">
							recording
						</StatusPill>
					)}
					{!profiling ? (
						<Button
							variant="primary"
							size="sm"
							onClick={prof.handleStartProfile}
						>
							start recording
						</Button>
					) : (
						<Button
							variant="danger"
							size="sm"
							onClick={prof.handleStopProfile}
						>
							stop &amp; render
						</Button>
					)}
				</div>
			</CardHeader>
			<CardContent>
				{profile ? (
					<ProfilerSummary profile={profile}>
						<div className="bg-[var(--color-surface-0)] border border-[var(--color-line-1)] rounded-sm p-2 overflow-x-hidden">
							<FlameChart profile={profile} />
						</div>
					</ProfilerSummary>
				) : (
					<p className="text-[11px] font-mono text-[var(--color-fg-3)]">
						{profiling
							? "recording… perform actions in ssg, then stop."
							: "click start recording, perform actions, then stop."}
					</p>
				)}
			</CardContent>
		</Card>
	);
}

type MemoryState = ReturnType<typeof useMemoryUsage>;

function MemoryCard({ mem }: { mem: MemoryState }) {
	const { memory, memLoading } = mem;
	return (
		<Card>
			<CardHeader className="flex items-center justify-between">
				<Eyebrow>memory</Eyebrow>
				<Button
					variant="ghost"
					size="sm"
					onClick={mem.handleRefreshMemory}
					disabled={memLoading}
				>
					{memLoading ? "…" : "refresh"}
				</Button>
			</CardHeader>
			<CardContent>
				{memory ? (
					<InspectorMemoryGrid memory={memory} formatValue={fmtBytes} />
				) : (
					<p className="text-[11px] font-mono text-[var(--color-fg-3)]">
						click refresh to fetch process.memoryUsage().
					</p>
				)}
			</CardContent>
		</Card>
	);
}

function ConsoleCard({ log }: { log: ReturnType<typeof useInspectorConsole> }) {
	const { console_, setConsole, consoleEndRef } = log;
	return (
		<Card>
			<CardHeader className="flex items-center justify-between">
				<Eyebrow>console</Eyebrow>
				<Button variant="ghost" size="sm" onClick={() => setConsole([])}>
					clear
				</Button>
			</CardHeader>
			<CardContent>
				<div className="bg-[var(--color-surface-0)] border border-[var(--color-line-1)] rounded-sm p-2 h-56 overflow-y-auto font-mono text-[11px]">
					{console_.length === 0 ? (
						<p className="text-[var(--color-fg-4)]">
							console output will appear here…
						</p>
					) : (
						console_.map((entry) => (
							<div
								key={entry.id}
								className={`py-0.5 border-b border-[var(--color-line-0)] ${
									CONSOLE_TYPE_COLOR[entry.type] ??
									"text-[var(--color-fg-1)]"
								}`}
							>
								<span className="text-[var(--color-fg-4)] mr-2 uppercase tracking-wider">
									[{entry.type}]
								</span>
								{entry.args.map(argToString).join(" ")}
							</div>
						))
					)}
					<div ref={consoleEndRef} />
				</div>
			</CardContent>
		</Card>
	);
}

function InspectorTab() {
	const inspector = useInspector();
	const prof = useCpuProfiler(inspector);
	const mem = useMemoryUsage(inspector);
	const log = useInspectorConsole(inspector);

	return (
		<div className="space-y-5">
			<InspectorConnectionCard inspector={inspector} />

			{inspector.connected && (
				<>
					<CpuProfilerCard prof={prof} />
					<MemoryCard mem={mem} />
					<ConsoleCard log={log} />
				</>
			)}

			{!inspector.connected && !inspector.connecting && (
				<EmptyState
					title={
						inspector.active
							? "waiting for inspector connection…"
							: "inspector auto-starts with ssg serve. profiler, memory, and console appear here once connected."
					}
				/>
			)}
		</div>
	);
}

type AuthState = ReturnType<typeof useAuth>;

function AccountBadge({ signedIn }: { signedIn: boolean }) {
	if (!signedIn) return <Badge variant="gray">Signed out</Badge>;
	return <Badge variant="green">Signed in</Badge>;
}

interface AccountActionProps {
	signedIn: boolean;
	checking: boolean;
	busy: boolean;
	onSignOut: () => void;
}

function AccountAction({ signedIn, checking, busy, onSignOut }: AccountActionProps) {
	if (checking || !signedIn) return null;
	return (
		<Button
			variant="secondary"
			size="sm"
			disabled={busy}
			onClick={onSignOut}
			title="Sign out of this dashboard session"
		>
			{busy ? "Signing out…" : "Sign out"}
		</Button>
	);
}

function SignedInDetails({ auth }: { auth: AuthState }) {
	const { email, status } = auth;
	return (
		<dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5 text-[13px]">
			<dt className="text-[var(--color-fg-3)]">User</dt>
			<dd className="text-[var(--color-fg-0)] font-medium">
				{email ?? "—"}
			</dd>
			{status?.auth_method ? (
				<>
					<dt className="text-[var(--color-fg-3)]">Method</dt>
					<dd className="text-[var(--color-fg-0)]">
						{status.auth_method}
					</dd>
				</>
			) : null}
		</dl>
	);
}

function SignedOutNote() {
	return (
		<p className="text-[13px] text-[var(--color-fg-3)]">
			Not signed in. ssg is free and works without an account.
		</p>
	);
}

function AccountBody({ auth, checking }: { auth: AuthState; checking: boolean }) {
	if (checking) {
		return (
			<p className="text-[13px] text-[var(--color-fg-3)]">
				Checking sign-in status…
			</p>
		);
	}
	return auth.signedIn ? (
		<SignedInDetails auth={auth} />
	) : (
		<SignedOutNote />
	);
}

export function AccountCard() {
	const auth = useAuth();
	const { signedIn, status, signOut, loading } = auth;
	const [busy, setBusy] = useState(false);
	const [signOutError, setSignOutError] = useState<string | null>(null);

	const checking = loading && status === null;

	const card = (
		<Card>
			<CardHeader>
				<div className="flex items-center justify-between gap-3">
					<div className="flex items-center gap-2">
						<h3 className="text-sm font-semibold text-[var(--color-fg-0)]">
							Dashboard session
						</h3>
						<AccountBadge signedIn={signedIn} />
					</div>
					<AccountAction
						signedIn={signedIn}
						checking={checking}
						busy={busy}
						onSignOut={() => {
							setBusy(true);
							setSignOutError(null);
							void signOut()
								.then((failure) => setSignOutError(failure))
								.finally(() => setBusy(false));
						}}
					/>
				</div>
				{signOutError !== null ? (
					<p
						role="alert"
						className="text-[12px] text-[var(--ds-text-primary)] border-l-2 border-l-[var(--ds-decision-block)] pl-2"
					>
						{signOutError}
					</p>
				) : null}
			</CardHeader>
			<CardContent>
				<AccountBody auth={auth} checking={checking} />
			</CardContent>
		</Card>
	);
	return card;
}

export function ProfilePage() {
	const [tab, setTab] = useState<"eval" | "inspector">("eval");

	return (
		<div className="space-y-5">
			<AccountCard />
			<div className="space-y-0">
				<div
					data-tutorial="profile-tabs"
					className="mb-5"
				>
					<Tabs
						variant="underline"
						aria-label="Profile view"
						value={tab}
						onChange={setTab}
						items={[
							{
								value: "eval",
								label: "eval profile",
								title: "View eval profile — latency breakdown and session history",
							},
							{
								value: "inspector",
								label: "runtime inspector",
								title:
									"View runtime inspector — CPU profiler, memory usage, and console output",
							},
						]}
					/>
				</div>
				{tab === "eval" ? <EvalProfileTab /> : <InspectorTab />}
			</div>
		</div>
	);
}
