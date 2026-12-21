import { type ReactNode, useState } from "react";
import {
	Table,
	TableBody,
	TableCell,
	TableHead,
	TableHeader,
	TableRow,
} from "../ui/table";
import { DECISION_COLOR } from "../ui/tone";
import type { ScoredPoint } from "../../lib/anomaly";
import {
	BAND_NAME,
	BAND_SHAPE,
	CHART_H,
	CHART_W,
	type ChartModel,
	type MarkerShape,
	bandThreshold,
	chartSummary,
	fmtLocalTime,
	fmtValue,
	fmtZ,
	markerPath,
} from "./anomalyModel";

const BAND_FILL: Record<1 | 2 | 3, string> = {
	1: DECISION_COLOR.ask,
	2: DECISION_COLOR.block,
	3: DECISION_COLOR.block,
};

function Shape({
	shape,
	x,
	y,
	fill,
	band,
	title,
}: {
	shape: MarkerShape;
	x: number;
	y: number;
	fill: string;
	band?: number;
	title?: string;
}) {
	const common = {
		fill,
		stroke: "var(--ds-text-primary)",
		strokeWidth: 1,
		"data-shape": shape,
		...(band !== undefined ? { "data-band": band } : {}),
	};
	const tip = title !== undefined ? <title>{title}</title> : null;
	if (shape === "circle") {
		return (
			<circle cx={x} cy={y} r={4} {...common}>
				{tip}
			</circle>
		);
	}
	return (
		<path d={markerPath(shape, x, y)} {...common}>
			{tip}
		</path>
	);
}

export interface OutlierRow {
	t: number;
	seriesLabel: string;
	value: number;
	z: number;
	band: 1 | 2 | 3;
}

export function outlierRows(label: string, scored: ReadonlyArray<ScoredPoint>): OutlierRow[] {
	const rows: OutlierRow[] = [];
	for (const p of scored) {
		if (p.band > 0 && p.value !== null && p.z !== null) {
			rows.push({ t: p.t, seriesLabel: label, value: p.value, z: p.z, band: p.band as 1 | 2 | 3 });
		}
	}
	return rows;
}

export function LazyDetails({
	className,
	summary,
	summaryClassName,
	children,
}: {
	className?: string;
	summary: ReactNode;
	summaryClassName?: string;
	children: ReactNode;
}) {
	const [opened, setOpened] = useState(false);
	return (
		<details
			className={className}
			onToggle={(e) => {
				if (e.currentTarget.open) setOpened(true);
			}}
		>
			<summary className={summaryClassName}>{summary}</summary>
			{opened && children}
		</details>
	);
}

export function SeriesChart({ label, model }: { label: string; model: ChartModel }) {
	const summary = chartSummary(label, model);
	return (
		<figure className="m-0 flex flex-col gap-1" data-series={label}>
			<figcaption className="flex items-baseline justify-between gap-2 text-[12px] text-[var(--ds-text-secondary)]">
				<span className="font-medium text-[var(--ds-text-primary)]">{label}</span>
				<span>
					peak {fmtValue(model.peak)}
					{model.learningOnly ? " · learning" : ""}
				</span>
			</figcaption>
			<svg
				role="img"
				aria-label={summary}
				viewBox={`0 0 ${CHART_W} ${CHART_H}`}
				className="h-auto w-full"
			>
				<line
					x1={0}
					y1={CHART_H - 10}
					x2={CHART_W}
					y2={CHART_H - 10}
					stroke="var(--ds-border-subtle)"
					strokeWidth={1}
				/>
				{model.warm !== null && (
					<g data-role="learning">
						<rect
							x={model.warm.x1}
							y={0}
							width={Math.max(model.warm.x2 - model.warm.x1, 4)}
							height={CHART_H - 10}
							fill="var(--ds-bg-subtle)"
							stroke="var(--ds-border-strong)"
							strokeDasharray="3 3"
							strokeWidth={1}
						/>
						<text x={model.warm.x1 + 4} y={11} fontSize={10} fill="var(--ds-text-secondary)">
							learning
						</text>
					</g>
				)}
				{model.path !== "" && (
					<path
						data-role="value-line"
						d={model.path}
						fill="none"
						stroke="var(--ds-text-secondary)"
						strokeWidth={1.5}
						strokeLinecap="round"
						strokeLinejoin="round"
					/>
				)}
				{model.markers.map((m, i) => (
					<Shape
						key={`${i}/${m.t}`}
						shape={m.shape}
						x={m.x}
						y={m.y}
						fill={BAND_FILL[m.band]}
						band={m.band}
						title={`${BAND_NAME[m.band]}: ${fmtLocalTime(m.t)}, value ${fmtValue(m.value)}, z ${fmtZ(m.z)}`}
					/>
				))}
			</svg>
		</figure>
	);
}

