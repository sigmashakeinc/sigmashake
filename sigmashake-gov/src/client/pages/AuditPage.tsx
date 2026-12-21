import type { ChangeEvent, Dispatch, MutableRefObject, SetStateAction } from "react";
import { memo, useEffect, useMemo, useRef, useState } from "react";
import { AuditConfigPanel } from "../components/audit/AuditConfigPanel";
import { AuditSinksPanel } from "../components/audit/AuditSinksPanel";
import { CountUp, Noise } from "../components/bits";
import { Alert } from "../components/ui/alert";
import { Button, IconButton } from "../components/ui/button";
import { EmptyState } from "../components/ui/empty-state";
import { Input, Select } from "../components/ui/field";
import { Feed, FeedMessage, decisionAvatar } from "../components/shell/FeedMessage";
import { ThreadPortal } from "../components/shell/ThreadPanel";
import { LogEntryDetail, type LogEntryData } from "../components/ui/log-entry";
import { SectionHeader } from "../components/ui/section-header";
import { Badge } from "../components/ui/badge";
import { useLiveRefetch } from "../hooks/useLiveRefetch";
import { explainToolCall, friendlyClient, isInternalTool } from "../lib/tool-explainer";
import { extractCommand, relativeTime } from "../lib/utils";
import { useActiveProject } from "../hooks/useActiveProject";
import { useProgressiveCount } from "../lib/progressive-count";
import { isRouteSwitching } from "../lib/route-nav";
import {
	auditQueryString,
	clientOptionLabel,
	decisionOptionLabel,
	DECISIONS,
	timeFilterText,
	useAuditUrlFilters,
	withClientOption,
} from "./auditUrlFilters";

export {
	auditDecisionFromSearch,
	auditFiltersFromSearch,
	timeFilterText,
	type AuditUrlFilters,
} from "./auditUrlFilters";

const PAGE_SIZE_OPTIONS = [50, 100, 250, 500];
const DEFAULT_PAGE_SIZE = 100;

export function isCurrentAuditResponse(
	requestKey: string,
	currentKey: string,
	seq: number,
	appliedSeq: number,
): boolean {
	return requestKey === currentKey && seq > appliedSeq;
}

export function shouldStartAuditRead(
	inFlightKey: string | null,
	requestKey: string,
): boolean {
	return inFlightKey !== requestKey;
}

interface AuditEnvelope {
	rows: LogEntryData[];
	total: number;
	limit: number;
	offset: number;
	nextOffset: number | null;
}

const DECISION_BADGE: Record<string, "green" | "red" | "amber" | "blue" | "gray"> = {
	allow: "green",
	block: "red",
	force: "blue",
	ask: "amber",
	log: "gray",
};

const DECISION_WORD: Record<string, string> = {
	allow: "Allowed",
	block: "Blocked",
	force: "Forced",
	ask: "Held",
	log: "Logged",
};

export function auditRowTime(row: LogEntryData): string {
	const tsSec = Number.isFinite(row.timestamp) ? row.timestamp : 0;
	return tsSec > 0 ? relativeTime(tsSec) : "—";
}

export function AuditMessage({
	row,
	selected,
	time,
	onOpen,
}: {
	row: LogEntryData;
	selected: boolean;
	time: string;
	onOpen: (id: string) => void;
}) {
	const avatar = decisionAvatar(row.decision);
	const explanation = explainToolCall(row.tool, row.input);
	const command = extractCommand(row.tool, row.input);
	return (
		<FeedMessage
			avatar={avatar.glyph}
			tone={avatar.tone}
			name={explanation.headline}
			time={time}
			body={
				<span className="flex flex-wrap items-center gap-2">
					<Badge variant={DECISION_BADGE[row.decision] ?? "gray"}>
						{DECISION_WORD[row.decision] ?? row.decision}
					</Badge>
					{!isInternalTool(row.tool) && command && (
						<span className="min-w-0 truncate font-mono text-[11px]" title={command}>
							{command}
						</span>
					)}
					<span className="text-[11px] opacity-80">{friendlyClient(row.client)}</span>
				</span>
			}
			selected={selected}
			onOpen={() => onOpen(row.id)}
			openText="Details"
			openLabel={`Open details of the ${DECISION_WORD[row.decision] ?? row.decision} action: ${explanation.headline}`}
			data-decision={row.decision}
		/>
	);
}

