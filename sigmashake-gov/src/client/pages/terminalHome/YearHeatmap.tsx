import { useLayoutEffect, useRef, useState } from "react";
import { InfoIcon } from "./Icons";
import {
	buildYearGrid,
	formatTokens,
	heatSummary,
	isBeforeCoverage,
	periodCaption,
	type HeatCell,
	type HeatMetric,
	type HomeDay,
	type SourceState,
} from "./model";
import { COMPACT, FOCUS_RING, MOTION, SKELETON, TEXT_MUTED, TEXT_PRIMARY, TEXT_SECONDARY } from "./style";

const LABEL_W = 32;
const LABEL_H = 20;
const FALLBACK_STEP = 12;
const MIN_STEP = 4;
const MAX_STEP = 32;
const MAX_ASPECT = 1.5;
const LEVEL_MIX = [0, 28, 50, 72, 100] as const;
const EMPTY_FILL = "color-mix(in oklab, var(--color-line-1) 50%, var(--color-surface-1))";
const CELL_EDGE = "stroke-transparent contrast-more:stroke-[var(--color-line-2)]";
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const MONTH_MIN_GAP = 30;
const WEEKDAY_LABELS: ReadonlyArray<readonly [row: number, text: string]> = [
	[1, "Mon"],
	[3, "Wed"],
	[5, "Fri"],
];
const METRIC_OPTIONS: ReadonlyArray<readonly [HeatMetric, string]> = [
	["tokens", "Tokens"],
	["sessions", "Sessions"],
];
const DEFAULT_METRIC: HeatMetric = "tokens";
const UNAVAILABLE_TEXT = "Activity data is unavailable. Retrying automatically.";

type Grid = (HeatCell | null)[][];

interface Box {
	w: number;
	h: number;
}

interface Layout {
	stepX: number;
	stepY: number;
	gap: number;
	cellW: number;
	cellH: number;
}

export interface HeatmapStates {
	sessions: SourceState;
	tokens: SourceState;
}

function levelFill(level: number): string {
	if (level === 0) return EMPTY_FILL;
	const mix = LEVEL_MIX[level] ?? 100;
	return `color-mix(in oklab, var(--color-brand) ${mix}%, var(--color-surface-2))`;
}

function cellLabel(cell: HeatCell, metric: HeatMetric): string {
	const count = cell.value.toLocaleString("en-US");
	return `${cell.date}: ${count} ${metric}`;
}

function layoutOf(weeks: number, box: Box | null): Layout {
	if (box === null || box.w <= 0 || box.h <= 0) {
		return { stepX: FALLBACK_STEP, stepY: FALLBACK_STEP, gap: 2, cellW: 10, cellH: 10 };
	}
	const byWidth = (box.w - LABEL_W) / weeks;
	const byHeight = (box.h - LABEL_H) / 7;
	const stepX = Math.max(MIN_STEP, Math.min(MAX_STEP, byWidth, byHeight));
	const stepY = Math.max(MIN_STEP, Math.min(byHeight, stepX * MAX_ASPECT));
	const gap = stepX >= 16 ? 3 : stepX >= 10 ? 2 : 1;
	return { stepX, stepY, gap, cellW: stepX - gap, cellH: stepY - gap };
}

function monthLabels(grid: Grid, step: number): Array<{ x: number; text: string }> {
	const out: Array<{ x: number; text: string }> = [];
	let lastMonth = -1;
	let lastX = -Infinity;
	grid.forEach((column, week) => {
		const first = column.find((cell): cell is HeatCell => cell !== null && Number(cell.date.slice(8, 10)) <= 7);
		if (first === undefined) return;
		const month = Number(first.date.slice(5, 7)) - 1;
		if (month === lastMonth) return;
		const x = LABEL_W + week * step;
		if (x - lastX < MONTH_MIN_GAP) return;
		lastMonth = month;
		lastX = x;
		out.push({ x, text: MONTHS[month] ?? "" });
	});
	return out;
}

function useBox(): [React.RefObject<HTMLDivElement | null>, Box | null] {
	const ref = useRef<HTMLDivElement | null>(null);
	const [box, setBox] = useState<Box | null>(null);
	useLayoutEffect(() => {
		const el = ref.current;
		if (el === null || typeof ResizeObserver === "undefined") return;
		const read = () => {
			const next = { w: el.clientWidth, h: el.clientHeight };
			setBox(prev => (prev !== null && Math.abs(prev.w - next.w) < 1 && Math.abs(prev.h - next.h) < 1 ? prev : next));
		};
		read();
		const observer = new ResizeObserver(read);
		observer.observe(el);
		return () => observer.disconnect();
	}, []);
	return [ref, box];
}

