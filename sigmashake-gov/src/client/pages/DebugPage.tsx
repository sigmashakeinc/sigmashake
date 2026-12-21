import { useEffect, useMemo, useRef, useState } from "react";
import { AnimatedList, ClickSpark, ElectricBorder } from "../components/bits";
import { resolveCssColor } from "../components/bits/lib/resolve-color";
import { Alert } from "../components/ui/alert";
import { Badge, StatusPill } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Card } from "../components/ui/card";
import { CodeBlock } from "../components/ui/code-block";
import { EmptyState } from "../components/ui/empty-state";
import { FieldError, Input } from "../components/ui/field";
import { Eyebrow } from "../components/ui/section-header";
import { Table, TableBody, TableCell, TableRow } from "../components/ui/table";
import { Tabs } from "../components/ui/tabs";
import { useFetch } from "../hooks/useFetch";
import { useSseEvents } from "../hooks/useSseEvents";
import { subscribeTheme } from "../hooks/useTheme";

interface Envelope<T> {
	uri: string;
	fetched_at_ms: number;
	snapshot_hash: string;
	lens: string;
	data: T;
	stale?: true;
	age_ms?: number;
	unchanged?: true;
}

interface RcaPack {
	id: string;
	ts_ms: number;
	severity: "critical" | "high" | "medium" | "low" | string;
	summary: string;
	trace_id?: string;
	hypothesis?: Array<{ cause: string; confidence: number; evidence: string[] }>;
	suggested_next_actions?: string[];
	state_snapshot?: Array<{ uri: string; hash: string }>;
	pack_hash?: string;
}

interface DebugFrameWire {
	trace_id: string;
	frame_id: string;
	stage: string;
	tool: string;
	rule_id?: string;
	result: "ok" | "error" | "skip";
	ts_start_ns: string;
	ts_end_ns: string;
	error?: { type: string; message: string };
	input_preview?: string;
}

type Tab = "rca" | "timeline" | "watch" | "state" | "metrics";

const TABS: Array<{ id: Tab; label: string; hint: string }> = [
	{ id: "rca", label: "rca", hint: "pre-computed root cause" },
	{ id: "timeline", label: "timeline", hint: "recent frames across traces" },
	{ id: "watch", label: "watch", hint: "subscribe to any ssg:// URI" },
	{ id: "state", label: "state", hint: "daemon runtime snapshot" },
	{ id: "metrics", label: "metrics", hint: "latency + counters" },
];

const PANE_INTROS: Record<
	Tab,
	{ title: string; body: string; useWhen: string }
> = {
	rca: {
		title: "Root Cause Analysis",
		body: "When an eval errors, an ssqa finding arrives, or a daemon-level error fires, SSG auto-composes a diagnosis with ranked hypotheses, evidence, and suggested next actions — the same pack Claude reads through MCP.",
		useWhen:
			"Something just broke and you want the short version before grepping logs.",
	},
	timeline: {
		title: "Eval Timeline",
		body: "Flame-chart of the last 1024 frames across every rule and tool call. Each row is one tool call (trace_id); each bar is one pipeline stage colored by kind; a red outline means that stage errored.",
		useWhen:
			"You want to see which stages a rule went through and how long each took. Click a bar to inspect the frame.",
	},
	watch: {
		title: "Live URI Watch",
		body: "Subscribe to any ssg:// resource and watch it update as the daemon emits events. Every CLI, MCP, and dashboard surface ultimately reads through these same URIs.",
		useWhen:
			"You know exactly which internal resource (rules, audit rows, frames, RCA pack, native stats) you want to inspect.",
	},
	state: {
		title: "Daemon Snapshot",
		body: "Live vitals for the SSG daemon process — uptime, rules loaded, native FFI availability, frame ring size, eval quotas, audit worker readiness.",
		useWhen:
			"The daemon feels off (slow, dropping events, refusing calls) and you want to confirm it's healthy.",
	},
	metrics: {
		title: "Performance Counters",
		body: "Latency distributions and event counters for the eval pipeline (per-stage timings, native call overhead, audit throughput).",
		useWhen:
			"Evals feel slow and you want to find the hot stage before optimizing.",
	},
};