export function isSameAuditRow(a: LogEntryData, b: LogEntryData): boolean {
	return (
		a === b ||
		(a.id === b.id &&
			a.timestamp === b.timestamp &&
			a.decision === b.decision &&
			a.tool === b.tool &&
			a.client === b.client &&
			a.input === b.input)
	);
}

export const AuditRow = memo(
	AuditMessage,
	(prev, next) =>
		prev.selected === next.selected &&
		prev.time === next.time &&
		isSameAuditRow(prev.row, next.row),
);

const ConfigPanel = memo(AuditConfigPanel);
const SinksPanel = memo(AuditSinksPanel);

interface AuditFilters {
	decision: string;
	tool: string;
	client: string;
	rule: string;
	since: number | null;
	until: number | null;
	pageSize: number;
	offset: number;
	activeProject: string;
}

interface ReadRefs {
	requestSeq: MutableRefObject<number>;
	appliedSeq: MutableRefObject<number>;
	currentKey: MutableRefObject<string>;
	unmounted: MutableRefObject<boolean>;
	inFlightSeq: MutableRefObject<number>;
	inFlightKey: MutableRefObject<string | null>;
	rerunWanted: MutableRefObject<boolean>;
}

interface ReadSinks {
	setData: (d: AuditEnvelope) => void;
	setLoading: (v: boolean) => void;
	setError: (e: string | null) => void;
	setRerun: Dispatch<SetStateAction<number>>;
}

function isStaleRead(refs: ReadRefs, requestKey: string, seq: number): boolean {
	return (
		refs.unmounted.current ||
		!isCurrentAuditResponse(
			requestKey,
			refs.currentKey.current,
			seq,
			refs.appliedSeq.current,
		)
	);
}

function settleRead(refs: ReadRefs, sinks: ReadSinks, seq: number): void {
	if (refs.inFlightSeq.current !== seq) return;
	refs.inFlightSeq.current = 0;
	refs.inFlightKey.current = null;
	if (refs.rerunWanted.current && !refs.unmounted.current) {
		refs.rerunWanted.current = false;
		sinks.setRerun((n) => n + 1);
	}
}

function beginAuditRead(refs: ReadRefs, sinks: ReadSinks, requestKey: string): void {
	const seq = ++refs.requestSeq.current;
	refs.inFlightSeq.current = seq;
	refs.inFlightKey.current = requestKey;
	refs.rerunWanted.current = false;
	sinks.setLoading(true);
	sinks.setError(null);
	fetch(`/api/state/activity?${requestKey}`)
		.then((r) => {
			if (!r.ok) throw new Error(`HTTP ${r.status}`);
			return r.json() as Promise<AuditEnvelope>;
		})
		.then((j) => {
			if (isStaleRead(refs, requestKey, seq)) return;
			refs.appliedSeq.current = seq;
			sinks.setData(j);
			sinks.setLoading(false);
		})
		.catch((e) => {
			if (isStaleRead(refs, requestKey, seq)) return;
			sinks.setError(e instanceof Error ? e.message : String(e));
			sinks.setLoading(false);
		})
		.finally(() => settleRead(refs, sinks, seq));
}

function useAuditReader(filters: AuditFilters) {
	const [data, setData] = useState<AuditEnvelope | null>(null);
	const [loading, setLoading] = useState(true);
	const [error, setError] = useState<string | null>(null);

	const refs: ReadRefs = {
		requestSeq: useRef(0),
		appliedSeq: useRef(0),
		currentKey: useRef(""),
		unmounted: useRef(false),
		inFlightSeq: useRef(0),
		inFlightKey: useRef<string | null>(null),
		rerunWanted: useRef(false),
	};
	const [rerun, setRerun] = useState(0);

	const liveTick = useLiveRefetch(["activity-updated"]);
	const { decision, tool, client, rule, since, until, pageSize, offset, activeProject } =
		filters;

	useEffect(() => {
		const requestKey = auditQueryString(
			filters,
			filters.pageSize,
			filters.offset,
			filters.activeProject,
		);
		refs.currentKey.current = requestKey;
		if (!shouldStartAuditRead(refs.inFlightKey.current, requestKey)) {
			refs.rerunWanted.current = true;
			return;
		}
		beginAuditRead(refs, { setData, setLoading, setError, setRerun }, requestKey);
	}, [
		decision,
		tool,
		client,
		rule,
		since,
		until,
		pageSize,
		offset,
		activeProject,
		liveTick,
		rerun,
	]);

	useEffect(() => {
		refs.unmounted.current = false;
		return () => {
			refs.unmounted.current = true;
		};
	}, []);

	return { data, loading, error };
}

