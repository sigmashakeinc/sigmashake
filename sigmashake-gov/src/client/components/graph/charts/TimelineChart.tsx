import { memo, useMemo } from "react";
import type { Decision } from "../../../core/types";
import type { EvalBurst } from "../../../core/eval-burst";
import { DECISION_COLOR } from "../../ui/tone";
import { burstId, DECISION_ORDER, formatNs } from "./chart-data";
import { buildTimeAxis } from "./TimeAxis";

export interface TimelineChartProps {
	bursts: readonly EvalBurst[];
	selectedId: string | null;
	onSelect(id: string | null, anchor?: { x: number; y: number }): void;
	labelDensity?: "normal" | "large";
}

const LANE_LABELS: Record<Decision, string> = {
	allow: "allow",
	ask: "ask",
	force: "force",
	block: "block",
	log: "log",
	shadow: "shadow",
};

interface BurstDotProps {
	burst: EvalBurst;
	index: number;
	lanes: readonly Decision[];
	laneHeightPct: number;
	selectedId: string | null;
	large: boolean;
	axis: ReturnType<typeof buildTimeAxis>;
	onSelect: TimelineChartProps["onSelect"];
}

function BurstDot({
	burst,
	index,
	lanes,
	laneHeightPct,
	selectedId,
	large,
	axis,
	onSelect,
}: BurstDotProps): React.ReactElement {
	const laneIndex = Math.max(0, lanes.indexOf(burst.decision));
	const top = laneIndex * laneHeightPct + laneHeightPct / 2;
	const id = burstId(burst);
	const selected = selectedId === id;
	const color = DECISION_COLOR[burst.decision] ?? "var(--ds-decision-shadow)";
	const jitter = ((index % 5) - 2) * (large ? 2.4 : 1.8);
	return (
		<button
			type="button"
			aria-label={`${burst.tool} ${burst.decision} event at ${new Date(
				burst.ts_ms,
			).toLocaleTimeString()}`}
			title={`${burst.tool} → ${burst.decision} · ${formatNs(
				burst.duration_ns,
			)}${burst.rule_id ? ` · ${burst.rule_id}` : ""}`}
			onClick={(e) => onSelect(id, { x: e.clientX, y: e.clientY })}
			className={`absolute h-4 w-4 -translate-x-1/2 -translate-y-1/2 rounded-full border transition-transform hover:scale-125 ${
				selected
					? "border-[var(--ds-text-primary)] ring-2 ring-[color:color-mix(in_srgb,var(--ds-decision-force)_60%,transparent)]"
					: "border-[color:color-mix(in_srgb,var(--ss-brand-on)_40%,transparent)]"
			}`}
			style={{
				left: `${axis.timeToPct(burst.ts_ms) * 100}%`,
				top: `calc(${top}% + ${jitter}px)`,
				background: color,
			}}
		/>
	);
}

export const TimelineChart = memo(function TimelineChart({
	bursts,
	selectedId,
	onSelect,
	labelDensity = "normal",
}: TimelineChartProps): React.ReactElement {
	const large = labelDensity === "large";
	const sorted = useMemo(
		() => [...bursts].sort((a, b) => a.ts_ms - b.ts_ms),
		[bursts],
	);
	const first = sorted[0]?.ts_ms ?? 0;
	const last = sorted[sorted.length - 1]?.ts_ms ?? first;
	const axis = useMemo(() => buildTimeAxis(first, last), [first, last]);

	if (sorted.length === 0) {
		return (
			<div className="flex h-full items-center justify-center text-[11px] font-mono text-[var(--color-fg-4)]">
				no session events in window
			</div>
		);
	}

	const counts = new Map<Decision, number>();
	for (const b of sorted) counts.set(b.decision, (counts.get(b.decision) ?? 0) + 1);
	const lanes = DECISION_ORDER.filter((decision) => (counts.get(decision) ?? 0) > 0);
	const laneHeightPct = 100 / Math.max(1, lanes.length);

	return (
		<div className="flex h-full flex-col overflow-hidden px-2 py-1.5">
			<div className="relative flex-1 overflow-hidden rounded-sm border border-[var(--color-line-0)] bg-[var(--ds-bg-subtle)]">
				{axis.ticks.map((tick) => (
					<span
						key={`${tick.timeMs}:${tick.pct}`}
						className="absolute bottom-0 top-0 border-l border-[var(--color-line-0)]"
						style={{ left: `${tick.pct * 100}%` }}
						aria-hidden="true"
					/>
				))}
				{lanes.map((decision, laneIndex) => {
					const top = laneIndex * laneHeightPct;
					return (
						<div
							key={decision}
							className="absolute left-0 right-0 border-t border-[var(--color-line-0)]"
							style={{ top: `${top}%`, height: `${laneHeightPct}%` }}
						>
							<span
								className={`absolute left-1 top-1 font-mono ${
									large ? "text-[11px]" : "text-[10px]"
								} text-[var(--color-fg-3)]`}
							>
								{LANE_LABELS[decision]}
							</span>
						</div>
					);
				})}
				{sorted.map((burst, index) => (
					<BurstDot
						key={burstId(burst)}
						burst={burst}
						index={index}
						lanes={lanes}
						laneHeightPct={laneHeightPct}
						selectedId={selectedId}
						large={large}
						axis={axis}
						onSelect={onSelect}
					/>
				))}
			</div>
			<div className="relative mt-1 h-7 shrink-0 font-mono text-[9px] text-[var(--color-fg-3)]">
				<div className="absolute left-0 right-0 top-2 border-t border-[var(--color-line-1)]" />
				{axis.ticks.map((tick) => (
					<span
						key={`${tick.timeMs}:label`}
						className="absolute top-0 flex -translate-x-1/2 flex-col items-center gap-1"
						style={{ left: `${tick.pct * 100}%` }}
					>
						<span
							className={`block w-px ${
								tick.major ? "h-3 bg-[var(--color-fg-3)]" : "h-2 bg-[var(--color-line-1)]"
							}`}
							aria-hidden="true"
						/>
						<span className="whitespace-nowrap">{tick.label}</span>
					</span>
				))}
			</div>
		</div>
	);
});