function Legend() {
	return (
		<div className={`flex items-center gap-2 text-xs ${TEXT_MUTED}`}>
			<span>Less</span>
			{LEVEL_MIX.map((mix, level) => (
				<span
					key={mix}
					aria-hidden="true"
					className="inline-block h-3 w-3 rounded-[4px] border border-transparent contrast-more:border-[var(--color-line-2)]"
					style={{ background: levelFill(level) }}
				/>
			))}
			<span>More</span>
		</div>
	);
}

function MetricToggle({ metric, onChange }: { metric: HeatMetric; onChange: (metric: HeatMetric) => void }) {
	return (
		<div
			role="group"
			aria-label="Heatmap metric"
			className="inline-flex gap-0.5 rounded-[var(--ss-radius-lg)] border border-[var(--color-line-2)] bg-[var(--color-surface-2)] p-0.5"
		>
			{METRIC_OPTIONS.map(([id, label]) => (
				<button
					key={id}
					type="button"
					aria-pressed={metric === id}
					onClick={() => onChange(id)}
					className={`${MOTION} ${FOCUS_RING} min-h-8 rounded-[var(--ss-radius-md)] px-3 text-xs ${TEXT_SECONDARY} hover:bg-[var(--color-surface-3)] aria-pressed:bg-[var(--color-surface-3)] aria-pressed:text-[var(--ds-text-primary)] max-lg:min-h-[44px] max-lg:min-w-[44px]`}
				>
					{label}
				</button>
			))}
		</div>
	);
}

function CellRect({
	cell,
	week,
	day,
	metric,
	sessionsSince,
	layout,
	decorative,
}: {
	cell: HeatCell;
	week: number;
	day: number;
	metric: HeatMetric;
	sessionsSince: string;
	layout: Layout;
	decorative: boolean;
}) {
	const x = LABEL_W + week * layout.stepX;
	const y = LABEL_H + day * layout.stepY;
	const radius = Math.min(layout.cellW, layout.cellH) >= 12 ? 3 : 2;
	if (decorative) {
		return (
			<rect
				x={x}
				y={y}
				width={layout.cellW}
				height={layout.cellH}
				rx={radius}
				aria-hidden="true"
				className={CELL_EDGE}
				style={{ fill: EMPTY_FILL, strokeWidth: 1 }}
			/>
		);
	}
	const noData = metric === "sessions" && isBeforeCoverage(cell.date, sessionsSince);
	const label = noData ? `${cell.date}: no session history` : cellLabel(cell, metric);
	return (
		<rect
			x={x}
			y={y}
			width={layout.cellW}
			height={layout.cellH}
			rx={radius}
			role="img"
			aria-label={label}
			data-no-data={noData ? "true" : undefined}
			className={noData ? undefined : CELL_EDGE}
			style={
				noData
					? {
							fill: "transparent",
							stroke: "var(--color-line-1)",
							strokeWidth: 1,
							strokeDasharray: "2 2",
						}
					: {
							fill: levelFill(cell.level),
							strokeWidth: 1,
						}
			}
		>
			<title>{label}</title>
		</rect>
	);
}

function HeatSvg({
	grid,
	metric,
	sessionsSince,
	layout,
	decorative,
	boxHeight,
}: {
	grid: Grid;
	metric: HeatMetric;
	sessionsSince: string;
	layout: Layout;
	decorative: boolean;
	boxHeight: number;
}) {
	const width = LABEL_W + grid.length * layout.stepX - layout.gap;
	const height = LABEL_H + 7 * layout.stepY - layout.gap;
	const top = Math.max(0, Math.floor((boxHeight - height) / 2));
	return (
		<svg
			width={width}
			height={height}
			viewBox={`0 0 ${width} ${height}`}
			aria-hidden={decorative ? "true" : undefined}
			className="absolute left-0 block"
			style={{ top }}
		>
			{monthLabels(grid, layout.stepX).map(label => (
				<text key={label.x} x={label.x} y={LABEL_H - 8} fontSize={12} style={{ fill: "var(--ds-text-muted)" }}>
					{label.text}
				</text>
			))}
			{WEEKDAY_LABELS.map(([row, text]) => (
				<text
					key={text}
					x={0}
					y={LABEL_H + row * layout.stepY + layout.cellH / 2}
					fontSize={12}
					dominantBaseline="central"
					style={{ fill: "var(--ds-text-muted)" }}
				>
					{text}
				</text>
			))}
			{grid.map((column, week) =>
				column.map((cell, day) =>
					cell === null ? null : (
						<CellRect
							key={cell.date}
							cell={cell}
							week={week}
							day={day}
							metric={metric}
							sessionsSince={sessionsSince}
							layout={layout}
							decorative={decorative}
						/>
					),
				),
			)}
		</svg>
	);
}

function Overlay({ children }: { children: string }) {
	return (
		<div
			role="status"
			className={`absolute inset-0 flex items-center justify-center gap-2 p-4 text-center text-sm ${TEXT_SECONDARY}`}
		>
			<InfoIcon />
			<span className="min-w-0">{children}</span>
		</div>
	);
}

