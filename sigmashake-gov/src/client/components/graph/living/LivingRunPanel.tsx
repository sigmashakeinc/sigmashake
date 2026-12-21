import * as React from "react";
import { Button } from "../../ui/button";
import { JobList } from "../../run/JobList";
import { RunHeader } from "../../run/RunHeader";
import { StepRow } from "../../run/StepRow";
import { formatDurationMs, opensByDefault, sortJobs } from "../../run/run-status";
import {
	LIVING_GRAPH_MODE_STORAGE_KEY,
	isLivingGraphMode,
	type LivingGraphMode,
} from "./living-render";
import {
	RUN_ID,
	createLivingRunMemo,
	deriveLivingRun,
	jobIdOfNode,
	NO_EDGES,
	NO_NODES,
	type LivingRun,
	type LivingRunBridge,
	type StepItem,
} from "./living-run-model";

export const RUN_PANEL_STORAGE_KEY = "ssg:ui:living-run-panel:v1";
export const RUN_PANEL_TICK_MS = 10_000;
export const NO_JOB_TEXT = "Job not found";

function locationHash(): string {
	if (typeof window === "undefined") return "";
	const loc = window.location as Location | undefined;
	return loc && typeof loc.hash === "string" ? loc.hash : "";
}

function canListenHash(): boolean {
	return typeof window !== "undefined" && typeof window.addEventListener === "function";
}

function canReplaceHash(): boolean {
	if (typeof window === "undefined") return false;
	const loc = window.location as Location | undefined;
	const hist = window.history as History | undefined;
	return !!loc && !!hist && typeof hist.replaceState === "function";
}

export type RunHashTarget = { runId: string; jobId?: string; stepId?: string };

export function parseRunHash(hash: string): RunHashTarget | null {
	if (!hash.startsWith("#run/")) return null;
	const segs = hash.slice(1).split("/");
	try {
		const runId = decodeURIComponent(segs[1] ?? "");
		if (runId === "") return null;
		const target: RunHashTarget = { runId };
		if (segs[2] === "job" && segs[3]) target.jobId = decodeURIComponent(segs[3]);
		if (target.jobId !== undefined && segs[4] === "step" && segs[5]) {
			target.stepId = decodeURIComponent(segs[5]);
		}
		return target;
	} catch {
		return null;
	}
}

export function buildRunHash(runId: string, jobId: string | null, stepId: string | null): string {
	let out = `#run/${encodeURIComponent(runId)}`;
	if (jobId) out += `/job/${encodeURIComponent(jobId)}`;
	if (jobId && stepId) out += `/step/${encodeURIComponent(stepId)}`;
	return out;
}

export type RunSelection = { jobId: string | null; stepId: string | null };

export function resolveRunSelection(
	run: LivingRun,
	selectedNodeId: string | null,
	localJobId: string | null,
): RunSelection {
	if (selectedNodeId) {
		const jobId = jobIdOfNode(run, selectedNodeId, localJobId);
		if (jobId) return { jobId, stepId: jobId === selectedNodeId ? null : selectedNodeId };
	}
	if (localJobId && run.stepsByJob.has(localJobId)) return { jobId: localJobId, stepId: null };
	const first = sortJobs(run.jobs)[0];
	return { jobId: first ? first.id : null, stepId: null };
}

export function resolveRunDefaultMode(): LivingGraphMode {
	if (typeof localStorage === "undefined") return "layered";
	try {
		const raw = localStorage.getItem(LIVING_GRAPH_MODE_STORAGE_KEY);
		return isLivingGraphMode(raw) ? raw : "layered";
	} catch {
		return "layered";
	}
}

export function readRunPanelCollapsed(): boolean {
	if (typeof localStorage === "undefined") return false;
	try {
		return localStorage.getItem(RUN_PANEL_STORAGE_KEY) === "collapsed";
	} catch {
		return false;
	}
}

export function writeRunPanelCollapsed(collapsed: boolean): void {
	if (typeof localStorage === "undefined") return;
	try {
		localStorage.setItem(RUN_PANEL_STORAGE_KEY, collapsed ? "collapsed" : "open");
	} catch {
		return;
	}
}