export function DebugPage(): React.ReactElement {
	const [tab, setTab] = useState<Tab>("rca");

	return (
		<div className="flex flex-col gap-4 min-h-[70vh]">
			<header className="space-y-2">
				<div className="flex items-center justify-between">
					<div className="flex items-center gap-3">
						<h1 className="text-sm font-mono uppercase tracking-wider text-[var(--color-fg-1)]">
							ai-native debugger
						</h1>
						<Badge variant="info">ssg:// unified resolver</Badge>
						<LiveIndicator />
					</div>
					<p className="text-[11px] font-mono text-[var(--color-fg-4)]">
						one surface · cli · mcp · dashboard
					</p>
				</div>
				<p className="text-(length:--text-xs) text-[var(--color-fg-3)] max-w-3xl leading-snug">
					See exactly what happened inside SSG during recent rule evaluations —
					which stage ran, which rule matched, how long each step took, and
					what went wrong. The same data Claude reads via MCP.
				</p>
			</header>

			<DebuggerIntro />

			<DebugOffBanner />

			<nav data-tutorial="debug-tabs">
				<Tabs<Tab>
					variant="underline"
					aria-label="Debugger views"
					items={TABS.map((t) => ({
						value: t.id,
						label: t.label,
						title: t.hint,
					}))}
					value={tab}
					onChange={setTab}
				/>
			</nav>

			<PaneIntro tab={tab} />

			<section data-tutorial="debug-pane" className="flex-1 min-h-0">
				{tab === "rca" && <RcaPane />}
				{tab === "timeline" && <TimelinePane />}
				{tab === "watch" && <WatchPane />}
				{tab === "state" && <UriPane uri="ssg://daemon/state" />}
				{tab === "metrics" && <UriPane uri="ssg://daemon/metrics" />}
			</section>
		</div>
	);
}

const INTRO_DISMISS_KEY = "ssg.debug.intro.dismissed";

function DebuggerIntro(): React.ReactElement | null {
	const [dismissed, setDismissed] = useState<boolean>(() => {
		if (typeof window === "undefined") return false;
		try {
			return window.localStorage.getItem(INTRO_DISMISS_KEY) === "1";
		} catch {
			return false;
		}
	});

	if (dismissed) {
		return (
			<div className="flex justify-end">
				<Button
					variant="ghost"
					size="sm"
					onClick={() => {
						setDismissed(false);
						try {
							window.localStorage.removeItem(INTRO_DISMISS_KEY);
						} catch {
						}
					}}
					title="Show the debugger intro and usage guide"
					className="font-mono text-[10px] uppercase tracking-wider"
				>
					what is this?
				</Button>
			</div>
		);
	}

	return (
		<Card as="aside" className="p-4 space-y-3">
			<div className="flex items-start justify-between gap-3">
				<div className="space-y-3 min-w-0 flex-1">
					<Eyebrow>who this page is for</Eyebrow>
					<p className="text-(length:--text-xs) text-[var(--color-fg-2)] leading-relaxed">
						SSG sits between your AI coding agent (Claude Code, Cursor, Copilot,
						…) and your filesystem/shell, deciding which tool calls to allow,
						block, or warn on. This page is the window into those decisions —
						useful any time SSG&apos;s behavior surprises you.
					</p>
					<div>
						<Eyebrow className="mb-1.5">what you&apos;d use it for</Eyebrow>
						<Table className="text-(length:--text-xs) text-[var(--color-fg-3)]">
							<TableBody>
								<IntroRow
									question="Why did SSG block my agent from running this command?"
									tab="rca"
									how="open RCA — or find the trace in Timeline and read the deciding rule"
								/>
								<IntroRow
									question="I just wrote a rule. Did it actually fire?"
									tab="timeline"
									how="trigger the tool call, find your trace, look for your rule_id in a match-stage bar"
								/>
								<IntroRow
									question="Are my rules even loaded? Did a syntax error skip one?"
									tab="state"
									how="check the rules_loaded count — or open Watch and resolve ssg://rules/list"
								/>
								<IntroRow
									question="My agent feels slow when SSG is on — is SSG the cause?"
									tab="metrics"
									how="look at per-stage latency; the hot stage tells you whether parse, match, native FFI, or audit is the culprit"
								/>
								<IntroRow
									question="Something errored and I want a one-line diagnosis before reading logs"
									tab="rca"
									how="the latest RCA pack ranks hypotheses by confidence and suggests next actions"
								/>
							</TableBody>
						</Table>
					</div>
					<p className="text-[11px] text-[var(--color-fg-4)] leading-relaxed">
						<span className="font-mono uppercase tracking-wider">heads up ·</span>{" "}
						The Timeline (every frame of every eval) is opt-in because it adds
						overhead. Restart the daemon with{" "}
						<code className="font-mono text-[var(--ds-text-primary)]">
							SSG_DEBUG_ENABLED=1 ./ssg daemon
						</code>{" "}
						to turn it on. RCA, State, and Metrics work without it.
					</p>
				</div>
				<Button
					variant="ghost"
					size="sm"
					onClick={() => {
						setDismissed(true);
						try {
							window.localStorage.setItem(INTRO_DISMISS_KEY, "1");
						} catch {
						}
					}}
					className="shrink-0 font-mono text-[10px] uppercase tracking-wider"
					title="Hide this panel"
				>
					hide
				</Button>
			</div>
		</Card>
	);
}

