import {
	type CSSProperties,
	type ReactNode,
	useCallback,
	useEffect,
	useState,
} from "react";
import { ClickSpark } from "../components/bits";
import { csrfHeaders } from "../lib/csrf";
import { AGENT_LOGO_VIEWBOX } from "./terminalHome/agentLogos";
import { clearHomeCache, readHomeCache, writeHomeCache } from "./terminalHome/cache";
import { InfoIcon, TerminalIcon } from "./terminalHome/Icons";
import { agentMark } from "./terminalHome/meta";
import {
	formatCompactCount,
	formatDuration,
	formatRelative,
	formatSince,
	formatTokens,
	MAX_HOME_CARDS,
	parseTerminalHome,
	periodCaption,
	periodNoun,
	sessionStatus,
	sessionSubtitle,
	sessionTitle,
	sparkline,
	TERMINAL_HOME_ENDPOINT,
	tokenShare,
	type HomeDay,
	type HomeSession,
	type HomeSources,
	type HomeTotals,
	type SourceState,
	type TerminalHome,
	trend,
	type Trend,
} from "./terminalHome/model";
import {
	CARD_RADIUS,
	COMPACT,
	FOCUS_RING,
	HAIRLINE,
	MOTION,
	PANEL_RADIUS,
	SKELETON,
	SURFACE,
	TEXT_MUTED,
	TEXT_PRIMARY,
	TEXT_SECONDARY,
} from "./terminalHome/style";
import { YearHeatmap } from "./terminalHome/YearHeatmap";

const POLL_MS = 15_000;
const FAST_POLL_MS = 10_000;
const CLOCK_MS = 30_000;
const CARD_FRAME = `min-w-0 overflow-hidden ${CARD_RADIUS} ${HAIRLINE} ${SURFACE} ${TEXT_PRIMARY}`;
const PANEL = `${PANEL_RADIUS} ${HAIRLINE} p-4`;
const METRIC_TILE = `flex min-h-[96px] min-w-0 flex-col justify-between overflow-hidden ${CARD_RADIUS} ${HAIRLINE} ${SURFACE} px-3 py-2 lg:min-h-0 lg:flex-1`;
const CARD_GRID =
	"grid min-h-0 grid-cols-1 gap-2 sm:grid-cols-2 lg:h-full lg:grid-cols-4 lg:grid-rows-[minmax(0,1fr)_minmax(0,1fr)]";
