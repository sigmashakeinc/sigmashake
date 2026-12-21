import { useEffect, useMemo, useState } from "react";
import { ClickSpark, CountUp } from "../components/bits";
import { Feed, FeedMessage } from "../components/shell/FeedMessage";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/field";
import { useFetch } from "../hooks/useFetch";
import {
	MIN_DEBOUNCE_MS,
	SLOW_REFETCH_GAP_MS,
	useLiveRefetch,
} from "../hooks/useLiveRefetch";
import { useActiveProject, withProject } from "../hooks/useActiveProject";

interface SessionListEntry {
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
	top_tool: string | null;
	top_rule: string | null;
	is_active: boolean;
	project_id: string;
	project_label: string;
}

interface SessionsListEnvelope {
	sessions: SessionListEntry[];
	total: number;
	limit: number;
	offset: number;
}

const PAGE_SIZE = 100;
const CLIENT_BADGE_VARIANT: Record<
	string,
	"amber" | "blue" | "green" | "purple" | "outline" | "gray"
> = {
	"claude-code": "amber",
	cursor: "blue",
	copilot: "green",
	antigravity: "purple",
	codex: "outline",
	pi: "amber",
	generic: "gray",
};

const TIME_FMT = new Intl.DateTimeFormat("en-US", {
	hour: "2-digit",
	minute: "2-digit",
	hour12: false,
});
const DAY_FMT = new Intl.DateTimeFormat("en-US", {
	month: "short",
	day: "numeric",
});

function fmtTs(epochS: number, now: Date = new Date()): string {
	if (!epochS) return "—";
	const d = new Date(epochS * 1000);
	const time = TIME_FMT.format(d);
	if (d.toDateString() === now.toDateString()) return `Today ${time}`;
	const y = new Date(now);
	y.setDate(y.getDate() - 1);
	if (d.toDateString() === y.toDateString()) return `Yesterday ${time}`;
	return `${DAY_FMT.format(d)} ${time}`;
}

function fmtDuration(s: number): string {
	if (s < 1) return "—";
	if (s < 60) return `${s}s`;
	if (s < 3600) return `${Math.floor(s / 60)}m`;
	const h = Math.floor(s / 3600);
	const m = Math.floor((s % 3600) / 60);
	return m > 0 ? `${h}h ${m}m` : `${h}h`;
}

function ClientBadge({ client }: { client: string }) {
	return (
		<Badge
			variant={CLIENT_BADGE_VARIANT[client] ?? "gray"}
			className="font-mono uppercase tracking-wide"
		>
			{client}
		</Badge>
	);
}

export function SessionMessage({
	session,
	selected,
	onOpen,
	now,
}: {
	session: SessionListEntry;
	selected: boolean;
	onOpen: () => void;
	now?: Date;
}) {
	const evals = Math.max(0, session.evals);
	const allowed = Math.max(0, session.allowed);
	const blocked = Math.max(0, session.blocked);
	const asked = Math.max(0, session.asked);
	const blockRatePct = evals > 0 ? Math.round((blocked / evals) * 1000) / 10 : 0;
	return (
		<FeedMessage
			avatar={session.is_active ? "●" : "○"}
			tone={session.is_active ? 3 : undefined}
			name={<span className="font-mono">{session.agent_id}</span>}
			time={fmtTs(session.started_at, now)}
			body={
				<span className="flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-[12px]">
					<ClientBadge client={session.client} />
					<span>{session.is_active ? "Live" : "Closed"}</span>
					<span>{fmtDuration(Math.max(0, session.duration_s))}</span>
					<span>{evals.toLocaleString()} evals</span>
					<span className="text-[var(--ds-decision-allow)]">{allowed.toLocaleString()} allowed</span>
					<span className={blocked > 0 ? "text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2" : ""}>
						{blocked.toLocaleString()} blocked
						{blockRatePct > 0 && ` (${blockRatePct}%)`}
					</span>
					<span className="text-[var(--ds-decision-ask)]">{asked.toLocaleString()} asked</span>
					{session.top_tool && <span title="Top tool">{session.top_tool}</span>}
					{session.top_rule && <span title="Top rule">{session.top_rule}</span>}
				</span>
			}
			selected={selected}
			onOpen={onOpen}
			openText="Inspect"
			openLabel={`Open the inspector of session ${session.agent_id}`}
			data-decision={blocked > 0 ? "block" : undefined}
		/>
	);
}