function HeatBody({
	days,
	metric,
	state,
	sessionsSince,
}: {
	days: readonly HomeDay[];
	metric: HeatMetric;
	state: SourceState;
	sessionsSince: string;
}) {
	const [ref, box] = useBox();
	const grid = buildYearGrid(days, metric);
	const layout = layoutOf(Math.max(grid.length, 1), box);
	const pending = state === "pending";
	const unavailable = state === "unavailable";
	return (
		<div ref={ref} className="relative min-h-[200px] min-w-0 flex-1 overflow-hidden lg:min-h-0">
			{pending ? (
				<div
					aria-busy="true"
					aria-label="Loading activity"
					role="group"
					className={`absolute inset-0 rounded-[var(--ss-radius-lg)] ${SKELETON}`}
				/>
			) : grid.length === 0 ? (
				<p className={`text-sm ${TEXT_SECONDARY}`}>No activity in the last year.</p>
			) : (
				<>
					<div className={unavailable ? "opacity-40" : undefined}>
						<HeatSvg
							grid={grid}
							metric={metric}
							sessionsSince={sessionsSince}
							layout={layout}
							decorative={unavailable}
							boxHeight={box === null ? 0 : box.h}
						/>
					</div>
					{unavailable ? <Overlay>{UNAVAILABLE_TEXT}</Overlay> : null}
				</>
			)}
			{unavailable && grid.length === 0 ? <Overlay>{UNAVAILABLE_TEXT}</Overlay> : null}
		</div>
	);
}

function figure(metric: HeatMetric, value: number): string {
	return metric === "tokens" ? formatTokens(value) : value.toLocaleString("en-US");
}

function shortDate(iso: string): string {
	return `${MONTHS[Number(iso.slice(5, 7)) - 1] ?? ""} ${Number(iso.slice(8, 10))}`;
}

function SummaryItem({ label, value, title }: { label: string; value: string; title: string }) {
	return (
		<span className="flex min-w-0 flex-col">
			<span className={`ss-truncate text-xs ${TEXT_MUTED}`}>{label}</span>
			<span className={`ss-num text-sm font-medium ${TEXT_PRIMARY}`} title={title}>
				{value}
			</span>
		</span>
	);
}

function Summary({
	days,
	metric,
	sessionsSince,
}: {
	days: readonly HomeDay[];
	metric: HeatMetric;
	sessionsSince: string;
}) {
	const s = heatSummary(days, metric, sessionsSince);
	if (s.counted === 0) return null;
	const unit = metric === "tokens" ? "tokens" : "sessions";
	const busiest = s.busiest === null ? "—" : `${shortDate(s.busiest.date)} · ${figure(metric, s.busiest.value)}`;
	return (
		<div
			data-heat-summary="true"
			className={`${COMPACT} grid min-w-0 grid-cols-3 gap-4 border-t border-[var(--color-line-1)] pt-3`}
		>
			<SummaryItem
				label="Active days"
				value={`${s.activeDays.toLocaleString("en-US")} of ${s.counted.toLocaleString("en-US")}`}
				title={`${s.activeDays} days with ${unit} out of ${s.counted}`}
			/>
			<SummaryItem
				label="Busiest day"
				value={busiest}
				title={s.busiest === null ? "No activity" : `${s.busiest.date}: ${s.busiest.value.toLocaleString("en-US")} ${unit}`}
			/>
			<SummaryItem
				label="Daily average"
				value={figure(metric, s.average)}
				title={`${s.average.toLocaleString("en-US")} ${unit} per day`}
			/>
		</div>
	);
}

export function YearHeatmap({
	days,
	sessionsSince = "",
	states = { sessions: "ok", tokens: "ok" },
	updating = false,
}: {
	days: readonly HomeDay[];
	sessionsSince?: string;
	states?: HeatmapStates;
	updating?: boolean;
}) {
	const [metric, setMetric] = useState<HeatMetric>(DEFAULT_METRIC);
	return (
		<div className="flex h-full min-h-0 min-w-0 flex-col gap-3">
			<div className="flex flex-wrap items-center justify-between gap-2">
				<div className="flex min-w-0 items-center gap-3">
					<span className={`text-sm font-medium ${TEXT_PRIMARY}`}>Activity</span>
					<span className={`text-xs ${TEXT_MUTED}`}>{periodCaption(days)}</span>
					{updating ? (
						<span data-home-updating="true" className={`text-xs ${TEXT_MUTED}`}>
							Updating…
						</span>
					) : null}
				</div>
				<div className="flex min-w-0 flex-wrap items-center gap-3">
					<Legend />
					<MetricToggle metric={metric} onChange={setMetric} />
				</div>
			</div>
			<HeatBody days={days} metric={metric} state={states[metric]} sessionsSince={sessionsSince} />
			{states[metric] === "ok" ? <Summary days={days} metric={metric} sessionsSince={sessionsSince} /> : null}
		</div>
	);
}
