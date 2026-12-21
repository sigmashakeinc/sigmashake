import { useLayoutEffect, useMemo, useRef, useState } from "react";
import {
	BandLegend,
	LazyDetails,
	OutlierTable,
	type OutlierRow,
	SeriesChart,
	outlierRows,
} from "../components/anomalies/AnomalyChart";
import {
	type AnomalyReport,
	BAND_NAME,
	type ChartModel,
	type FeedNote,
	type Lane,
	LANE_TITLE,
	WINDOWS,
	type WindowKey,
	buildChart,
	fmtBucket,
	fmtTime,
	hasSamples,
	parseAnomalies,
	parseStrikeHistory,
	parseStrikeTap,
} from "../components/anomalies/anomalyModel";
import { FindingList } from "../components/anomalies/FindingCard";
import { HowToRead } from "../components/anomalies/HowToRead";
import { collectFindings } from "../components/anomalies/findings";
import { ElectricBorder, Noise } from "../components/bits";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Card, CardContent, CardHeader } from "../components/ui/card";
import { Eyebrow } from "../components/ui/section-header";
import { type Band, type ScoredPoint, scoreSeries } from "../lib/anomaly";
import { takeKick } from "../lib/route-prefetch";
import { sharedGetResponse } from "../lib/shared-get";

export const STRIKE_BASE = "http://127.0.0.1:7932";

const TOP_SERIES = 3;

export type PageState =
	| { kind: "loading" }
	| { kind: "unreachable"; message: string }
	| { kind: "ready"; report: AnomalyReport; strike: Lane | null };

type FetchFn = (input: string, init?: RequestInit) => Promise<Response>;

const defaultFetch: FetchFn = (input, init) => globalThis.fetch(input, init);

async function loadStrikeFeed(signal: AbortSignal, doFetch: FetchFn): Promise<FeedNote | null> {
	try {
		const res = await doFetch(`${STRIKE_BASE}/api/feedstatus`, { signal });
		if (!res.ok) return null;
		return parseStrikeTap(await res.json());
	} catch {
		return null;
	}
}

async function loadStrikeLane(signal: AbortSignal, doFetch: FetchFn): Promise<Lane> {
	const lane = (
		status: Lane["status"],
		series: Lane["series"] = [],
		feed: FeedNote | null = null,
	): Lane => ({
		source: "strike",
		status,
		historySince: series[0]?.points[0]?.[0] ?? null,
		series,
		...(feed !== null ? { feed } : {}),
	});
	const feedPromise = loadStrikeFeed(signal, doFetch);
	try {
		const res = await doFetch(`${STRIKE_BASE}/api/posture`, { signal });
		const feed = await feedPromise;
		if (!res.ok) return lane("unreachable", [], feed);
		const series = parseStrikeHistory(await res.json());
		if (series === null) return lane("unreachable", [], feed);
		return lane(hasSamples([series]) ? "ok" : "no-data", [series], feed);
	} catch {
		return lane("unreachable");
	}
}

export async function loadGovAnomalies(
	win: WindowKey,
	signal: AbortSignal,
	doFetch: FetchFn = defaultFetch,
): Promise<PageState> {
	const url = `/api/json/anomalies?window=${win}`;
	let res: Response;
	try {
		res = takeKick(url)
			? await sharedGetResponse(url, "mount", undefined, signal)
			: await doFetch(url, { signal });
	} catch {
		return { kind: "unreachable", message: "The dashboard daemon is unreachable." };
	}
	if (!res.ok) {
		return { kind: "unreachable", message: `The dashboard daemon answered HTTP ${res.status}.` };
	}
	let report: AnomalyReport | null;
	try {
		report = parseAnomalies(await res.json());
	} catch {
		report = null;
	}
	if (report === null) {
		return { kind: "unreachable", message: "The dashboard daemon sent an unexpected answer." };
	}
	return { kind: "ready", report, strike: null };
}

interface ScoredSeries {
	key: string;
	label: string;
	model: ChartModel;
	points: ScoredPoint[];
	rows: OutlierRow[];
}