function rowMatchesQuery(r: LogEntryData, q: string): boolean {
	return (
		r.tool.toLowerCase().includes(q) ||
		r.decision.toLowerCase().includes(q) ||
		(r.rule_id ?? "").toLowerCase().includes(q) ||
		(r.client ?? "").toLowerCase().includes(q) ||
		(r.source_file ?? "").toLowerCase().includes(q) ||
		r.input.toLowerCase().includes(q)
	);
}

function visibleRows(data: AuditEnvelope | null, search: string): LogEntryData[] {
	const rows = Array.isArray(data?.rows) ? data.rows : [];
	const q = search.trim().toLowerCase();
	if (!q) return rows;
	return rows.filter((r) => rowMatchesQuery(r, q));
}

interface FilterBarProps {
	decision: string;
	client: string;
	tool: string;
	pageSize: number;
	onDecision: (e: ChangeEvent<HTMLSelectElement | HTMLInputElement>) => void;
	onClient: (e: ChangeEvent<HTMLSelectElement | HTMLInputElement>) => void;
	onTool: (e: ChangeEvent<HTMLSelectElement | HTMLInputElement>) => void;
	onPageSize: (n: number) => void;
}

function AuditFilterBar(p: FilterBarProps) {
	return (
		<div
			data-tutorial="audit-filters"
			className="flex flex-wrap items-center gap-2"
		>
			<Select
				id="audit-filter-decision"
				aria-label="Decision"
				controlSize="sm"
				className="w-auto"
				value={p.decision}
				onChange={p.onDecision}
			>
				{DECISIONS.map((d) => (
					<option key={d} value={d}>
						{decisionOptionLabel(d)}
					</option>
				))}
			</Select>
			<Select
				id="audit-filter-client"
				aria-label="AI agent"
				controlSize="sm"
				className="w-auto"
				value={p.client}
				onChange={p.onClient}
			>
				{withClientOption(p.client).map((c) => (
					<option key={c} value={c}>
						{clientOptionLabel(c)}
					</option>
				))}
			</Select>
			<Input
				id="audit-filter-tool"
				type="text"
				aria-label="Filter by tool"
				controlSize="sm"
				placeholder="Filter by tool…"
				value={p.tool}
				onChange={p.onTool}
				className="w-36"
			/>
			<Select
				id="audit-page-size"
				aria-label="Rows per page"
				controlSize="sm"
				className="w-auto"
				value={p.pageSize}
				onChange={(e) => p.onPageSize(Number(e.target.value))}
				title="Rows per page"
			>
				{PAGE_SIZE_OPTIONS.map((n) => (
					<option key={n} value={n}>
						{n} / page
					</option>
				))}
			</Select>
		</div>
	);
}

const NOTICE_CLASS =
	"flex flex-wrap items-center gap-2 text-sm text-[var(--ds-text-secondary)]";

function AuditFilterNotices({
	since,
	until,
	rule,
	onClearTime,
	onClearRule,
}: {
	since: number | null;
	until: number | null;
	rule: string;
	onClearTime: () => void;
	onClearRule: () => void;
}) {
	const timeOn = since !== null || until !== null;
	return (
		<>
			{timeOn && (
				<div role="status" data-role="time-filter" className={NOTICE_CLASS}>
					<span>{timeFilterText(since, until)}</span>
					<Button size="sm" variant="secondary" onClick={onClearTime}>
						Clear time filter
					</Button>
				</div>
			)}
			{rule !== "" && (
				<div role="status" data-role="rule-filter" className={NOTICE_CLASS}>
					<span>Showing events of rule {rule}</span>
					<Button size="sm" variant="secondary" onClick={onClearRule}>
						Clear rule filter
					</Button>
				</div>
			)}
		</>
	);
}

function AuditHeading({ data, total }: { data: AuditEnvelope | null; total: number }) {
	return (
		<div>
			<SectionHeader level={1} title="What your AI tried to do" />
			<p className="text-sm text-[var(--ds-text-secondary)] mt-1 leading-relaxed">
				Every move your AI agent made — and what SigmaShake decided.
				{data && (
					<span className="text-[var(--ds-text-muted)] tabular-nums ml-1.5">
						· <CountUp to={total} duration={0.8} separator="," /> action
						{total === 1 ? "" : "s"} on record
					</span>
				)}
			</p>
		</div>
	);
}

