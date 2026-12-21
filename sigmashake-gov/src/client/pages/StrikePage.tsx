import { toneTextStyle } from "../components/ui/tone";
import {
	createContext,
	type MutableRefObject,
	memo,
	useCallback,
	useContext,
	useEffect,
	useLayoutEffect,
	useMemo,
	useRef,
	useState,
} from "react";
import type { EvalBurst } from "../core/eval-burst";
import { StrikeVerdictCard } from "../components/StrikeVerdictCard";
import { ClickSpark } from "../components/bits";
import {
	LivingGraphCanvas,
	type LivingTreeSpec,
} from "../components/graph/living/LivingGraphCanvas";
import type { LivingNode } from "../components/graph/living/living-graph-model";
import { Badge } from "../components/ui/badge";
import { Button, IconButton } from "../components/ui/button";
import { Card, CardContent, CardHeader } from "../components/ui/card";
import { Eyebrow } from "../components/ui/section-header";
import {
	Table,
	TableBody,
	TableCell,
	TableHead,
	TableHeader,
	TableRow,
} from "../components/ui/table";
import { DECISION_COLOR } from "../components/ui/tone";
import { useBuiltinFeatures } from "../hooks/useBuiltinFeatures";
import {
	STRIKE_OBSERVER_LABELS,
	STRIKE_OBSERVERS,
	type StrikeCheck,
	type StrikeCheckStatus,
	type StrikeObserver,
	type StrikeRiskBand,
	type UseStrikeFeedResult,
	fetchKicked,
	fetchStrikeVerdict,
	peekStrikeVerdictLife,
	useStrikeFeed,
} from "../hooks/useStrikeFeed";
import { shouldReduceMotion } from "../lib/anima";
import { after } from "../lib/timers";
import { type HoldCommit, isRouteSwitching, useHeldCommits } from "../lib/route-nav";
import {
	normalizeForensicsPayload,
	type ForensicsFileChange,
	type ForensicsPayload,
	type ForensicsProcess,
	type RawForensicsPayload,
} from "./forensics-normalize";
import {
	buildPosture,
	CHECK_STATES,
	type Check,
	type CheckState,
	classifyHttp,
	type Fetched,
	type FeedStatusBody,
	feedFetched,
	type GovHealth,
	type GovSetup,
	HOOK_LABEL,
	type Layer,
	type LayerState,
	parseFeedStatus,
	parseHealth,
	parsePosture,
	parseSetup,
	posturePollPlan,
	type PostureModel,
	type PosturePayload,
	type Property,
	STATE_ICON,
	STATE_LABEL,
	sectionTitle,
	type Timeline,
	verdictFetched,
} from "./strikePosture";

const STRIKE_BASE = "http://127.0.0.1:7932";
const POLL_MS = 30_000;
const SECURITY_MAP_POLL_MS = 5_000;
const STRIKE_FEATURE_ID = "strike-monitoring";

type ForensicsStatus = "loading" | "ok" | "unavailable" | "paused";

const BUSY_MARKER = { role: "status", "aria-busy": true } as const;

