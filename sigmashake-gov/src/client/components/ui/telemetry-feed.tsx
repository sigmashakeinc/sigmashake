import { cva, type VariantProps } from "../../lib/cva";
import { useLayoutEffect, useMemo, useRef, useState } from "react";
import type { EvalBurst } from "../../core/eval-burst";
import { animate, shouldReduceMotion } from "../../lib/anima";
import { friendlyToolVerb } from "../../lib/tool-explainer";
import { cn } from "../../lib/utils";
import { DECISION_COLOR, DECISION_TEXT_CLASS } from "./tone";

const feedVariants = cva(
	"relative font-mono text-[11px] overflow-hidden border bg-[var(--ds-bg-surface)] border-[var(--ds-border-subtle)] rounded-[var(--ss-radius-md)]",
	{
		variants: {
			density: {
				compact: "",
				roomy: "text-[12px]",
			},
		},
		defaultVariants: { density: "compact" },
	},
);

const DECISION_STRIP: Record<string, string> = DECISION_COLOR;
const DECISION_TEXT: Record<string, string> = DECISION_TEXT_CLASS;

interface CommonProps extends VariantProps<typeof feedVariants> {
	className?: string;
	height?: number;
}

interface DecisionFeedProps extends CommonProps {
	variant?: "decision";
	bursts: ReadonlyArray<EvalBurst>;
	windowSize?: number;
	filterDecision?: string | null;
	filterClient?: string | null;
}

interface RawFeedProps extends CommonProps {
	variant: "raw";
	lines: ReadonlyArray<string>;
	windowSize?: number;
}

export type TelemetryFeedProps = DecisionFeedProps | RawFeedProps;

function formatTs(ms: number): string {
	const d = new Date(ms);
	const hh = String(d.getHours()).padStart(2, "0");
	const mm = String(d.getMinutes()).padStart(2, "0");
	const ss = String(d.getSeconds()).padStart(2, "0");
	const mmm = String(d.getMilliseconds()).padStart(3, "0");
	return `${hh}:${mm}:${ss}.${mmm}`;
}

function formatDuration(ns: number): string {
	if (ns < 1000) return `${ns} ns`;
	if (ns < 1_000_000) return `${(ns / 1000).toFixed(1)} µs`;
	if (ns < 1_000_000_000) return `${(ns / 1_000_000).toFixed(2)} ms`;
	return `${(ns / 1_000_000_000).toFixed(2)} s`;
}

export function TelemetryFeed(props: TelemetryFeedProps) {
	if (props.variant === "raw") {
		return <RawFeed {...props} />;
	}
	return <DecisionFeed {...(props as DecisionFeedProps)} />;
}

function selectLiveSlice(
	bursts: ReadonlyArray<EvalBurst>,
	windowSize: number,
	filterDecision: string | null | undefined,
	filterClient: string | null | undefined,
): EvalBurst[] {
	let arr: ReadonlyArray<EvalBurst> = bursts;
	if (filterDecision) arr = arr.filter((b) => b.decision === filterDecision);
	if (filterClient) arr = arr.filter((b) => b.client === filterClient);
	const tail = arr.slice(-windowSize);
	const out = new Array<EvalBurst>(tail.length);
	for (let i = 0; i < tail.length; i++) {
		out[i] = tail[tail.length - 1 - i]!;
	}
	return out;
}

function previewTextOf(b: EvalBurst): string {
	if (b.input_preview && b.input_preview.length > 0) return b.input_preview;
	return b.rule_id ? `rule: ${b.rule_id}` : "—";
}

function useNewestRowAnimation(
	filtered: ReadonlyArray<EvalBurst>,
	paused: boolean,
	topRowRef: React.RefObject<HTMLDivElement | null>,
) {
	const lastAnimatedTs = useRef<number>(0);
	useLayoutEffect(() => {
		if (paused) return;
		const top = filtered[0];
		if (!top) return;
		if (top.ts_ms === lastAnimatedTs.current) return;
		lastAnimatedTs.current = top.ts_ms;
		const el = topRowRef.current;
		if (!el) return;
		if (shouldReduceMotion()) return;
		animate(el, {
			translateX: [-10, 0],
			opacity: [0, 1],
			duration: 220,
			ease: "outExpo",
		});
	}, [filtered, paused]);
}