function AuditSearchBox({ search, setSearch }: { search: string; setSearch: (s: string) => void }) {
	return (
		<div className="relative">
			<svg
				className="absolute left-3 top-1/2 -translate-y-1/2 text-[var(--ds-text-muted)] pointer-events-none"
				aria-hidden="true"
				width="13"
				height="13"
				viewBox="0 0 24 24"
				fill="none"
				stroke="currentColor"
				strokeWidth="2"
				strokeLinecap="round"
				strokeLinejoin="round"
			>
				<circle cx="11" cy="11" r="8" />
				<line x1="21" y1="21" x2="16.65" y2="16.65" />
			</svg>
			<Input
				id="audit-search"
				type="text"
				aria-label="Search within this page"
				placeholder="Search within this page…"
				value={search}
				onChange={(e) => setSearch(e.target.value)}
				className="pl-9 pr-10"
			/>
			{search && (
				<IconButton
					size="sm"
					aria-label="Clear search"
					onClick={() => setSearch("")}
					className="absolute right-1 top-1/2 -translate-y-1/2"
					title="Clear search"
				>
					<svg
						width="13"
						height="13"
						viewBox="0 0 24 24"
						fill="none"
						stroke="currentColor"
						strokeWidth="2.5"
						strokeLinecap="round"
						strokeLinejoin="round"
					>
						<line x1="18" y1="6" x2="6" y2="18" />
						<line x1="6" y1="6" x2="18" y2="18" />
					</svg>
				</IconButton>
			)}
		</div>
	);
}

function AuditLoadingSkeleton() {
	return (
		<div
			role="status"
			aria-busy="true"
			aria-label="Loading audit log"
			className="relative overflow-hidden space-y-1.5"
		>
			<Noise patternAlpha={5} />
			{Array.from({ length: 10 }).map((_, i) => (
				<div
					key={i}
					className="relative z-10 h-9 bg-[var(--ds-bg-surface)] rounded-[var(--ss-radius-md)] border border-[var(--ds-border-subtle)] border-l-2 border-l-[var(--ds-border-strong)] shimmer"
				/>
			))}
		</div>
	);
}

function emptyTitle(search: string, total: number): string {
	if (search) return "No actions on this page match your search.";
	if (total === 0) {
		return "Nothing yet — connect an AI agent and its actions will show up here.";
	}
	return "No rows on this page match the filter.";
}

function AuditEmpty({ search, total, onClear }: { search: string; total: number; onClear: () => void }) {
	return (
		<div className="relative overflow-hidden rounded-[var(--ss-radius-xl)]">
			<Noise patternAlpha={6} />
			<EmptyState
				title={emptyTitle(search, total)}
				action={
					search ? (
						<Button
							variant="ghost"
							size="sm"
							onClick={onClear}
							title="Clear search filter"
						>
							Clear search
						</Button>
					) : undefined
				}
			/>
		</div>
	);
}

interface PagerProps {
	data: AuditEnvelope;
	total: number;
	offset: number;
	pageSize: number;
	setOffset: (n: number) => void;
}

function AuditPager({ data, total, offset, pageSize, setOffset }: PagerProps) {
	const page = Math.floor(offset / pageSize) + 1;
	const totalPages = Math.max(1, Math.ceil(total / pageSize));
	const showingFrom = total === 0 ? 0 : offset + 1;
	const showingTo = Math.min(offset + (data.rows?.length ?? 0), total);
	return (
		<div className="flex items-center justify-between gap-3 pt-2">
			<span className="text-xs font-mono text-[var(--ds-text-secondary)] tabular-nums">
				showing {showingFrom.toLocaleString()}–{showingTo.toLocaleString()}{" "}
				of {total.toLocaleString()}
			</span>
			<div className="flex items-center gap-2">
				<Button
					variant="secondary"
					size="sm"
					onClick={() => setOffset(0)}
					disabled={offset === 0}
					title="Go to first page"
				>
					⟪ first
				</Button>
				<Button
					variant="secondary"
					size="sm"
					onClick={() => setOffset(Math.max(0, offset - pageSize))}
					disabled={offset === 0}
					title="Go to previous page"
				>
					‹ prev
				</Button>
				<span className="text-xs font-mono text-[var(--ds-text-secondary)] tabular-nums">
					page {page} / {totalPages}
				</span>
				<Button
					variant="secondary"
					size="sm"
					onClick={() =>
						setOffset(data.nextOffset != null ? data.nextOffset : offset)
					}
					disabled={data.nextOffset == null}
					title="Go to next page"
				>
					next ›
				</Button>
				<Button
					variant="secondary"
					size="sm"
					onClick={() => setOffset((totalPages - 1) * pageSize)}
					disabled={data.nextOffset == null}
					title="Go to last page"
				>
					last ⟫
				</Button>
			</div>
		</div>
	);
}

