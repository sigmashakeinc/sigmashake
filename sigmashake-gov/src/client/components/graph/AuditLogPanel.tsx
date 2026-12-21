import { useEffect, useMemo, useRef, useState } from "react";
import type { Decision } from "../../core/types";
import { ClickSpark, Noise } from "../bits";
import { LogEntry, type LogEntryData } from "../ui/log-entry";
import { Button, IconButton } from "../ui/button";
import { Input } from "../ui/field";
import { Eyebrow } from "../ui/section-header";
import { DECISION_COLOR } from "../ui/tone";

export interface AuditLogEntry {
	id: string;
	ts_ms: number;
	decision: string;
	tool: string;
	rule_id: string | null;
	input: string;
	duration_ns: number | null;
	rule_message: string | null;
	client: string | null;
	source_file: string | null;
	rules_evaluated: number | null;
}

interface AuditLogPanelProps {
	sessionKey: string;
	entries: readonly AuditLogEntry[];
	loading: boolean;
	error: string | null;
	playingIndex: number;
}

function toLogEntryData(
	entry: AuditLogEntry,
	sessionKey: string,
): LogEntryData {
	const colon = sessionKey.indexOf(":");
	const clientFromKey = colon > 0 ? sessionKey.slice(0, colon) : null;
	const tsMs = Number.isFinite(entry.ts_ms) ? entry.ts_ms : 0;
	return {
		id: entry.id,
		tool: entry.tool,
		input: entry.input,
		decision: entry.decision,
		rule_id: entry.rule_id,
		source_file: entry.source_file,
		timestamp: Math.floor(tsMs / 1000),
		client: entry.client ?? clientFromKey,
		duration_ns: entry.duration_ns,
		rules_evaluated: entry.rules_evaluated,
		rule_message: entry.rule_message,
	};
}

function entryMatchesQuery(e: AuditLogEntry, q: string): boolean {
	return (
		e.tool.toLowerCase().includes(q) ||
		e.decision.toLowerCase().includes(q) ||
		(e.rule_id ?? "").toLowerCase().includes(q) ||
		(e.rule_message ?? "").toLowerCase().includes(q) ||
		e.input.toLowerCase().includes(q)
	);
}

function filterEntries(
	entries: readonly AuditLogEntry[],
	query: string,
	decisionFilter: string | null,
): readonly AuditLogEntry[] {
	const q = query.trim().toLowerCase();
	if (!q && !decisionFilter) return entries;
	return entries.filter((e) => {
		if (decisionFilter && e.decision !== decisionFilter) return false;
		if (!q) return true;
		return entryMatchesQuery(e, q);
	});
}

interface CountLabelInput {
	loading: boolean;
	error: string | null;
	filterActive: boolean;
	filteredCount: number;
	totalCount: number;
}

function auditCountLabel(c: CountLabelInput): string {
	if (c.loading) return "loading…";
	if (c.error) return "error";
	if (c.filterActive) return `${c.filteredCount} / ${c.totalCount}`;
	return `${c.totalCount} event${c.totalCount === 1 ? "" : "s"}`;
}

interface FilterBarProps {
	query: string;
	setQuery(next: string): void;
	decisionFilter: string | null;
	setDecisionFilter(next: string | null): void;
	decisionsPresent: readonly string[];
}

function DecisionChip({
	decision: d,
	decisionFilter,
	setDecisionFilter,
}: {
	decision: string;
	decisionFilter: string | null;
	setDecisionFilter(next: string | null): void;
}): React.ReactElement {
	const color = DECISION_COLOR[d as Decision] ?? "var(--ds-decision-shadow)";
	const active = decisionFilter === d;
	return (
		<Button
			type="button"
			variant={active ? "secondary" : "outline"}
			size="sm"
			onClick={() => setDecisionFilter(active ? null : d)}
			title={active ? `Clear ${d} filter` : `Filter by ${d} decisions`}
			className="h-6 min-h-6 gap-1 px-1.5 text-[10px] font-mono uppercase tracking-wider"
			style={active ? { borderColor: color } : undefined}
		>
			<span
				aria-hidden
				className="size-1.5 rounded-full shrink-0"
				style={{ background: color }}
			/>
			{d}
		</Button>
	);
}

function FilterBar({
	query,
	setQuery,
	decisionFilter,
	setDecisionFilter,
	decisionsPresent,
}: FilterBarProps): React.ReactElement {
	return (
		<div className="flex flex-wrap items-center gap-2 px-3 py-1.5 border-b border-[var(--color-line-1)] bg-[var(--ds-bg-subtle)] shrink-0">
			<div className="relative flex-1 min-w-[140px]">
				<Input
					controlSize="sm"
					type="text"
					value={query}
					onChange={(e) => setQuery(e.target.value)}
					placeholder="Search tool, rule, input…"
					aria-label="Search audit log"
					className="w-full pr-6 font-mono text-[11px]"
				/>
				{query && (
					<IconButton
						onClick={() => setQuery("")}
						aria-label="Clear search"
						title="Clear search"
						className="absolute right-0.5 top-1/2 -translate-y-1/2 size-6 text-[13px] leading-none"
					>
						×
					</IconButton>
				)}
			</div>
			<div className="flex flex-wrap items-center gap-1">
				<ClickSpark sparkColor="var(--ds-color-primary)">
					<Button
						type="button"
						variant={decisionFilter === null ? "secondary" : "outline"}
						size="sm"
						onClick={() => setDecisionFilter(null)}
						title="Show all decisions"
						className="h-6 min-h-6 px-1.5 text-[10px] font-mono uppercase tracking-wider"
					>
						all
					</Button>
				</ClickSpark>
				{decisionsPresent.map((d) => (
					<DecisionChip
						key={d}
						decision={d}
						decisionFilter={decisionFilter}
						setDecisionFilter={setDecisionFilter}
					/>
				))}
			</div>
		</div>
	);
}