function scoreLane(lane: Lane): { series: ScoredSeries[]; top: Band; rows: OutlierRow[] } {
	const series: ScoredSeries[] = lane.series.map((s) => {
		const points = scoreSeries(s.points);
		return {
			key: s.key,
			label: s.label,
			model: buildChart(points),
			points,
			rows: outlierRows(s.label, points),
		};
	});
	series.sort((a, b) => b.model.top - a.model.top || b.model.peak - a.model.peak);
	let top: Band = 0;
	for (const s of series) if (s.model.top > top) top = s.model.top;
	return { series, top, rows: series.flatMap((s) => s.rows) };
}

function LaneMessage({ children, dataRole }: { children: string; dataRole?: string }) {
	return (
		<p role="status" data-role={dataRole} className="m-0 text-[12px] text-[var(--ds-text-muted)]">
			{children}
		</p>
	);
}

function laneNote(lane: Lane, bucketS: number | null): string {
	const parts: string[] = [];
	if (bucketS !== null) parts.push(`${fmtBucket(bucketS)} buckets`);
	if (lane.historySince !== null) parts.push(`history since ${fmtTime(lane.historySince)}`);
	return parts.join(" · ");
}

type ScoredLane = ReturnType<typeof scoreLane>;

const STATUS_TEXT: Partial<Record<Lane["status"], string>> = {
	unreachable: "Source unreachable",
	"no-data": "No samples yet",
};

const BAND_VARIANT: Record<Band, "success" | "warning" | "error"> = {
	0: "success",
	1: "warning",
	2: "error",
	3: "error",
};

function StatusMessage({ status }: { status: Lane["status"] }) {
	const text = STATUS_TEXT[status];
	return text === undefined ? null : <LaneMessage>{text}</LaneMessage>;
}

function NoDataState() {
	return (
		<div className="relative overflow-hidden rounded-[var(--ss-radius-md)]">
			<Noise patternAlpha={6} />
			<div className="relative z-10">
				<StatusMessage status="no-data" />
			</div>
		</div>
	);
}

function FeedNotes({ feed }: { feed: FeedNote | undefined }) {
	const gapRows = feed?.gapRows ?? 0;
	return (
		<>
			{feed?.down === true && (
				<LaneMessage dataRole="feed-down">SSG feed down — strike sees no new calls</LaneMessage>
			)}
			{gapRows > 0 && (
				<LaneMessage dataRole="feed-gap">
					{`${gapRows} ${gapRows === 1 ? "call" : "calls"} not observed`}
				</LaneMessage>
			)}
		</>
	);
}

function LaneBadges({ feedDown, ok, top }: { feedDown: boolean; ok: boolean; top: Band }) {
	const showBand = ok && !(feedDown && top === 0);
	return (
		<div className="flex items-center gap-2">
			{feedDown && (
				<span data-role="lane-feed">
					<Badge variant="warning">Feed down</Badge>
				</span>
			)}
			{showBand && (
				<span data-role="lane-band" data-band={top}>
					<Badge variant={BAND_VARIANT[top]}>{BAND_NAME[top]}</Badge>
				</span>
			)}
		</div>
	);
}

function LaneHeader({
	lane,
	note,
	top,
}: {
	lane: Lane;
	note: string;
	top: Band;
}) {
	const ok = lane.status === "ok";
	return (
		<CardHeader>
			<div className="flex flex-col gap-0.5">
				<Eyebrow as="h2">{LANE_TITLE[lane.source]}</Eyebrow>
				{ok && note !== "" && (
					<span className="caption text-[var(--ds-text-secondary)]">{note}</span>
				)}
			</div>
			<LaneBadges feedDown={lane.feed?.down === true} ok={ok} top={top} />
		</CardHeader>
	);
}

function ScoredBody({
	scored,
	source,
	bucketS,
}: {
	scored: ScoredLane;
	source: Lane["source"];
	bucketS: number | null;
}) {
	const rest = scored.series.slice(TOP_SERIES);
	const findings = useMemo(
		() => collectFindings(source, bucketS ?? 0, scored.series),
		[scored, source, bucketS],
	);
	return (
		<>
			{scored.series.slice(0, TOP_SERIES).map((s) => (
				<SeriesChart key={s.key} label={s.label} model={s.model} />
			))}
			{rest.length > 0 && (
				<LazyDetails
					summary={`Show ${rest.length} more series`}
					summaryClassName="cursor-pointer text-[12px] text-[var(--ds-text-secondary)]"
				>
					<div className="flex flex-col gap-3 pt-2">
						{rest.map((s) => (
							<SeriesChart key={s.key} label={s.label} model={s.model} />
						))}
					</div>
				</LazyDetails>
			)}
			<BandLegend />
			<FindingList items={findings} />
			<OutlierTable rows={scored.rows} />
		</>
	);
}