function formatBytes(bytes: number): string {
	if (bytes < 1024) return `${String(bytes)} B`;
	if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
	return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

function formatPct(pct: number): string {
	return `${pct.toFixed(1)}%`;
}

function relSec(atSec: number): string {
	const diffSec = Math.max(0, Math.round(Date.now() / 1000 - atSec));
	if (diffSec < 60) return `${String(diffSec)}s ago`;
	if (diffSec < 3600) return `${String(Math.floor(diffSec / 60))}m ago`;
	return `${String(Math.floor(diffSec / 3600))}h ago`;
}

function absTimeSec(atSec: number): string {
	return new Date(atSec * 1000).toLocaleString([], {
		month: "short",
		day: "numeric",
		hour: "2-digit",
		minute: "2-digit",
		second: "2-digit",
	});
}

const CHANGE_COLOR: Record<string, string> = {
	modified: "var(--color-decision-ask)",
	created: "var(--color-decision-allow)",
	deleted: "var(--color-decision-block)",
};

function CountCell({ count }: { count: number }) {
	return (
		<TableCell className="h-auto py-2 align-top text-[12px] text-[var(--color-fg-3)]">
			{count > 0
				? String(count)
				: <span className="text-[var(--color-fg-4)]">—</span>}
		</TableCell>
	);
}

function ExpandToggle({ hasDetails, expanded, onToggle }: { hasDetails: boolean; expanded: boolean; onToggle: () => void }) {
	return (
		<TableCell className="h-auto py-2 align-top w-6">
			{hasDetails ? (
				<IconButton
					size="sm"
					onClick={onToggle}
					className="text-[11px]"
					aria-expanded={expanded}
					aria-label={expanded ? "Collapse process details" : "Expand process details"}
				>
					<span
						aria-hidden="true"
						style={{
							display: "inline-block",
							transform: expanded ? "rotate(90deg)" : "rotate(0deg)",
							transition: "transform 120ms ease",
							fontSize: "9px",
						}}
					>
						▶
					</span>
				</IconButton>
			) : (
				<span className="w-4 inline-block" aria-hidden="true" />
			)}
		</TableCell>
	);
}

function ConnectionLine({
	ip,
	domain,
}: {
	ip: ForensicsProcess["remoteIPs"][number];
	domain: { name: string } | null;
}) {
	return (
		<div
			className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5"
		>
			<span className="text-[11px] font-mono text-[var(--color-fg-1)]">
				{ip.ip}:{String(ip.port)}
			</span>
			{domain !== null && (
				<span className="text-[11px] text-[var(--color-fg-3)]">
					{domain.name}{" "}
					<span className="text-[var(--color-fg-4)]">(unverified)</span>
				</span>
			)}
			<span
				className="text-[10px] text-[var(--color-fg-4)]"
				title={absTimeSec(ip.firstSeen)}
			>
				first {relSec(ip.firstSeen)}
			</span>
			{ip.lastSeen !== ip.firstSeen && (
				<span
					className="text-[10px] text-[var(--color-fg-4)]"
					title={absTimeSec(ip.lastSeen)}
				>
					· last {relSec(ip.lastSeen)}
				</span>
			)}
		</div>
	);
}

function domainAt(proc: ForensicsProcess, idx: number, rdnsEnabled: boolean) {
	return rdnsEnabled && proc.domains && proc.domains[idx]
		? proc.domains[idx]
		: null;
}

function ConnectionsBlock({ proc, rdnsEnabled }: { proc: ForensicsProcess; rdnsEnabled: boolean }) {
	if (proc.remoteIPs.length === 0) return null;
	return (
		<div className="flex flex-col gap-1">
			<p className="text-[11px] font-medium text-[var(--color-fg-3)] uppercase tracking-wide">
				Connections
			</p>
			<div className="flex flex-col gap-1">
				{proc.remoteIPs.map((ip, idx) => (
					<ConnectionLine
						key={`${ip.ip}:${String(ip.port)}:${String(ip.firstSeen)}`}
						ip={ip}
						domain={domainAt(proc, idx, rdnsEnabled)}
					/>
				))}
			</div>
		</div>
	);
}

function FileChangesBlock({ files }: { files: ForensicsProcess["files"] }) {
	if (files.length === 0) return null;
	return (
		<div className="flex flex-col gap-1">
			<p className="text-[11px] font-medium text-[var(--color-fg-3)] uppercase tracking-wide">
				File changes
			</p>
			<div className="flex flex-col gap-1">
				{files.map((f) => (
					<div
						key={`${f.path}:${String(f.at)}`}
						className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5"
					>
						<span
							className="text-[10px] font-medium"
							style={toneTextStyle(CHANGE_COLOR[f.change] ?? "var(--color-fg-3)")}
						>
							{f.change}
						</span>
						<span className="text-[11px] font-mono text-[var(--color-fg-1)] break-all">
							{f.path}
						</span>
						<span
							className="text-[10px] text-[var(--color-fg-4)]"
							title={absTimeSec(f.at)}
						>
							{relSec(f.at)}
						</span>
					</div>
				))}
			</div>
		</div>
	);
}

function sameList<T extends object>(a: readonly T[], b: readonly T[]): boolean {
	if (a === b) return true;
	if (a.length !== b.length) return false;
	return a.every((item, i) => {
		const other = b[i] as Record<string, unknown>;
		return Object.entries(item).every(([k, v]) => other[k] === v);
	});
}

interface ProcessRowProps {
	proc: ForensicsProcess;
	rdnsEnabled: boolean;
	rowIndex?: number;
}

function sameProcessFields(a: ForensicsProcess, b: ForensicsProcess): boolean {
	return (
		a.pid === b.pid &&
		a.startTime === b.startTime &&
		a.name === b.name &&
		a.cmdLabel === b.cmdLabel &&
		a.cpuPct === b.cpuPct &&
		a.rssBytes === b.rssBytes
	);
}

export function sameProcessRow(
	prev: ProcessRowProps,
	next: ProcessRowProps,
): boolean {
	const a = prev.proc;
	const b = next.proc;
	return (
		prev.rdnsEnabled === next.rdnsEnabled &&
		prev.rowIndex === next.rowIndex &&
		sameProcessFields(a, b) &&
		sameList(a.remoteIPs, b.remoteIPs) &&
		sameList(a.files, b.files) &&
		sameList(a.domains ?? [], b.domains ?? [])
	);
}

export const ForensicsTickContext = createContext(0);

export function ProcessDetailsRow({
	proc,
	rdnsEnabled,
}: {
	proc: ForensicsProcess;
	rdnsEnabled: boolean;
}) {
	useContext(ForensicsTickContext);
	return (
		<TableRow>
			<TableCell />
			<TableCell colSpan={6} className="h-auto pb-3 align-top">
				<div className="flex flex-col gap-3 bg-[var(--ds-bg-subtle)] rounded-[6px] p-3">
					<ConnectionsBlock proc={proc} rdnsEnabled={rdnsEnabled} />

					<FileChangesBlock files={proc.files} />
				</div>
			</TableCell>
		</TableRow>
	);
}

export const ProcessRow = memo(function ProcessRow({
	proc,
	rdnsEnabled,
	rowIndex,
}: ProcessRowProps) {
	const [expanded, setExpanded] = useState(false);
	const hasDetails =
		proc.remoteIPs.length > 0 || proc.files.length > 0;

	return (
		<>
			<TableRow aria-rowindex={rowIndex}>
				<ExpandToggle
					hasDetails={hasDetails}
					expanded={expanded}
					onToggle={() => setExpanded((o) => !o)}
				/>
				<TableCell className="h-auto py-2 align-top [overflow-wrap:anywhere]">
					<span className="text-[12px] font-medium text-[var(--color-fg-1)]">
						{proc.name}
					</span>
					{proc.cmdLabel !== proc.name && (
						<span className="text-[11px] text-[var(--color-fg-3)] ml-1">
							({proc.cmdLabel})
						</span>
					)}
				</TableCell>
				<TableCell className="h-auto py-2 align-top text-[12px] font-mono text-[var(--color-fg-2)]">
					{String(proc.pid)}
				</TableCell>
				<TableCell className="h-auto py-2 align-top text-[12px] font-mono text-[var(--color-fg-2)]">
					{formatPct(proc.cpuPct)}
				</TableCell>
				<TableCell className="h-auto py-2 align-top text-[12px] font-mono text-[var(--color-fg-2)]">
					{formatBytes(proc.rssBytes)}
				</TableCell>
				<CountCell count={proc.remoteIPs.length} />
				<CountCell count={proc.files.length} />
			</TableRow>

			{expanded && hasDetails && (
				<ProcessDetailsRow proc={proc} rdnsEnabled={rdnsEnabled} />
			)}
		</>
	);
}, sameProcessRow);

export const GROUP_ROWS = 25;
const OVERSCAN_PX = 600;
const ROW_PX_GUESS = 37;
const TABLE_COLUMNS = 7;

interface GroupRange {
	lo: number;
	hi: number;
}
const NO_GROUPS: GroupRange = { lo: 1, hi: 0 };
const ALL_GROUPS: GroupRange = { lo: 0, hi: Number.POSITIVE_INFINITY };
const NO_ROWS: readonly ForensicsProcess[] = [];

function scrollParentOf(el: HTMLElement): Element | null {
	for (let p = el.parentElement; p; p = p.parentElement) {
		const overflowY = getComputedStyle(p).overflowY;
		if (
			(overflowY === "auto" || overflowY === "scroll") &&
			p.scrollHeight > p.clientHeight + 1
		) {
			return p;
		}
	}
	return null;
}

function groupIdOf(el: HTMLElement): number {
	return Number(el.getAttribute("data-group"));
}

function groupRowsOf(el: HTMLElement): number {
	return Number(el.getAttribute("data-rows"));
}

function firstGroupWithRows(elements: ReadonlySet<HTMLElement>): HTMLElement | null {
	for (const el of elements) {
		if (groupRowsOf(el) > 0) return el;
	}
	return null;
}

function adoptRowHeight(el: HTMLElement, rowPx: MutableRefObject<number>): boolean {
	const rows = groupRowsOf(el);
	const height = el.getBoundingClientRect().height;
	if (!(height > 0 && Math.abs(height / rows - rowPx.current) > 1)) return false;
	rowPx.current = height / rows;
	return true;
}

function pinnedGroupOf(elements: ReadonlySet<HTMLElement>): number {
	const focusedEl = document.activeElement;
	if (focusedEl === null || focusedEl === document.body) return -1;
	for (const el of elements) {
		if (el.contains(focusedEl)) return groupIdOf(el);
	}
	return -1;
}

function rangeOfGroups(ids: ReadonlySet<number>): GroupRange {
	if (ids.size === 0) return NO_GROUPS;
	const list = [...ids];
	return { lo: Math.min(...list), hi: Math.max(...list) };
}

interface GroupWindowRefs {
	elements: MutableRefObject<Set<HTMLElement>>;
	observer: MutableRefObject<IntersectionObserver | null>;
	inWindow: MutableRefObject<Set<number>>;
	measured: MutableRefObject<Map<number, number>>;
	rowPx: MutableRefObject<number>;
	rootEl: MutableRefObject<Element | null>;
}

interface GroupWindowSetters {
	setPinned: React.Dispatch<React.SetStateAction<number>>;
	setRange: React.Dispatch<React.SetStateAction<GroupRange>>;
}

function applyGroupEntry(entry: IntersectionObserverEntry, refs: GroupWindowRefs): void {
	const el = entry.target as HTMLElement;
	const group = groupIdOf(el);
	if (entry.isIntersecting) {
		refs.inWindow.current.add(group);
		return;
	}
	refs.inWindow.current.delete(group);
	const rows = groupRowsOf(el);
	const height = el.getBoundingClientRect().height;
	if (rows > 0 && height > 0) {
		refs.measured.current.set(group, height);
		refs.rowPx.current = height / rows;
	}
}

function onGroupEntries(
	entries: IntersectionObserverEntry[],
	refs: GroupWindowRefs,
	set: GroupWindowSetters,
): void {
	for (const entry of entries) applyGroupEntry(entry, refs);
	const pin = pinnedGroupOf(refs.elements.current);
	set.setPinned((prev) => (prev === pin ? prev : pin));
	const next = rangeOfGroups(refs.inWindow.current);
	set.setRange((prev) => (prev.lo === next.lo && prev.hi === next.hi ? prev : next));
}

function startGroupObserver(refs: GroupWindowRefs, set: GroupWindowSetters): () => void {
	const first = refs.elements.current.values().next().value;
	const root = first === undefined ? null : scrollParentOf(first);
	refs.rootEl.current = root;
	const io = new IntersectionObserver((entries) => onGroupEntries(entries, refs, set), {
		root,
		rootMargin: `${String(OVERSCAN_PX)}px 0px`,
	});
	refs.observer.current = io;
	for (const el of refs.elements.current) io.observe(el);
	return () => {
		io.disconnect();
		refs.observer.current = null;
		refs.inWindow.current.clear();
	};
}

function useRowHeightProbe(
	elements: MutableRefObject<Set<HTMLElement>>,
	rowPx: MutableRefObject<number>,
	range: GroupRange,
): void {
	const [, setRevision] = useState(0);
	const rowPxKnown = useRef(false);
	useLayoutEffect(() => {
		if (rowPxKnown.current) return;
		const el = firstGroupWithRows(elements.current);
		if (el === null) return;
		rowPxKnown.current = true;
		if (adoptRowHeight(el, rowPx)) setRevision((r) => r + 1);
	}, [range]);
}

function useRootRevision(
	canObserve: boolean,
	range: GroupRange,
	elements: MutableRefObject<Set<HTMLElement>>,
	rootEl: MutableRefObject<Element | null>,
): number {
	const rootChecked = useRef(false);
	const [rootRevision, setRootRevision] = useState(0);
	useLayoutEffect(() => {
		if (!canObserve || rootChecked.current || range.lo > range.hi) return;
		rootChecked.current = true;
		const first = elements.current.values().next().value;
		if (first === undefined) return;
		if (scrollParentOf(first) !== rootEl.current) setRootRevision((r) => r + 1);
	}, [range]);
	return rootRevision;
}

function useGroupWindow(groupCount: number) {
	const canObserve = typeof IntersectionObserver === "function";
	const [range, setRange] = useState<GroupRange>(
		canObserve ? NO_GROUPS : ALL_GROUPS,
	);
	const elements = useRef(new Set<HTMLElement>());
	const observer = useRef<IntersectionObserver | null>(null);
	const inWindow = useRef(new Set<number>());
	const [pinned, setPinned] = useState(-1);
	const measured = useRef(new Map<number, number>());
	const rowPx = useRef(ROW_PX_GUESS);
	const rootEl = useRef<Element | null>(null);
	useRowHeightProbe(elements, rowPx, range);
	const rootRevision = useRootRevision(canObserve, range, elements, rootEl);

	const groupRef = useCallback((el: HTMLElement | null) => {
		if (el === null) return;
		elements.current.add(el);
		observer.current?.observe(el);
		return () => {
			elements.current.delete(el);
			observer.current?.unobserve(el);
		};
	}, []);

	const refs: GroupWindowRefs = { elements, observer, inWindow, measured, rowPx, rootEl };
	useEffect(() => {
		if (!canObserve || groupCount === 0) return;
		return startGroupObserver(refs, { setPinned, setRange });
	}, [canObserve, groupCount, rootRevision]);

	return { range, pinned, groupRef, measured, rowPx };
}

type GroupProps = {
	index: number;
	rows: readonly ForensicsProcess[];
	spacerPx: number;
	rdnsEnabled: boolean;
	groupRef: (el: HTMLElement | null) => void | (() => void);
};

function sameGroup(prev: GroupProps, next: GroupProps): boolean {
	if (
		prev.index !== next.index ||
		prev.rdnsEnabled !== next.rdnsEnabled ||
		prev.groupRef !== next.groupRef ||
		prev.rows.length !== next.rows.length
	) {
		return false;
	}
	if (next.rows.length === 0) return prev.spacerPx === next.spacerPx;
	return next.rows.every((proc, i) =>
		sameProcessRow(
			{ proc: prev.rows[i] as ForensicsProcess, rdnsEnabled: prev.rdnsEnabled },
			{ proc, rdnsEnabled: next.rdnsEnabled },
		),
	);
}

const ProcessGroup = memo(function ProcessGroup({
	index,
	rows,
	spacerPx,
	rdnsEnabled,
	groupRef,
}: GroupProps) {
	return (
		<tbody ref={groupRef} data-group={index} data-rows={rows.length}>
			{rows.length > 0 ? (
				rows.map((proc, i) => (
					<ProcessRow
						key={`${String(proc.pid)}-${String(proc.startTime)}`}
						proc={proc}
						rdnsEnabled={rdnsEnabled}
						rowIndex={index * GROUP_ROWS + i + 2}
					/>
				))
			) : (
				<tr aria-hidden="true" style={{ height: spacerPx }}>
					<td colSpan={TABLE_COLUMNS} className="p-0" />
				</tr>
			)}
		</tbody>
	);
}, sameGroup);

export function ProcessRows({
	processes,
	rdnsEnabled,
}: {
	processes: readonly ForensicsProcess[];
	rdnsEnabled: boolean;
}) {
	const groupCount = Math.ceil(processes.length / GROUP_ROWS);
	const { range, pinned, groupRef, measured, rowPx } = useGroupWindow(groupCount);
	const groups = [];
	for (let g = 0; g < groupCount; g++) {
		const from = g * GROUP_ROWS;
		const count = Math.min(GROUP_ROWS, processes.length - from);
		const near = (g >= range.lo && g <= range.hi) || g === pinned;
		groups.push(
			<ProcessGroup
				key={g}
				index={g}
				rows={near ? processes.slice(from, from + count) : NO_ROWS}
				spacerPx={measured.current.get(g) ?? Math.round(rowPx.current * count)}
				rdnsEnabled={rdnsEnabled}
				groupRef={groupRef}
			/>,
		);
	}
	return <>{groups}</>;
}

function FileChangeTimeline({
	changes,
}: {
	changes: ForensicsFileChange[];
}) {
	if (changes.length === 0) {
		return (
			<div className="bits-empty-state-surface rounded-sm px-3 py-3">
				<p className="relative text-[12px] text-[var(--color-fg-4)]">
					No file changes recorded in this window.
				</p>
			</div>
		);
	}
	return (
		<div
			className="flex flex-col gap-1.5"
			role="list"
			aria-label="Recent file changes"
		>
			{changes.map((fc, i) => (
				<div
					key={i}
					role="listitem"
					className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5"
				>
					<span
						className="shrink-0 text-[10px] font-medium"
						style={toneTextStyle(CHANGE_COLOR[fc.change] ?? "var(--color-fg-3)")}
					>
						{fc.change}
					</span>
					<span className="text-[11px] font-mono text-[var(--color-fg-1)] break-all">
						{fc.path}
					</span>
					<span className="text-[10px] text-[var(--color-fg-3)]">
						pid {String(fc.pid)}
					</span>
					<span
						className="text-[10px] text-[var(--color-fg-4)]"
						title={absTimeSec(fc.at)}
					>
						{relSec(fc.at)}
					</span>
				</div>
			))}
		</div>
	);
}

function ActivityHeader() {
	return (
		<CardHeader>
			<Eyebrow>Activity</Eyebrow>
			<span className="caption text-[var(--color-fg-3)]">
				Process &amp; connection forensics
			</span>
		</CardHeader>
	);
}

function forensicsNotice(status: ForensicsStatus): string {
	if (status === "loading") return "Loading activity…";
	if (status === "paused") return "STRIKE monitoring paused — resume above to see activity.";
	return "Activity unavailable — STRIKE daemon unreachable";
}

function ForensicsNotice({ status }: { status: ForensicsStatus }) {
	return (
		<Card>
			<ActivityHeader />
			<CardContent>
				<p
					className="text-[12px] text-[var(--color-fg-4)]"
					{...(status === "loading" ? BUSY_MARKER : {})}
				>
					{forensicsNotice(status)}
				</p>
			</CardContent>
		</Card>
	);
}

function hasForensicsData(
	status: ForensicsStatus,
	payload: ForensicsPayload | null,
): payload is ForensicsPayload {
	return status === "ok" && payload !== null;
}

function CorrelationNote({ payload }: { payload: ForensicsPayload }) {
	if (payload.netCorrelationDegraded === true && payload.netCorrelationNote) {
		return (
			<p className="text-[11px] text-[var(--color-fg-3)] leading-snug px-4 pt-3 pb-1 border-l-2 border-[var(--color-fg-4)] ml-4 mt-3">
				{payload.netCorrelationNote}
			</p>
		);
	}
	if (payload.netCorrelationDegraded !== true && (payload.netCandidateConns ?? 0) > 0) {
		return (
			<p className="text-[11px] text-[var(--color-fg-4)] leading-snug px-4 pt-3 pb-1">
				{payload.netResolvedConns ?? 0} of {payload.netCandidateConns} same-user connections mapped to processes this cycle.
			</p>
		);
	}
	return null;
}

function ProcessTable({ processes, rdnsEnabled }: { processes: ForensicsProcess[]; rdnsEnabled: boolean }) {
	if (processes.length === 0) {
		return (
			<div className="bits-empty-state-surface border-0">
				<p className="relative text-[12px] text-[var(--color-fg-4)] px-4 py-3">
					No processes observed in this window.
				</p>
			</div>
		);
	}
	return (
		<Table
			aria-label="Process activity"
			aria-rowcount={processes.length + 1}
			className="table-fixed"
		>
			<TableHeader>
				<TableRow aria-rowindex={1}>
					<TableHead className="w-12" aria-hidden="true" />
					<TableHead>
						Process
					</TableHead>
					<TableHead className="w-16">
						PID
					</TableHead>
					<TableHead className="w-16">
						CPU
					</TableHead>
					<TableHead className="w-20">
						RSS
					</TableHead>
					<TableHead className="w-16">
						Conn
					</TableHead>
					<TableHead className="w-16">
						Files
					</TableHead>
				</TableRow>
			</TableHeader>
			<ProcessRows processes={processes} rdnsEnabled={rdnsEnabled} />
		</Table>
	);
}

function ForensicsData({ payload }: { payload: ForensicsPayload }) {
	const { processes, fileChanges, rdnsEnabled, at } = payload;
	const absTs = absTimeSec(at);

	return (
		<>
			<Card>
				<CardHeader>
					<div className="flex flex-col gap-0.5">
						<Eyebrow>Activity</Eyebrow>
						<span className="caption text-[var(--color-fg-3)]">
							Process &amp; connection forensics
						</span>
					</div>
					<span
						className="caption text-[var(--color-fg-4)] shrink-0"
						title={absTs}
					>
						Updated {relSec(at)}
					</span>
				</CardHeader>
				<CardContent className="overflow-x-auto p-0">
					<CorrelationNote payload={payload} />
					<ProcessTable processes={processes} rdnsEnabled={rdnsEnabled} />
					{!rdnsEnabled && (
						<p className="text-[11px] text-[var(--color-fg-4)] px-4 pb-3">
							Reverse DNS lookup is disabled — showing IPs only.
							Set{" "}
							<span className="font-mono">STRIKE_FORENSICS_RDNS=1</span>{" "}
							to enable domain resolution.
						</p>
					)}
				</CardContent>
			</Card>

			<Card>
				<CardHeader>
					<Eyebrow>
						Recent file changes
					</Eyebrow>
					<span className="caption text-[var(--color-fg-3)]">
						Newest first
					</span>
				</CardHeader>
				<CardContent>
					<FileChangeTimeline changes={fileChanges} />
				</CardContent>
			</Card>
		</>
	);
}

export const ForensicsPanel = memo(function ForensicsPanel({
	forensicsStatus,
	payload,
}: {
	forensicsStatus: ForensicsStatus;
	payload: ForensicsPayload | null;
}) {
	const [tick, setTick] = useState(0);
	useEffect(() => {
		if (forensicsStatus !== "ok") return;
		const t = setInterval(() => {
			if (!isRouteSwitching()) setTick((n) => n + 1);
		}, 5_000);
		return () => clearInterval(t);
	}, [forensicsStatus]);

	if (!hasForensicsData(forensicsStatus, payload)) {
		return <ForensicsNotice status={forensicsStatus} />;
	}

	return (
		<ForensicsTickContext.Provider value={tick}>
			<ForensicsData payload={payload} />
		</ForensicsTickContext.Provider>
	);
});

type SecurityMapStatus = "loading" | "ok" | "unavailable" | "paused";

const SECURITY_MAP_STATUS_COLOR: Record<StrikeCheckStatus, string> = {
	clear: "var(--color-decision-allow)",
	flagged: "var(--color-decision-block)",
	unavailable: "var(--color-fg-4)",
};

const SECURITY_MAP_BAND_COLOR: Record<StrikeRiskBand, string> = {
	safe: "var(--color-decision-allow)",
	suspicious: "var(--color-decision-ask)",
	compromised: "var(--color-decision-block)",
};

function StrikeStatusList({
	band,
	checks,
	observerActivity,
}: {
	band: StrikeRiskBand;
	checks: readonly StrikeCheck[];
	observerActivity: ReadonlyMap<
		StrikeObserver,
		{ phase: "start" | "end"; count?: number }
	>;
}) {
	return (
		<div className="flex flex-col gap-2" aria-label="STRIKE status (text)">
			<div className="flex items-center gap-2 text-[11px]">
				<span className="font-medium text-[var(--color-fg-2)]">Verdict</span>
				<span
					className="font-mono"
					style={toneTextStyle(SECURITY_MAP_BAND_COLOR[band])}
				>
					{band}
				</span>
			</div>
			<ul className="flex flex-col gap-0.5" aria-label="Observers">
				{STRIKE_OBSERVERS.map((o) => {
					const activity = observerActivity.get(o);
					return (
						<li
							key={o}
							className="flex items-center justify-between text-[11px] text-[var(--color-fg-3)]"
						>
							<span>{STRIKE_OBSERVER_LABELS[o]}</span>
							<span className="text-[var(--color-fg-4)]">
								{activity?.phase === "start"
									? "scanning…"
									: activity && typeof activity.count === "number"
										? `idle · last pass ${String(activity.count)}`
										: "idle"}
							</span>
						</li>
					);
				})}
			</ul>
			<ul className="flex flex-col gap-0.5" aria-label="Checks">
				{checks.length === 0 ? (
					<li className="text-[11px] text-[var(--color-fg-4)]">
						No checks reported yet.
					</li>
				) : (
					checks.map((c) => (
						<li
							key={c.key}
							className="flex items-center justify-between text-[11px]"
						>
							<span className="text-[var(--color-fg-2)]">{c.label}</span>
							<span style={toneTextStyle(SECURITY_MAP_STATUS_COLOR[c.status])}>
								{c.status}
							</span>
						</li>
					))
				)}
			</ul>
		</div>
	);
}

function StrikeActivityCard({ children, caption }: { children: React.ReactNode; caption?: string }) {
	return (
		<Card>
			<CardHeader>
				<Eyebrow>
					STRIKE activity
				</Eyebrow>
				{caption !== undefined && (
					<span className="caption text-[var(--color-fg-3)]">{caption}</span>
				)}
			</CardHeader>
			<CardContent className={caption === undefined ? undefined : "flex flex-col gap-3"}>
				{children}
			</CardContent>
		</Card>
	);
}

function livingNotice(mapStatus: SecurityMapStatus): string {
	if (mapStatus === "loading") return "Loading STRIKE activity…";
	if (mapStatus === "paused") return "STRIKE monitoring paused — resume above to see live activity.";
	return "STRIKE activity unavailable — daemon unreachable.";
}

type ObserverActivity = ReadonlyMap<
	StrikeObserver,
	{ phase: "start" | "end"; count?: number }
>;

type LivingSelection = {
	node: LivingNode;
	burst: EvalBurst | null;
} | null;

interface LivingBodyProps {
	band: StrikeRiskBand;
	checks: readonly StrikeCheck[];
	bursts: readonly EvalBurst[];
	trees: readonly LivingTreeSpec[];
	observerActivity: ObserverActivity;
	strikeEnabled: boolean;
	reducedMotion: boolean;
	selection: LivingSelection;
	onSelect: (node: LivingNode | null, latestBurst: EvalBurst | null) => void;
}

function LivingBody({ band, checks, bursts, trees, observerActivity, strikeEnabled, reducedMotion, selection, onSelect }: LivingBodyProps) {
	return (
		<>
			<div
				className="relative rounded-[var(--ss-radius-md)] border border-[var(--ds-border-subtle)] overflow-hidden"
				style={{ minHeight: 360 }}
			>
				<LivingGraphCanvas
					bursts={bursts}
					trees={trees}
					selectedNodeId={selection?.node.id ?? null}
					onSelect={onSelect}
					paused={!strikeEnabled}
					reducedMotion={reducedMotion}
					defaultMode="layered"
					minHeightPx={360}
				/>
			</div>
			{selection && (
				<p className="text-[11px] text-[var(--color-fg-3)]">
					Selected: {selection.node.label}
				</p>
			)}
			<StrikeStatusList
				band={band}
				checks={checks}
				observerActivity={observerActivity}
			/>
		</>
	);
}

export function StrikeLivingPanel({
	mapStatus,
	band,
	checks,
	bursts,
	trees,
	observerActivity,
	strikeEnabled,
	reducedMotion,
}: {
	mapStatus: SecurityMapStatus;
	band: StrikeRiskBand | null;
	checks: readonly StrikeCheck[];
	bursts: readonly EvalBurst[];
	trees: readonly LivingTreeSpec[];
	observerActivity: ObserverActivity;
	strikeEnabled: boolean;
	reducedMotion: boolean;
}) {
	const [selection, setSelection] = useState<LivingSelection>(null);
	const handleSelect = useCallback(
		(node: LivingNode | null, latestBurst: EvalBurst | null) => {
			setSelection(node ? { node, burst: latestBurst } : null);
		},
		[],
	);

	if (
		mapStatus === "loading" ||
		mapStatus === "unavailable" ||
		mapStatus === "paused" ||
		band === null
	) {
		return (
			<StrikeActivityCard>
				<p
					className="text-[12px] text-[var(--color-fg-4)]"
					{...(mapStatus === "loading" ? BUSY_MARKER : {})}
				>
					{livingNotice(mapStatus)}
				</p>
			</StrikeActivityCard>
		);
	}

	return (
		<StrikeActivityCard
			caption={`Live — ${String(bursts.length)} event${bursts.length === 1 ? "" : "s"}`}
		>
			<LivingBody
				band={band}
				checks={checks}
				bursts={bursts}
				trees={trees}
				observerActivity={observerActivity}
				strikeEnabled={strikeEnabled}
				reducedMotion={reducedMotion}
				selection={selection}
				onSelect={handleSelect}
			/>
		</StrikeActivityCard>
	);
}

type FeedStatusPayload = FeedStatusBody;

type FeedStatusState = "loading" | "ok" | "offline" | "paused";

function feedStateOfBody(body: FeedStatusPayload | null): FeedStatusState {
	return body === null ? "offline" : "ok";
}

function FeedCard({ children, style, className }: { children: React.ReactNode; style?: React.CSSProperties | undefined; className?: string }) {
	return (
		<Card>
			<CardHeader>
				<Eyebrow>
					Threat feed
				</Eyebrow>
			</CardHeader>
			<CardContent className={className} style={style}>
				{children}
			</CardContent>
		</Card>
	);
}

function FeedNote({ children, busy }: { children: React.ReactNode; busy?: boolean }) {
	return (
		<p
			className="text-[12px] text-[var(--color-fg-4)]"
			{...(busy === true ? BUSY_MARKER : {})}
		>
			{children}
		</p>
	);
}

function FeedCounts({ payload }: { payload: FeedStatusPayload }) {
	return (
		<>
			<div className="grid grid-cols-2 gap-x-4 gap-y-1 text-[11px] text-[var(--color-fg-3)]">
				<span>Feed present</span>
				<span>{payload.feed.present ? "yes" : "no"}</span>
				{payload.feed.version && (
					<>
						<span>Version</span>
						<span className="font-mono">{payload.feed.version}</span>
					</>
				)}
				<span>Checks run</span>
				<span>{payload.counts.checksRun.toLocaleString()}</span>
				<span>Scans</span>
				<span>{payload.counts.scans.toLocaleString()}</span>
				<span>Verdict changes</span>
				<span>{payload.counts.verdictChanges.toLocaleString()}</span>
			</div>
			<p className="text-[10px] text-[var(--color-fg-4)]">
				Counts are since the monitor started, not a lifetime total.
			</p>
		</>
	);
}

function feedNotice(feedState: FeedStatusState, payload: FeedStatusPayload | null): string | null {
	if (payload !== null) return null;
	if (feedState === "paused") return "STRIKE monitoring paused.";
	if (feedState === "loading") return "Loading feed status…";
	if (feedState === "offline") return "Feed status unavailable — STRIKE daemon unreachable.";
	return null;
}

export function FeedStatusPanel({
	feedState,
	payload,
}: {
	feedState: FeedStatusState;
	payload: FeedStatusPayload | null;
}) {
	const notice = feedNotice(feedState, payload);
	if (notice !== null) {
		return (
			<FeedCard>
				<FeedNote busy={feedState === "loading"}>{notice}</FeedNote>
			</FeedCard>
		);
	}

	if (payload === null) return null;

	return (
		<FeedCard
			className="flex flex-col gap-2"
			style={feedState === "offline" ? { opacity: 0.55 } : undefined}
		>
			{feedState === "offline" && (
				<p className="text-[11px] text-[var(--color-fg-3)] border-l-2 border-[var(--color-fg-4)] pl-2">
					Offline — showing the last known feed status.
				</p>
			)}
			{payload.feed.stale && (
				<p className="text-[11px] text-[var(--color-fg-3)]">
					STRIKE is still monitoring locally.
				</p>
			)}
			<FeedCounts payload={payload} />
		</FeedCard>
	);
}

const STATE_BADGE: Record<
	LayerState,
	"success" | "warning" | "error" | "gray" | "outline"
> = {
	pass: "success",
	warn: "warning",
	fail: "error",
	unknown: "gray",
	by_design: "outline",
};

const STATE_RING_COLOR: Record<CheckState, string> = {
	pass: DECISION_COLOR.allow,
	warn: DECISION_COLOR.ask,
	fail: DECISION_COLOR.block,
	unknown: DECISION_COLOR.shadow,
};

function StateBadge({ state }: { state: LayerState }) {
	return (
		<Badge variant={STATE_BADGE[state]}>
			<span aria-hidden="true">{STATE_ICON[state]}</span>
			{STATE_LABEL[state]}
		</Badge>
	);
}

function EvidenceLines({ lines }: { lines: readonly string[] }) {
	if (lines.length === 0) return null;
	return (
		<ul className="m-0 flex list-none flex-col gap-0.5 p-0">
			{lines.map((line) => (
				<li key={line} className="text-[11px] text-[var(--color-fg-3)]">
					{line}
				</li>
			))}
		</ul>
	);
}

function ScorecardRing({ model }: { model: PostureModel }) {
	const { ring, counts } = model;
	return (
		<div className="flex flex-wrap items-center gap-4">
			<svg
				role="img"
				aria-label={ring.aria}
				viewBox="0 0 100 100"
				width={96}
				height={96}
				className="shrink-0"
			>
				<circle
					cx={50}
					cy={50}
					r={ring.radius}
					fill="none"
					stroke="var(--ds-border-subtle)"
					strokeWidth={10}
				/>
				{ring.segments.map((seg) => (
					<circle
						key={seg.state}
						cx={50}
						cy={50}
						r={ring.radius}
						fill="none"
						stroke={STATE_RING_COLOR[seg.state]}
						strokeWidth={10}
						strokeDasharray={`${String(seg.length)} ${String(ring.circumference - seg.length)}`}
						strokeDashoffset={seg.offset}
						transform="rotate(-90 50 50)"
					/>
				))}
				<text
					x={50}
					y={50}
					textAnchor="middle"
					dominantBaseline="central"
					fontSize={20}
					fill="var(--ds-text-primary)"
				>
					{String(ring.total)}
				</text>
			</svg>
			<ul className="m-0 flex list-none flex-col gap-1 p-0" aria-label="Check counts">
				{CHECK_STATES.map((s) => (
					<li key={s} className="flex items-center gap-2 text-[12px]">
						<StateBadge state={s} />
						<span className="font-mono text-[var(--color-fg-1)]">
							{String(counts[s])}
						</span>
					</li>
				))}
			</ul>
		</div>
	);
}

function RiskSparkline({ timeline }: { timeline: Timeline }) {
	return (
		<div className="flex flex-col gap-1">
			{timeline.empty ? null : (
				<svg
					role="img"
					aria-label={timeline.aria}
					viewBox={`0 0 ${String(timeline.width)} ${String(timeline.height)}`}
					width="100%"
					height={timeline.height}
					preserveAspectRatio="none"
				>
					{timeline.marks.map((m) => (
						<line
							key={m.label}
							x1={0}
							x2={timeline.width}
							y1={m.y}
							y2={m.y}
							stroke="var(--ds-border-subtle)"
							strokeDasharray="3,3"
						/>
					))}
					<polyline
						points={timeline.points}
						fill="none"
						stroke="var(--ds-text-primary)"
						strokeWidth={1.5}
						strokeLinejoin="round"
						strokeLinecap="round"
					/>
					{timeline.last && (
						<circle cx={timeline.last.x} cy={timeline.last.y} r={3} fill="var(--ds-text-primary)" />
					)}
				</svg>
			)}
			<p className="m-0 text-[11px] text-[var(--color-fg-3)]">
				Risk timeline: {timeline.summary}
			</p>
		</div>
	);
}

function CheckRow({ check }: { check: Check }) {
	return (
		<div className="flex flex-col gap-1">
			<div className="flex flex-wrap items-center gap-2">
				<StateBadge state={check.state} />
				<span className="text-[12px] font-medium text-[var(--color-fg-1)]">
					{check.title}
				</span>
			</div>
			<p className="m-0 text-[12px] text-[var(--color-fg-2)]">{check.reason}</p>
			<EvidenceLines lines={check.evidence} />
		</div>
	);
}

function PropertyRow({ property }: { property: Property }) {
	return (
		<div className="flex flex-col gap-1">
			<div className="flex flex-wrap items-center gap-2">
				<StateBadge state="by_design" />
				<span className="text-[12px] font-medium text-[var(--color-fg-1)]">
					{property.title}
				</span>
			</div>
			<p className="m-0 text-[12px] text-[var(--color-fg-2)]">{property.text}</p>
			<EvidenceLines lines={property.evidence} />
		</div>
	);
}

function LayerBlock({
	layer,
	timeline,
}: {
	layer: Layer;
	timeline: Timeline;
}) {
	return (
		<section
			aria-label={`${layer.title}: ${STATE_LABEL[layer.state]}`}
			className="flex flex-col gap-2 rounded-[var(--ss-radius-md)] border border-[var(--ds-border-subtle)] p-3"
		>
			<div className="flex flex-wrap items-center justify-between gap-2">
				<Eyebrow as="h3">{layer.title}</Eyebrow>
				<StateBadge state={layer.state} />
			</div>
			{layer.checks.map((c) => (
				<CheckRow key={c.key} check={c} />
			))}
			{layer.key === "runtime" && <RiskSparkline timeline={timeline} />}
			{layer.properties.map((p) => (
				<PropertyRow key={p.key} property={p} />
			))}
		</section>
	);
}

function HostMatrix({ model }: { model: PostureModel }) {
	return (
		<div className="flex flex-col gap-2">
			<Eyebrow as="h3">Agent hosts</Eyebrow>
			{model.hostsNote !== null && (
				<p className="m-0 text-[11px] text-[var(--color-fg-3)]">
					{model.hostsNote}
				</p>
			)}
			{model.hosts.length > 0 && (
				<Table aria-label="Agent host hook wiring">
					<TableHeader>
						<TableRow>
							<TableHead>Agent host</TableHead>
							<TableHead>Hook wiring</TableHead>
						</TableRow>
					</TableHeader>
					<TableBody>
						{model.hosts.map((h) => (
							<TableRow key={h.id}>
								<TableCell className="h-auto py-2 text-[12px] text-[var(--color-fg-1)]">
									{h.label}
								</TableCell>
								<TableCell className="h-auto py-2">
									<Badge
										variant={
											h.hook === "wired"
												? "success"
												: h.hook === "not_wired"
													? "warning"
													: "gray"
										}
									>
										{HOOK_LABEL[h.hook]}
									</Badge>
								</TableCell>
							</TableRow>
						))}
					</TableBody>
				</Table>
			)}
		</div>
	);
}

function DefenseStackSection({ model }: { model: PostureModel }) {
	return (
		<Card as="section" aria-label="Defense stack">
			<CardHeader>
				<div className="flex flex-col gap-0.5">
					<Eyebrow>Defense stack</Eyebrow>
					<span className="text-[13px] font-medium text-[var(--color-fg-1)]">
						{sectionTitle(model.headline.state)}
					</span>
				</div>
				<StateBadge state={model.headline.state} />
			</CardHeader>
			<CardContent className="flex flex-col gap-3">
				<p className="m-0 text-[12px] text-[var(--color-fg-2)]">
					{model.headline.text}
				</p>
				<ScorecardRing model={model} />
				{model.layers.map((layer) => (
					<LayerBlock key={layer.key} layer={layer} timeline={model.timeline} />
				))}
				<HostMatrix model={model} />
			</CardContent>
		</Card>
	);
}

interface PostureFetches {
	posture: Fetched<PosturePayload>;
	health: Fetched<GovHealth>;
	setup: Fetched<GovSetup>;
}

const PENDING_FETCHES: PostureFetches = {
	posture: { status: "pending" },
	health: { status: "pending" },
	setup: { status: "pending" },
};

const PAUSED_FETCHES: PostureFetches = {
	posture: { status: "paused" },
	health: { status: "paused" },
	setup: { status: "paused" },
};

async function getFetched<T>(
	url: string,
	parse: (raw: unknown) => Fetched<T>,
	signal: AbortSignal,
): Promise<Fetched<T>> {
	try {
		const res = await fetchKicked(url, signal);
		const kind = classifyHttp(res.status, res.ok);
		if (kind !== null) return { status: kind };
		try {
			return parse(await res.json());
		} catch {
			return { status: "invalid" };
		}
	} catch {
		return { status: "error" };
	}
}

function combineStrikeStatus(
	enabled: boolean,
	feedStatus: SecurityMapStatus,
	mapStatus: SecurityMapStatus,
): SecurityMapStatus {
	if (!enabled) return "paused";
	return feedStatus !== "loading" ? feedStatus : mapStatus;
}

async function fetchPostureFetches(
	signal: AbortSignal,
): Promise<PostureFetches> {
	const [posture, health, setup] = await Promise.all([
		getFetched(`${STRIKE_BASE}/api/posture`, parsePosture, signal),
		getFetched("/api/health", parseHealth, signal),
		getFetched("/api/json/setup-status", parseSetup, signal),
	]);
	return { posture, health, setup };
}

function startPosturePoll(
	setFetches: (next: PostureFetches) => void,
	commit: (apply: () => void) => void,
): () => void {
	const controller = new AbortController();
	let timer: ReturnType<typeof setInterval> | null = null;
	const stop = () => {
		if (timer !== null) clearInterval(timer);
		timer = null;
	};
	const run = async () => {
		const next = await fetchPostureFetches(controller.signal);
		if (controller.signal.aborted) return;
		commit(() => {
			if (controller.signal.aborted) return;
			setFetches(next);
		});
	};
	void run();
	timer = setInterval(() => void run(), POLL_MS);
	return () => {
		controller.abort();
		stop();
	};
}

function feedLikeOf(payload: FeedStatusPayload | null) {
	return payload ? { ...payload.feed } : null;
}

interface PostureModelSources {
	hold: HoldCommit;
	strikeEnabled: boolean;
	status: SecurityMapStatus;
	band: StrikeRiskBand | null;
	checks: readonly StrikeCheck[];
	feedState: FeedStatusState;
	feedPayload: FeedStatusPayload | null;
}

function usePostureModel(src: PostureModelSources): PostureModel {
	const { hold, strikeEnabled, status, band, checks, feedState, feedPayload } =
		src;
	const plan = posturePollPlan(strikeEnabled, status);
	const [postureFetches, setPostureFetches] =
		useState<PostureFetches>(PENDING_FETCHES);

	useEffect(() => {
		if (plan === "paused") {
			setPostureFetches(PAUSED_FETCHES);
			return;
		}
		if (plan === "idle") {
			setPostureFetches(PENDING_FETCHES);
			return;
		}
		return startPosturePoll(setPostureFetches, (apply) =>
			hold("posture", apply),
		);
	}, [plan, hold]);

	return useMemo(
		() =>
			buildPosture({
				now: Date.now(),
				verdict: verdictFetched(status, band, checks),
				feed: feedFetched(feedState, feedLikeOf(feedPayload)),
				posture: postureFetches.posture,
				health: postureFetches.health,
				setup: postureFetches.setup,
			}),
		[status, band, checks, feedState, feedPayload, postureFetches],
	);
}

interface SecurityMapSeed {
	status: SecurityMapStatus;
	band: StrikeRiskBand | null;
	checks: StrikeCheck[];
	leftMs: number;
}

const NO_MAP_SEED: SecurityMapSeed = { status: "loading", band: null, checks: [], leftMs: 0 };

function seedSecurityMap(strikeEnabled: boolean): SecurityMapSeed {
	const kept = strikeEnabled ? peekStrikeVerdictLife() : null;
	if (kept !== null && kept.body !== null && typeof kept.body === "object") {
		const { band, checks } = kept.body as { band?: unknown; checks?: unknown };
		if (band === "safe" || band === "suspicious" || band === "compromised") {
			return {
				status: "ok",
				band,
				checks: Array.isArray(checks) ? (checks as StrikeCheck[]) : [],
				leftMs: kept.leftMs,
			};
		}
	}
	return NO_MAP_SEED;
}

const INITIAL_FEED: UseStrikeFeedResult = {
	status: "loading",
	band: null,
	checks: [],
	events: [],
	bursts: [],
	trees: [],
};

export function StrikeFeedSource({
	enabled,
	onFeed,
}: {
	enabled: boolean;
	onFeed: (feed: UseStrikeFeedResult) => void;
}): null {
	const { status, band, checks, events, bursts, trees } = useStrikeFeed(enabled);
	useEffect(() => {
		onFeed({ status, band, checks, events, bursts, trees });
	}, [status, band, checks, events, bursts, trees, onFeed]);
	return null;
}

type IntervalRef = MutableRefObject<ReturnType<typeof setInterval> | null>;

function clearIntervalRef(ref: IntervalRef): void {
	if (ref.current !== null) {
		clearInterval(ref.current);
		ref.current = null;
	}
}

function abortRef(ref: MutableRefObject<AbortController | null>): void {
	if (ref.current !== null) {
		ref.current.abort();
		ref.current = null;
	}
}

function useObserverActivity(events: ReturnType<typeof useStrikeFeed>["events"]): ObserverActivity {
	return useMemo(() => {
		const map = new Map<StrikeObserver, { phase: "start" | "end"; count?: number }>();
		for (const ev of events) {
			if (ev.kind === "scan" && ev.observer && ev.phase) {
				map.set(
					ev.observer,
					typeof ev.count === "number"
						? { phase: ev.phase, count: ev.count }
						: { phase: ev.phase },
				);
			}
		}
		return map;
	}, [events]);
}

type ForensicsRead =
	| { kind: "failed" }
	| { kind: "ok"; payload: ForensicsPayload };

async function readForensics(res: Response, isLive: () => boolean): Promise<ForensicsRead | null> {
	if (!res.ok) return { kind: "failed" };
	const raw = (await res.json()) as RawForensicsPayload;
	if (!isLive()) return null;
	return { kind: "ok", payload: normalizeForensicsPayload(raw) };
}

interface ForensicsSinks {
	setStatus: (s: ForensicsStatus) => void;
	setPayload: (p: ForensicsPayload | null) => void;
	commit: (apply: () => void) => void;
}

function applyForensicsRead(out: ForensicsRead, s: ForensicsSinks): void {
	if (out.kind === "failed") {
		s.setStatus("unavailable");
		s.setPayload(null);
	} else {
		s.setStatus("ok");
		s.setPayload(out.payload);
	}
}

async function pollForensicsOnce(
	controller: AbortController,
	isLive: () => boolean,
	s: ForensicsSinks,
): Promise<void> {
	try {
		const res = await fetchKicked(`${STRIKE_BASE}/api/forensics`, controller.signal);
		if (!isLive()) return;
		const out = await readForensics(res, isLive);
		if (out !== null) s.commit(() => applyForensicsRead(out, s));
	} catch {
		if (controller.signal.aborted) return;
		if (!isLive()) return;
		s.commit(() => applyForensicsRead({ kind: "failed" }, s));
	}
}

function useForensicsPoll(strikeEnabled: boolean, hold: HoldCommit) {
	const [forensicsStatus, setForensicsStatus] =
		useState<ForensicsStatus>("loading");
	const [payload, setPayload] = useState<ForensicsPayload | null>(null);
	const pollRef: IntervalRef = useRef<ReturnType<typeof setInterval> | null>(null);
	const forensicsEnabledRef = useRef(false);
	const forensicsAbortRef = useRef<AbortController | null>(null);

	const pollForensics = useCallback(async () => {
		const controller = new AbortController();
		forensicsAbortRef.current = controller;
		await pollForensicsOnce(controller, () => forensicsEnabledRef.current, {
			setStatus: setForensicsStatus,
			setPayload,
			commit: (apply) =>
				hold("forensics", () => {
					if (forensicsEnabledRef.current) apply();
				}),
		});
	}, [hold]);

	useEffect(() => {
		forensicsEnabledRef.current = strikeEnabled;
		if (!strikeEnabled) {
			clearIntervalRef(pollRef);
			abortRef(forensicsAbortRef);
			setForensicsStatus("paused");
			setPayload(null);
			return;
		}
		void pollForensics();
		pollRef.current = setInterval(() => void pollForensics(), POLL_MS);
		return () => {
			forensicsEnabledRef.current = false;
			clearIntervalRef(pollRef);
			abortRef(forensicsAbortRef);
		};
	}, [pollForensics, strikeEnabled]);

	return { forensicsStatus, payload };
}

type VerdictBody = { band: StrikeRiskBand; checks?: StrikeCheck[] };

interface MapSinks {
	setStatus: (s: SecurityMapStatus) => void;
	setBand: (b: StrikeRiskBand | null) => void;
	setChecks: (c: StrikeCheck[]) => void;
	commit: (apply: () => void) => void;
}

async function pollVerdictOnce(isLive: () => boolean, s: MapSinks): Promise<void> {
	try {
		const res = await fetchStrikeVerdict();
		if (!isLive()) return;
		if (!res.ok) {
			s.commit(() => s.setStatus("unavailable"));
			return;
		}
		const body = (await res.json()) as VerdictBody;
		if (!isLive()) return;
		s.commit(() => {
			s.setBand(body.band);
			s.setChecks(body.checks ?? []);
			s.setStatus("ok");
		});
	} catch {
		s.commit(() => s.setStatus("unavailable"));
	}
}

function useMapSeedExpiry(
	leftMs: number,
	seeded: MutableRefObject<boolean>,
	reset: () => void,
): void {
	useEffect(() => {
		if (leftMs <= 0) return;
		return after(leftMs, () => {
			if (!seeded.current) return;
			seeded.current = false;
			reset();
		});
	}, [leftMs]);
}

function useSecurityMapFallback(
	strikeEnabled: boolean,
	feedStatus: string,
	hold: HoldCommit,
) {
	const [mapSeed] = useState(() => seedSecurityMap(strikeEnabled));
	const [mapStatus, setMapStatus] = useState<SecurityMapStatus>(mapSeed.status);
	const [mapBand, setMapBand] = useState<StrikeRiskBand | null>(mapSeed.band);
	const [mapChecks, setMapChecks] = useState<StrikeCheck[]>(mapSeed.checks);
	const mapSeeded = useRef(mapSeed.leftMs > 0);
	useMapSeedExpiry(mapSeed.leftMs, mapSeeded, () => {
		setMapStatus("loading");
		setMapBand(null);
		setMapChecks([]);
	});
	const mapPollRef: IntervalRef = useRef<ReturnType<typeof setInterval> | null>(null);
	const mapEnabledRef = useRef(false);

	const pollSecurityMap = useCallback(
		() =>
			pollVerdictOnce(() => mapEnabledRef.current, {
				setStatus: setMapStatus,
				setBand: setMapBand,
				setChecks: setMapChecks,
				commit: (apply) =>
					hold("map", () => {
						if (!mapEnabledRef.current) return;
						mapSeeded.current = false;
						apply();
					}),
			}),
		[hold],
	);

	const fallbackActive = strikeEnabled && feedStatus !== "ok";
	useEffect(() => {
		mapEnabledRef.current = fallbackActive;
		if (!fallbackActive) {
			clearIntervalRef(mapPollRef);
			if (!strikeEnabled) setMapStatus("paused");
			return;
		}
		void pollSecurityMap();
		mapPollRef.current = setInterval(
			() => void pollSecurityMap(),
			SECURITY_MAP_POLL_MS,
		);
		return () => {
			mapEnabledRef.current = false;
			if (mapPollRef.current !== null) clearInterval(mapPollRef.current);
		};
	}, [pollSecurityMap, strikeEnabled, fallbackActive]);

	return { mapStatus, mapBand, mapChecks };
}

interface FeedSinks {
	setState: (s: FeedStatusState) => void;
	setPayload: (p: FeedStatusPayload | null) => void;
	commit: (apply: () => void) => void;
}

async function pollFeedOnce(isLive: () => boolean, s: FeedSinks): Promise<void> {
	try {
		const res = await fetchKicked(`${STRIKE_BASE}/api/feedstatus`);
		if (!isLive()) return;
		if (!res.ok) {
			s.commit(() => s.setState("offline"));
			return;
		}
		const body = parseFeedStatus(await res.json());
		if (!isLive()) return;
		s.commit(() => {
			s.setPayload(body);
			s.setState(feedStateOfBody(body));
		});
	} catch {
		s.commit(() => s.setState("offline"));
	}
}

function useFeedStatusPoll(strikeEnabled: boolean, hold: HoldCommit) {
	const [feedState, setFeedState] = useState<FeedStatusState>("loading");
	const [feedPayload, setFeedPayload] = useState<FeedStatusPayload | null>(
		null,
	);
	const feedPollRef: IntervalRef = useRef<ReturnType<typeof setInterval> | null>(null);
	const feedEnabledRef = useRef(false);

	const pollFeedStatus = useCallback(
		() =>
			pollFeedOnce(() => feedEnabledRef.current, {
				setState: setFeedState,
				setPayload: setFeedPayload,
				commit: (apply) =>
					hold("feed", () => {
						if (feedEnabledRef.current) apply();
					}),
			}),
		[hold],
	);

	useEffect(() => {
		feedEnabledRef.current = strikeEnabled;
		if (!strikeEnabled) {
			clearIntervalRef(feedPollRef);
			setFeedState("paused");
			return;
		}
		void pollFeedStatus();
		feedPollRef.current = setInterval(() => void pollFeedStatus(), POLL_MS);
		return () => {
			feedEnabledRef.current = false;
			if (feedPollRef.current !== null) clearInterval(feedPollRef.current);
		};
	}, [pollFeedStatus, strikeEnabled]);

	return { feedState, feedPayload };
}

function MonitoringSwitchCard({ strikeEnabled, onToggle }: { strikeEnabled: boolean; onToggle: () => void }) {
	return (
		<Card>
			<CardContent className="flex items-center justify-between gap-3 py-3">
				<div className="flex flex-col gap-0.5">
					<span className="text-[12px] font-medium text-[var(--color-fg-1)]">
						STRIKE monitoring
					</span>
					<span className="text-[11px] text-[var(--color-fg-4)]">
						{strikeEnabled
							? "Polling verdict + activity every 30s."
							: "Paused — no polling, no live containment actions."}
					</span>
				</div>
				<span className="inline-block shrink-0">
					<ClickSpark sparkColor="var(--color-brand)">
						<Button
							variant="secondary"
							size="sm"
							onClick={onToggle}
							aria-pressed={strikeEnabled}
						>
							{strikeEnabled ? "Pause" : "Resume"}
						</Button>
					</ClickSpark>
				</span>
			</CardContent>
		</Card>
	);
}

export function StrikePage() {
	const { features, setFeature } = useBuiltinFeatures();
	const strikeEnabled = features[STRIKE_FEATURE_ID] ?? true;

	const hold = useHeldCommits(isRouteSwitching);
	const [strikeFeed, setStrikeFeed] =
		useState<UseStrikeFeedResult>(INITIAL_FEED);
	const onFeed = useCallback(
		(next: UseStrikeFeedResult) => hold("sse", () => setStrikeFeed(next)),
		[hold],
	);
	const observerActivity = useObserverActivity(strikeFeed.events);

	const forensics = useForensicsPoll(strikeEnabled, hold);

	const { mapStatus, mapBand, mapChecks } = useSecurityMapFallback(
		strikeEnabled,
		strikeFeed.status,
		hold,
	);

	const { feedState, feedPayload } = useFeedStatusPoll(strikeEnabled, hold);

	const usingMapFallback = strikeFeed.status === "loading" && mapStatus === "ok";
	const combinedStrikeStatus = combineStrikeStatus(
		strikeEnabled,
		strikeFeed.status,
		mapStatus,
	);
	const combinedBand = usingMapFallback ? mapBand : strikeFeed.band;
	const combinedChecks = usingMapFallback ? mapChecks : strikeFeed.checks;

	const postureModel = usePostureModel({
		hold,
		strikeEnabled,
		status: combinedStrikeStatus,
		band: combinedBand,
		checks: combinedChecks,
		feedState,
		feedPayload,
	});

	return (
		<div className="flex flex-col gap-4 p-4 max-w-2xl">
			<StrikeFeedSource enabled={strikeEnabled} onFeed={onFeed} />
			<MonitoringSwitchCard
				strikeEnabled={strikeEnabled}
				onToggle={() => setFeature(STRIKE_FEATURE_ID, !strikeEnabled)}
			/>
			<StrikeVerdictCard />
			<DefenseStackSection model={postureModel} />
			<StrikeLivingPanel
				mapStatus={combinedStrikeStatus}
				band={combinedBand}
				checks={combinedChecks}
				bursts={strikeFeed.bursts}
				trees={strikeFeed.trees}
				observerActivity={observerActivity}
				strikeEnabled={strikeEnabled}
				reducedMotion={shouldReduceMotion()}
			/>
			<FeedStatusPanel
				feedState={feedState}
				payload={feedPayload}
			/>
			<ForensicsPanel
				forensicsStatus={forensics.forensicsStatus}
				payload={forensics.payload}
			/>
		</div>
	);
}
