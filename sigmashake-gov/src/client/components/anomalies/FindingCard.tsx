import { type ReactNode, useEffect, useId, useRef, useState } from "react";
import type { ConcernLevel } from "../../lib/anomalyExplain";
import { Badge } from "../ui/badge";
import { Button } from "../ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../ui/table";
import { fmtLocalTime } from "./anomalyModel";
import {
	type EventsState,
	type FindingItem,
	auditHref,
	eventsUrl,
	explainItem,
	loadEvents,
} from "./findings";

export const FINDING_CAP = 10;

const LEVEL_VARIANT: Record<ConcernLevel, "info" | "warning" | "error"> = {
	watch: "info",
	look: "warning",
	act: "error",
};

const LEVEL_HINT: Record<ConcernLevel, string> = {
	watch: "Worth a glance. You do not need to act unless it repeats.",
	look: "Check the cause today.",
	act: "Check the cause now.",
};

const ICON_PROPS = {
	width: 12,
	height: 12,
	viewBox: "0 0 24 24",
	fill: "none",
	stroke: "currentColor",
	strokeWidth: 2.5,
	strokeLinecap: "round",
	strokeLinejoin: "round",
	"aria-hidden": true,
} as const;

function LevelIcon({ level }: { level: ConcernLevel | null }) {
	if (level === "act") {
		return (
			<svg {...ICON_PROPS} data-icon="act">
				<path d="M12 3 2 21h20L12 3z" />
				<line x1="12" y1="10" x2="12" y2="15" />
				<line x1="12" y1="18" x2="12" y2="18.5" />
			</svg>
		);
	}
	if (level === "look") {
		return (
			<svg {...ICON_PROPS} data-icon="look">
				<circle cx="11" cy="11" r="7" />
				<line x1="21" y1="21" x2="16.5" y2="16.5" />
			</svg>
		);
	}
	return (
		<svg {...ICON_PROPS} data-icon="watch">
			<path d="M2 12s4-7 10-7 10 7 10 7-4 7-10 7S2 12 2 12z" />
			<circle cx="12" cy="12" r="3" />
		</svg>
	);
}

export function LevelBadge({ level, label }: { level: ConcernLevel | null; label: string }) {
	return (
		<span role="img" aria-label={`Concern level: ${label}`} data-role="level-badge">
			<Badge variant={level === null ? "gray" : LEVEL_VARIANT[level]}>
				<LevelIcon level={level} />
				{label}
			</Badge>
		</span>
	);
}

function useWindowEvents(url: string | null, open: boolean): { state: EventsState; retry: () => void } {
	const startsLoading = useRef(open && url !== null);
	const [state, setState] = useState<EventsState>(() =>
		startsLoading.current ? { kind: "loading" } : { kind: "idle" },
	);
	const [attempt, setAttempt] = useState(0);
	const mounted = useRef(true);
	const requested = useRef(-1);

	useEffect(() => {
		mounted.current = true;
		return () => {
			mounted.current = false;
		};
	}, []);

	useEffect(() => {
		if (!open || url === null || requested.current === attempt) return;
		requested.current = attempt;
		if (startsLoading.current) startsLoading.current = false;
		else setState({ kind: "loading" });
		void loadEvents(url).then((next) => {
			if (mounted.current) setState(next);
		});
	}, [open, url, attempt]);

	return { state, retry: () => setAttempt((n) => n + 1) };
}

function EventsTable({ state }: { state: Extract<EventsState, { kind: "ok" }> }) {
	if (state.rows.length === 0) {
		return (
			<p role="status" data-role="events-empty" className="m-0 text-[12px] text-[var(--ds-text-muted)]">
				No events recorded in this window.
			</p>
		);
	}
	return (
		<>
			<Table>
				<TableHeader>
					<TableRow>
						<TableHead>Time</TableHead>
						<TableHead>Tool</TableHead>
						<TableHead>Decision</TableHead>
						<TableHead>Rule</TableHead>
						<TableHead>Client</TableHead>
						<TableHead>Command</TableHead>
					</TableRow>
				</TableHeader>
				<TableBody>
					{state.rows.map((r) => (
						<TableRow key={r.id} data-role="event-row">
							<TableCell>{fmtLocalTime(r.timestamp * 1000)}</TableCell>
							<TableCell>{r.tool}</TableCell>
							<TableCell>{r.decision}</TableCell>
							<TableCell>{r.ruleId ?? "-"}</TableCell>
							<TableCell>{r.client ?? "-"}</TableCell>
							<TableCell>
								<span className="block max-w-[32ch] truncate font-mono text-[11px]" title={r.input}>
									{r.input}
								</span>
							</TableCell>
						</TableRow>
					))}
				</TableBody>
			</Table>
			{state.total > state.rows.length && (
				<p className="m-0 text-[11px] text-[var(--ds-text-muted)]">
					Showing {state.rows.length} of {state.total} events.
				</p>
			)}
		</>
	);
}

function EventsBody({ state, onRetry }: { state: EventsState; onRetry: () => void }) {
	if (state.kind === "error") {
		return (
			<div className="flex flex-wrap items-center gap-2">
				<p role="alert" data-role="events-error" className="m-0 text-[12px]">
					Could not load the events. {state.message}
				</p>
				<Button size="sm" variant="secondary" onClick={onRetry}>
					Retry
				</Button>
			</div>
		);
	}
	if (state.kind === "ok") return <EventsTable state={state} />;
	return (
		<p role="status" data-role="events-loading" className="m-0 text-[12px] text-[var(--ds-text-muted)]">
			{state.kind === "loading" ? "Loading events…" : "Events load when you open this card."}
		</p>
	);
}