function SessionsLoadingRow() {
	return (
		<p
			role="status"
			aria-busy="true"
			className="px-3 py-6 text-center text-[12px] text-[var(--color-fg-4)]"
		>
			Loading sessions…
		</p>
	);
}

export function SessionsErrorRow({
	error,
	hasList,
	onRetry,
}: {
	error: string;
	hasList: boolean;
	onRetry: () => void;
}) {
	const message = error.replace(/\.$/, "");
	const lastList = hasList ? " Showing the last list." : "";
	return (
		<div
			role="alert"
			className="flex flex-wrap items-center justify-center gap-3 px-3 py-6 text-center text-[12px] text-[var(--ds-text-primary)] border-l-2 border-l-[var(--ds-decision-block)]"
		>
			<span>{`Failed to load sessions: ${message}.${lastList}`}</span>
			<Button type="button" variant="secondary" size="sm" onClick={onRetry}>
				Retry
			</Button>
		</div>
	);
}

function SessionsEmptyRow({
	hasSessions,
	filter,
}: {
	hasSessions: boolean;
	filter: string;
}) {
	return (
		<div className="bits-empty-state-surface flex min-h-[72px] items-center justify-center px-3 py-6 text-center text-[12px] text-[var(--color-fg-4)]">
			<span className="relative z-10">
				{hasSessions
					? `No sessions match "${filter}".`
					: "No sessions recorded yet."}
			</span>
		</div>
	);
}

function useHeldError(loading: boolean, error: string | null): string | null {
	const [held, setHeld] = useState<string | null>(null);
	let next = held;
	if (error !== null) next = error;
	else if (!loading) next = null;
	if (next !== held) setHeld(next);
	return next;
}

export function SessionsStatus({
	loading,
	error,
	loaded,
	sessionCount,
	shownCount,
	filter,
	onRetry,
}: {
	loading: boolean;
	error: string | null;
	loaded: boolean;
	sessionCount: number;
	shownCount: number;
	filter: string;
	onRetry: () => void;
}) {
	const shownError = useHeldError(loading, error);
	return (
		<>
			{loading && !loaded && shownError === null && <SessionsLoadingRow />}
			{shownError !== null && (
				<SessionsErrorRow
					error={shownError}
					hasList={shownCount > 0}
					onRetry={onRetry}
				/>
			)}
			{shownError === null && loaded && shownCount === 0 && (
				<SessionsEmptyRow hasSessions={sessionCount > 0} filter={filter} />
			)}
		</>
	);
}