function FeedRow({
	b,
	rowRef,
}: {
	b: EvalBurst;
	rowRef: React.RefObject<HTMLDivElement | null> | undefined;
}) {
	const previewText = previewTextOf(b);
	return (
		<div
			ref={rowRef}
			className="telemetry-row grid items-center gap-2 px-3 py-1 border-b border-[var(--color-line-0)] last:border-b-0 hover:bg-[var(--ds-bg-subtle)]"
			style={{
				gridTemplateColumns:
					"90px 56px minmax(80px, 130px) minmax(0, 1fr) 70px 80px",
				borderLeft: `3px solid ${DECISION_STRIP[b.decision] ?? "var(--ds-border-strong)"}`,
			}}
		>
			<span className="text-[var(--color-fg-3)] tabular-nums">
				{formatTs(b.ts_ms)}
			</span>
			<span
				className={cn(
					"uppercase tracking-wide font-medium",
					DECISION_TEXT[b.decision] ?? "text-[var(--color-fg-2)]",
				)}
			>
				{b.decision}
			</span>
			<span
				className="text-[var(--color-fg-1)] truncate"
				title={
					b.tool
						? `${b.tool} — ${friendlyToolVerb(b.tool)}`
						: "unknown tool"
				}
			>
				{b.tool || "—"}
			</span>
			<span className="text-[var(--color-fg-2)] truncate" title={previewText}>
				{previewText}
			</span>
			<span className="text-[var(--color-fg-2)] tabular-nums text-right">
				{formatDuration(b.duration_ns)}
			</span>
			<span
				className="text-[var(--color-fg-3)] truncate text-right"
				title={b.client}
			>
				{b.client}
			</span>
		</div>
	);
}

function DecisionFeed({
	bursts,
	windowSize = 60,
	filterDecision,
	filterClient,
	className,
	density,
	height = 260,
}: DecisionFeedProps) {
	const [paused, setPaused] = useState(false);
	const frozenRef = useRef<ReadonlyArray<EvalBurst> | null>(null);

	const liveSlice = useMemo(
		() => selectLiveSlice(bursts, windowSize, filterDecision, filterClient),
		[bursts, filterDecision, filterClient, windowSize],
	);

	if (paused) {
		if (frozenRef.current === null) frozenRef.current = liveSlice;
	} else {
		frozenRef.current = null;
	}
	const filtered = paused && frozenRef.current ? frozenRef.current : liveSlice;

	const topRowRef = useRef<HTMLDivElement | null>(null);
	useNewestRowAnimation(filtered, paused, topRowRef);

	return (
		<div
			className={cn(feedVariants({ density, className }))}
			onMouseEnter={() => setPaused(true)}
			onMouseLeave={() => setPaused(false)}
		>
			<div
				className="overflow-auto"
				style={{ height }}
				tabIndex={0}
				role="region"
				aria-label="Telemetry feed, newest first"
			>
				{filtered.length === 0 ? (
					<div className="px-3 py-4 text-[var(--ds-text-muted)]">
						— waiting for events —
					</div>
				) : (
					filtered.map((b, i) => (
						<FeedRow
							key={b.audit_id ?? `${b.ts_ms}:${b.tool}`}
							b={b}
							rowRef={i === 0 ? topRowRef : undefined}
						/>
					))
				)}
			</div>
			{paused ? <PausedTag /> : null}
		</div>
	);
}

function RawFeed({
	lines,
	windowSize = 300,
	className,
	density,
	height = 260,
}: RawFeedProps) {
	const [paused, setPaused] = useState(false);
	const frozenRef = useRef<ReadonlyArray<string> | null>(null);

	const liveWindow = useMemo(() => {
		const tail = lines.slice(-windowSize);
		const out = new Array<string>(tail.length);
		for (let i = 0; i < tail.length; i++) {
			out[i] = tail[tail.length - 1 - i]!;
		}
		return out;
	}, [lines, windowSize]);

	if (paused) {
		if (frozenRef.current === null) frozenRef.current = liveWindow;
	} else {
		frozenRef.current = null;
	}
	const window = paused && frozenRef.current ? frozenRef.current : liveWindow;

	return (
		<div
			className={cn(feedVariants({ density, className }))}
			onMouseEnter={() => setPaused(true)}
			onMouseLeave={() => setPaused(false)}
		>
			<div
				className="overflow-auto px-3 py-2 leading-relaxed text-[var(--color-fg-2)] whitespace-pre"
				style={{ height }}
				tabIndex={0}
				role="region"
				aria-label="Log tail, newest first"
			>
				{window.length === 0 ? (
					<span className="text-[var(--ds-text-muted)]">— empty —</span>
				) : (
					window.map((line, i) => (
						<div
							key={`${i}:${line.slice(0, 40)}`}
							className="hover:bg-[var(--ds-bg-subtle)]"
						>
							{line}
						</div>
					))
				)}
			</div>
			{paused ? <PausedTag /> : null}
		</div>
	);
}

function PausedTag() {
	return (
		<span className="absolute top-1 right-2 text-[10px] uppercase tracking-wider font-mono text-[var(--ds-text-primary)] bg-[var(--ds-bg-canvas)] px-1.5 py-0.5 border border-[var(--ds-border-strong)] rounded-[var(--ss-radius-xs)]">
			paused
		</span>
	);
}