export function stepIsOpen(
	step: StepItem,
	overrides: ReadonlyMap<string, boolean>,
	selectedStepId: string | null,
): boolean {
	const chosen = overrides.get(step.id);
	if (chosen !== undefined) return chosen;
	return opensByDefault(step.status) || step.id === selectedStepId;
}

function ageText(nowMs: number, lastSeenMs: number): string {
	return `${formatDurationMs(nowMs - lastSeenMs)} ago`;
}

function StepDetail({ step, nowMs }: { step: StepItem; nowMs: number }) {
	return (
		<dl className="m-0 grid grid-cols-[auto_1fr] gap-x-3 gap-y-0.5 px-3 py-1.5 text-[11px] font-mono text-[var(--color-fg-3)]">
			<dt>Target</dt>
			<dd className="m-0 min-w-0 break-all" title={step.target}>
				{step.target}
			</dd>
			<dt>Last decision</dt>
			<dd className="m-0">{step.decision ?? "none"}</dd>
			<dt>Rule</dt>
			<dd className="m-0 min-w-0 break-all">{step.rule ?? "none"}</dd>
			<dt>Calls</dt>
			<dd className="m-0">{step.count}</dd>
			<dt>Last seen</dt>
			<dd className="m-0">{ageText(nowMs, step.lastSeenMs)}</dd>
		</dl>
	);
}

export type LivingRunPanelProps = {
	run: LivingRun;
	nowMs: number;
	selectedNodeId: string | null;
	onSelectNode: (id: string | null) => void;
	collapsed: boolean;
	onToggleCollapsed: () => void;
	detailsOpen: boolean;
	onToggleDetails: () => void;
};

const PANEL_BASE =
	"flex min-h-0 flex-col overflow-y-auto border-[var(--color-line-1)] bg-[var(--color-surface-1)]";
const PANEL_OPEN = `${PANEL_BASE} max-h-[55%] border-b @3xl:max-h-72 @7xl:max-h-none @7xl:w-[26rem] @7xl:shrink-0 @7xl:border-b-0 @7xl:border-r`;
const PANEL_COLLAPSED = `${PANEL_BASE} shrink-0 border-b @7xl:border-b-0 @7xl:border-r`;

type PanelButtonsProps = Pick<
	LivingRunPanelProps,
	"collapsed" | "onToggleCollapsed" | "detailsOpen" | "onToggleDetails"
>;

function PanelButtons({
	collapsed,
	onToggleCollapsed,
	detailsOpen,
	onToggleDetails,
}: PanelButtonsProps) {
	return (
		<>
			{collapsed ? null : (
				<Button
					type="button"
					variant="outline"
					size="sm"
					className="@3xl:hidden"
					aria-expanded={detailsOpen}
					onClick={onToggleDetails}
				>
					{detailsOpen ? "Hide jobs" : "Show jobs"}
				</Button>
			)}
			<Button
				type="button"
				variant="outline"
				size="sm"
				aria-expanded={!collapsed}
				onClick={onToggleCollapsed}
			>
				{collapsed ? "Show run panel" : "Hide run panel"}
			</Button>
		</>
	);
}

function PanelToolbar(props: PanelButtonsProps) {
	return (
		<div className="flex flex-wrap items-center justify-end gap-1 px-2 py-1">
			<PanelButtons {...props} />
		</div>
	);
}

