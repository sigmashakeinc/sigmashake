import { useEffect, useMemo, useState } from "react";
import type { AuditLogEntry } from "../components/graph/AuditLogPanel";
import { AuditLogPanel } from "../components/graph/AuditLogPanel";
import { ClickSpark, CountUp, ElectricBorder } from "../components/bits";
import { Alert } from "../components/ui/alert";
import { StatusPill } from "../components/ui/badge";
import { Card } from "../components/ui/card";
import { Eyebrow } from "../components/ui/section-header";
import { DECISION_COLOR, DECISION_TEXT_CLASS } from "../components/ui/tone";
import { useFetch } from "../hooks/useFetch";
import { useLiveRefetch } from "../hooks/useLiveRefetch";
import {
	MALFORMED_SESSION_REASON,
	deriveSessionErrorReason,
} from "./session-not-found-reason";

interface SessionDetail {
	session_key: string;
	summary: {
		session_key: string;
		session_id: string | null;
		client: string;
		agent_id: string;
		started_at: number;
		ended_at: number;
		duration_s: number;
		evals: number;
		allowed: number;
		blocked: number;
		asked: number;
		forced: number;
		is_active: boolean;
	};
	tools: {
		top: Array<{ tool: string; hits: number }>;
		other: number;
	};
	rules: Array<{
		rule_id: string;
		rule_message: string | null;
		hits: number;
	}>;
	latency: Array<{ bucket: string; hits: number }>;
	audit: AuditLogEntry[];
}

const DECISION_PALETTE: Record<string, string> = DECISION_COLOR;

const LATENCY_BUCKETS = ["<1ms", "1-10ms", "10-100ms", "100ms-1s", ">1s"];
const LATENCY_BAR_TRACK_PX = 64;

function fmtTs(epochS: number): string {
	if (!epochS) return "—";
	return new Date(epochS * 1000).toLocaleString();
}

function fmtDuration(s: number): string {
	if (s < 1) return "<1s";
	if (s < 60) return `${s}s`;
	if (s < 3600) return `${Math.floor(s / 60)}m ${s % 60}s`;
	const h = Math.floor(s / 3600);
	const m = Math.floor((s % 3600) / 60);
	return m > 0 ? `${h}h ${m}m` : `${h}h`;
}

interface SectionProps {
	title: string;
	hint?: string;
	children: React.ReactNode;
}

function Section({ title, hint, children }: SectionProps) {
	return (
		<Card className="overflow-hidden">
			<header className="flex items-center justify-between px-3 py-1.5 border-b border-[var(--ds-border-subtle)] bg-[var(--ds-bg-subtle)] shrink-0">
				<Eyebrow>{title}</Eyebrow>
				{hint && (
					<span className="text-[10px] font-mono text-[var(--color-fg-4)]">
						{hint}
					</span>
				)}
			</header>
			<div className="p-3 flex flex-col gap-2 flex-1 min-h-0">{children}</div>
		</Card>
	);
}

