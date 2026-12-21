import { memo, useMemo, useState } from "react";
import type { EvalBurst } from "../../../core/eval-burst";
import { sessionKeyOf } from "../types";
import { DECISION_COLOR } from "../../ui/tone";
import {
	buildFlameModel,
	flattenFlame,
	type FlameMetric,
	type FlameNode,
	formatNs,
} from "./chart-data";

export interface FlameChartProps {
	bursts: readonly EvalBurst[];
	selectedId: string | null;
	onSelect(id: string | null, anchor?: { x: number; y: number }): void;
	labelDensity?: "normal" | "large";
}

function toolColor(name: string): string {
	let h = 0;
	for (let i = 0; i < name.length; i++) h = (h * 31 + name.charCodeAt(i)) >>> 0;
	const mix = h % 101;
	return `color-mix(in srgb, var(--ds-decision-ask) ${mix}%, var(--ds-decision-block))`;
}

const ROW_H = 26;

function cellFill(n: FlameNode): string {
	if (n.depth === 0) return "var(--color-surface-2)";
	if (n.depth === 1) return toolColor(n.name);
	return DECISION_COLOR[n.decision ?? "shadow"] ?? "var(--ds-decision-shadow)";
}

function cellLabel(n: FlameNode, metric: FlameMetric): string {
	const v = metric === "duration" ? formatNs(n.value) : `${n.value}`;
	return `${n.name} · ${v}`;
}

function MetricToggle({
	metric,
	onChange,
}: {
	metric: FlameMetric;
	onChange(next: FlameMetric): void;
}): React.ReactElement {
	return (
		<div className="inline-flex overflow-hidden rounded border border-[var(--color-line-1)] text-[9px] font-mono uppercase tracking-wider">
			{(["count", "duration"] as const).map((m) => (
				<button
					key={m}
					type="button"
					onClick={() => onChange(m)}
					aria-pressed={metric === m}
					title={m === "count" ? "Size cells by call count" : "Size cells by cumulative duration"}
					className={`cursor-pointer px-1.5 py-0.5 transition-colors ${
						metric === m
							? "bg-[color-mix(in_srgb,var(--ds-decision-ask)_15%,transparent)] text-[var(--ds-decision-ask)]"
							: "text-[var(--color-fg-4)] hover:text-[var(--color-fg-2)]"
					}`}
				>
					{m === "count" ? "calls" : "time"}
				</button>
			))}
		</div>
	);
}

interface FlameCellProps {
	node: FlameNode;
	metric: FlameMetric;
	selectedId: string | null;
	large: boolean;
	onPick(n: FlameNode, e: React.MouseEvent): void;
}

function FlameCell({
	node: n,
	metric,
	selectedId,
	large,
	onPick,
}: FlameCellProps): React.ReactElement | null {
	const widthPct = (n.x1 - n.x0) * 100;
	if (widthPct < 0.4) return null;
	const selected = n.id != null && selectedId != null && selectedId === n.id;
	const wideEnough = widthPct > (large ? 6 : 9);
	return (
		<button
			type="button"
			onClick={(e) => onPick(n, e)}
			title={cellLabel(n, metric)}
			className={`absolute flex items-center overflow-hidden rounded-[2px] border border-[color:color-mix(in_srgb,var(--ss-brand-on)_25%,transparent)] px-1 text-left ${
				n.id ? "cursor-pointer" : "cursor-default"
			} ${selected ? "ring-1 ring-[var(--ds-decision-force)]" : ""}`}
			style={{
				left: `${n.x0 * 100}%`,
				width: `${widthPct}%`,
				top: n.depth * ROW_H,
				height: ROW_H - 2,
				background: cellFill(n),
			}}
		>
			{wideEnough && (
				<span
					className={`truncate font-mono ${
						large ? "text-[11px]" : "text-[10px]"
					} ${n.depth === 0 ? "text-[var(--color-fg-2)]" : "text-[var(--ss-brand-on)]"}`}
				>
					{n.name}
				</span>
			)}
		</button>
	);
}

export const FlameChart = memo(function FlameChart({
	bursts,
	selectedId,
	onSelect,
	labelDensity = "normal",
}: FlameChartProps): React.ReactElement {
	const large = labelDensity === "large";
	const [metric, setMetric] = useState<FlameMetric>("count");
	const rootName = useMemo(
		() => (bursts.length > 0 ? sessionKeyOf(bursts[0]!) : "session"),
		[bursts],
	);
	const cells = useMemo(() => {
		const root = buildFlameModel(bursts, rootName, metric);
		return flattenFlame(root);
	}, [bursts, rootName, metric]);

	if (bursts.length === 0 || cells.length <= 1) {
		return (
			<div className="flex h-full items-center justify-center text-[11px] font-mono text-[var(--color-fg-4)]">
				no tool calls in window
			</div>
		);
	}

	const handlePick = (n: FlameNode, e: React.MouseEvent): void => {
		if (n.id) onSelect(n.id, { x: e.clientX, y: e.clientY });
	};

	const maxDepth = cells.reduce((m, c) => Math.max(m, c.depth), 0);
	const stackH = (maxDepth + 1) * ROW_H;

	return (
		<div className="flex h-full flex-col overflow-hidden p-2">
			<div className="mb-1 flex shrink-0 items-center justify-between">
				<span
					className={`font-mono uppercase tracking-wider ${
						large ? "text-[11px]" : "text-[10px]"
					} text-[var(--color-fg-4)]`}
				>
					flame · root → tool → decision
				</span>
				<MetricToggle metric={metric} onChange={setMetric} />
			</div>
			<div className="relative flex-1 overflow-auto">
				<div className="relative w-full" style={{ height: stackH }}>
					{cells.map((n) => (
						<FlameCell
							key={`${n.depth}:${n.name}:${n.x0.toFixed(4)}`}
							node={n}
							metric={metric}
							selectedId={selectedId}
							large={large}
							onPick={handlePick}
						/>
					))}
				</div>
			</div>
		</div>
	);
});