function useRunHashLink(
	run: LivingRun,
	onJobFound: (jobId: string) => void,
	onSelectNode: (id: string | null) => void,
) {
	const pendingRef = React.useRef<RunHashTarget | null>(null);
	const [tick, setTick] = React.useState(0);
	const [notFound, setNotFound] = React.useState(false);
	React.useEffect(() => {
		pendingRef.current = parseRunHash(locationHash());
		setTick((t) => t + 1);
		if (!canListenHash()) return undefined;
		const onHash = (): void => {
			pendingRef.current = parseRunHash(locationHash());
			setTick((t) => t + 1);
		};
		window.addEventListener("hashchange", onHash);
		return () => window.removeEventListener("hashchange", onHash);
	}, []);
	React.useEffect(() => {
		const pending = pendingRef.current;
		if (!pending || run.jobs.length === 0) return;
		pendingRef.current = null;
		const steps = pending.jobId === undefined ? undefined : run.stepsByJob.get(pending.jobId);
		if (pending.jobId === undefined || steps === undefined) {
			setNotFound(pending.jobId !== undefined);
			return;
		}
		setNotFound(false);
		onJobFound(pending.jobId);
		const step = pending.stepId === undefined ? undefined : steps.find((s) => s.id === pending.stepId);
		onSelectNode(step ? step.nodeId : pending.jobId);
	}, [run, tick, onJobFound, onSelectNode]);
	return { pendingRef, notFound, clearNotFound: () => setNotFound(false) };
}

function useRunHashWrite(
	pendingRef: React.RefObject<RunHashTarget | null>,
	selectedNodeId: string | null,
	selection: RunSelection,
) {
	const { jobId, stepId } = selection;
	const previousRef = React.useRef<string | null>(null);
	React.useEffect(() => {
		const was = previousRef.current;
		previousRef.current = selectedNodeId;
		if (pendingRef.current || !canReplaceHash()) return;
		const current = locationHash();
		let next: string | null = null;
		if (selectedNodeId !== null && jobId !== null) next = buildRunHash(RUN_ID, jobId, stepId);
		else if (selectedNodeId === null && was !== null && current.startsWith("#run/")) next = "";
		if (next === null || next === current) return;
		const base = `${window.location.pathname}${window.location.search}`;
		window.history.replaceState(window.history.state, "", `${base}${next}`);
	}, [pendingRef, selectedNodeId, jobId, stepId]);
}

export function LivingRunPanel(props: LivingRunPanelProps) {
	const { run, nowMs, selectedNodeId, onSelectNode, collapsed } = props;
	const [localJobId, setLocalJobId] = React.useState<string | null>(null);
	const [overrides, setOverrides] = React.useState<ReadonlyMap<string, boolean>>(() => new Map());
	const hash = useRunHashLink(run, setLocalJobId, onSelectNode);
	const selection = resolveRunSelection(run, selectedNodeId, localJobId);
	useRunHashWrite(hash.pendingRef, selectedNodeId, selection);
	const buttons: PanelButtonsProps = {
		collapsed,
		onToggleCollapsed: props.onToggleCollapsed,
		detailsOpen: props.detailsOpen,
		onToggleDetails: props.onToggleDetails,
	};
	if (collapsed) {
		return (
			<aside aria-label="Run view" className={PANEL_COLLAPSED}>
				<PanelToolbar {...buttons} />
			</aside>
		);
	}
	const steps = selection.jobId ? (run.stepsByJob.get(selection.jobId) ?? []) : [];
	const hidden = selection.jobId ? (run.hiddenByJob.get(selection.jobId) ?? 0) : 0;
	const onSelectJob = (id: string): void => {
		hash.clearNotFound();
		setLocalJobId(id);
		onSelectNode(id);
	};
	const onToggleStep = (step: StepItem): void => {
		const open = stepIsOpen(step, overrides, selection.stepId);
		setOverrides((cur) => new Map(cur).set(step.id, !open));
		hash.clearNotFound();
		onSelectNode(step.nodeId);
	};
	return (
		<aside aria-label="Run view" className={PANEL_OPEN}>
			<RunHeader {...run.header} actions={<PanelButtons {...buttons} />} />
			{hash.notFound ? (
				<p role="status" className="m-0 px-3 py-1 text-[11px] text-[var(--color-fg-3)]">
					{NO_JOB_TEXT}
				</p>
			) : null}
			<div
				className={`${props.detailsOpen ? "flex" : "hidden"} min-h-0 flex-1 flex-col @3xl:grid @3xl:grid-cols-[auto_1fr] @7xl:flex @7xl:flex-col`}
			>
				<JobList jobs={run.jobs} selectedId={selection.jobId} onSelect={onSelectJob} />
				{steps.length === 0 ? null : (
					<section aria-label="Steps" className="min-w-0 py-1">
						{steps.map((step) => (
							<div
								key={step.id}
								aria-current={step.id === selection.stepId ? "true" : undefined}
								className={
									step.id === selection.stepId
										? "border-l-2 border-[var(--color-brand)]"
										: "border-l-2 border-transparent"
								}
							>
								<StepRow
									id={step.id}
									title={`${step.kind} · ${step.title}${step.shared ? " · shared" : ""}`}
									status={step.status}
									durationMs={step.durationMs}
									expanded={stepIsOpen(step, overrides, selection.stepId)}
									onToggle={() => onToggleStep(step)}
								>
									<StepDetail step={step} nowMs={nowMs} />
								</StepRow>
							</div>
						))}
						{hidden > 0 ? (
							<p className="m-0 px-3 py-1 text-[11px] font-mono text-[var(--color-fg-4)]">
								+{hidden} more
							</p>
						) : null}
					</section>
				)}
			</div>
		</aside>
	);
}

