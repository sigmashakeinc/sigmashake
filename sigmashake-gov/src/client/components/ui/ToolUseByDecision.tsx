import { useMemo } from "react";
import type { EvalBurst } from "../../core/eval-burst";
import {
	aggregateByTool,
	DECISION_ORDER,
} from "../graph/charts/chart-data";
import { cn } from "../../lib/utils";
import { DECISION_COLOR, DECISION_TEXT_CLASS } from "./tone";

interface ToolUseByDecisionProps {
	bursts: readonly EvalBurst[];
	limit?: number;
	className?: string;
}

const DECISION_FILL: Record<string, string> = DECISION_COLOR;
const DECISION_TEXT: Record<string, string> = DECISION_TEXT_CLASS;

export function ToolUseByDecision({
	bursts,
	limit = 8,
	className,
}: ToolUseByDecisionProps) {
	const rows = useMemo(
		() => aggregateByTool(bursts).slice(0, limit),
		[bursts, limit],
	);

	if (rows.length === 0) {
		return (
			<div
				className={cn(
					"rounded-[var(--ss-radius-xl)] border border-dashed border-[var(--ds-border-subtle)] px-4 py-6 text-center text-xs font-mono text-[var(--ds-text-secondary)]",
					className,
				)}
			>
				no tool-call data yet
			</div>
		);
	}

	const present = DECISION_ORDER.filter((d) =>
		rows.some((r) => r.byDecision[d] > 0),
	);

	return (
		<div className={cn("flex flex-col gap-2", className)}>
			{rows.map((row) => (
				<div
					key={row.tool}
					className="flex items-center gap-2 text-[11px] font-mono"
				>
					<span
						className="w-28 shrink-0 truncate text-[var(--ds-text-secondary)]"
						title={row.tool}
					>
						{row.tool}
					</span>
					<div className="flex h-3 flex-1 overflow-hidden rounded-full border border-[var(--ds-border-subtle)] bg-[var(--ds-bg-subtle)]">
						{row.count === 0
							? null
							: DECISION_ORDER.map((d) => {
									const n = row.byDecision[d];
									if (!n) return null;
									return (
										<div
											key={d}
											style={{
												width: `${(n / row.count) * 100}%`,
												background: DECISION_FILL[d],
											}}
											title={`${row.tool} · ${d}: ${n}`}
										/>
									);
								})}
					</div>
					<span className="w-10 shrink-0 text-right tabular-nums text-[var(--ds-text-secondary)]">
						{row.count}
					</span>
				</div>
			))}
			{present.length > 0 ? (
				<div className="mt-1 flex flex-wrap gap-x-3 gap-y-0.5 text-[10px] font-mono">
					{present.map((d) => (
						<span
							key={d}
							className={cn(
								"flex items-center gap-1 uppercase tracking-wide",
								DECISION_TEXT[d],
							)}
						>
							<span
								className="h-1.5 w-1.5 rounded-sm"
								style={{ background: DECISION_FILL[d] }}
							/>
							{d}
						</span>
					))}
				</div>
			) : null}
		</div>
	);
}