function IntroRow({
	question,
	tab,
	how,
}: {
	question: string;
	tab: Tab;
	how: string;
}): React.ReactElement {
	return (
		<TableRow>
			<TableCell className="h-auto align-top py-1 pr-3 text-(length:--text-xs) text-[var(--color-fg-2)] w-[55%]">
				{question}
			</TableCell>
			<TableCell className="h-auto align-top py-1 pr-3 w-[80px]">
				<Badge variant="info" className="text-[10px] uppercase tracking-wider">
					{tab}
				</Badge>
			</TableCell>
			<TableCell className="h-auto align-top py-1 text-[11px] text-[var(--color-fg-4)] leading-snug">
				{how}
			</TableCell>
		</TableRow>
	);
}

function DebugOffBanner(): React.ReactElement | null {
	const { data } = useFetch<Envelope<DaemonStateLite>>(
		"/api/json/debug?uri=ssg%3A%2F%2Fdaemon%2Fstate",
		[],
	);
	if (data?.data?.debug_enabled !== false) return null;
	return (
		<Alert tone="warn" role="status" title="timeline disabled · frame collection is off">
			<p className="text-(length:--text-xs) leading-snug">
				The daemon is running but not capturing per-stage eval frames — so the
				Timeline tab will stay empty no matter how many tool calls fire. RCA,
				State, and Metrics still work.
			</p>
			<p className="text-(length:--text-xs) leading-snug">
				To turn frame capture on, restart with{" "}
				<code className="font-mono bg-[var(--ds-bg-subtle)] px-1.5 py-0.5 rounded-sm">
					SSG_DEBUG_ENABLED=1 ./ssg daemon
				</code>
				. It&apos;s opt-in because collecting every frame adds overhead on the
				hot path.
			</p>
		</Alert>
	);
}

function PaneIntro({ tab }: { tab: Tab }): React.ReactElement {
	const intro = PANE_INTROS[tab];
	return (
		<Card className="px-3 py-2 space-y-1">
			<Eyebrow>{intro.title}</Eyebrow>
			<p className="text-(length:--text-xs) text-[var(--color-fg-2)] leading-snug">
				{intro.body}
			</p>
			<p className="text-[11px] text-[var(--color-fg-4)] leading-snug">
				<span className="font-mono uppercase tracking-wider">use when ·</span>{" "}
				{intro.useWhen}
			</p>
		</Card>
	);
}

interface DaemonStateLite {
	debug_enabled?: boolean;
	rules_loaded?: number;
	uptime_ms?: number;
}

function LiveIndicator(): React.ReactElement {
	const c = useSseEvents(["debug-frame"]);
	const count = c["debug-frame"] ?? 0;
	const { data } = useFetch<Envelope<DaemonStateLite>>(
		"/api/json/debug?uri=ssg%3A%2F%2Fdaemon%2Fstate",
		[count],
	);
	const debugEnabled = data?.data?.debug_enabled;

	if (debugEnabled === false) {
		return (
			<StatusPill
				tone="warn"
				className="font-mono uppercase tracking-wider"
				title="Frame collection is OFF. Restart the daemon with SSG_DEBUG_ENABLED=1 to capture frames."
			>
				debug off
			</StatusPill>
		);
	}

	if (debugEnabled === undefined) {
		return (
			<StatusPill tone="idle" className="font-mono uppercase tracking-wider">
				connecting…
			</StatusPill>
		);
	}

	return (
		<StatusPill
			tone="ok"
			pulse
			className="font-mono uppercase tracking-wider"
			title={`Debug collection is on. ${count} debug-frame bursts received this session.`}
		>
			live · {count}
		</StatusPill>
	);
}

function RcaMain({ pack, loading, hasData, error }: { pack: RcaPack | null; loading: boolean; hasData: boolean; error: string | null }) {
	return (
		<Card as="article" className="p-4 space-y-3">
			{loading && !hasData && (
				<p
					role="status"
					aria-busy="true"
					className="text-sm text-[var(--color-fg-4)]"
				>
					loading RCA pack…
				</p>
			)}
			{error && (
				<FieldError>rca fetch error: {error}</FieldError>
			)}
			{!loading && !pack && (
				<EmptyState
					title="no current RCA pack"
					description="Packs are composed automatically when an eval errors, an ssqa finding arrives, or a daemon-level error fires. Nothing to diagnose yet — you're green."
				/>
			)}
			{pack && <RcaContent pack={pack} />}
		</Card>
	);
}