function DecisionDonut({
	allowed: rawAllowed,
	blocked: rawBlocked,
	asked: rawAsked,
	forced: rawForced,
}: {
	allowed: number;
	blocked: number;
	asked: number;
	forced: number;
}) {
	const allowed = Math.max(0, rawAllowed);
	const blocked = Math.max(0, rawBlocked);
	const asked = Math.max(0, rawAsked);
	const forced = Math.max(0, rawForced);
	const total = allowed + blocked + asked + forced;
	if (total === 0) {
		return (
			<div className="text-[11px] font-mono text-[var(--color-fg-4)]">
				No evals recorded.
			</div>
		);
	}
	const segs = [
		{ label: "allow", value: allowed, color: DECISION_PALETTE.allow },
		{ label: "block", value: blocked, color: DECISION_PALETTE.block },
		{ label: "ask", value: asked, color: DECISION_PALETTE.ask },
		{ label: "force", value: forced, color: DECISION_PALETTE.force },
	].filter((s) => s.value > 0);
	const radius = 32;
	const circ = 2 * Math.PI * radius;
	let offset = 0;
	return (
		<div className="ss-decisions flex items-center gap-4">
			<svg
				width="92"
				height="92"
				viewBox="-46 -46 92 92"
				className="ss-decisions-donut shrink-0"
			>
				<circle r={radius} fill="none" stroke="var(--ds-bg-subtle)" strokeWidth="12" />
				{segs.map((seg) => {
					const frac = seg.value / total;
					const dash = frac * circ;
					const el = (
						<circle
							key={seg.label}
							r={radius}
							fill="none"
							stroke={seg.color}
							strokeWidth="12"
							strokeDasharray={`${dash} ${circ - dash}`}
							strokeDashoffset={-offset}
							transform="rotate(-90)"
						/>
					);
					offset += dash;
					return el;
				})}
				<text
					textAnchor="middle"
					dy="0.35em"
					fontSize="14"
					fontFamily="var(--font-mono)"
					fill="var(--color-fg-1)"
				>
					{total}
				</text>
			</svg>
			<ul className="min-w-0 flex-1 flex flex-col gap-1 text-[11px] font-mono">
				{segs.map((seg) => {
					const pct = Math.round((seg.value / total) * 1000) / 10;
					return (
						<li key={seg.label} className="flex min-w-0 items-center gap-2">
							<span
								className="size-2 rounded-sm shrink-0"
								style={{ background: seg.color }}
							/>
							<span className="uppercase tracking-wide text-[var(--color-fg-2)] w-10 shrink-0">
								{seg.label}
							</span>
							<span className="tabular-nums text-[var(--color-fg-1)] font-semibold">
								{seg.value}
							</span>
							<span className="ml-auto shrink-0 whitespace-nowrap pr-1 text-[var(--color-fg-4)]">
								{pct}%
							</span>
						</li>
					);
				})}
			</ul>
		</div>
	);
}

function HorizontalBars({
	rows,
	maxRows = 10,
	emptyMessage,
}: {
	rows: Array<{ label: string; sublabel?: string | null; value: number }>;
	maxRows?: number;
	emptyMessage: string;
}) {
	if (rows.length === 0) {
		return (
			<div className="text-[11px] font-mono text-[var(--color-fg-4)]">
				{emptyMessage}
			</div>
		);
	}
	const shown = rows.slice(0, maxRows).map((r) => ({
		...r,
		value: Math.max(0, r.value),
	}));
	const max = Math.max(...shown.map((r) => r.value), 1);
	return (
		<ul className="flex flex-col gap-1.5 text-[11px] font-mono">
			{shown.map((r) => {
				const pct = Math.max(2, (r.value / max) * 100);
				return (
					<li key={r.label} className="flex flex-col gap-0.5">
						<div className="flex items-center justify-between gap-2">
							<span
								className="truncate text-[var(--color-fg-2)]"
								title={r.label}
							>
								{r.label}
							</span>
							<span className="tabular-nums text-[var(--color-fg-1)] font-semibold shrink-0">
								{r.value}
							</span>
						</div>
						<div className="h-1 rounded-sm bg-[var(--ds-bg-subtle)] overflow-hidden">
							<div
								className="h-full bg-[var(--color-fg-3)]"
								style={{ width: `${pct}%` }}
							/>
						</div>
						{r.sublabel && (
							<span
								className="text-[10px] text-[var(--color-fg-4)] truncate"
								title={r.sublabel}
							>
								{r.sublabel}
							</span>
						)}
					</li>
				);
			})}
		</ul>
	);
}

