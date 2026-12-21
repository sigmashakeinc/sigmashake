import { useCallback, useEffect, useRef, useState } from "react";
import type { ReactNode } from "react";
import type { CdpProfile } from "../components/FlameChart";
import { FlameChart } from "../components/FlameChart";
import { ClickSpark, CountUp, ElectricBorder } from "../components/bits";
import { Alert } from "../components/ui/alert";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Card, CardContent, CardHeader } from "../components/ui/card";
import { CodeBlock } from "../components/ui/code-block";
import { EmptyState } from "../components/ui/empty-state";
import { Eyebrow } from "../components/ui/section-header";
import { HealthPanel, HealthRow } from "../components/ui/health-panel";
import { LiveCounter } from "../components/ui/live-counter";
import {
	InspectorMemoryGrid,
	MetricPanel,
	ProfilerSummary,
	ProgressBar,
} from "../components/ui/metrics";
import { useFetch } from "../hooks/useFetch";
import { useInspector } from "../hooks/useInspector";
import { useSseEvents } from "../hooks/useSseEvents";
import { csrfHeaders } from "../lib/csrf";
import { after } from "../lib/timers";
import { readJsonAny } from "../lib/utils";
import { roleLimit, useRoleDisabled } from "../lib/whoami";

interface DbTable {
	name: string;
	row_count: number;
}

interface WalCheckpoint {
	busy: number;
	log: number;
	checkpointed: number;
}

interface ObservabilityData {
	db: {
		path: string;
		file_size_bytes: number;
		journal_mode: string;
		synchronous: string;
		cache_size_kb: number;
		page_size: number;
		page_count: number;
		allocated_bytes: number;
		wal_checkpoint: WalCheckpoint | null;
		tables: DbTable[];
		error?: string;
	};
	audit: {
		total_rows: number;
		max_rows: number;
		utilization_pct: number;
		oldest_timestamp: number | null;
		newest_timestamp: number | null;
	};
	rules: {
		file_count: number;
		file_rule_count: number;
		db_rule_count: number;
		db_enabled_count: number;
		drift_detected: boolean;
		drift_details: {
			only_in_files: string[];
			only_in_db: string[];
		};
		rules_dir: string;
		last_reload_at: number | null;
	};
	process: {
		pid: number;
		uptime_ms: number;
		memory_rss_mb: number;
		runtime?: string;
		runtime_version?: string;
		bun_version: string;
		node_version: string;
		platform: string;
		arch: string;
	};
	flight_recorder: {
		path: string;
		file_size_bytes: number;
		approx_entries: number;
	};
	daemon: "connected" | "disconnected";
}