export function SessionsPage({
	selectedKey,
	onOpenSession,
}: {
	selectedKey: string | null;
	onOpenSession: (key: string, label: string) => void;
}) {
	const now = new Date();
	const { activeProject } = useActiveProject();
	const [offset, setOffset] = useState(0);
	const [filter, setFilter] = useState("");

	useEffect(() => {
		setOffset(0);
	}, [activeProject]);

	const liveTick = useLiveRefetch(
		["activity-updated"],
		MIN_DEBOUNCE_MS,
		SLOW_REFETCH_GAP_MS,
	);

	const url = withProject(
		`/api/json/sessions/list?limit=${PAGE_SIZE}&offset=${offset}`,
		activeProject,
	);
	const { data, loading, error, refetch } = useFetch<SessionsListEnvelope>(
		url,
		[liveTick, activeProject],
	);

	const sessions = data?.sessions ?? [];
	const total = data?.total ?? 0;

	const filtered = useMemo(() => {
		if (!filter.trim()) return sessions;
		const q = filter.toLowerCase();
		return sessions.filter(
			(s) =>
				s.session_key.toLowerCase().includes(q) ||
				s.client.toLowerCase().includes(q) ||
				(s.top_tool ?? "").toLowerCase().includes(q) ||
				(s.top_rule ?? "").toLowerCase().includes(q),
		);
	}, [sessions, filter]);

	const activeCount = sessions.filter((s) => s.is_active).length;
	const totalEvals = sessions.reduce((s, r) => s + Math.max(0, r.evals), 0);
	const totalBlocked = sessions.reduce(
		(s, r) => s + Math.max(0, r.blocked),
		0,
	);
	const blockRate =
		totalEvals > 0 ? Math.round((totalBlocked / totalEvals) * 1000) / 10 : 0;

	return (
		<div className="flex flex-col gap-4 p-4">
			<header className="flex flex-col gap-2">
				<div className="flex flex-wrap items-center justify-between gap-2">
					<div>
						<h1 className="text-lg font-semibold">Sessions</h1>
						<p className="text-[12px] text-[var(--color-fg-3)] mt-1">
							Every AI agent session recorded by the daemon. Click a row to open
							its inspector — graph, charts, and full audit log.
						</p>
					</div>
					<div className="flex items-center gap-3 text-[11px] font-mono text-[var(--color-fg-3)]">
						<span>
							<span className="text-[var(--color-fg-1)] font-semibold">
								<CountUp to={total} separator="," duration={0.8} />
							</span>{" "}
							total
						</span>
						<span className="text-[var(--color-fg-4)]">·</span>
						<span>
							<span className="text-[var(--ds-decision-allow)] font-semibold">
								<CountUp to={activeCount} duration={0.6} />
							</span>{" "}
							active
						</span>
						<span className="text-[var(--color-fg-4)]">·</span>
						<span>
							<span className="text-[var(--color-fg-1)] font-semibold">
								<CountUp to={totalEvals} separator="," duration={0.8} />
							</span>{" "}
							evals on page
						</span>
						<span className="text-[var(--color-fg-4)]">·</span>
						<span>
							<span
								className={
									blockRate > 0
										? "text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2 font-semibold"
										: "text-[var(--ds-decision-allow)]"
								}
							>
								{blockRate}%
							</span>{" "}
							blocked
						</span>
					</div>
				</div>
				<div className="flex items-center gap-2">
					<Input
						data-tutorial="sessions-filter"
						type="search"
						controlSize="sm"
						aria-label="Filter sessions"
						value={filter}
						onChange={(e) => setFilter(e.target.value)}
						placeholder="Filter by client, session, tool, or rule…"
						className="flex-1 font-mono"
					/>
					<span className="inline-block shrink-0">
						<ClickSpark sparkColor="var(--ss-brand)">
							<Button
								data-tutorial="sessions-refresh"
								type="button"
								variant="secondary"
								size="sm"
								title="Refresh the sessions list"
								onClick={() => refetch()}
								className="font-mono uppercase tracking-wide"
							>
								Refresh
							</Button>
						</ClickSpark>
					</span>
				</div>
			</header>

			<SessionsStatus
				loading={loading}
				error={error}
				loaded={data !== null}
				sessionCount={sessions.length}
				shownCount={filtered.length}
				filter={filter}
				onRetry={() => refetch()}
			/>
			{filtered.length > 0 && (
				<Feed label="Sessions" data-tutorial="sessions-table">
					{filtered.map((s) => (
						<SessionMessage
							key={s.session_key}
							session={s}
							selected={s.session_key === selectedKey}
							onOpen={() => onOpenSession(s.session_key, s.agent_id)}
							now={now}
						/>
					))}
				</Feed>
			)}

			{total > PAGE_SIZE && (
				<footer className="flex items-center justify-between text-[11px] font-mono text-[var(--color-fg-3)]">
					<span>
						{offset + 1}–{Math.min(offset + PAGE_SIZE, total)} of{" "}
						{total.toLocaleString()}
					</span>
					<div className="flex items-center gap-2">
						<Button type="button" variant="secondary" size="sm" disabled={offset === 0} title="Go to the previous page of sessions" onClick={() => setOffset(Math.max(0, offset - PAGE_SIZE))}>
							← Prev
						</Button>
						<Button type="button" variant="secondary" size="sm" disabled={offset + PAGE_SIZE >= total} title="Go to the next page of sessions" onClick={() => setOffset(offset + PAGE_SIZE)}>
							Next →
						</Button>
					</div>
				</footer>
			)}
		</div>
	);
}