function LatencyHistogram({
	latency,
}: {
	latency: Array<{ bucket: string; hits: number }>;
}) {
	const byBucket: Record<string, number> = {};
	for (const r of latency) byBucket[r.bucket] = Math.max(0, r.hits);
	const max = Math.max(...Object.values(byBucket), 1);
	const total = Object.values(byBucket).reduce((s, v) => s + v, 0);
	if (total === 0) {
		return (
			<div className="text-[11px] font-mono text-[var(--color-fg-4)]">
				No latency data.
			</div>
		);
	}
	return (
		<div className="flex items-end gap-2">
			{LATENCY_BUCKETS.map((b) => {
				const v = byBucket[b] ?? 0;
				const h = Math.round((v / max) * LATENCY_BAR_TRACK_PX);
				return (
					<div
						key={b}
						className="flex flex-1 min-w-0 flex-col items-center gap-1"
					>
						<div
							className="flex w-full items-end"
							style={{ height: `${LATENCY_BAR_TRACK_PX}px` }}
						>
							<div
								className="w-full rounded-sm bg-[var(--color-fg-3)]"
								style={{
									height: `${h}px`,
									minHeight: v > 0 ? "4px" : "0px",
								}}
								title={`${v} evals in ${b}`}
							/>
						</div>
						<span
							className="w-full truncate text-center text-[10px] font-mono leading-tight text-[var(--color-fg-3)]"
							title={b}
						>
							{b}
						</span>
						<span className="text-[10px] font-mono leading-tight text-[var(--color-fg-4)] tabular-nums">
							{v}
						</span>
					</div>
				);
			})}
		</div>
	);
}

function SessionNotFound({
	sessionKey,
	reason,
}: {
	sessionKey: string;
	reason: string;
}) {
	return (
		<div className="flex flex-col gap-3 p-4">
			<header>
				<h1 className="text-lg font-semibold">Session inspector</h1>
				<p className="text-[12px] text-[var(--color-fg-3)] mt-1 font-mono">
					Session: <span className="break-all">{sessionKey}</span>
				</p>
			</header>
			<Alert tone="critical" className="font-mono">
				{reason}
				<div className="mt-2">
					<a
						href="/sessions"
						className="text-[var(--ds-link)] hover:underline"
					>
						← Back to sessions
					</a>
				</div>
			</Alert>
		</div>
	);
}

interface SessionDetailPageProps {
	sessionKey: string;
}

type BarRow = { label: string; sublabel?: string | null; value: number };

function toolRowsOf(data: SessionDetail | null): BarRow[] {
	if (!data?.tools) return [];
	const top: BarRow[] = (Array.isArray(data.tools.top) ? data.tools.top : []).map(
		(t) => ({
			label: t.tool,
			value: Math.max(0, t.hits),
		}),
	);
	if ((data.tools.other ?? 0) > 0) {
		top.push({
			label: `(${data.tools.other} other)`,
			value: Math.max(0, data.tools.other),
		});
	}
	return top;
}

function ruleRowsFromAudit(auditEntries: AuditLogEntry[]): BarRow[] {
	const byRule = new Map<string, { message: string | null; hits: number }>();
	for (const e of auditEntries) {
		if (!e.rule_id) continue;
		const prev = byRule.get(e.rule_id);
		if (prev) prev.hits += 1;
		else byRule.set(e.rule_id, { message: e.rule_message, hits: 1 });
	}
	return [...byRule.entries()]
		.map(([ruleId, v]) => ({
			label: ruleId,
			sublabel: v.message,
			value: v.hits,
		}))
		.sort((a, b) => b.value - a.value);
}

function ruleRowsOf(data: SessionDetail | null): BarRow[] {
	if (!data) return [];
	const rules = Array.isArray(data.rules) ? data.rules : [];
	const auditEntries = Array.isArray(data.audit) ? data.audit : [];
	if (rules.length > 0) {
		return rules.map((r) => ({
			label: r.rule_id,
			sublabel: r.rule_message,
			value: Math.max(0, r.hits),
		}));
	}
	return ruleRowsFromAudit(auditEntries);
}

type SessionSummary = SessionDetail["summary"];

function clampSummary(raw: SessionSummary): SessionSummary {
	return {
		...raw,
		evals: Math.max(0, raw.evals),
		allowed: Math.max(0, raw.allowed),
		blocked: Math.max(0, raw.blocked),
		asked: Math.max(0, raw.asked),
		forced: Math.max(0, raw.forced),
		duration_s: Math.max(0, raw.duration_s),
	};
}