function RcaSide({ snapshotHash, refetch }: { snapshotHash: string | null | undefined; refetch: () => void }) {
	return (
		<Card as="aside" className="p-3 text-[11px] font-mono text-[var(--color-fg-4)] space-y-2">
			<p className="uppercase tracking-wider text-[var(--color-fg-2)]">
				how claude sees this
			</p>
			<CodeBlock className="text-[10px] whitespace-pre-wrap leading-snug">
				ssg debug rca --current --json
				{"\n"}# or via MCP:
				{"\n"}ssg_debug_rca({"{"}auto_current:true{"}"})
			</CodeBlock>
			<ClickSpark sparkColor="var(--color-brand)">
				<Button
					variant="secondary"
					size="sm"
					onClick={refetch}
					title="Refresh the RCA pack from the daemon"
					className="w-full mt-2"
				>
					refresh
				</Button>
			</ClickSpark>
			{snapshotHash && (
				<p className="text-[10px] opacity-60">
					hash {snapshotHash.slice(0, 12)}…
				</p>
			)}
		</Card>
	);
}

function RcaPane(): React.ReactElement {
	const c = useSseEvents(["debug-frame", "activity-updated"]);
	const { data, loading, error, refetch } = useFetch<
		Envelope<{ pack: RcaPack | null }>
	>("/api/json/debug?uri=ssg%3A%2F%2Frca%2Fcurrent", [
		c["debug-frame"],
		c["activity-updated"],
	]);
	const pack = data?.data?.pack ?? null;

	return (
		<div className="grid grid-cols-1 xl:grid-cols-[1fr_340px] gap-4">
			<RcaMain pack={pack} loading={loading} hasData={!!data} error={error} />
			<RcaSide snapshotHash={data?.snapshot_hash} refetch={refetch} />
		</div>
	);
}
function severityVariant(sev: string): "red" | "amber" | "blue" | "outline" {
	if (sev === "critical") return "red";
	if (sev === "high") return "amber";
	if (sev === "medium") return "blue";
	return "outline";
}

function RcaContent({ pack }: { pack: RcaPack }): React.ReactElement {
	return (
		<>
			<header className="flex items-start justify-between gap-4">
				<div>
					<Eyebrow>
						rca pack · {new Date(pack.ts_ms).toLocaleTimeString()}
					</Eyebrow>
					<h2 className="text-[15px] font-medium text-[var(--color-fg-1)] mt-1">
						{pack.summary}
					</h2>
					{pack.trace_id && (
						<p className="text-[11px] font-mono text-[var(--color-fg-4)] mt-1">
							trace_id · {pack.trace_id}
						</p>
					)}
				</div>
				{pack.severity === "critical" || pack.severity === "high" ? (
					<ElectricBorder
						color="var(--color-decision-block)"
						borderRadius={999}
					>
						<Badge
							variant={severityVariant(pack.severity)}
							className="uppercase tracking-wider"
						>
							{pack.severity}
						</Badge>
					</ElectricBorder>
				) : (
					<Badge
						variant={severityVariant(pack.severity)}
						className="uppercase tracking-wider"
					>
						{pack.severity}
					</Badge>
				)}
			</header>

			{pack.hypothesis && pack.hypothesis.length > 0 && (
				<section>
					<Eyebrow role="heading" aria-level={3} className="mb-2">
						hypothesis
					</Eyebrow>
					<ol className="space-y-2">
						{pack.hypothesis.map((h, i) => (
							<li
								key={i}
								className="p-2 rounded-[var(--ss-radius-md)] bg-[var(--ds-bg-subtle)] border border-[var(--ds-border-subtle)]"
							>
								<div className="flex items-center justify-between gap-3">
									<p className="text-[13px] text-[var(--color-fg-1)]">
										{h.cause}
									</p>
									<span className="text-[10px] font-mono text-[var(--color-fg-4)]">
										conf {(h.confidence * 100).toFixed(0)}%
									</span>
								</div>
								{h.evidence.length > 0 && (
									<ul className="mt-1 pl-3 text-[11px] text-[var(--color-fg-3)] list-disc list-inside space-y-0.5">
										{h.evidence.map((e, j) => (
											<li key={j}>{e}</li>
										))}
									</ul>
								)}
							</li>
						))}
					</ol>
				</section>
			)}

			{pack.suggested_next_actions &&
				pack.suggested_next_actions.length > 0 && (
					<section>
						<Eyebrow role="heading" aria-level={3} className="mb-2">
							suggested next actions
						</Eyebrow>
						<AnimatedList
							items={pack.suggested_next_actions}
							className="!w-full max-w-full"
							showGradients={false}
							enableArrowNavigation={false}
							displayScrollbar={false}
						/>
					</section>
				)}

			{pack.state_snapshot && pack.state_snapshot.length > 0 && (
				<section>
					<Eyebrow role="heading" aria-level={3} className="mb-2">
						expand
					</Eyebrow>
					<ul className="space-y-1 text-[11px] font-mono">
						{pack.state_snapshot.map((s) => (
							<li key={s.uri} className="text-[var(--color-fg-3)]">
								<code className="text-[var(--ds-link)]">{s.uri}</code>
								<span className="opacity-50 ml-2">{s.hash.slice(0, 10)}…</span>
							</li>
						))}
					</ul>
				</section>
			)}
		</>
	);
}

