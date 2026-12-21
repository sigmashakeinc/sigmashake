import { memo, useEffect, useMemo, useRef } from "react";
import type { EvalBurst } from "../../../core/eval-burst";
import { DECISION_COLOR } from "../../ui/tone";
import { buildTraceModel, formatNs, type TraceRow } from "./chart-data";
import { buildTimeAxis } from "./TimeAxis";

export interface TraceChartProps {
	bursts: readonly EvalBurst[];
	selectedId: string | null;
	onSelect(id: string | null, anchor?: { x: number; y: number }): void;
	labelDensity?: "normal" | "large";
}

const MAX_BAR_PCT = 34;

interface TraceRowButtonProps {
	row: TraceRow;
	axis: ReturnType<typeof buildTimeAxis>;
	selectedId: string | null;
	large: boolean;
	rowH: string;
	onPick(row: TraceRow, e: React.MouseEvent): void;
}

function TraceRowButton({
	row,
	axis,
	selectedId,
	large,
	rowH,
	onPick,
}: TraceRowButtonProps): React.ReactElement {
	const barWidthPct = Math.max(1.5, row.widthFrac * MAX_BAR_PCT);
	const leftPct = Math.min(axis.timeToPct(row.ts_ms) * 100, 100 - barWidthPct);
	const selected = selectedId != null && selectedId === row.id;
	const color = DECISION_COLOR[row.decision] ?? "var(--ds-decision-shadow)";
	return (
		<button
			type="button"
			onClick={(e) => onPick(row, e)}
			className={`grid grid-cols-[minmax(72px,24%)_1fr] items-center gap-2 rounded-sm ${rowH} ${
				selected ? "bg-[var(--ds-fill-4)] ring-1 ring-[color:color-mix(in_srgb,var(--ds-decision-force)_40%,transparent)]" : ""
			}`}
			title={`${row.tool} → ${row.decision} · ${formatNs(
				row.durationNs,
			)}${row.rule_id ? ` · ${row.rule_id}` : ""}`}
		>
			<span
				className={`truncate text-left font-mono ${
					large ? "text-[12px]" : "text-[11px]"
				} text-[var(--color-fg-2)]`}
			>
				{row.tool}
			</span>
			<span className="relative h-full w-full">
				<span
					className="absolute top-1/2 flex -translate-y-1/2 items-center rounded-sm px-1"
					style={{
						left: `${leftPct}%`,
						width: `${barWidthPct}%`,
						minWidth: 6,
						height: large ? 14 : 11,
						background: color,
					}}
				>
					<span
						className={`truncate font-mono ${
							large ? "text-[10px]" : "text-[9px]"
						} text-[var(--ss-brand-on)]`}
					>
						{formatNs(row.durationNs)}
					</span>
				</span>
			</span>
		</button>
	);
}

export const TraceChart = memo(function TraceChart({
	bursts,
	selectedId,
	onSelect,
	labelDensity = "normal",
}: TraceChartProps): React.ReactElement {
	const large = labelDensity === "large";
	const model = useMemo(() => buildTraceModel(bursts), [bursts]);
	const axis = useMemo(() => buildTimeAxis(model.t0, model.t1), [model.t0, model.t1]);
	const scrollRef = useRef<HTMLDivElement>(null);

	const pinnedRef = useRef(true);
	useEffect(() => {
		const el = scrollRef.current;
		if (!el || !pinnedRef.current) return;
		el.scrollTop = el.scrollHeight;
	}, [model.rows.length]);

	if (model.rows.length === 0) {
		return (
			<div className="flex h-full items-center justify-center text-[11px] font-mono text-[var(--color-fg-4)]">
				no tool calls in window
			</div>
		);
	}

	const onScroll = (e: React.UIEvent<HTMLDivElement>): void => {
		const el = e.currentTarget;
		pinnedRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
	};

	const handlePick = (row: TraceRow, e: React.MouseEvent): void => {
		onSelect(row.id, { x: e.clientX, y: e.clientY });
	};

	const rowH = large ? "h-6" : "h-5";

	return (
		<div className="flex h-full flex-col overflow-hidden">
			<div
				ref={scrollRef}
				onScroll={onScroll}
				className="flex-1 overflow-y-auto px-2 py-1.5"
			>
				<div className="flex flex-col gap-[3px]">
					{model.rows.map((row) => (
						<TraceRowButton
							key={row.id}
							row={row}
							axis={axis}
							selectedId={selectedId}
							large={large}
							rowH={rowH}
							onPick={handlePick}
						/>
					))}
				</div>
			</div>
				<div className="relative shrink-0 border-t border-[var(--color-line-0)] px-2 py-1.5 font-mono text-[9px] text-[var(--color-fg-3)]">
					<div className="relative h-6" aria-hidden="true">
						<div className="absolute left-0 right-0 top-2 border-t border-[var(--color-line-1)]" />
						{axis.ticks.map((tick) => (
							<span
								key={`${tick.timeMs}:${tick.pct}`}
								className="absolute top-0 flex -translate-x-1/2 flex-col items-center gap-1"
								style={{ left: `${tick.pct * 100}%` }}
							>
								<span
									className={`block w-px ${
										tick.major
											? "h-3 bg-[var(--color-fg-3)]"
											: "h-2 bg-[var(--color-line-1)]"
									}`}
								/>
								<span className="whitespace-nowrap text-[var(--color-fg-3)]">
									{tick.label}
								</span>
							</span>
						))}
					</div>
					<div className="mt-1 flex items-center justify-between uppercase tracking-wider text-[var(--color-fg-4)]">
						<span>{Math.round(axis.spanMs / 1000)}s wall clock</span>
						<span>{model.rows.length} spans · width = duration (log)</span>
						<span>now</span>
					</div>
				</div>
		</div>
	);
});