function blockRateOf(summary: SessionSummary): number {
	return summary.evals > 0
		? Math.round((summary.blocked / summary.evals) * 1000) / 10
		: 0;
}

function toolBucketCount(data: SessionDetail): number {
	return (data.tools?.top?.length ?? 0) + ((data.tools?.other ?? 0) > 0 ? 1 : 0);
}

function noRuleMessage(evals: number): string {
	if (evals > 0) {
		return `No rule matched any of the ${evals} tool call${
			evals === 1 ? "" : "s"
		} in this session — all allowed by the default policy.`;
	}
	return "No rule activity recorded for this session.";
}

function LoadingSession({ sessionKey }: { sessionKey: string }) {
	return (
		<div
			role="status"
			aria-busy="true"
			className="flex flex-col gap-3 p-4 text-[12px] font-mono text-[var(--color-fg-3)]"
		>
			<span className="break-all">Loading session {sessionKey}…</span>
			<span
				aria-hidden="true"
				className="h-1 w-full animate-pulse rounded-full bg-[var(--ds-bg-subtle)] motion-reduce:animate-none"
			/>
			<span
				aria-hidden="true"
				className="h-1 w-2/3 animate-pulse rounded-full bg-[var(--ds-bg-subtle)] motion-reduce:animate-none"
			/>
		</div>
	);
}

function BlockedStat({ summary, blockRate }: { summary: SessionSummary; blockRate: number }) {
	if (summary.blocked > 0) {
		return (
			<ElectricBorder borderRadius={6} color="var(--color-decision-block)">
				<Stat
					label="Blocked"
					value={
						<>
							<CountUp to={summary.blocked} duration={0.6} />{" "}
							({blockRate}%)
						</>
					}
					color={DECISION_TEXT_CLASS.block}
				/>
			</ElectricBorder>
		);
	}
	return <Stat label="Blocked" value="0" />;
}

function SessionHeader({ summary, blockRate }: { summary: SessionSummary; blockRate: number }) {
	return (
		<header className="flex flex-col gap-2">
			<div className="flex items-center gap-3 text-[11px] font-mono text-[var(--color-fg-3)]">
				<span className="inline-block shrink-0">
					<ClickSpark sparkColor="var(--ss-brand)">
						<a
							href="/sessions"
							data-tutorial="sd-back"
							className="hover:underline"
						>
							← Sessions
						</a>
					</ClickSpark>
				</span>
				<span className="text-[var(--color-fg-4)]">/</span>
				<span className="text-[var(--color-fg-1)] font-semibold">
					{summary.agent_id}
				</span>
			</div>
			<div className="flex flex-wrap items-end justify-between gap-3">
				<div>
					<h1 className="text-lg font-semibold">
						{summary.client}{" "}
						<span className="text-[var(--color-fg-3)] font-mono text-[14px] ml-2">
							{summary.agent_id}
						</span>
					</h1>
					<p className="text-[11px] font-mono text-[var(--color-fg-3)] mt-1 break-all">
						{summary.session_id ?? "(no session_id — solo bucket)"}
					</p>
				</div>
				<div className="flex flex-wrap items-center gap-3 text-[11px] font-mono">
					<StatusPill
						tone={summary.is_active ? "ok" : "idle"}
						pulse={summary.is_active}
					>
						{summary.is_active ? "Live" : "Closed"}
					</StatusPill>
					<Stat
						label="Evals"
						value={<CountUp to={summary.evals} separator="," duration={0.6} />}
					/>
					<BlockedStat summary={summary} blockRate={blockRate} />
					<Stat
						label="Asked"
						value={<CountUp to={summary.asked} separator="," duration={0.6} />}
						color={DECISION_TEXT_CLASS.ask}
					/>
					<Stat label="Started" value={fmtTs(summary.started_at)} />
					<Stat label="Duration" value={fmtDuration(summary.duration_s)} />
				</div>
			</div>
		</header>
	);
}