interface EvaldLogData {
	lines: string[];
	path: string;
	error?: string;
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

function fmtBytes(b: number): string {
	if (b === 0) return "0 B";
	if (b < 1024) return `${b} B`;
	if (b < 1024 * 1024) return `${(b / 1024).toFixed(1)} KB`;
	if (b < 1024 * 1024 * 1024) return `${(b / (1024 * 1024)).toFixed(2)} MB`;
	return `${(b / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

function fmtBytesShort(b: number): string {
	if (b < 1024) return `${b}B`;
	if (b < 1024 * 1024) return `${(b / 1024).toFixed(1)}KB`;
	return `${(b / 1024 / 1024).toFixed(1)}MB`;
}

function fmtUptime(ms: number): string {
	const s = Math.floor(ms / 1000);
	if (s < 60) return `${s}s`;
	const m = Math.floor(s / 60);
	if (m < 60) return `${m}m ${s % 60}s`;
	const h = Math.floor(m / 60);
	return `${h}h ${m % 60}m`;
}

function fmtTs(epochSeconds: number | null): string {
	if (!epochSeconds) return "—";
	return new Date(epochSeconds * 1000).toLocaleString();
}

function fmtRelativeTs(epochMs: number | null): string {
	if (!epochMs || epochMs === 0) return "never";
	const diff = Math.round((Date.now() - epochMs) / 1000);
	if (diff < 5) return "just now";
	if (diff < 60) return `${diff}s ago`;
	const m = Math.floor(diff / 60);
	if (m < 60) return `${m}m ago`;
	return `${Math.floor(m / 60)}h ago`;
}

function SectionLabel({
	children,
	className,
}: {
	children: React.ReactNode;
	className?: string;
}) {
	return <Eyebrow className={`mb-2.5 ${className ?? ""}`}>{children}</Eyebrow>;
}

function KV({
	label,
	value,
	mono = true,
	accent,
}: {
	label: string;
	value: React.ReactNode;
	mono?: boolean;
	accent?: string;
}) {
	return (
		<div className="flex items-baseline justify-between gap-4 py-1.5 border-b border-[var(--color-line-0)] last:border-0">
			<span className="text-xs text-[var(--color-fg-3)] shrink-0 font-mono">
				{label}
			</span>
			<span
				className={`text-xs text-right truncate max-w-[65%] ${mono ? "font-mono tabular-nums" : ""} ${accent ?? "text-[var(--color-fg-1)]"}`}
			>
				{value}
			</span>
		</div>
	);
}

function StatusPill({
	ok,
	label,
	badLabel,
}: {
	ok: boolean;
	label: string;
	badLabel?: string;
}) {
	return ok ? (
		<Badge variant="green">{label}</Badge>
	) : (
		<Badge variant="red">{badLabel ?? label}</Badge>
	);
}

function CapacityBar({
	pct,
	total,
	max,
}: {
	pct: number;
	total: number;
	max: number;
}) {
	const tone: "green" | "amber" | "red" =
		pct < 60 ? "green" : pct < 85 ? "amber" : "red";
	const valueColor =
		pct >= 85
			? "text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2"
			: pct >= 60
				? "text-[var(--ds-decision-ask)]"
				: "text-[var(--ds-decision-allow)]";

	return (
		<div className="space-y-1.5">
			<div className="flex items-center justify-between text-xs font-mono tabular-nums">
				<span className="text-[var(--color-fg-3)]">
					{total.toLocaleString()} / {max.toLocaleString()} rows
				</span>
				<span className={valueColor}>{pct}%</span>
			</div>
			<ProgressBar pct={pct} tone={tone} className="h-1.5" />
		</div>
	);
}

const AUTO_PROFILE_DURATION_MS = 3000;

const CONSOLE_TYPE_COLOR: Record<string, string> = {
	log: "text-[var(--color-fg-1)]",
	info: "text-[var(--ds-decision-force)]",
	warn: "text-[var(--ds-decision-ask)]",
	error: "text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2",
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

function useConsoleFeed(inspector: Inspector) {
	const [console_, setConsole] = useState<ConsoleEntry[]>([]);
	const consoleEndRef = useRef<HTMLDivElement>(null);
	const entryIdRef = useRef(0);
	const consoleFirstRenderRef = useRef(true);

	useEffect(() => {
		if (consoleFirstRenderRef.current) {
			consoleFirstRenderRef.current = false;
			return;
		}
		const end = consoleEndRef.current;
		if (!end) return;
		const container = end.parentElement;
		if (container) {
			container.scrollTop = container.scrollHeight;
		}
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
	}, [inspector.connected, inspector.onEvent, inspector.sendCommand]); // eslint-disable-line react-hooks/exhaustive-deps

	return { console_, setConsole, consoleEndRef };
}

function useAutoConnect(inspector: Inspector) {
	useEffect(() => {
		if (
			inspector.preconfiguredTarget &&
			!inspector.connected &&
			!inspector.connecting
		) {
			inspector.connect(inspector.preconfiguredTarget.id);
		}
	}, [inspector]); // eslint-disable-line react-hooks/exhaustive-deps
}

async function readMemoryUsage(inspector: Inspector): Promise<MemoryUsage> {
	const result = await inspector.sendCommand<RuntimeEvalResult>(
		"Runtime.evaluate",
		{
			expression: "JSON.stringify(process.memoryUsage())",
			returnByValue: true,
		},
	);
	return JSON.parse(result.result.value as string) as MemoryUsage;
}

interface ProfileSinks {
	setProfiling: (v: boolean) => void;
	setProfile: (p: CdpProfile | null) => void;
}

async function runAutoProfile(inspector: Inspector, s: ProfileSinks): Promise<void> {
	try {
		await inspector.sendCommand("Profiler.enable");
		await inspector.sendCommand("Profiler.start");
		s.setProfiling(true);

		after(AUTO_PROFILE_DURATION_MS, async () => {
			try {
				const result = await inspector.sendCommand<{ profile: CdpProfile }>(
					"Profiler.stop",
				);
				s.setProfiling(false);
				s.setProfile(result.profile);
			} catch {
				s.setProfiling(false);
			}
		});
	} catch {
	}
}

function useInspectorProfile(inspector: Inspector) {
	const [profiling, setProfiling] = useState(false);
	const [profile, setProfile] = useState<CdpProfile | null>(null);
	const [memory, setMemory] = useState<MemoryUsage | null>(null);
	const [memLoading, setMemLoading] = useState(false);
	const [autoStarted, setAutoStarted] = useState(false);

	useEffect(() => {
		if (!inspector.connected || autoStarted || profiling || profile) return;
		setAutoStarted(true);

		void runAutoProfile(inspector, { setProfiling, setProfile });

		readMemoryUsage(inspector)
			.then(setMemory)
			.catch(() => {
			});
	}, [
		inspector.connected,
		autoStarted,
		profiling,
		profile,
		inspector.sendCommand,
	]); // eslint-disable-line react-hooks/exhaustive-deps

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

	const handleRefreshMemory = useCallback(async () => {
		setMemLoading(true);
		try {
			setMemory(await readMemoryUsage(inspector));
		} catch {
		} finally {
			setMemLoading(false);
		}
	}, [inspector]);

	return {
		profiling,
		profile,
		memory,
		memLoading,
		autoStarted,
		handleStartProfile,
		handleStopProfile,
		handleRefreshMemory,
	};
}

function InspectorInactive() {
	return (
		<Card>
			<CardHeader className="flex items-center justify-between">
				<Eyebrow>runtime inspector</Eyebrow>
				<Badge variant="outline">inactive</Badge>
			</CardHeader>
			<CardContent>
				<p className="text-[11px] font-mono text-[var(--color-fg-4)]">
					the bun inspector is not active. restart{" "}
					<code className="text-[var(--color-brand-text)]">ssg serve</code> to
					enable it automatically.
				</p>
			</CardContent>
		</Card>
	);
}

function InspectorDisconnected({ inspector }: { inspector: Inspector }) {
	const handleReconnect = useCallback(() => {
		if (inspector.preconfiguredTarget) {
			inspector.connect(inspector.preconfiguredTarget.id);
		}
	}, [inspector]);

	return (
		<Card>
			<CardHeader className="flex items-center justify-between">
				<Eyebrow>runtime inspector</Eyebrow>
				<div className="flex items-center gap-2">
					<Badge variant="amber">
						{inspector.connecting ? "connecting…" : "available"}
					</Badge>
					{!inspector.connecting && (
						<Button variant="ghost" size="sm" onClick={handleReconnect}>
							connect
						</Button>
					)}
				</div>
			</CardHeader>
			<CardContent>
				<p className="text-[11px] font-mono text-[var(--color-fg-4)]">
					{inspector.connecting
						? "establishing websocket connection to bun inspector…"
						: "inspector is active but not connected. click connect to start profiling."}
				</p>
			</CardContent>
		</Card>
	);
}

function InspectorConnectedHeader({ inspector }: { inspector: Inspector }) {
	return (
		<Card>
			<CardHeader className="flex items-center justify-between">
				<Eyebrow>runtime inspector</Eyebrow>
				<div className="flex items-center gap-3">
					<span className="flex items-center gap-1.5 text-[11px] font-mono text-[var(--color-fg-2)]">
						<span className="inline-block w-1.5 h-1.5 rounded-full bg-[var(--ds-decision-allow)]" />
						connected
						{inspector.bunVersion ? ` · bun v${inspector.bunVersion}` : ""}
					</span>
					<Button variant="ghost" size="sm" onClick={inspector.disconnect}>
						disconnect
					</Button>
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

type InspectorProfile = ReturnType<typeof useInspectorProfile>;

function ProfilerCard({ prof }: { prof: InspectorProfile }) {
	const { profiling, profile } = prof;
	return (
		<Card>
			<CardHeader className="flex items-center justify-between">
				<Eyebrow>cpu profiler</Eyebrow>
				<div className="flex items-center gap-2">
					{profiling && (
						<span className="text-[10px] font-mono uppercase tracking-wider text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2 flex items-center gap-1.5">
							<span className="inline-block w-1.5 h-1.5 rounded-full bg-[var(--ds-decision-block)] pulse-soft" />
							recording
						</span>
					)}
					{!profiling ? (
						<Button variant="primary" size="sm" onClick={prof.handleStartProfile}>
							start recording
						</Button>
					) : (
						<Button variant="danger" size="sm" onClick={prof.handleStopProfile}>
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
							? `recording cpu profile (auto-captures ${AUTO_PROFILE_DURATION_MS / 1000}s)… perform actions in ssg to generate data.`
							: "click start recording, or wait for auto-capture on page load."}
					</p>
				)}
			</CardContent>
		</Card>
	);
}

function MemoryCard({ prof }: { prof: InspectorProfile }) {
	const { memory, memLoading, autoStarted } = prof;
	return (
		<Card>
			<CardHeader className="flex items-center justify-between">
				<Eyebrow>memory</Eyebrow>
				<Button
					variant="ghost"
					size="sm"
					onClick={prof.handleRefreshMemory}
					disabled={memLoading}
				>
					{memLoading ? "…" : "refresh"}
				</Button>
			</CardHeader>
			<CardContent>
				{memory ? (
					<InspectorMemoryGrid memory={memory} formatValue={fmtBytesShort} />
				) : (
					<p className="text-[11px] font-mono text-[var(--color-fg-3)]">
						{autoStarted
							? "fetching memory metrics…"
							: "click refresh to fetch process.memoryUsage()."}
					</p>
				)}
			</CardContent>
		</Card>
	);
}

function ConsoleCard({ feed }: { feed: ReturnType<typeof useConsoleFeed> }) {
	const { console_, setConsole, consoleEndRef } = feed;
	return (
		<Card>
			<CardHeader className="flex items-center justify-between">
				<Eyebrow>console</Eyebrow>
				<Button variant="ghost" size="sm" onClick={() => setConsole([])}>
					clear
				</Button>
			</CardHeader>
			<CardContent>
				<div className="bg-[var(--color-surface-0)] border border-[var(--color-line-1)] rounded-sm p-2 h-40 overflow-y-auto font-mono text-[11px]">
					{console_.length === 0 ? (
						<p className="text-[var(--color-fg-4)]">
							console output will appear here…
						</p>
					) : (
						console_.map((entry) => (
							<div
								key={entry.id}
								className={`py-0.5 border-b border-[var(--color-line-0)] ${
									CONSOLE_TYPE_COLOR[entry.type] ?? "text-[var(--color-fg-1)]"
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

function RuntimeInspectorSection() {
	const inspector = useInspector();
	const feed = useConsoleFeed(inspector);
	useAutoConnect(inspector);
	const prof = useInspectorProfile(inspector);

	if (!inspector.active) return <InspectorInactive />;
	if (!inspector.connected) return <InspectorDisconnected inspector={inspector} />;

	return (
		<div className="space-y-5">
			<InspectorConnectedHeader inspector={inspector} />
			<ProfilerCard prof={prof} />
			<MemoryCard prof={prof} />
			<ConsoleCard feed={feed} />
		</div>
	);
}

function DaemonLogBody({ data, lines, bottomRef }: { data: EvaldLogData | null; lines: string[]; bottomRef: React.RefObject<HTMLDivElement | null> }) {
	return (
		<>
			{data?.error && (
				<p className="text-xs text-[var(--ds-text-primary)] border-l-2 border-l-[var(--ds-decision-block)] pl-2 font-mono mb-2">{data.error}</p>
			)}
			{lines.length === 0 && !data?.error && (
				<EmptyState
					className="py-6"
					title="no log entries yet"
					description={
						<>
							start the daemon with{" "}
							<code className="text-[var(--color-brand-text)]">ssg serve</code> to
							generate log output.
						</>
					}
				/>
			)}
			{lines.length > 0 && (
				<CodeBlock className="text-[10px] whitespace-pre-wrap break-all max-h-80 overflow-y-auto leading-relaxed">
					{lines.join("\n")}
					<div ref={bottomRef} />
				</CodeBlock>
			)}
		</>
	);
}

function DaemonLogSection() {
	const [tick, setTick] = useState(0);
	const { data } = useFetch<EvaldLogData>("/api/json/evald-log", [tick]);
	const bottomRef = useRef<HTMLDivElement>(null);
	const daemonLogFirstRenderRef = useRef(true);

	useEffect(() => {
		const id = setInterval(() => setTick((t) => t + 1), 5000);
		return () => clearInterval(id);
	}, []);

	useEffect(() => {
		if (daemonLogFirstRenderRef.current) {
			daemonLogFirstRenderRef.current = false;
			return;
		}
		const bottom = bottomRef.current;
		if (!bottom) return;
		const container = bottom.parentElement;
		if (container) {
			container.scrollTop = container.scrollHeight;
		}
	}, []);

	const lines = data?.lines ?? [];

	return (
		<Card>
			<CardHeader className="flex items-center justify-between">
				<Eyebrow>daemon log</Eyebrow>
				<span className="text-[10px] font-mono text-[var(--color-fg-4)] truncate max-w-[60%]">
					{data?.path ? data.path : "loading…"} · last 200 lines · 5s refresh
				</span>
			</CardHeader>
			<CardContent>
				<DaemonLogBody data={data} lines={lines} bottomRef={bottomRef} />
			</CardContent>
		</Card>
	);
}

function DriftAlertBorder({
	active,
	children,
}: {
	active: boolean;
	children: ReactNode;
}) {
	if (!active) return <>{children}</>;
	return (
		<ElectricBorder color="var(--color-decision-block)" borderRadius={4}>
			{children}
		</ElectricBorder>
	);
}

type SyncStatus = "idle" | "loading" | "done" | "error";
type ReloadStatus = "idle" | "loading" | "done";

interface SyncAnswer {
	ok: boolean;
	synced?: number;
	pruned_count?: number;
	message?: string;
	error?: string;
}

function syncDoneText(result: SyncAnswer): string {
	const prunedNote =
		(result.pruned_count ?? 0) > 0
			? ` (${result.pruned_count} orphan(s) pruned)`
			: "";
	return (result.message ?? `synced ${result.synced} rules`) + prunedNote;
}

function useRuleActions(refetch: () => void) {
	const [syncStatus, setSyncStatus] = useState<SyncStatus>("idle");
	const [syncMessage, setSyncMessage] = useState("");
	const [reloadStatus, setReloadStatus] = useState<ReloadStatus>("idle");

	const handleSyncToDb = useCallback(async () => {
		setSyncStatus("loading");
		try {
			const res = await fetch("/api/rules/sync-to-db", {
				method: "POST",
				headers: csrfHeaders(),
			});
			const result = await readJsonAny<SyncAnswer>(res);
			if (result.ok) {
				setSyncStatus("done");
				setSyncMessage(syncDoneText(result));
				refetch();
			} else {
				setSyncStatus("error");
				setSyncMessage(result.error ?? "sync failed");
			}
		} catch (e) {
			setSyncStatus("error");
			setSyncMessage(String(e));
		}
	}, [refetch]);

	const handleForceReload = useCallback(async () => {
		setReloadStatus("loading");
		try {
			await fetch("/api/rules/force-reload", {
				method: "POST",
				headers: csrfHeaders(),
			});
			setReloadStatus("done");
			refetch();
			after(3000, () => setReloadStatus("idle"));
		} catch {
			setReloadStatus("idle");
		}
	}, [refetch]);

	return {
		syncStatus,
		setSyncStatus,
		syncMessage,
		reloadStatus,
		handleSyncToDb,
		handleForceReload,
	};
}

function reloadLabel(status: ReloadStatus): string {
	if (status === "loading") return "…";
	return status === "done" ? "✓ reloaded" : "↻ force reload";
}

function DriftHelp() {
	return (
		<Alert tone="info" className="mb-4">
		<div className="space-y-2 text-[11px] font-mono leading-relaxed text-[var(--color-fg-3)]">
			<div className="text-[var(--color-fg-2)]">
				<code>.rules files</code> and <code>db rules</code> are{" "}
				<span className="text-[var(--ds-decision-ask)]">not auto-synced</span>. A
				mismatch is usually expected:
			</div>
			<ul className="space-y-1 pl-3 list-disc marker:text-[var(--color-fg-4)]">
				<li>
					<span className="text-[var(--color-fg-2)]">
						one file can hold many rules
					</span>{" "}
					— compare <code>db rules</code> against{" "}
					<code>file_rule_count</code>, not <code>file_count</code>.
				</li>
				<li>
					<span className="text-[var(--color-fg-2)]">
						only in files
					</span>{" "}
					means unsynced edits — run{" "}
					<code className="text-[var(--ds-decision-ask)]">ssg sync</code> or click{" "}
					<code>↑ sync files → db</code>.
				</li>
				<li>
					<span className="text-[var(--color-fg-2)]">only in db</span>{" "}
					with <code>source_file IS NULL</code> is healthy — hub, fleet,
					or cloud-synced rules legitimately live only in the db.
				</li>
				<li>
					<span className="text-[var(--color-fg-2)]">only in db</span>{" "}
					with <code>source_file</code> set means an orphan from a
					deleted file —{" "}
					<code className="text-[var(--ds-decision-ask)]">ssg sync</code> prunes it.
				</li>
				<li>
					<span className="text-[var(--color-fg-2)]">db rules</span>{" "}
					includes disabled rows; <code>db_enabled_count</code> excludes
					them.
				</li>
			</ul>
			<div className="pt-1.5 border-t border-[var(--color-line-0)]">
				full reference:{" "}
				<a
					href="https://docs.sigmashake.com/rule-storage"
					target="_blank"
					rel="noopener noreferrer"
					className="text-[var(--color-fg-2)] underline decoration-dotted underline-offset-2 hover:text-[var(--ds-decision-ask)] transition-colors"
				>
					docs.sigmashake.com/rule-storage ↗
				</a>
			</div>
		</div>
		</Alert>
	);
}

type RulesData = ObservabilityData["rules"];

function DriftSummaryStats({ rules }: { rules: RulesData }) {
	const onlyFiles = rules.drift_details.only_in_files.length;
	const onlyDb = rules.drift_details.only_in_db.length;
	return (
		<div className="grid grid-cols-2 sm:grid-cols-4 gap-2">
			{[
				{
					label: ".rules files",
					value: rules.file_count,
					sub: `${rules.file_rule_count} rules total`,
					tone: "neutral" as const,
				},
				{
					label: "db rules",
					value: rules.db_rule_count,
					sub: `${rules.db_enabled_count} enabled`,
					tone: "neutral" as const,
				},
				{
					label: "only in files",
					value: onlyFiles,
					tone: onlyFiles > 0 ? ("amber" as const) : ("gray" as const),
				},
				{
					label: "only in db",
					value: onlyDb,
					tone: onlyDb > 0 ? ("red" as const) : ("gray" as const),
				},
			].map(({ label, value, sub, tone }) => (
				<MetricPanel
					key={label}
					label={label}
					value={<CountUp to={value} duration={0.8} />}
					sub={sub}
					tone={tone}
					labelPlacement="above"
					subClassName="text-[var(--color-fg-4)]"
					valueClassName="text-xl font-medium tabular-nums"
				/>
			))}
		</div>
	);
}

function DriftDetails({ rules, expanded, onToggle }: { rules: RulesData; expanded: boolean; onToggle: () => void }) {
	return (
		<div>
			<Button
				variant="ghost"
				size="sm"
				onClick={onToggle}
				title={expanded ? "Hide drift details" : "Show drift details — rules only in files or only in db"}
				className="font-mono text-[10px] uppercase tracking-wider"
			>
				{expanded ? "▾" : "▸"} view drift details
			</Button>
			{expanded && (
				<div className="mt-3 space-y-3">
					{rules.drift_details.only_in_files.length > 0 && (
						<div>
							<div className="text-[10px] font-mono uppercase tracking-wider text-[var(--ds-decision-ask)] mb-1.5">
								in .rules files but not in db — run{" "}
								<code className="text-[var(--ds-decision-ask)]">ssg sync</code>
							</div>
							<div className="bg-[var(--color-surface-0)] border border-[var(--ds-decision-ask)] rounded-sm p-2 space-y-0.5 max-h-40 overflow-y-auto">
								{rules.drift_details.only_in_files.map((id) => (
									<div
										key={id}
										className="font-mono text-[11px] text-[var(--ds-decision-ask)]"
									>
										+ {id}
									</div>
								))}
							</div>
						</div>
					)}
					{rules.drift_details.only_in_db.length > 0 && (
						<div>
							<div className="text-[10px] font-mono uppercase tracking-wider text-[var(--ds-text-primary)] border-l-2 border-l-[var(--ds-decision-block)] pl-2 mb-1.5">
								in db but not in any .rules file — orphaned rules
							</div>
							<div className="bg-[var(--color-surface-0)] border border-[var(--ds-decision-block)] rounded-sm p-2 space-y-0.5 max-h-40 overflow-y-auto">
								{rules.drift_details.only_in_db.map((id) => (
									<div
										key={id}
										className="font-mono text-[11px] text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2"
									>
										− {id}
									</div>
								))}
							</div>
						</div>
					)}
				</div>
			)}
		</div>
	);
}

function SyncFeedback({ status, message, onDismiss }: { status: SyncStatus; message: string; onDismiss: () => void }) {
	if (status !== "done" && status !== "error") return null;
	const ok = status === "done";
	return (
		<Alert
			tone={ok ? "success" : "critical"}
			className="font-mono text-xs"
			action={
				<Button
					variant="outline"
					size="sm"
					onClick={onDismiss}
					title={ok ? "Dismiss sync success notification" : "Dismiss sync error notification"}
					className="text-[10px] uppercase tracking-wider"
				>
					dismiss
				</Button>
			}
		>
			<span>{ok ? "✓" : "✗"} {message}</span>
		</Alert>
	);
}

interface DriftBodyProps {
	rules: RulesData;
	driftDetected: boolean;
	driftExpanded: boolean;
	setDriftExpanded: (fn: (e: boolean) => boolean) => void;
	actions: ReturnType<typeof useRuleActions>;
}

function DriftBody({ rules, driftDetected, driftExpanded, setDriftExpanded, actions }: DriftBodyProps) {
	const { syncStatus, reloadStatus } = actions;
	const syncLocked = useRoleDisabled("config_admin", syncStatus === "loading");
	const reloadLocked = useRoleDisabled("config_admin", reloadStatus === "loading");
	return (
		<div className="space-y-4">
			<DriftSummaryStats rules={rules} />

			{driftDetected && (
				<DriftDetails
					rules={rules}
					expanded={driftExpanded}
					onToggle={() => setDriftExpanded((e) => !e)}
				/>
			)}

			<div className="flex flex-wrap items-center gap-2 pt-3 border-t border-[var(--color-line-0)]">
				<span className="inline-block shrink-0">
					<ClickSpark sparkColor="var(--color-brand)">
						<Button
							variant="primary"
							size="sm"
							onClick={actions.handleSyncToDb}
							disabled={syncLocked}
							title={roleLimit("config_admin")}
						>
							{syncStatus === "loading"
								? "syncing…"
								: "↑ sync files → db"}
						</Button>
					</ClickSpark>
				</span>
				<Button
					variant="ghost"
					size="sm"
					onClick={actions.handleForceReload}
					disabled={reloadLocked}
					title={roleLimit("config_admin")}
				>
					{reloadLabel(reloadStatus)}
				</Button>
				<span className="text-[10px] font-mono text-[var(--color-fg-4)] ml-auto">
					{rules.db_rule_count === 0
						? "⚠ db empty — daemon falls back to file-based loading"
						: `db has ${rules.db_rule_count} rules — indexed queries`}
				</span>
			</div>

			<SyncFeedback
				status={syncStatus}
				message={actions.syncMessage}
				onDismiss={() => actions.setSyncStatus("idle")}
			/>

			<div className="flex items-center gap-4 text-[11px] font-mono text-[var(--color-fg-4)] pt-2 border-t border-[var(--color-line-0)]">
				<span>
					rules dir:{" "}
					<span className="text-[var(--color-fg-2)]">
						{rules.rules_dir}
					</span>
				</span>
				<span className="ml-auto">
					last reload:{" "}
					<span className="text-[var(--color-fg-2)]">
						{fmtRelativeTs(rules.last_reload_at)}
					</span>
				</span>
			</div>
		</div>
	);
}

function DriftDetectorCard({ rules, refetch }: { rules: RulesData | undefined; refetch: () => void }) {
	const [driftExpanded, setDriftExpanded] = useState(false);
	const [helpExpanded, setHelpExpanded] = useState(false);
	const actions = useRuleActions(refetch);
	const driftDetected = rules?.drift_detected ?? false;

	return (
		<DriftAlertBorder active={!!driftDetected}>
		<Card
			data-tutorial="observ-drift"
			className={
				driftDetected
					? "border-[var(--ds-decision-block)] border-l-2"
					: "border-[var(--ds-decision-allow)] border-l-2"
			}
		>
			<CardHeader className="flex items-center justify-between">
				<div className="flex items-center gap-2">
					<Eyebrow>rule drift detector</Eyebrow>
					<span className="text-[10px] font-mono text-[var(--color-fg-4)]">
						— .rules files vs sqlite
					</span>
					<Button
						variant="outline"
						size="sm"
						onClick={() => setHelpExpanded((h) => !h)}
						aria-expanded={helpExpanded}
						aria-label="Explain these counts"
						title="Why do these numbers differ?"
						className="font-mono text-[10px]"
					>
						{helpExpanded ? "× close" : "? why these numbers"}
					</Button>
				</div>
				{rules &&
					(driftDetected ? (
						<Badge variant="red">⚠ drift detected</Badge>
					) : (
						<Badge variant="green">✓ in sync</Badge>
					))}
			</CardHeader>
			<CardContent>
				{helpExpanded && <DriftHelp />}
				{!rules ? (
					<LoadingNote />
				) : (
					<DriftBody
						rules={rules}
						driftDetected={driftDetected}
						driftExpanded={driftExpanded}
						setDriftExpanded={setDriftExpanded}
						actions={actions}
					/>
				)}
			</CardContent>
		</Card>
		</DriftAlertBorder>
	);
}

function LoadingNote() {
	return (
		<p className="text-[11px] font-mono text-[var(--color-fg-4)]">
			loading…
		</p>
	);
}

type DbData = ObservabilityData["db"];
type AuditData = ObservabilityData["audit"];
type ProcData = ObservabilityData["process"];
type FlightData = ObservabilityData["flight_recorder"];

const BAD_ACCENT =
	"text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2";

function okAccent(ok: boolean): string {
	return ok ? "text-[var(--ds-decision-allow)]" : "text-[var(--ds-decision-ask)]";
}

function pctAccent(pct: number): string {
	if (pct >= 85) return BAD_ACCENT;
	return pct >= 60 ? "text-[var(--ds-decision-ask)]" : "text-[var(--ds-decision-allow)]";
}

function DbDetails({ db }: { db: DbData }) {
	return (
		<div>
			<SectionLabel>storage</SectionLabel>
			<KV label="file path" value={db.path} />
			<KV label="file size" value={fmtBytes(db.file_size_bytes)} />
			<KV
				label="allocated"
				value={`${fmtBytes(db.allocated_bytes)} (${db.page_count.toLocaleString()} pages × ${db.page_size}B)`}
			/>

			<SectionLabel className="mt-4">
				pragma configuration
			</SectionLabel>
			<KV
				label="journal_mode"
				value={db.journal_mode}
				accent={okAccent(db.journal_mode === "wal")}
			/>
			<KV
				label="synchronous"
				value={db.synchronous}
				accent={okAccent(db.synchronous === "NORMAL")}
			/>
			<KV
				label="cache_size"
				value={`${db.cache_size_kb.toLocaleString()} KB (${Math.round(db.cache_size_kb / 1024)} MB)`}
			/>
			<KV
				label="page_size"
				value={`${db.page_size.toLocaleString()} B`}
			/>
			{db.wal_checkpoint && (
				<KV
					label="wal checkpoint"
					value={`log ${db.wal_checkpoint.log}, checkpointed ${db.wal_checkpoint.checkpointed}, busy ${db.wal_checkpoint.busy}`}
				/>
			)}

			<SectionLabel className="mt-4">table row counts</SectionLabel>
			{db.tables.map((t) => (
				<KV
					key={t.name}
					label={t.name}
					value={
						t.row_count >= 0 ? t.row_count.toLocaleString() : "error"
					}
					accent={
						t.row_count < 0
							? BAD_ACCENT
							: "text-[var(--color-fg-1)]"
					}
				/>
			))}
		</div>
	);
}

function SqliteCard({ db }: { db: DbData | undefined }) {
	return (
		<Card>
			<CardHeader className="flex items-center justify-between">
				<Eyebrow>sqlite database</Eyebrow>
				{db && !db.error && (
					<div className="flex items-center gap-1.5">
						<StatusPill
							ok={db.journal_mode === "wal"}
							label="wal"
							badLabel="no wal"
						/>
						<StatusPill
							ok={db.synchronous === "NORMAL"}
							label="normal"
							badLabel={db.synchronous}
						/>
					</div>
				)}
			</CardHeader>
			<CardContent>
				{!db ? (
					<LoadingNote />
				) : db.error ? (
					<Alert tone="critical" className="font-mono text-xs">
						{db.error}
					</Alert>
				) : (
					<DbDetails db={db} />
				)}
			</CardContent>
		</Card>
	);
}

function AuditDetails({ audit }: { audit: AuditData }) {
	return (
		<div className="space-y-4">
			<CapacityBar
				pct={audit.utilization_pct}
				total={audit.total_rows}
				max={audit.max_rows}
			/>
			<div>
				<KV
					label="total rows"
					value={audit.total_rows.toLocaleString()}
				/>
				<KV
					label="rotation limit"
					value={audit.max_rows.toLocaleString()}
				/>
				<KV
					label="utilization"
					value={`${audit.utilization_pct}%`}
					accent={pctAccent(audit.utilization_pct)}
				/>
				<KV
					label="oldest entry"
					value={fmtTs(audit.oldest_timestamp)}
				/>
				<KV
					label="newest entry"
					value={fmtTs(audit.newest_timestamp)}
				/>
			</div>
			{audit.utilization_pct >= 85 && (
				<Alert tone="critical" className="font-mono text-[11px]">
					⚠ audit log nearing rotation limit. oldest entries will be
					purged automatically.
				</Alert>
			)}
		</div>
	);
}

function AuditCapacityCard({ audit }: { audit: AuditData | undefined }) {
	return (
		<Card data-tutorial="observ-capacity">
			<CardHeader>
				<Eyebrow>audit log capacity</Eyebrow>
			</CardHeader>
			<CardContent>
				{!audit ? <LoadingNote /> : <AuditDetails audit={audit} />}
			</CardContent>
		</Card>
	);
}

function runtimeText(proc: ProcData): string {
	if (proc.runtime_version) return `${proc.runtime ?? "runtime"} ${proc.runtime_version}`;
	return proc.bun_version !== "unknown" ? `bun ${proc.bun_version}` : proc.node_version;
}

function ProcessCard({ proc }: { proc: ProcData | undefined }) {
	return (
		<Card>
			<CardHeader>
				<Eyebrow>process &amp; runtime</Eyebrow>
			</CardHeader>
			<CardContent>
				{!proc ? (
					<LoadingNote />
				) : (
					<div>
						<KV label="pid" value={proc.pid} />
						<KV label="uptime" value={fmtUptime(proc.uptime_ms)} />
						<KV label="memory (rss)" value={`${proc.memory_rss_mb} MB`} />
						<KV label="runtime" value={runtimeText(proc)} />
						<KV label="node compat" value={proc.node_version} />
						<KV
							label="platform"
							value={`${proc.platform} / ${proc.arch}`}
						/>
					</div>
				)}
			</CardContent>
		</Card>
	);
}

function FlightCell({ label, text, dim }: { label: string; text: string; dim: boolean }) {
	return (
		<div>
			<Eyebrow className="mb-1.5">{label}</Eyebrow>
			<div
				className={`text-xs font-mono tabular-nums ${dim ? "text-[var(--color-fg-4)]" : "text-[var(--color-fg-1)]"}`}
			>
				{text}
			</div>
		</div>
	);
}

function FlightRecorderCard({ flight }: { flight: FlightData | undefined }) {
	return (
		<Card>
			<CardHeader>
				<Eyebrow>flight recorder</Eyebrow>
			</CardHeader>
			<CardContent>
				{!flight ? (
					<LoadingNote />
				) : (
					<div className="grid grid-cols-3 gap-4">
						<div>
							<Eyebrow className="mb-1.5">log file</Eyebrow>
							<div className="text-xs font-mono text-[var(--color-fg-1)] truncate">
								{`…${flight.path.slice(-50)}`}
							</div>
						</div>
						<FlightCell
							label="file size"
							text={fmtBytes(flight.file_size_bytes)}
							dim={flight.file_size_bytes === 0}
						/>
						<FlightCell
							label="approx. entries"
							text={
								flight.approx_entries === 0
									? "—"
									: flight.approx_entries.toLocaleString()
							}
							dim={flight.approx_entries === 0}
						/>
					</div>
				)}
			</CardContent>
		</Card>
	);
}

const API_REFERENCE: Array<[string, string]> = [
	["/api/json/observability", "sqlite health, rule drift, process info"],
	["/api/state/runtime", "eval latency, decision counters, memory"],
	["/api/state/activity-tail?after=0&limit=20", "recent eval events (live feed)"],
	["/api/json/daemon-status", "daemon pid, status, log tail"],
	["/api/json/evald-log", "last 200 lines of evald.log (daemon stderr)"],
	["/healthz", "process liveness"],
	["/readyz", "sqlite liveness"],
];

function ApiReferenceCard() {
	return (
		<Card>
			<CardHeader>
				<Eyebrow>observability api</Eyebrow>
			</CardHeader>
			<CardContent>
				<p className="text-[11px] font-mono text-[var(--color-fg-3)] mb-2.5">
					machine-readable endpoints for automated monitoring and ai agent
					triage:
				</p>
				<div className="space-y-1 font-mono text-[11px]">
					{API_REFERENCE.map(([path, desc]) => (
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
							<span className="text-[var(--color-fg-4)] hidden sm:inline">
								— {desc}
							</span>
						</div>
					))}
				</div>
			</CardContent>
		</Card>
	);
}

function ObservabilityHeader({ lastRefreshed, onRefresh }: { lastRefreshed: number; onRefresh: () => void }) {
	return (
		<div className="flex items-center justify-between">
			<div>
				<h1 className="text-xl font-medium tracking-tight text-[var(--color-fg-0)]">
					Observability
				</h1>
				<p className="text-[12px] font-mono text-[var(--color-fg-3)] mt-0.5">
					sqlite health · rule drift · runtime profiler · diagnostics
				</p>
			</div>
			<div className="flex items-center gap-3">
				<span className="text-[10px] font-mono text-[var(--color-fg-4)] tabular-nums">
					refreshed {fmtRelativeTs(lastRefreshed)}
				</span>
				<Button variant="ghost" size="sm" onClick={onRefresh}>
					refresh
				</Button>
			</div>
		</div>
	);
}

export function ObservabilityPage() {
	const counters = useSseEvents(["runtime-tick", "rules-changed"]);
	const { data, refetch } = useFetch<ObservabilityData>(
		"/api/json/observability",
		[counters["runtime-tick"], counters["rules-changed"]],
	);
	const [lastRefreshed, setLastRefreshed] = useState(Date.now());

	useEffect(() => {
		if (data) setLastRefreshed(Date.now());
	}, [data]);

	const db = data?.db;
	const rules = data?.rules;
	const audit = data?.audit;
	const proc = data?.process;
	const flight = data?.flight_recorder;

	const driftDetected = rules?.drift_detected ?? false;

	return (
		<div className="space-y-5">
			<ObservabilityHeader lastRefreshed={lastRefreshed} onRefresh={refetch} />

			<PitBoxStrip
				db={db}
				audit={audit}
				proc={proc}
				flight={flight}
				driftDetected={driftDetected}
			/>

			<DriftDetectorCard rules={rules} refetch={refetch} />

			<div className="grid grid-cols-1 lg:grid-cols-2 gap-5">
				<SqliteCard db={db} />

				<div className="space-y-5">
					<AuditCapacityCard audit={audit} />
					<ProcessCard proc={proc} />
				</div>
			</div>

			<FlightRecorderCard flight={flight} />

			<RuntimeInspectorSection />

			<DaemonLogSection />

			<ApiReferenceCard />
		</div>
	);
}

interface PitBoxStripProps {
	db: ObservabilityData["db"] | undefined;
	audit: ObservabilityData["audit"] | undefined;
	proc: ObservabilityData["process"] | undefined;
	flight: ObservabilityData["flight_recorder"] | undefined;
	driftDetected: boolean;
}

type PanelStatus = "ok" | "warn" | "error" | "unknown";

function dbPanelStatus(db: DbData | undefined): PanelStatus {
	if (!db) return "unknown";
	if (db.error) return "error";
	return db.journal_mode === "wal" && db.synchronous === "NORMAL" ? "ok" : "warn";
}

function auditPanelStatus(audit: AuditData | undefined): PanelStatus {
	if (!audit) return "unknown";
	if (audit.utilization_pct >= 85) return "error";
	return audit.utilization_pct >= 60 ? "warn" : "ok";
}

function procPanelStatus(proc: ProcData | undefined): "ok" | "warn" | "unknown" {
	if (!proc) return "unknown";
	return proc.memory_rss_mb > 600 ? "warn" : "ok";
}

function capacityTone(audit: AuditData | undefined): "bad" | "warn" | "good" {
	if (audit && audit.utilization_pct >= 85) return "bad";
	return audit && audit.utilization_pct >= 60 ? "warn" : "good";
}

function SizeCounter({ bytes }: { bytes: number | undefined }) {
	if (bytes === undefined) return <>—</>;
	return <LiveCounter value={bytes} format={(n) => fmtBytesShort(n)} />;
}

function dbText(db: DbData | undefined, key: "journal_mode" | "synchronous"): string {
	return db?.[key] ?? "—";
}

function dbStatusLabel(db: DbData | undefined): string {
	return db?.journal_mode?.toUpperCase() ?? "idle";
}

function SqlitePanel({ db, driftDetected }: { db: DbData | undefined; driftDetected: boolean }) {
	return (
		<HealthPanel
			title="sqlite"
			status={dbPanelStatus(db)}
			statusLabel={dbStatusLabel(db)}
		>
			<HealthRow label="size" value={<SizeCounter bytes={db?.file_size_bytes} />} mono />
			<HealthRow label="journal" value={dbText(db, "journal_mode")} mono />
			<HealthRow label="sync" value={dbText(db, "synchronous")} mono />
			<HealthRow
				label="tables"
				value={db?.tables?.length ?? 0}
				tone={driftDetected ? "warn" : "neutral"}
			/>
		</HealthPanel>
	);
}

function capacityText(audit: AuditData | undefined): string {
	if (!audit) return "—";
	return `${((audit.total_rows / Math.max(1, audit.max_rows)) * 100).toFixed(1)}%`;
}

function AuditPanel({ audit }: { audit: AuditData | undefined }) {
	return (
		<HealthPanel
			title="audit log"
			status={auditPanelStatus(audit)}
			statusLabel={audit ? `${audit.utilization_pct}%` : "idle"}
		>
			<HealthRow
				label="rows"
				value={audit ? <LiveCounter value={audit.total_rows} /> : "—"}
			/>
			<HealthRow
				label="capacity"
				value={capacityText(audit)}
				tone={capacityTone(audit)}
			/>
			<HealthRow
				label="oldest"
				value={fmtTs(audit?.oldest_timestamp ?? null)}
				mono
			/>
			<HealthRow
				label="newest"
				value={fmtTs(audit?.newest_timestamp ?? null)}
				mono
			/>
		</HealthPanel>
	);
}

function panelRuntimeText(proc: ProcData | undefined): string {
	if (proc?.runtime_version) return `${proc.runtime ?? "runtime"} ${proc.runtime_version}`;
	return proc?.bun_version ?? "—";
}

function ProcessPanel({ proc }: { proc: ProcData | undefined }) {
	return (
		<HealthPanel
			title="process"
			status={procPanelStatus(proc)}
			statusLabel={proc ? `pid ${proc.pid}` : "idle"}
		>
			<HealthRow
				label="uptime"
				value={proc ? fmtUptime(proc.uptime_ms) : "—"}
				mono
			/>
			<HealthRow
				label="rss"
				value={
					proc ? (
						<span>
							<LiveCounter
								value={proc.memory_rss_mb}
								format={(n) => n.toFixed(0)}
							/>
							<span className="text-[var(--color-fg-3)] ml-1">MB</span>
						</span>
					) : (
						"—"
					)
				}
			/>
			<HealthRow label="runtime" value={panelRuntimeText(proc)} mono />
			<HealthRow
				label="platform"
				value={proc ? `${proc.platform}/${proc.arch}` : "—"}
				mono
			/>
		</HealthPanel>
	);
}

function FlightPanel({ flight }: { flight: FlightData | undefined }) {
	const status = flight && flight.file_size_bytes > 0 ? "ok" : "unknown";
	return (
		<HealthPanel
			title="flight recorder"
			status={status}
			statusLabel={
				flight ? `${flight.approx_entries.toLocaleString()} entries` : "idle"
			}
		>
			<HealthRow
				label="size"
				value={<SizeCounter bytes={flight?.file_size_bytes} />}
				mono
			/>
			<HealthRow
				label="entries"
				value={flight ? <LiveCounter value={flight.approx_entries} /> : "—"}
			/>
		</HealthPanel>
	);
}

function PitBoxStrip({
	db,
	audit,
	proc,
	flight,
	driftDetected,
}: PitBoxStripProps) {
	return (
		<div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-4">
			<SqlitePanel db={db} driftDetected={driftDetected} />
			<AuditPanel audit={audit} />
			<ProcessPanel proc={proc} />
			<FlightPanel flight={flight} />
		</div>
	);
}