const STAGE_ORDER = [
	"hook-ingress",
	"parse",
	"match",
	"ffi-call",
	"decide",
	"audit",
	"respond",
];
const STAGE_FALLBACK = "var(--ds-text-muted)";
const STAGE_COLORS: Record<string, string> = {
	"hook-ingress": "var(--ds-decision-force)",
	parse: "var(--ds-decision-log)",
	match: "var(--ds-decision-allow)",
	"ffi-call": "var(--ds-decision-ask)",
	decide: "var(--ds-link)",
	audit: "var(--ds-text-muted)",
	respond: "var(--ds-text-secondary)",
};

interface CanvasInks {
	grid: string;
	label: string;
	outline: string;
	failure: string;
	font: string;
}

function readCanvasInks(): CanvasInks {
	return {
		grid: resolveCssColor("var(--ds-line-faint)", "currentColor"),
		label: resolveCssColor("var(--ds-text-muted)", "currentColor"),
		outline: resolveCssColor("var(--ds-focus-ring)", "currentColor"),
		failure: resolveCssColor("var(--ds-decision-block)", "currentColor"),
		font: resolveCssColor("var(--ss-font-code)", "ui-monospace, monospace"),
	};
}

function FramesHeader({ count, dropped }: { count: number; dropped: number }) {
	return (
		<div className="flex items-center justify-between">
			<Eyebrow role="heading" aria-level={3}>
				frames · {count}
				{dropped > 0 && (
					<span className="ml-2 text-[var(--ds-decision-ask)]">
						dropped · {dropped}
					</span>
				)}
			</Eyebrow>
			<span className="text-[10px] font-mono text-[var(--color-fg-4)]">
				ssg://frames/recent
			</span>
		</div>
	);
}

function FramesBody({ frames, loading, onSelect }: { frames: DebugFrameWire[]; loading: boolean; onSelect: (f: DebugFrameWire | null) => void }) {
	if (loading && frames.length === 0) {
		return <p className="text-sm text-[var(--color-fg-4)]">loading…</p>;
	}
	if (frames.length === 0) return <EmptyFrames />;
	return (
		<>
			<TimelineCanvas frames={frames} onSelect={onSelect} />
			<StageLegend />
		</>
	);
}

function FrameInspector({ selected }: { selected: DebugFrameWire | null }) {
	return (
		<Card as="aside" className="p-3 space-y-2 text-[11px] font-mono text-[var(--color-fg-3)]">
			<p className="uppercase tracking-wider text-[var(--color-fg-2)]">
				frame inspector
			</p>
			{selected ? (
				<FrameDetail frame={selected} />
			) : (
				<p className="opacity-60">click a bar to inspect</p>
			)}
		</Card>
	);
}

function TimelinePane(): React.ReactElement {
	const c = useSseEvents(["debug-frame"]);
	const { data, loading, error } = useFetch<
		Envelope<{ frames: DebugFrameWire[]; count: number; dropped: number }>
	>("/api/json/debug?uri=ssg%3A%2F%2Fframes%2Frecent%3Flimit%3D1024", [
		c["debug-frame"],
	]);
	const frames = data?.data?.frames ?? [];
	const dropped = data?.data?.dropped ?? 0;
	const [selected, setSelected] = useState<DebugFrameWire | null>(null);

	return (
		<div className="grid grid-cols-1 xl:grid-cols-[1fr_320px] gap-4">
			<Card as="article" className="p-3 space-y-2">
				<FramesHeader count={frames.length} dropped={dropped} />
				{error && (
					<FieldError>timeline fetch error: {error}</FieldError>
				)}
				<FramesBody frames={frames} loading={loading} onSelect={setSelected} />
			</Card>
			<FrameInspector selected={selected} />
		</div>
	);
}
function EmptyFrames(): React.ReactElement {
	return (
		<div className="text-(length:--text-xs) text-[var(--color-fg-3)] space-y-2 py-4">
			<p className="text-[13px] text-[var(--color-fg-2)]">
				no frames captured yet
			</p>
			<p className="text-[11px] text-[var(--color-fg-4)] leading-relaxed">
				Frame collection is opt-in so it adds zero cost when off. Restart the
				daemon with the env var below, then any tool call (Bash, Read, Edit,
				MCP) will stream frames into this view in real time:
			</p>
			<CodeBlock className="text-[11px]">SSG_DEBUG_ENABLED=1 ./ssg daemon</CodeBlock>
			<p className="text-[11px] text-[var(--color-fg-4)]">
				Each bar = one stage of one eval. Click a bar to inspect the frame —
				rule that matched, duration, error type, input preview.
			</p>
		</div>
	);
}

