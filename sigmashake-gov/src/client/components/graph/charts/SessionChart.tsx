import { memo } from "react";
import type { EvalBurst } from "../../../core/eval-burst";
import { GraphCanvas } from "../GraphCanvas";
import { BarChart } from "./BarChart";
import type { ChartType } from "./chart-types";
import { FlameChart } from "./FlameChart";
import { NodeTreeChart } from "./NodeTreeChart";
import { TimelineChart } from "./TimelineChart";
import { TraceChart } from "./TraceChart";

export interface SessionChartProps {
	chartType: ChartType;
	bursts: readonly EvalBurst[];
	spiralBursts: readonly EvalBurst[];
	paused: boolean;
	selectedId: string | null;
	onSelect(id: string | null, anchor?: { x: number; y: number }): void;
	burstSeq: number;
	compact?: boolean;
	activePanelCount?: number;
	labelDensity?: "normal" | "large";
	onFrameTime?(emaMs: number): void;
}

export const SessionChart = memo(function SessionChart(
	props: SessionChartProps,
): React.ReactElement {
	const {
		chartType,
		bursts,
		spiralBursts,
		paused,
		selectedId,
		onSelect,
		burstSeq,
		compact,
		activePanelCount,
		labelDensity,
		onFrameTime,
	} = props;

	switch (chartType) {
			case "trace":
				return (
					<TraceChart
					bursts={bursts}
					selectedId={selectedId}
					onSelect={onSelect}
						labelDensity={labelDensity}
					/>
				);
			case "timeline":
				return (
					<TimelineChart
						bursts={bursts}
						selectedId={selectedId}
						onSelect={onSelect}
						labelDensity={labelDensity}
					/>
				);
		case "flame":
			return (
				<FlameChart
					bursts={bursts}
					selectedId={selectedId}
					onSelect={onSelect}
					labelDensity={labelDensity}
				/>
			);
		case "bars-h":
			return (
				<BarChart
					bursts={bursts}
					orientation="horizontal"
					selectedId={selectedId}
					onSelect={onSelect}
					labelDensity={labelDensity}
				/>
			);
		case "bars-v":
			return (
				<BarChart
					bursts={bursts}
					orientation="vertical"
					selectedId={selectedId}
					onSelect={onSelect}
					labelDensity={labelDensity}
				/>
			);
		case "tree":
			return (
				<NodeTreeChart
					bursts={bursts}
					selectedId={selectedId}
					onSelect={onSelect}
					labelDensity={labelDensity}
				/>
			);
		default:
			return (
				<GraphCanvas
					bursts={spiralBursts}
					paused={paused}
					selectedId={selectedId}
					onSelect={onSelect}
					burstSeq={burstSeq}
					compact={compact}
					activePanelCount={activePanelCount}
					labelDensity={labelDensity}
					onFrameTime={onFrameTime}
				/>
			);
	}
});
