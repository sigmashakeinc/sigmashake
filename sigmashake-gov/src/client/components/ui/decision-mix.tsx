import { useEffect, useRef } from "react";
import { animate, shouldReduceMotion } from "../../lib/anima";
import { cn } from "../../lib/utils";
import { LiveCounter } from "./live-counter";
import { DECISION_COLOR, DECISION_TEXT_CLASS } from "./tone";

interface Segment {
	key: string;
	label: string;
	value: number;
	color: string;
	textClass: string;
}

interface DecisionMixProps {
	counters: {
		allow: number;
		block: number;
		ask: number;
		log: number;
		force: number;
		shadow: number;
	};
	className?: string;
	showLegend?: boolean;
}

const SEGMENT_DEFS = [
	{ key: "allow", label: "Allow" },
	{ key: "ask", label: "Ask" },
	{ key: "block", label: "Block" },
	{ key: "force", label: "Force" },
	{ key: "log", label: "Log" },
	{ key: "shadow", label: "Shadow" },
] as const;

function buildSegments(counters: DecisionMixProps["counters"]): Segment[] {
	return SEGMENT_DEFS.map((d) => ({
		key: d.key,
		label: d.label,
		value: counters[d.key],
		color: DECISION_COLOR[d.key],
		textClass: DECISION_TEXT_CLASS[d.key],
	}));
}

function animateSegments(
	row: HTMLDivElement,
	segments: Segment[],
	total: number,
	prevPct: Record<string, number>,
): void {
	const bars = row.querySelectorAll<HTMLDivElement>("[data-seg]");
	if (bars.length === 0) return;

	const reduced = shouldReduceMotion();
	bars.forEach((el) => {
		const key = el.dataset.seg!;
		const seg = segments.find((s) => s.key === key);
		if (!seg) return;
		const pct = total === 0 ? 0 : (seg.value / total) * 100;
		const prev = prevPct[key] ?? 0;
		if (reduced || Math.abs(prev - pct) < 0.01) {
			el.style.width = `${pct}%`;
		} else {
			const ease = "outExpo";
			animate(el, { width: [`${prev}%`, `${pct}%`], duration: 480, ease });
		}
		prevPct[key] = pct;
	});
}

function MixLegend({ segments }: { segments: Segment[] }) {
	return (
		<div className="grid grid-cols-2 gap-x-3 gap-y-1 text-[11px] font-mono">
			{segments.map((s) => (
				<div
					key={s.key}
					className="flex items-center justify-between gap-2 min-w-0"
				>
					<span className="flex items-center gap-1.5 min-w-0">
						<span
							className="h-2 w-2 shrink-0 rounded-sm"
							style={{ background: s.color }}
						/>
						<span
							className={cn("uppercase tracking-wide truncate", s.textClass)}
						>
							{s.label}
						</span>
					</span>
					<LiveCounter
						value={s.value}
						className="shrink-0 tabular-nums text-[var(--ds-text-primary)]"
					/>
				</div>
			))}
		</div>
	);
}

export function DecisionMix({
	counters,
	className,
	showLegend = true,
}: DecisionMixProps) {
	const segments = buildSegments(counters);
	const total = segments.reduce((s, x) => s + x.value, 0);

	const rowRef = useRef<HTMLDivElement | null>(null);
	const prevPctRef = useRef<Record<string, number>>({});

	useEffect(() => {
		const row = rowRef.current;
		if (!row) return;
		animateSegments(row, segments, total, prevPctRef.current);
	}, [total, segments.find]);

	return (
		<div className={cn("flex flex-col gap-2", className)}>
			<div
				ref={rowRef}
				className="flex h-3 w-full overflow-hidden rounded-full border border-[var(--ds-border-subtle)] bg-[var(--ds-bg-subtle)]"
			>
				{total === 0 ? (
					<div className="w-full bg-[var(--ds-bg-subtle)]" />
				) : (
					segments.map((s) => (
						<div
							key={s.key}
							data-seg={s.key}
							style={{
								width: `${total === 0 ? 0 : (s.value / total) * 100}%`,
								background: s.color,
							}}
						/>
					))
				)}
			</div>
			{showLegend ? <MixLegend segments={segments} /> : null}
		</div>
	);
}