function StageLegend(): React.ReactElement {
	return (
		<div className="flex flex-wrap gap-3 text-[10px] font-mono text-[var(--color-fg-4)]">
			{STAGE_ORDER.map((s) => (
				<span key={s} className="flex items-center gap-1">
					<span
						className="inline-block w-2 h-2 rounded-sm"
						style={{ background: STAGE_COLORS[s] }}
					/>
					{s}
				</span>
			))}
		</div>
	);
}

interface HitRect {
	x: number;
	y: number;
	w: number;
	h: number;
	frame: DebugFrameWire;
}

interface TraceRow {
	trace_id: string;
	frames: DebugFrameWire[];
}

function groupByTrace(frames: DebugFrameWire[]): TraceRow[] {
	const byTrace = new Map<string, DebugFrameWire[]>();
	for (const f of frames) {
		const arr = byTrace.get(f.trace_id) ?? [];
		arr.push(f);
		byTrace.set(f.trace_id, arr);
	}
	const rows = Array.from(byTrace.entries()).map(([trace_id, fs]) => ({
		trace_id,
		frames: fs.slice().sort((a, b) => cmpBig(a.ts_start_ns, b.ts_start_ns)),
	}));
	rows.sort((a, b) =>
		cmpBig(a.frames[0].ts_start_ns, b.frames[0].ts_start_ns),
	);
	return rows;
}

function timeRange(frames: DebugFrameWire[]): { tMin: bigint; tMax: bigint } {
	let tMin: bigint | null = null;
	let tMax: bigint | null = null;
	for (const f of frames) {
		const s = BigInt(f.ts_start_ns);
		const e = BigInt(f.ts_end_ns);
		if (tMin === null || s < tMin) tMin = s;
		if (tMax === null || e > tMax) tMax = e;
	}
	return { tMin: tMin ?? 0n, tMax: tMax ?? 1n };
}

const ROW_H = 18;
const ROW_PAD = 4;
const LABEL_W = 110;

interface ChartGeometry {
	tMin: bigint;
	spanNs: number;
	chartX: number;
	chartW: number;
}

function drawTimeGrid(
	ctx: CanvasRenderingContext2D,
	width: number,
	height: number,
	inks: CanvasInks,
): void {
	ctx.strokeStyle = inks.grid;
	ctx.lineWidth = 1;
	for (let i = 1; i < 4; i++) {
		const x = (i * width) / 4;
		ctx.beginPath();
		ctx.moveTo(x, 0);
		ctx.lineTo(x, height);
		ctx.stroke();
	}
}

function drawFrameBar(
	ctx: CanvasRenderingContext2D,
	f: DebugFrameWire,
	y: number,
	g: ChartGeometry,
	inks: CanvasInks,
): HitRect {
	const s = Number(BigInt(f.ts_start_ns) - g.tMin);
	const e = Number(BigInt(f.ts_end_ns) - g.tMin);
	const x = g.chartX + (s / g.spanNs) * g.chartW;
	const w = Math.max(2, ((e - s) / g.spanNs) * g.chartW);
	ctx.fillStyle = resolveCssColor(
		STAGE_COLORS[f.stage] ?? STAGE_FALLBACK,
		"currentColor",
	);
	ctx.globalAlpha = f.result === "error" ? 1 : 0.82;
	ctx.fillRect(x, y, w, ROW_H);
	ctx.globalAlpha = 1;
	if (f.result === "error") {
		ctx.strokeStyle = inks.failure;
		ctx.lineWidth = 1.5;
		ctx.strokeRect(x + 0.5, y + 0.5, w - 1, ROW_H - 1);
	}
	return { x, y, w, h: ROW_H, frame: f };
}

function drawTraceRow(
	ctx: CanvasRenderingContext2D,
	row: TraceRow,
	i: number,
	g: ChartGeometry,
	inks: CanvasInks,
): HitRect[] {
	const y = 8 + i * (ROW_H + ROW_PAD);
	ctx.fillStyle = inks.label;
	ctx.fillText(row.trace_id.slice(0, 10), 6, y + ROW_H / 2);
	return row.frames.map((f) => drawFrameBar(ctx, f, y, g, inks));
}

function drawHover(
	ctx: CanvasRenderingContext2D,
	hits: HitRect[],
	hoverIdx: number,
	inks: CanvasInks,
): void {
	if (hoverIdx < 0 || hoverIdx >= hits.length) return;
	const h = hits[hoverIdx];
	ctx.strokeStyle = inks.outline;
	ctx.lineWidth = 1.5;
	ctx.strokeRect(h.x + 0.5, h.y + 0.5, h.w - 1, h.h - 1);
}