export function LaneCard({ lane, bucketS }: { lane: Lane; bucketS: number | null }) {
	const ok = lane.status === "ok";
	const scored = useMemo(() => (ok ? scoreLane(lane) : null), [lane, ok]);
	return (
		<Card data-lane={lane.source} data-status={lane.status}>
			<LaneHeader lane={lane} note={laneNote(lane, bucketS)} top={scored?.top ?? 0} />
			<CardContent className="flex flex-col gap-3">
				<FeedNotes feed={lane.feed} />
				{lane.status === "no-data" ? <NoDataState /> : <StatusMessage status={lane.status} />}
				{scored !== null && (
					<ScoredBody scored={scored} source={lane.source} bucketS={bucketS} />
				)}
			</CardContent>
		</Card>
	);
}

export function WindowToggle({
	value,
	onChange,
}: {
	value: WindowKey;
	onChange: (w: WindowKey) => void;
}) {
	return (
		<div className="flex gap-2" role="group" aria-label="Time window">
			{WINDOWS.map((w) => (
				<Button
					key={w}
					size="sm"
					variant={w === value ? "primary" : "secondary"}
					aria-pressed={w === value}
					onClick={() => onChange(w)}
				>
					{w}
				</Button>
			))}
		</div>
	);
}

export function AnomaliesView({
	win,
	onWindow,
	onRefresh,
	state,
}: {
	win: WindowKey;
	onWindow: (w: WindowKey) => void;
	onRefresh: () => void;
	state: PageState;
}) {
	return (
		<div className="flex flex-col gap-4">
			{state.kind === "ready" && <HowToRead />}
			<div className="flex flex-wrap items-center justify-between gap-2">
				<WindowToggle value={win} onChange={onWindow} />
				<Button size="sm" variant="secondary" onClick={onRefresh}>
					Refresh
				</Button>
			</div>
			{state.kind === "loading" && (
				<p role="status" aria-busy="true" className="m-0 text-[12px] text-[var(--ds-text-muted)]">
					Loading anomalies…
				</p>
			)}
			{state.kind === "unreachable" && (
				<ElectricBorder color="var(--ds-decision-block)" borderRadius={6} className="!overflow-visible">
					<p role="alert" data-state="unreachable" className="m-0 px-3 py-2 text-[13px]">
						Anomalies unavailable. {state.message}
					</p>
				</ElectricBorder>
			)}
			{state.kind === "ready" && (
				<>
					{state.strike === null ? (
						<LaneMessage dataRole="strike-pending">Loading STRIKE…</LaneMessage>
					) : (
						<LaneCard lane={state.strike} bucketS={null} />
					)}
					{state.report.lanes.map((lane) => (
						<LaneCard key={lane.source} lane={lane} bucketS={state.report.bucketS} />
					))}
				</>
			)}
		</div>
	);
}

export function AnomaliesPage() {
	const [win, setWin] = useState<WindowKey>("24h");
	const [tick, setTick] = useState(0);
	const [state, setState] = useState<PageState>({ kind: "loading" });
	const started = useRef(false);

	// biome-ignore lint/correctness/useExhaustiveDependencies: tick is a refresh trigger, not read in the body
	useLayoutEffect(() => {
		const controller = new AbortController();
		if (started.current) setState({ kind: "loading" });
		started.current = true;
		void loadGovAnomalies(win, controller.signal).then((next) => {
			if (controller.signal.aborted) return;
			setState(next);
			if (next.kind !== "ready") return;
			void loadStrikeLane(controller.signal, defaultFetch).then((strike) => {
				if (!controller.signal.aborted) setState({ ...next, strike });
			});
		});
		return () => controller.abort();
	}, [win, tick]);

	return (
		<AnomaliesView
			win={win}
			onWindow={setWin}
			onRefresh={() => setTick((n) => n + 1)}
			state={state}
		/>
	);
}