interface SessionPanelsProps {
	summary: SessionSummary;
	toolBuckets: number;
	toolRows: BarRow[];
	ruleRows: BarRow[];
	latency: SessionDetail["latency"];
}

function SessionPanels({ summary, toolBuckets, toolRows, ruleRows, latency }: SessionPanelsProps) {
	return (
		<div className="grid grid-cols-1 @lg:grid-cols-2 @3xl:grid-cols-4 gap-3">
			<Section title="Decisions" hint={`${summary.evals} evals`}>
				<DecisionDonut
					allowed={summary.allowed}
					blocked={summary.blocked}
					asked={summary.asked}
					forced={summary.forced}
				/>
			</Section>
			<Section title="Top tools" hint={`${toolBuckets} buckets`}>
				<HorizontalBars rows={toolRows} emptyMessage="No tool activity." />
			</Section>
			<Section
				title="Top rules"
				hint={`${ruleRows.length} rule${ruleRows.length === 1 ? "" : "s"}`}
			>
				<HorizontalBars
					rows={ruleRows}
					emptyMessage={noRuleMessage(summary.evals)}
				/>
			</Section>
			<Section title="Latency" hint="duration buckets">
				<LatencyHistogram latency={latency} />
			</Section>
		</div>
	);
}

function detailLists(data: SessionDetail) {
	const {
		audit = [] as SessionDetail["audit"],
		latency = [] as SessionDetail["latency"],
	} = data;
	return { audit, latency };
}

function sessionEarlyView(
	sessionKey: string,
	data: SessionDetail | null,
	loading: boolean,
	error: string | null,
): React.ReactElement | null {
	if (error) {
		return (
			<SessionNotFound
				sessionKey={sessionKey}
				reason={deriveSessionErrorReason(error)}
			/>
		);
	}
	if (loading && !data) return <LoadingSession sessionKey={sessionKey} />;
	if (!data?.summary) {
		return (
			<SessionNotFound sessionKey={sessionKey} reason={MALFORMED_SESSION_REASON} />
		);
	}
	return null;
}

export function SessionDetailPage({ sessionKey }: SessionDetailPageProps) {
	const liveTick = useLiveRefetch(["activity-updated"]);
	const [lastActive, setLastActive] = useState(false);
	const url = `/api/json/sessions/detail?session_key=${encodeURIComponent(
		sessionKey,
	)}&audit_limit=500`;
	const { data, loading, error } = useFetch<SessionDetail>(url, [
		lastActive ? liveTick : 0,
	]);
	useEffect(() => {
		setLastActive(Boolean(data?.summary?.is_active));
	}, [data?.summary?.is_active]);

	const toolRows = useMemo(() => toolRowsOf(data), [data]);
	const ruleRows = useMemo(() => ruleRowsOf(data), [data]);

	const early = sessionEarlyView(sessionKey, data, loading, error);
	if (early) return early;
	if (!data) return null;

	const { audit, latency } = detailLists(data);
	const summary = clampSummary(data.summary);
	const blockRate = blockRateOf(summary);

	return (
		<div className="@container flex flex-col gap-4 p-4 h-full min-h-0">
			<SessionHeader summary={summary} blockRate={blockRate} />

			<SessionPanels
				summary={summary}
				toolBuckets={toolBucketCount(data)}
				toolRows={toolRows}
				ruleRows={ruleRows}
				latency={latency}
			/>

			<div data-tutorial="sd-audit" className="flex-1 min-h-[400px]">
				<AuditLogPanel
					sessionKey={sessionKey}
					entries={audit}
					loading={loading}
					error={null}
					playingIndex={-1}
				/>
			</div>
		</div>
	);
}

function Stat({
	label,
	value,
	color,
}: {
	label: string;
	value: React.ReactNode;
	color?: string;
}) {
	return (
		<div className="flex flex-col">
			<span className="text-[10px] uppercase tracking-wide text-[var(--color-fg-4)]">
				{label}
			</span>
			<span className={`tabular-nums ${color ?? "text-[var(--color-fg-1)]"}`}>
				{value}
			</span>
		</div>
	);
}