export type LivingRunLayoutProps = {
	bridge: LivingRunBridge;
	bursts: readonly unknown[];
	selectedNodeId: string | null;
	className?: string | undefined;
	children: React.ReactNode;
};

type DerivedRun = { run: LivingRun; nowMs: number };

export function useLivingRunDerivation(
	bridge: LivingRunBridge,
	bursts: readonly unknown[],
	collapsed: boolean,
): DerivedRun {
	const memo = React.useMemo(createLivingRunMemo, []);
	const [derived, setDerived] = React.useState<DerivedRun>(() => ({
		run: deriveLivingRun(NO_NODES, 0, NO_EDGES),
		nowMs: 0,
	}));
	const [tick, setTick] = React.useState(0);
	React.useEffect(() => {
		if (collapsed) return undefined;
		const id = setInterval(() => {
			if (typeof document !== "undefined" && document.hidden) return;
			setTick((t) => t + 1);
		}, RUN_PANEL_TICK_MS);
		return () => clearInterval(id);
	}, [collapsed]);
	React.useEffect(() => {
		if (collapsed) return;
		const nowMs = bridge.nowMs();
		const run = memo(bridge.nodes(), bridge.edges(), nowMs);
		setDerived((cur) => (cur.run === run && cur.nowMs === nowMs ? cur : { run, nowMs }));
	}, [bridge, memo, tick, bursts, collapsed]);
	return derived;
}

export function LivingRunLayout(props: LivingRunLayoutProps) {
	const { bridge, bursts, selectedNodeId, className, children } = props;
	const [collapsed, setCollapsed] = React.useState<boolean>(readRunPanelCollapsed);
	const [detailsOpen, setDetailsOpen] = React.useState(false);
	const derived = useLivingRunDerivation(bridge, bursts, collapsed);
	const toggleCollapsed = React.useCallback(() => {
		writeRunPanelCollapsed(!collapsed);
		setCollapsed(!collapsed);
	}, [collapsed]);
	const toggleDetails = React.useCallback(() => setDetailsOpen((cur) => !cur), []);
	return (
		<div
			data-run-layout=""
			className={`@container relative h-full w-full min-h-0 min-w-0 ${className ?? ""}`}
		>
			<div className="flex h-full min-h-0 min-w-0 flex-col @7xl:flex-row">
				<LivingRunPanel
					run={derived.run}
					nowMs={derived.nowMs}
					selectedNodeId={selectedNodeId}
					onSelectNode={bridge.focusNode}
					collapsed={collapsed}
					onToggleCollapsed={toggleCollapsed}
					detailsOpen={detailsOpen}
					onToggleDetails={toggleDetails}
				/>
				<div className="flex min-h-0 min-w-0 flex-1 flex-col">{children}</div>
			</div>
		</div>
	);
}