export function BandLegend() {
	const bands: Array<1 | 2 | 3> = [1, 2, 3];
	return (
		<ul
			className="m-0 flex list-none flex-wrap gap-x-4 gap-y-1 p-0 text-[11px] text-[var(--ds-text-secondary)]"
			aria-label="Band legend"
		>
			{bands.map((b) => (
				<li key={b} className="flex items-center gap-1">
					<svg width={12} height={12} viewBox="0 0 12 12" aria-hidden="true">
						<Shape shape={BAND_SHAPE[b]} x={6} y={6} fill={BAND_FILL[b]} />
					</svg>
					{BAND_NAME[b]} (z ≥ {bandThreshold(b)})
				</li>
			))}
			<li>Dashed region: learning, no bands yet</li>
		</ul>
	);
}

export const OUTLIER_ROW_CAP = 100;

const OUTLIER_SUMMARY_CLASS = "cursor-pointer text-[var(--ds-text-secondary)]";

function OutlierRows({ rows }: { rows: ReadonlyArray<OutlierRow> }) {
	const sorted = [...rows].sort((a, b) => b.band - a.band || b.t - a.t);
	const shown = sorted.slice(0, OUTLIER_ROW_CAP);
	return (
		<>
			<Table>
				<TableHeader>
					<TableRow>
						<TableHead>Time</TableHead>
						<TableHead>Series</TableHead>
						<TableHead>Value</TableHead>
						<TableHead>z</TableHead>
						<TableHead>Band</TableHead>
					</TableRow>
				</TableHeader>
				<TableBody>
					{shown.map((r, i) => (
						<TableRow key={`${i}/${r.seriesLabel}/${r.t}`}>
							<TableCell>{fmtLocalTime(r.t)}</TableCell>
							<TableCell>{r.seriesLabel}</TableCell>
							<TableCell>{fmtValue(r.value)}</TableCell>
							<TableCell>{fmtZ(r.z)}</TableCell>
							<TableCell>{BAND_NAME[r.band]}</TableCell>
						</TableRow>
					))}
				</TableBody>
			</Table>
			{sorted.length > shown.length && (
				<p className="m-0 py-1 text-[var(--ds-text-muted)]">
					{sorted.length - shown.length} more outliers not shown.
				</p>
			)}
		</>
	);
}

export function OutlierTable({ rows }: { rows: ReadonlyArray<OutlierRow> }) {
	const summary = `Outliers (${rows.length})`;
	if (rows.length === 0) {
		return (
			<details className="text-[12px]">
				<summary className={OUTLIER_SUMMARY_CLASS}>{summary}</summary>
				<p className="m-0 py-2 text-[var(--ds-text-muted)]">No outliers in this window.</p>
			</details>
		);
	}
	return (
		<LazyDetails className="text-[12px]" summary={summary} summaryClassName={OUTLIER_SUMMARY_CLASS}>
			<OutlierRows rows={rows} />
		</LazyDetails>
	);
}