function drawTimeline(
	canvas: HTMLCanvasElement,
	rows: TraceRow[],
	tMin: bigint,
	tMax: bigint,
	hoverIdx: number,
): HitRect[] | null {
	const dpr = window.devicePixelRatio || 1;
	const width = canvas.clientWidth;
	const height = Math.max(120, rows.length * 22 + 24);
	canvas.width = width * dpr;
	canvas.height = height * dpr;
	canvas.style.height = `${height}px`;
	const ctx = canvas.getContext("2d");
	if (!ctx) return null;
	ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
	ctx.clearRect(0, 0, width, height);

	const inks = readCanvasInks();
	drawTimeGrid(ctx, width, height, inks);

	const geometry: ChartGeometry = {
		tMin,
		spanNs: tMax > tMin ? Number(tMax - tMin) : 1,
		chartX: LABEL_W,
		chartW: width - LABEL_W - 8,
	};

	ctx.font = `10px ${inks.font}`;
	ctx.textBaseline = "middle";

	const hits: HitRect[] = [];
	rows.forEach((row, i) => {
		hits.push(...drawTraceRow(ctx, row, i, geometry, inks));
	});
	drawHover(ctx, hits, hoverIdx, inks);
	return hits;
}

function hitIndexAt(rects: HitRect[], x: number, y: number): number {
	for (let i = rects.length - 1; i >= 0; i--) {
		const h = rects[i];
		if (x >= h.x && x <= h.x + h.w && y >= h.y && y <= h.y + h.h) return i;
	}
	return -1;
}

function TimelineCanvas({
	frames,
	onSelect,
}: {
	frames: DebugFrameWire[];
	onSelect: (f: DebugFrameWire | null) => void;
}): React.ReactElement {
	const canvasRef = useRef<HTMLCanvasElement>(null);
	const hitRectsRef = useRef<HitRect[]>([]);
	const [hoverIdx, setHoverIdx] = useState<number>(-1);
	const [themeTick, setThemeTick] = useState(0);

	useEffect(() => subscribeTheme(() => setThemeTick((n) => n + 1)), []);

	const { rows, tMin, tMax } = useMemo(
		() => ({ rows: groupByTrace(frames), ...timeRange(frames) }),
		[frames],
	);

	useEffect(() => {
		const canvas = canvasRef.current;
		if (!canvas) return;
		const hits = drawTimeline(canvas, rows, tMin, tMax, hoverIdx);
		if (hits) hitRectsRef.current = hits;
	}, [rows, tMin, tMax, hoverIdx, themeTick]);

	function findHit(e: React.MouseEvent<HTMLCanvasElement>): number {
		const canvas = canvasRef.current;
		if (!canvas) return -1;
		const rect = canvas.getBoundingClientRect();
		return hitIndexAt(hitRectsRef.current, e.clientX - rect.left, e.clientY - rect.top);
	}

	return (
		<canvas
			ref={canvasRef}
			className="w-full block cursor-crosshair"
			onMouseMove={(e) => setHoverIdx(findHit(e))}
			onMouseLeave={() => setHoverIdx(-1)}
			onClick={(e) => {
				const idx = findHit(e);
				if (idx >= 0) onSelect(hitRectsRef.current[idx].frame);
				else onSelect(null);
			}}
		/>
	);
}
function FrameDetail({ frame }: { frame: DebugFrameWire }): React.ReactElement {
	const durNs = Number(BigInt(frame.ts_end_ns) - BigInt(frame.ts_start_ns));
	const durText =
		durNs >= 1_000_000
			? `${(durNs / 1_000_000).toFixed(2)}ms`
			: durNs >= 1_000
				? `${(durNs / 1_000).toFixed(1)}µs`
				: `${durNs}ns`;
	return (
		<dl className="space-y-1">
			<Row k="stage">
				<span
					className="inline-block w-2 h-2 rounded-sm mr-1 align-middle"
					style={{ background: STAGE_COLORS[frame.stage] ?? STAGE_FALLBACK }}
				/>
				{frame.stage}
			</Row>
			<Row k="tool">{frame.tool}</Row>
			<Row k="result">
				<span
					className={
						frame.result === "error"
							? "text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2"
							: frame.result === "skip"
								? "text-[var(--color-fg-4)]"
								: "text-[var(--ds-decision-allow)]"
					}
				>
					{frame.result}
				</span>
			</Row>
			<Row k="dur">{durText}</Row>
			{frame.rule_id && <Row k="rule">{frame.rule_id}</Row>}
			{frame.error && (
				<>
					<Row k="err.type">
						<span className="text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2">{frame.error.type}</span>
					</Row>
					<Row k="err.msg">
						<span className="text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2">{frame.error.message}</span>
					</Row>
				</>
			)}
			{frame.input_preview && (
				<Row k="input">
					<code className="text-[10px] break-all">{frame.input_preview}</code>
				</Row>
			)}
			<Row k="trace">
				<code className="text-[10px]">{frame.trace_id}</code>
			</Row>
			<Row k="frame">
				<code className="text-[10px]">{frame.frame_id}</code>
			</Row>
		</dl>
	);
}