const LIVE_LOADING = "Loading sessions";
const LIVE_ERROR = "Could not load sessions";
const ELLIPSIS: CSSProperties = { whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" };

type TrendKey = "sessions" | "tokens" | "lands";

function navigateTo(href: string): void {
	history.pushState(null, "", href);
	window.dispatchEvent(new PopStateEvent("popstate"));
}

function sessionHref(id: string): string {
	return `/terminal?session=${encodeURIComponent(id)}`;
}

const UNKNOWN_AGENT = "Unknown agent";

function LogoGlyph({ path, source }: { path: string; source: string }) {
	return (
		<svg
			viewBox={AGENT_LOGO_VIEWBOX}
			width={16}
			height={16}
			fill="currentColor"
			aria-hidden="true"
			data-logo-source={source}
			className="shrink-0"
		>
			<path d={path} />
		</svg>
	);
}

function AgentMark({ agent }: { agent: string }) {
	const mark = agentMark(agent);
	const unknown = mark.id === "generic";
	const label = unknown ? UNKNOWN_AGENT : mark.label;
	return (
		<span
			role="img"
			aria-label={label}
			title={label}
			className={`inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-[var(--ss-radius-sm)] border border-[var(--color-line-2)] bg-[var(--color-surface-3)] text-xs font-medium ${TEXT_PRIMARY}`}
		>
			{unknown ? <TerminalIcon /> : mark.logo === null ? mark.letters : <LogoGlyph path={mark.logo.path} source={mark.logo.source} />}
		</span>
	);
}

function StatusLabel({ session, now }: { session: HomeSession; now: number }) {
	const active = sessionStatus(session.updated, now) === "active";
	return (
		<span className={`inline-flex shrink-0 items-center gap-2 text-xs ${TEXT_SECONDARY}`}>
			<span
				aria-hidden="true"
				className="inline-block h-2 w-2 rounded-full"
				style={{ background: active ? "var(--ds-decision-allow)" : "var(--ds-text-muted)" }}
			/>
			{active ? "Active" : "Idle"}
		</span>
	);
}

function Kpi({ label, value, title }: { label: string; value: string; title: string }) {
	return (
		<span className="flex min-w-0 flex-col">
			<span className={`ss-truncate text-xs ${TEXT_MUTED}`} style={ELLIPSIS}>
				{label}
			</span>
			<span className={`ss-num text-base font-medium leading-5 ${TEXT_PRIMARY} [@media(min-height:900px)]:text-xl [@media(min-height:900px)]:leading-7`} title={title}>
				{value}
			</span>
		</span>
	);
}

const NO_PROJECT = "No project";

function secondLine(id: string, name: string, subtitle: string): string {
	if (subtitle === "") return NO_PROJECT;
	if (subtitle === name) return `Session ${id.slice(-8)}`;
	return subtitle;
}

function shareLabel(share: number): string {
	if (share > 0 && share < 0.01) return "<1%";
	return `${Math.round(share * 100)}%`;
}

function TokenMeter({ share, title }: { share: number; title: string }) {
	const width = share > 0 ? Math.max(2, Math.round(share * 100)) : 0;
	return (
		<span aria-hidden="true" title={title} className={`${COMPACT} flex shrink-0 items-center gap-2`}>
			<span className="block h-1 min-w-0 flex-1 overflow-hidden rounded-full bg-[var(--color-surface-3)]">
				<span
					className="block h-full rounded-full bg-[var(--ds-text-muted)]"
					style={{ width: `${width}%` }}
				/>
			</span>
			<span className={`ss-num hidden text-xs ${TEXT_MUTED} [@media(min-height:900px)]:inline`}>
				{shareLabel(share)}
			</span>
		</span>
	);
}

function SessionCard({
	session,
	now,
	maxTokens,
}: {
	session: HomeSession;
	now: number;
	maxTokens: number;
}) {
	const mark = agentMark(session.agent);
	const name = sessionTitle(session, mark.label === "Agent" ? "" : mark.label);
	const subtitle = sessionSubtitle(session);
	const detail = secondLine(session.id, name, subtitle);
	const tokensFull = `${session.tokens.toLocaleString("en-US")} tokens`;
	const share = tokenShare(session.tokens, maxTokens);
	return (
		<button
			type="button"
			data-session-card="true"
			onClick={() => navigateTo(sessionHref(session.id))}
			className={`${CARD_FRAME} ${FOCUS_RING} ${MOTION} flex min-h-[44px] flex-col gap-2 px-3 py-2 text-left hover:border-[var(--color-line-2)] hover:bg-[var(--color-surface-2)] lg:h-full lg:min-h-0`}
		>
			<span className="flex min-w-0 flex-col gap-1">
				<span className="flex min-w-0 items-center justify-between gap-2">
					<span
						title={name}
						className={`ss-truncate min-w-0 flex-1 text-sm font-medium ${TEXT_PRIMARY}`}
						style={ELLIPSIS}
					>
						{name}
					</span>
					<StatusLabel session={session} now={now} />
				</span>
				<span
					title={detail === NO_PROJECT ? undefined : detail}
					className={`ss-truncate font-mono text-xs ${TEXT_MUTED}`}
					style={ELLIPSIS}
				>
					{detail}
				</span>
			</span>
			<span className="grid min-w-0 grid-cols-3 gap-2">
				<Kpi label="Tools" value={formatCompactCount(session.toolCalls)} title={`${session.toolCalls.toLocaleString("en-US")} tool calls`} />
				<Kpi label="Duration" value={formatDuration(session.created, now)} title={`Started ${session.created}`} />
				<Kpi label="Tokens" value={formatTokens(session.tokens)} title={tokensFull} />
			</span>
			<TokenMeter share={share} title={`${shareLabel(share)} of the busiest session's tokens`} />
			<span className="mt-auto flex min-w-0 items-center justify-between gap-2">
				<span
					className={`ss-num min-w-0 text-xs ${TEXT_MUTED}`}
					title={session.updated === "" ? undefined : `Last activity ${session.updated}`}
				>
					{`Last activity ${formatRelative(session.updated, now)}`}
				</span>
				<AgentMark agent={session.agent} />
			</span>
		</button>
	);
}

function SkeletonBar({ className }: { className: string }) {
	return <span className={`block rounded-[var(--ss-radius-xs)] ${SKELETON} ${className}`} />;
}

function SkeletonCard() {
	return (
		<div
			aria-hidden="true"
			className={`${CARD_FRAME} flex min-h-[88px] flex-col gap-2 px-3 py-2 lg:h-full lg:min-h-0`}
		>
			<SkeletonBar className="h-4 w-2/3" />
			<SkeletonBar className="h-3 w-1/3" />
			<SkeletonBar className="mt-auto h-6 w-full" />
		</div>
	);
}

function Notice({ children, action }: { children: ReactNode; action?: ReactNode }) {
	return (
		<div
			className={`${PANEL} flex min-h-[120px] flex-col items-center justify-center gap-3 text-center text-sm ${TEXT_SECONDARY} lg:h-full lg:min-h-0`}
		>
			<p>{children}</p>
			{action}
		</div>
	);
}

function ActionButton({ onClick, children }: { onClick: () => void; children: ReactNode }) {
	return (
		<ClickSpark sparkColor="var(--color-brand)">
			<button
				type="button"
				onClick={onClick}
				className={`${MOTION} ${FOCUS_RING} min-h-[44px] rounded-[var(--ss-radius-md)] border border-[var(--color-line-2)] bg-[var(--color-surface-2)] px-3 py-1 text-sm ${TEXT_PRIMARY} hover:bg-[var(--color-surface-3)] lg:min-h-8`}
			>
				{children}
			</button>
		</ClickSpark>
	);
}

function formatCount(key: TrendKey, value: number): string {
	return key === "tokens" ? formatTokens(value) : formatCompactCount(value);
}

function trendLine(t: Trend): string {
	if (t.deltaPct === null) return "— vs prior 30d";
	if (t.deltaPct > 0) return `▲ +${t.deltaPct}% vs prior 30d`;
	if (t.deltaPct < 0) return `▼ -${Math.abs(t.deltaPct)}% vs prior 30d`;
	return "0% vs prior 30d";
}

function Sparkline({ values }: { values: readonly number[] }) {
	const width = 100;
	const height = 24;
	const max = Math.max(1, ...values);
	const step = values.length > 1 ? width / (values.length - 1) : 0;
	const points = values
		.map((v, i) => `${(i * step).toFixed(1)},${(height - 2 - (v / max) * (height - 4)).toFixed(1)}`)
		.join(" ");
	return (
		<svg
			viewBox={`0 0 ${width} ${height}`}
			preserveAspectRatio="none"
			aria-hidden="true"
			className="block h-6 min-w-0 max-w-24 flex-1"
		>
			<polyline
				points={points}
				fill="none"
				style={{ stroke: "var(--ds-text-secondary)" }}
				strokeWidth={1.5}
				strokeLinecap="round"
				strokeLinejoin="round"
				vectorEffect="non-scaling-stroke"
			/>
		</svg>
	);
}

interface AllTimeInfo {
	state: SourceState | null;
	since: string;
}

interface MetricTileProps {
	label: string;
	metricKey: TrendKey;
	totals: HomeTotals;
	state: SourceState;
	days: readonly HomeDay[];
	allTime?: AllTimeInfo;
}

function allTimeShown(metricKey: TrendKey, totals: HomeTotals, allTime: AllTimeInfo | undefined): boolean {
	return metricKey === "tokens" && allTime !== undefined && allTime.state === "ok" && totals.tokensAllTime > 0;
}

function TileHeader({ label, caption, always }: { label: string; caption: string; always: boolean }) {
	return (
		<span className="flex min-w-0 items-baseline justify-between gap-2">
			<span className={`ss-truncate text-xs ${TEXT_SECONDARY}`} title={`${label}, ${caption}`} style={ELLIPSIS}>
				{label}
			</span>
			<span
				className={`ss-truncate shrink text-xs ${TEXT_MUTED} ${always ? "" : "hidden min-[1600px]:inline"}`}
				style={ELLIPSIS}
			>
				{caption}
			</span>
		</span>
	);
}

function allTimeLine(totals: HomeTotals, days: readonly HomeDay[], state: SourceState, since: string): string {
	const parts: string[] = [];
	if (since !== "") parts.push(`Since ${formatSince(since)}`);
	if (state === "ok") parts.push(`${formatTokens(totals.tokens)} ${periodNoun(days)}`);
	return parts.join(" · ");
}

function AllTimeBody({
	totals,
	days,
	state,
	since,
}: {
	totals: HomeTotals;
	days: readonly HomeDay[];
	state: SourceState;
	since: string;
}) {
	const line = allTimeLine(totals, days, state, since);
	const titleParts = [since === "" ? "All time" : `All time since ${since}`];
	if (state === "ok") {
		titleParts.push(`${totals.tokens.toLocaleString("en-US")} tokens ${periodNoun(days)}`);
		titleParts.push(trendLine(trend(days, "tokens")));
	}
	return (
		<>
			<span className="flex min-w-0 items-center justify-between gap-2">
				<span
					className={`ss-num shrink-0 text-xl font-medium leading-6 ${TEXT_PRIMARY}`}
					title={`${totals.tokensAllTime.toLocaleString("en-US")} tokens all time`}
				>
					{formatTokens(totals.tokensAllTime)}
				</span>
				<Sparkline values={sparkline(days, "tokens")} />
			</span>
			<span className={`ss-truncate text-xs ${TEXT_SECONDARY}`} title={titleParts.join(". ")} style={ELLIPSIS}>
				{line === "" ? "All time" : line}
			</span>
		</>
	);
}

function allTimeNote(allTime: AllTimeInfo | undefined, metricKey: TrendKey, line: string): ReactNode {
	if (metricKey !== "tokens" || allTime === undefined) return null;
	if (allTime.state === "pending") {
		return (
			<span aria-busy="true" className={`ss-truncate text-xs ${TEXT_MUTED}`} title={line} style={ELLIPSIS}>
				All-time total loading
			</span>
		);
	}
	if (allTime.state === "unavailable") {
		return (
			<span className={`ss-truncate text-xs ${TEXT_MUTED}`} title={line} style={ELLIPSIS}>
				All-time total unavailable
			</span>
		);
	}
	return null;
}

function TileBody({ metricKey, totals, days, state, allTime }: Omit<MetricTileProps, "label">) {
	if (allTimeShown(metricKey, totals, allTime) && allTime !== undefined) {
		return <AllTimeBody totals={totals} days={days} state={state} since={allTime.since} />;
	}
	if (state === "pending") {
		return (
			<span aria-busy="true" className="flex min-w-0 flex-1 flex-col justify-center gap-2">
				<SkeletonBar className="h-6 w-1/2" />
				<SkeletonBar className="h-3 w-3/4" />
			</span>
		);
	}
	if (state === "unavailable") {
		return (
			<span className={`flex min-w-0 flex-1 items-center gap-2 text-xs ${TEXT_SECONDARY}`}>
				<InfoIcon />
				<span className="min-w-0">
					<span className="block">Source unavailable</span>
					<span className={`block ${TEXT_MUTED}`}>Retrying automatically</span>
				</span>
			</span>
		);
	}
	const line = trendLine(trend(days, metricKey));
	const value = formatCount(metricKey, totals[metricKey]);
	const note = allTimeNote(allTime, metricKey, line);
	return (
		<>
			<span className="flex min-w-0 items-center justify-between gap-2">
				<span
					className={`ss-num shrink-0 text-xl font-medium leading-6 ${TEXT_PRIMARY}`}
					title={totals[metricKey].toLocaleString("en-US")}
				>
					{value}
				</span>
				<Sparkline values={sparkline(days, metricKey)} />
			</span>
			{note === null ? (
				<span className={`ss-truncate text-xs ${TEXT_SECONDARY}`} title={line} style={ELLIPSIS}>
					{line}
				</span>
			) : (
				note
			)}
		</>
	);
}

function MetricTile({ label, metricKey, totals, state, days, allTime }: MetricTileProps) {
	const allTimeOn = allTimeShown(metricKey, totals, allTime);
	return (
		<div className={METRIC_TILE}>
			<TileHeader label={label} caption={allTimeOn ? "All time" : periodCaption(days)} always={allTimeOn} />
			<TileBody metricKey={metricKey} totals={totals} days={days} state={state} allTime={allTime} />
		</div>
	);
}

function SessionsArea({
	data,
	error,
	now,
	onRetry,
}: {
	data: TerminalHome | null;
	error: string | null;
	now: number;
	onRetry: () => void;
}) {
	if (data === null) {
		if (error === null) return <SkeletonGrid />;
		return (
			<Notice action={<ActionButton onClick={onRetry}>Retry</ActionButton>}>
				{`Could not load terminal home. ${error}`}
			</Notice>
		);
	}
	if (data.sessions.length === 0) {
		if (data.sources.sessions === "pending") return <SkeletonGrid />;
		if (data.sources.sessions === "unavailable") {
			return (
				<Notice action={<ActionButton onClick={onRetry}>Retry</ActionButton>}>
					The session source is unavailable. Retrying automatically.
				</Notice>
			);
		}
		return (
			<Notice action={<ActionButton onClick={() => navigateTo("/terminal")}>Open terminal</ActionButton>}>
				No active sessions
			</Notice>
		);
	}
	const maxTokens = Math.max(...data.sessions.map((s) => s.tokens));
	return (
		<div data-session-grid="true" className={CARD_GRID}>
			{data.sessions.map((session) => (
				<SessionCard key={session.id} session={session} now={now} maxTokens={maxTokens} />
			))}
		</div>
	);
}

function SkeletonGrid() {
	return (
		<div role="group" aria-busy="true" aria-label="Loading sessions" className={CARD_GRID}>
			{Array.from({ length: MAX_HOME_CARDS }, (_, i) => (
				<SkeletonCard key={i} />
			))}
		</div>
	);
}

type HomeLoad =
	| { kind: "loading" }
	| { kind: "ready"; home: TerminalHome; cached: boolean }
	| { kind: "error"; message: string };

async function readRefusalBody(res: Response): Promise<unknown> {
	try {
		return await res.json();
	} catch {
		return null;
	}
}

function isObject(value: unknown): value is Record<string, unknown> {
	return typeof value === "object" && value !== null;
}

function refusalDetail(body: unknown): string {
	const error = isObject(body) ? body["error"] : undefined;
	return typeof error === "string" && error !== "" ? ` ${error}` : "";
}

async function refusedLoad(res: Response): Promise<HomeLoad> {
	const body = await readRefusalBody(res);
	return {
		kind: "error",
		message: `Terminal home was refused (HTTP ${res.status}).${refusalDetail(body)}`,
	};
}

async function loadHome(signal: AbortSignal): Promise<HomeLoad> {
	const res = await fetch(TERMINAL_HOME_ENDPOINT, {
		signal,
		headers: { ...csrfHeaders() },
		credentials: "same-origin",
		cache: "no-store",
	});
	if (res.status === 401 || res.status === 403) clearHomeCache();
	if (res.status === 403) return refusedLoad(res);
	if (!res.ok) return { kind: "error", message: `Request failed (HTTP ${res.status}).` };
	const home = parseTerminalHome(await res.json());
	if (home === null) {
		return { kind: "error", message: "The daemon returned an unexpected response." };
	}
	writeHomeCache(home, Date.now());
	return { kind: "ready", home, cached: false };
}

function initialLoad(): HomeLoad {
	const home = readHomeCache(Date.now());
	return home === null ? { kind: "loading" } : { kind: "ready", home, cached: true };
}

function needsFastRefresh(load: HomeLoad): boolean {
	if (load.kind !== "ready" || load.cached) return false;
	const s = load.home.sources;
	return (
		load.home.stale ||
		s.sessions === "pending" ||
		s.tokens === "pending" ||
		s.lands === "pending" ||
		s.tokensAllTime === "pending"
	);
}

function useTerminalHome(): { load: HomeLoad; retry: () => void } {
	const [load, setLoad] = useState<HomeLoad>(initialLoad);
	const [attempt, setAttempt] = useState(0);
	const retry = useCallback(() => setAttempt((n) => n + 1), []);

	useEffect(() => {
		const controller = new AbortController();
		loadHome(controller.signal)
			.catch((): HomeLoad | null =>
				controller.signal.aborted ? null : { kind: "error", message: "Could not reach the daemon." },
			)
			.then((next) => {
				if (next !== null && !controller.signal.aborted) setLoad(next);
			});
		return () => controller.abort();
	}, [attempt]);

	const fast = needsFastRefresh(load);
	useEffect(() => {
		if (!fast) return;
		const id = setInterval(() => {
			clearInterval(id);
			retry();
		}, FAST_POLL_MS);
		return () => clearInterval(id);
	}, [fast, load, retry]);

	useEffect(() => {
		const id = setInterval(() => {
			if (document.visibilityState === "visible") retry();
		}, POLL_MS);
		return () => clearInterval(id);
	}, [retry]);

	return { load, retry };
}

function readyMessage(home: TerminalHome): string {
	const n = home.sessions.length;
	if (n === 0 && home.sources.sessions === "pending") return LIVE_LOADING;
	if (n === 0 && home.sources.sessions === "unavailable") return LIVE_ERROR;
	if (n === 0) return "No active sessions";
	return `${n} active ${n === 1 ? "session" : "sessions"}`;
}

function liveMessage(load: HomeLoad): string {
	switch (load.kind) {
		case "loading":
			return LIVE_LOADING;
		case "error":
			return LIVE_ERROR;
		case "ready":
			return load.cached ? LIVE_LOADING : readyMessage(load.home);
	}
}

function metricStates(sources: HomeSources | null): HomeSources {
	return sources ?? { sessions: "pending", tokens: "pending", lands: "pending", tokensAllTime: null };
}

function HeatmapPanel(props: {
	parsed: TerminalHome | null;
	loading: boolean;
	updating: boolean;
}) {
	const { parsed, loading, updating } = props;
	if (parsed === null) {
		return (
			<div
				aria-hidden={loading ? "true" : undefined}
				data-tutorial="home-heatmap"
				className={`${PANEL} flex min-h-[160px] min-w-0 items-center justify-center gap-2 overflow-hidden text-center text-sm ${TEXT_SECONDARY} max-lg:shrink-0 lg:min-h-0 lg:flex-[4_1_0%] ${loading ? SKELETON : SURFACE}`}
			>
				{loading ? null : (
					<>
						<InfoIcon />
						<span className="min-w-0">
							Activity is unavailable until Terminal home loads.
						</span>
					</>
				)}
			</div>
		);
	}
	return (
		<div
			data-tutorial="home-heatmap"
			className={`${PANEL} min-w-0 overflow-hidden max-lg:shrink-0 lg:min-h-0 lg:flex-[4_1_0%]`}
		>
			<YearHeatmap
				days={parsed.days}
				sessionsSince={parsed.sessionsSince}
				states={parsed.sources}
				updating={updating}
			/>
		</div>
	);
}

function MetricTiles(props: { parsed: TerminalHome; states: HomeSources }) {
	const { parsed, states } = props;
	return (
		<>
			<MetricTile label="Sessions created" metricKey="sessions" totals={parsed.totals} state={states.sessions} days={parsed.days} />
			<MetricTile
				label="Tokens used"
				metricKey="tokens"
				totals={parsed.totals}
				state={states.tokens}
				days={parsed.days}
				allTime={{ state: states.tokensAllTime, since: parsed.allTimeSince }}
			/>
			<MetricTile label="Scion lands" metricKey="lands" totals={parsed.totals} state={states.lands} days={parsed.days} />
		</>
	);
}

export function TerminalHomePage() {
	const { load, retry } = useTerminalHome();
	const [now, setNow] = useState(() => Date.now());

	useEffect(() => {
		const id = setInterval(() => setNow(Date.now()), CLOCK_MS);
		return () => clearInterval(id);
	}, []);

	const parsed = load.kind === "ready" ? load.home : null;
	const error = load.kind === "error" ? load.message : null;
	const loading = load.kind === "loading";
	const liveText = liveMessage(load);
	const states = metricStates(parsed === null ? null : parsed.sources);
	const updating = load.kind === "ready" && (load.cached || load.home.stale);

	return (
		<div
			data-tutorial="home-grid"
			data-motion-inside=""
			className="terminal-home-page box-border flex h-full min-h-0 min-w-0 flex-1 flex-col gap-4 overflow-y-auto overflow-x-hidden p-4 lg:grid lg:grid-rows-[minmax(0,1fr)_minmax(0,1fr)] lg:overflow-hidden"
		>
			<h2 className="sr-only">Active sessions and activity</h2>
			<p role="status" aria-live="polite" aria-atomic="true" data-home-live="true" className="sr-only">
				{liveText}
			</p>
			<section
				aria-labelledby="terminal-home-sessions"
				data-home-region="sessions"
				className="min-h-0 min-w-0 overflow-hidden max-lg:shrink-0 lg:grid lg:grid-cols-[minmax(0,1fr)] lg:grid-rows-[minmax(0,1fr)]"
			>
				<h2 id="terminal-home-sessions" className="sr-only">
					Active sessions
				</h2>
				<SessionsArea
					data={parsed}
					error={error}
					now={now}
					onRetry={retry}
				/>
			</section>
			<section
				aria-labelledby="terminal-home-activity"
				data-home-region="activity"
				className="flex min-h-0 min-w-0 flex-col gap-4 overflow-hidden max-lg:shrink-0 lg:flex-row"
			>
				<h2 id="terminal-home-activity" className="sr-only">
					Year activity and totals
				</h2>
				<HeatmapPanel parsed={parsed} loading={loading} updating={updating} />
				<div className="flex min-h-0 min-w-0 flex-col gap-2 max-lg:shrink-0 lg:flex-[1_1_0%]">
					{parsed === null ? null : <MetricTiles parsed={parsed} states={states} />}
				</div>
			</section>
		</div>
	);
}