interface AuditListProps {
	data: AuditEnvelope | null;
	loading: boolean;
	error: string | null;
	visible: LogEntryData[];
	shownRows: LogEntryData[];
	search: string;
	total: number;
	selectedId: string | null;
	setSelectedId: (id: string) => void;
	setSearch: (s: string) => void;
}

function AuditList(p: AuditListProps) {
	const { data, loading, error, visible } = p;
	return (
		<>
			{error && (
				<Alert tone="critical">failed to load audit log: {error}</Alert>
			)}

			{loading && !data && <AuditLoadingSkeleton />}

			{!loading && !error && visible.length === 0 && (
				<AuditEmpty search={p.search} total={p.total} onClear={() => p.setSearch("")} />
			)}

			{visible.length > 0 && (
				<Feed label="Audit log">
					{p.shownRows.map((row) => (
						<AuditRow
							key={row.id}
							row={row}
							selected={row.id === p.selectedId}
							time={auditRowTime(row)}
							onOpen={p.setSelectedId}
						/>
					))}
				</Feed>
			)}
		</>
	);
}

export function AuditPage() {
	const [search, setSearch] = useState("");
	const [pageSize, setPageSize] = useState(DEFAULT_PAGE_SIZE);
	const [offset, setOffset] = useState(0);
	const {
		decision,
		tool,
		client,
		rule,
		since,
		until,
		setDecision,
		setTool,
		setClient,
		clearTimeWindow,
		clearRule,
	} = useAuditUrlFilters(setOffset);
	const [selectedId, setSelectedId] = useState<string | null>(null);

	const { activeProject } = useActiveProject();

	useEffect(() => {
		setOffset(0);
	}, [activeProject]);

	const { data, loading, error } = useAuditReader({
		decision,
		tool,
		client,
		rule,
		since,
		until,
		pageSize,
		offset,
		activeProject,
	});

	const resetPage =
		<T,>(setter: (v: T) => void) =>
		(e: ChangeEvent<HTMLSelectElement | HTMLInputElement>) => {
			setter(e.target.value as T);
			setOffset(0);
		};

	const visible = useMemo<LogEntryData[]>(() => visibleRows(data, search), [data, search]);

	const shownCount = useProgressiveCount(visible.length, {
		paused: isRouteSwitching,
	});
	const shownRows = useMemo(
		() => (visible.length > shownCount ? visible.slice(0, shownCount) : visible),
		[visible, shownCount],
	);

	const selectedRow =
		selectedId === null ? undefined : visible.find((r) => r.id === selectedId);

	const total = data?.total ?? 0;

	return (
		<div className="space-y-4">
			<div className="flex flex-col gap-2 sm:flex-row sm:items-start sm:justify-between">
				<AuditHeading data={data} total={total} />
				<AuditFilterBar
					decision={decision}
					client={client}
					tool={tool}
					pageSize={pageSize}
					onDecision={resetPage(setDecision)}
					onClient={resetPage(setClient)}
					onTool={resetPage(setTool)}
					onPageSize={(n) => {
						setPageSize(n);
						setOffset(0);
					}}
				/>
			</div>

			<AuditFilterNotices
				since={since}
				until={until}
				rule={rule}
				onClearTime={clearTimeWindow}
				onClearRule={clearRule}
			/>

			<div data-tutorial="audit-config">
				<ConfigPanel />
			</div>
			<div data-tutorial="audit-sinks">
				<SinksPanel />
			</div>

			<AuditSearchBox search={search} setSearch={setSearch} />

			<AuditList
				data={data}
				loading={loading}
				error={error}
				visible={visible}
				shownRows={shownRows}
				search={search}
				total={total}
				selectedId={selectedId}
				setSelectedId={setSelectedId}
				setSearch={setSearch}
			/>

			{data && total > pageSize && (
				<AuditPager
					data={data}
					total={total}
					offset={offset}
					pageSize={pageSize}
					setOffset={setOffset}
				/>
			)}

			<ThreadPortal
				open={selectedRow !== undefined}
				title="Audit entry"
				onClose={() => setSelectedId(null)}
			>
				{selectedRow && <LogEntryDetail row={selectedRow} />}
			</ThreadPortal>
		</div>
	);
}