const LINK_CLASS =
	"text-[12px] text-[var(--ds-link)] underline underline-offset-2 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)]";

function Section({ title, children }: { title: string; children: ReactNode }) {
	return (
		<section className="flex flex-col gap-1">
			<h5 className="m-0 text-[12px] font-semibold text-[var(--ds-text-primary)]">{title}</h5>
			{children}
		</section>
	);
}

function BulletList({ title, items }: { title: string; items: ReadonlyArray<string> }) {
	if (items.length === 0) return null;
	return (
		<div className="flex flex-col gap-0.5">
			<p className="m-0 text-[12px] font-medium text-[var(--ds-text-secondary)]">{title}</p>
			<ul className="m-0 list-disc pl-5 text-[12px] text-[var(--ds-text-secondary)]">
				{items.map((t) => (
					<li key={t}>{t}</li>
				))}
			</ul>
		</div>
	);
}

type Drill = ReturnType<typeof explainItem>["drill"];

function DrillSection({
	drill,
	state,
	onRetry,
}: {
	drill: Drill;
	state: EventsState;
	onRetry: () => void;
}) {
	if (drill === null) return null;
	if (drill.kind === "page") {
		return (
			<Section title="Where to look">
				<a href={drill.href} data-role="drill-page" className={LINK_CLASS}>
					Open the related page
				</a>
			</Section>
		);
	}
	return (
		<Section title="Events in this window">
			<EventsBody state={state} onRetry={onRetry} />
			<a href={auditHref(drill.params)} data-role="drill-audit" className={LINK_CLASS}>
				Open in audit log
			</a>
		</Section>
	);
}

export function FindingCard({ item, defaultOpen }: { item: FindingItem; defaultOpen: boolean }) {
	const [open, setOpen] = useState(defaultOpen);
	const bodyId = useId();
	const ex = explainItem(item);
	const url = ex.drill !== null && ex.drill.kind === "audit" ? eventsUrl(ex.drill.params) : null;
	const events = useWindowEvents(url, open);
	return (
		<section
			data-role="finding"
			data-level={ex.level ?? "learning"}
			data-open={open}
			className="rounded-[var(--ss-radius-md)] border border-[var(--ds-border-subtle)] bg-[var(--ds-bg-surface)]"
		>
			<h4 className="m-0">
				<button
					type="button"
					aria-expanded={open}
					aria-controls={bodyId}
					onClick={() => setOpen((v) => !v)}
					className="flex w-full flex-wrap items-center gap-x-3 gap-y-1 rounded-[var(--ss-radius-md)] px-3 py-2 text-left text-[13px] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)]"
				>
					<LevelBadge level={ex.level} label={ex.levelLabel} />
					<span className="min-w-0 flex-1 font-medium text-[var(--ds-text-primary)]">{ex.headline}</span>
					<time
						dateTime={new Date(item.point.t).toISOString()}
						className="text-[11px] text-[var(--ds-text-secondary)]"
					>
						{fmtLocalTime(item.point.t)}
					</time>
				</button>
			</h4>
			<div id={bodyId} hidden={!open}>
			<div className="flex flex-col gap-3 px-3 pb-3">
				<Section title="Why this is flagged">
					<p className="m-0 text-[12px] text-[var(--ds-text-secondary)]">{ex.why}</p>
				</Section>
				<Section title="Should I be concerned?">
					<p className="m-0 text-[12px] text-[var(--ds-text-secondary)]">
						<strong className="text-[var(--ds-text-primary)]">{ex.levelLabel}.</strong>{" "}
						{ex.level === null ? "" : LEVEL_HINT[ex.level]} This is a reason to check, not proof of an attack.
					</p>
					<BulletList title="Possible concerning causes" items={ex.meaning.concerning} />
					<BulletList title="Possible benign causes" items={ex.meaning.benign} />
				</Section>
				<Section title="What to check">
					<ol className="m-0 list-decimal pl-5 text-[12px] text-[var(--ds-text-secondary)]">
						{ex.checks.map((c) => (
							<li key={c}>{c}</li>
						))}
					</ol>
				</Section>
				{ex.related.length > 0 && (
					<Section title="Other signals that moved at the same time">
						<ul className="m-0 list-disc pl-5 text-[12px] text-[var(--ds-text-secondary)]">
							{ex.related.map((r) => (
								<li key={r}>{r}</li>
							))}
						</ul>
					</Section>
				)}
				<DrillSection drill={ex.drill} state={events.state} onRetry={events.retry} />
			</div>
			</div>
		</section>
	);
}

export function FindingList({ items }: { items: ReadonlyArray<FindingItem> }) {
	const [all, setAll] = useState(false);
	if (items.length === 0) return null;
	const shown = all ? items : items.slice(0, FINDING_CAP);
	return (
		<div className="flex flex-col gap-2" data-role="findings">
			<h3 className="m-0 text-[12px] font-semibold text-[var(--ds-text-primary)]">
				Findings ({items.length})
			</h3>
			<ul aria-label="Findings" className="m-0 flex list-none flex-col gap-2 p-0">
				{shown.map((item, i) => (
					<li key={item.id}>
						<FindingCard item={item} defaultOpen={i === 0} />
					</li>
				))}
			</ul>
			{items.length > shown.length && (
				<Button size="sm" variant="secondary" onClick={() => setAll(true)}>
					Show all {items.length} findings
				</Button>
			)}
		</div>
	);
}