interface ListNoticesProps {
	error: string | null;
	loading: boolean;
	entryCount: number;
	filteredCount: number;
}

function ListNotices({
	error,
	loading,
	entryCount,
	filteredCount,
}: ListNoticesProps): React.ReactElement {
	return (
		<>
			{error && (
				<div className="px-3 py-4 text-[11px] font-mono text-[var(--ds-text-primary)] border-l-2 border-l-[var(--ds-decision-block)]">
					{error}
				</div>
			)}
			{!error && !loading && entryCount === 0 && (
				<div className="bits-empty-state-surface px-3 py-4 rounded-sm">
					<div className="absolute inset-0 opacity-15 pointer-events-none">
						<Noise patternAlpha={8} />
					</div>
					<p className="relative text-[11px] font-mono text-[var(--color-fg-4)]">
						No audit entries for this session yet.
					</p>
				</div>
			)}
			{!error && entryCount > 0 && filteredCount === 0 && (
				<div className="px-3 py-4 text-[11px] font-mono text-[var(--color-fg-4)]">
					No events match the current filter.
				</div>
			)}
		</>
	);
}

function PanelHeader({
	sessionKey,
	countLabel,
}: {
	sessionKey: string;
	countLabel: string;
}): React.ReactElement {
	return (
		<header className="flex items-center justify-between px-3 py-1.5 border-b border-[var(--color-line-1)] bg-[var(--ds-bg-subtle)] shrink-0">
			<div className="flex items-center gap-2 text-[11px] font-mono">
				<Eyebrow as="span">audit log</Eyebrow>
				<span className="text-[var(--color-fg-4)]">·</span>
				<span
					className="text-[var(--color-fg-2)] truncate"
					title={sessionKey}
				>
					{sessionKey}
				</span>
			</div>
			<span className="text-[10px] font-mono text-[var(--color-fg-4)] tabular-nums">
				{countLabel}
			</span>
		</header>
	);
}

function distinctDecisions(entries: readonly AuditLogEntry[]): string[] {
	const seen = new Set<string>();
	for (const e of entries) seen.add(e.decision);
	return [...seen].sort();
}

function useDropStaleFilter(
	decisionFilter: string | null,
	decisionsPresent: readonly string[],
	setDecisionFilter: (next: string | null) => void,
): void {
	useEffect(() => {
		if (decisionFilter && !decisionsPresent.includes(decisionFilter)) {
			setDecisionFilter(null);
		}
	}, [decisionFilter, decisionsPresent, setDecisionFilter]);
}

function useScrollPlayingRow(
	playingId: string | null,
	rowRefs: React.RefObject<Map<string, HTMLDivElement>>,
): void {
	useEffect(() => {
		if (!playingId) return;
		const row = rowRefs.current.get(playingId);
		if (row) {
			row.scrollIntoView({ behavior: "smooth", block: "nearest" });
		}
	}, [playingId, rowRefs]);
}

export function AuditLogPanel(props: AuditLogPanelProps): React.ReactElement {
	const { sessionKey, entries, loading, error, playingIndex } = props;

	const listRef = useRef<HTMLDivElement>(null);
	const rowRefs = useRef<Map<string, HTMLDivElement>>(new Map());

	const [query, setQuery] = useState("");
	const [decisionFilter, setDecisionFilter] = useState<string | null>(null);

	const decisionsPresent = useMemo(() => distinctDecisions(entries), [entries]);

	useDropStaleFilter(decisionFilter, decisionsPresent, setDecisionFilter);

	const filtered = useMemo(
		() => filterEntries(entries, query, decisionFilter),
		[entries, query, decisionFilter],
	);

	const filterActive = query.trim().length > 0 || decisionFilter !== null;

	const playingId =
		playingIndex >= 0 ? (entries[playingIndex]?.id ?? null) : null;

	useScrollPlayingRow(playingId, rowRefs);

	const setRowRef =
		(id: string) =>
		(el: HTMLDivElement | null): void => {
			if (el) rowRefs.current.set(id, el);
			else rowRefs.current.delete(id);
		};

	const countLabel = auditCountLabel({
		loading,
		error,
		filterActive,
		filteredCount: filtered.length,
		totalCount: entries.length,
	});

	return (
		<div className="flex flex-col h-full min-h-0 rounded-sm border border-[var(--color-line-1)] bg-[var(--color-surface-1)] overflow-hidden">
			<PanelHeader sessionKey={sessionKey} countLabel={countLabel} />

			{!error && entries.length > 0 && (
				<FilterBar
					query={query}
					setQuery={setQuery}
					decisionFilter={decisionFilter}
					setDecisionFilter={setDecisionFilter}
					decisionsPresent={decisionsPresent}
				/>
			)}

			<div
				ref={listRef}
				className="flex-1 min-h-0 overflow-y-auto p-2 space-y-1.5"
			>
				<ListNotices
					error={error}
					loading={loading}
					entryCount={entries.length}
					filteredCount={filtered.length}
				/>
				{filtered.map((entry) => {
					const isPlaying = entry.id === playingId;
					return (
						<div
							key={entry.id}
							ref={setRowRef(entry.id)}
							className={
								isPlaying
									? "rounded-sm ring-1 ring-inset ring-[color:color-mix(in_srgb,var(--ds-decision-force)_40%,transparent)]"
									: undefined
							}
						>
							<LogEntry
								row={toLogEntryData(entry, sessionKey)}
								defaultExpanded={isPlaying}
							/>
						</div>
					);
				})}
			</div>
		</div>
	);
}
