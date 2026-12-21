import { memo, useMemo } from "react";
import type { Decision } from "../../../core/types";
import type { EvalBurst } from "../../../core/eval-burst";
import { DECISION_COLOR } from "../../ui/tone";
import {
	aggregateByTool,
	DECISION_ORDER,
	type ToolAggregate,
} from "./chart-data";

export interface BarChartProps {
	bursts: readonly EvalBurst[];
	orientation: "horizontal" | "vertical";
	selectedId: string | null;
	onSelect(id: string | null, anchor?: { x: number; y: number }): void;
	labelDensity?: "normal" | "large";
}

function latestIdForTool(
	bursts: readonly EvalBurst[],
	tool: string,
): string | null {
	for (let i = bursts.length - 1; i >= 0; i--) {
		const b = bursts[i]!;
		if (b.tool === tool) return b.audit_id ?? `${b.ts_ms}:${b.tool}`;
	}
	return null;
}

function DecisionKey({ large }: { large: boolean }): React.ReactElement {
	return (
		<div
			className={`flex flex-wrap items-center gap-x-3 gap-y-1 ${
				large ? "text-[11px]" : "text-[10px]"
			} font-mono text-[var(--color-fg-4)]`}
		>
			{DECISION_ORDER.map((d) => (
				<span key={d} className="inline-flex items-center gap-1">
					<span
						className="inline-block h-1.5 w-1.5 rounded-full"
						style={{ background: DECISION_COLOR[d] }}
					/>
					<span className="uppercase tracking-wide">{d}</span>
				</span>
			))}
		</div>
	);
}

type PickHandler = (agg: ToolAggregate, e: React.MouseEvent) => void;

interface BarListProps {
	aggs: readonly ToolAggregate[];
	maxCount: number;
	large: boolean;
	handlePick: PickHandler;
}

function segmentsFor(agg: ToolAggregate): { d: Decision; frac: number }[] {
	return DECISION_ORDER.filter((d) => agg.byDecision[d] > 0).map((d) => ({
		d,
		frac: agg.byDecision[d] / agg.count,
	}));
}

function HorizontalBars({
	aggs,
	maxCount,
	large,
	handlePick,
}: BarListProps): React.ReactElement {
	return (
		<div className="flex h-full flex-col gap-2 overflow-hidden p-2">
			<DecisionKey large={large} />
			<div className="flex flex-1 flex-col gap-1.5 overflow-y-auto pr-1">
				{aggs.map((agg) => {
					const barPct = (agg.count / maxCount) * 100;
					const segs = segmentsFor(agg);
					return (
						<button
							key={agg.tool}
							type="button"
							onClick={(e) => handlePick(agg, e)}
							className="grid grid-cols-[minmax(64px,26%)_1fr_auto] items-center gap-2 text-left"
							title={`${agg.tool} · ${agg.count} calls`}
						>
							<span
								className={`truncate font-mono ${
									large ? "text-[12px]" : "text-[11px]"
								} text-[var(--color-fg-2)]`}
							>
								{agg.tool}
							</span>
							<span className="relative block h-4 overflow-hidden rounded-sm bg-[var(--color-surface-0)]">
								<span
									className="absolute inset-y-0 left-0 flex overflow-hidden rounded-sm"
									style={{ width: `${barPct}%` }}
								>
									{segs.map((s) => (
										<span
											key={s.d}
											className="h-full"
											style={{
												width: `${s.frac * 100}%`,
												background: DECISION_COLOR[s.d],
											}}
										/>
									))}
								</span>
							</span>
							<span
								className={`tabular-nums font-mono ${
									large ? "text-[12px]" : "text-[10px]"
								} text-[var(--color-fg-3)]`}
							>
								{agg.count}
							</span>
						</button>
					);
				})}
			</div>
		</div>
	);
}

function VerticalBars({
	aggs,
	maxCount,
	large,
	handlePick,
}: BarListProps): React.ReactElement {
	return (
		<div className="flex h-full flex-col gap-2 overflow-hidden p-2">
			<DecisionKey large={large} />
			<div className="flex flex-1 items-end gap-2 overflow-x-auto pb-1">
				{aggs.map((agg) => {
					const barPct = (agg.count / maxCount) * 100;
					const segs = segmentsFor(agg);
					return (
						<button
							key={agg.tool}
							type="button"
							onClick={(e) => handlePick(agg, e)}
							className="flex h-full min-w-[40px] flex-1 flex-col items-center justify-end gap-1"
							title={`${agg.tool} · ${agg.count} calls`}
						>
							<span
								className={`tabular-nums font-mono ${
									large ? "text-[11px]" : "text-[10px]"
								} text-[var(--color-fg-3)]`}
							>
								{agg.count}
							</span>
							<span
								className="flex w-full max-w-[56px] flex-col-reverse overflow-hidden rounded-sm bg-[var(--color-surface-0)]"
								style={{ height: `${barPct}%`, minHeight: 4 }}
							>
								{segs.map((s) => (
									<span
										key={s.d}
										className="w-full"
										style={{
											height: `${s.frac * 100}%`,
											background: DECISION_COLOR[s.d],
										}}
									/>
								))}
							</span>
							<span
								className={`w-full truncate text-center font-mono ${
									large ? "text-[11px]" : "text-[9px]"
								} text-[var(--color-fg-2)]`}
							>
								{agg.tool}
							</span>
						</button>
					);
				})}
			</div>
		</div>
	);
}

export const BarChart = memo(function BarChart({
	bursts,
	orientation,
	onSelect,
	labelDensity = "normal",
}: BarChartProps): React.ReactElement {
	const large = labelDensity === "large";
	const aggs = useMemo(() => aggregateByTool(bursts, large ? 12 : 8), [
		bursts,
		large,
	]);
	const maxCount = useMemo(
		() => aggs.reduce((m, a) => Math.max(m, a.count), 1),
		[aggs],
	);

	if (aggs.length === 0) {
		return (
			<div className="flex h-full items-center justify-center text-[11px] font-mono text-[var(--color-fg-4)]">
				no tool calls in window
			</div>
		);
	}

	const handlePick: PickHandler = (agg, e) => {
		const id = latestIdForTool(bursts, agg.tool);
		if (id) onSelect(id, { x: e.clientX, y: e.clientY });
	};

	if (orientation === "horizontal") {
		return (
			<HorizontalBars
				aggs={aggs}
				maxCount={maxCount}
				large={large}
				handlePick={handlePick}
			/>
		);
	}

	return (
		<VerticalBars
			aggs={aggs}
			maxCount={maxCount}
			large={large}
			handlePick={handlePick}
		/>
	);
});