function Row({
	k,
	children,
}: {
	k: string;
	children: React.ReactNode;
}): React.ReactElement {
	return (
		<div className="flex gap-2 text-[11px] leading-tight">
			<dt className="text-[var(--color-fg-4)] w-16 shrink-0 uppercase tracking-wider">
				{k}
			</dt>
			<dd className="text-[var(--color-fg-2)] break-all min-w-0">{children}</dd>
		</div>
	);
}

function cmpBig(a: string, b: string): number {
	const A = BigInt(a);
	const B = BigInt(b);
	return A < B ? -1 : A > B ? 1 : 0;
}

const DEFAULT_URIS = [
	"ssg://daemon/state",
	"ssg://daemon/metrics",
	"ssg://audit/recent?limit=10",
	"ssg://frames/recent?limit=32",
	"ssg://rules/list",
	"ssg://rca/current",
	"ssg://native/stats",
];

function WatchPane(): React.ReactElement {
	const [uri, setUri] = useState("ssg://daemon/state");
	const [submitted, setSubmitted] = useState("ssg://daemon/state");
	return (
		<div className="space-y-3">
			<div className="flex flex-wrap gap-2">
				{DEFAULT_URIS.map((u) => (
					<Button
						key={u}
						variant={submitted === u ? "secondary" : "outline"}
						size="sm"
						aria-pressed={submitted === u}
						onClick={() => {
							setUri(u);
							setSubmitted(u);
						}}
						title={`Resolve and watch ${u}`}
						className="font-mono text-[10px]"
					>
						{u}
					</Button>
				))}
			</div>
			<form
				className="flex items-center gap-2"
				onSubmit={(e) => {
					e.preventDefault();
					setSubmitted(uri);
				}}
			>
				<Input
					value={uri}
					onChange={(e) => setUri(e.target.value)}
					placeholder="ssg://source/path?k=v"
					aria-label="ssg:// URI"
					controlSize="sm"
					className="flex-1 font-mono"
				/>
				<Button
					type="submit"
					variant="secondary"
					size="sm"
					title="Resolve the entered ssg:// URI and display its data"
					className="font-mono uppercase tracking-wider"
				>
					resolve
				</Button>
			</form>
			<UriPane uri={submitted} />
		</div>
	);
}

function UriHeader({ uri, data, refetch }: { uri: string; data: Envelope<unknown> | null; refetch: () => void }) {
	return (
		<header className="flex items-center justify-between">
			<div className="flex items-center gap-2">
				<Eyebrow role="heading" aria-level={3}>
					{uri}
				</Eyebrow>
				{data?.snapshot_hash && (
					<span className="text-[10px] font-mono text-[var(--color-fg-4)]">
						hash {data.snapshot_hash.slice(0, 10)}…
					</span>
				)}
				{data?.stale && (
					<Badge variant="amber" className="text-[10px]">
						stale {data.age_ms ? `${Math.round(data.age_ms / 1000)}s` : ""}
					</Badge>
				)}
			</div>
			<Button
				variant="ghost"
				size="sm"
				onClick={refetch}
				title="Refresh this URI's data from the daemon"
				className="font-mono text-[10px] uppercase tracking-wider"
			>
				refresh
			</Button>
		</header>
	);
}

function UriPane({ uri }: { uri: string }): React.ReactElement {
	const c = useSseEvents([
		"debug-frame",
		"activity-updated",
		"counters-updated",
	]);
	const { data, loading, error, refetch } = useFetch<Envelope<unknown>>(
		`/api/json/debug?uri=${encodeURIComponent(uri)}`,
		[c["debug-frame"], c["activity-updated"], c["counters-updated"], uri],
	);
	const body = data ? JSON.stringify(data.data, null, 2) : "";
	return (
		<Card className="p-3 space-y-2">
			<UriHeader uri={uri} data={data} refetch={refetch} />
			{loading && !data && (
				<p className="text-sm text-[var(--color-fg-4)]">resolving…</p>
			)}
			{error && <FieldError>{error}</FieldError>}
			{body && (
				<CodeBlock className="text-[11px] leading-snug overflow-auto max-h-[60vh] whitespace-pre-wrap break-all">
					{body}
				</CodeBlock>
			)}
		</Card>
	);
}
