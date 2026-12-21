import { toneTextStyle } from "./tone";
import { useEffect, useMemo, useRef } from "react";
import { type AnimHandle, animate } from "../../lib/anima";
import { stagger } from "../../lib/anima/stagger";
import { cn } from "../../lib/utils";
import { LiveCounter } from "./live-counter";
import { Eyebrow } from "./section-header";
import { StreamingSparkline } from "./streaming-sparkline";

interface SystemPulseProps {
	cpuPct: number;
	cpuSeries: number[];
	cpuLimit?: number | undefined;

	memMb: number;
	memSeries: number[];
	memLimit?: number | undefined;

	heapUsedMb: number;
	heapTotalMb: number;
	heapSeries: number[];

	uptimeSec: number;

	className?: string;
}

function formatUptime(sec: number): string {
	if (sec < 60) return `${Math.floor(sec)}s`;
	if (sec < 3600) return `${Math.floor(sec / 60)}m ${Math.floor(sec % 60)}s`;
	if (sec < 86_400) {
		const h = Math.floor(sec / 3600);
		const m = Math.floor((sec % 3600) / 60);
		return `${h}h ${m}m`;
	}
	const d = Math.floor(sec / 86_400);
	const h = Math.floor((sec % 86_400) / 3600);
	return `${d}d ${h}h`;
}

function pulseColor(value: number, limit: number | undefined): string {
	if (limit === undefined || limit <= 0) return "var(--ds-text-primary)";
	const ratio = value / limit;
	if (ratio >= 0.9) return "var(--ds-decision-block)";
	if (ratio >= 0.7) return "var(--ds-decision-ask)";
	return "var(--ds-decision-allow)";
}

function fillFromColor(color: string): string {
	if (color === "var(--ds-decision-block)")
		return "color-mix(in srgb, var(--ds-decision-block) 14%, transparent)";
	if (color === "var(--ds-decision-ask)")
		return "color-mix(in srgb, var(--ds-decision-ask) 14%, transparent)";
	if (color === "var(--ds-decision-allow)")
		return "color-mix(in srgb, var(--ds-decision-allow) 14%, transparent)";
	if (color === "var(--ds-decision-log)")
		return "color-mix(in srgb, var(--ds-decision-log) 14%, transparent)";
	return "color-mix(in srgb, var(--ds-text-primary) 12%, transparent)";
}

function projectSeries(
	series: ReadonlyArray<number>,
	windowMs: number,
): ReadonlyArray<{ ts: number; v: number }> {
	if (series.length === 0) return [];
	const now = Date.now();
	const step = windowMs / Math.max(1, series.length);
	const out: { ts: number; v: number }[] = new Array(series.length);
	for (let i = 0; i < series.length; i++) {
		out[i] = {
			ts: now - (series.length - 1 - i) * step,
			v: series[i]!,
		};
	}
	return out;
}

export function SystemPulse({
	cpuPct,
	cpuSeries,
	cpuLimit,
	memMb,
	memSeries,
	memLimit,
	heapUsedMb,
	heapTotalMb,
	heapSeries,
	uptimeSec,
	className,
}: SystemPulseProps) {
	const windowMs = 60_000;
	const cpuColor = pulseColor(cpuPct, cpuLimit);
	const memColor = pulseColor(memMb, memLimit);
	const heapColor = "var(--ds-decision-log)";

	const cpuSamples = useMemo(
		() => projectSeries(cpuSeries, windowMs),
		[cpuSeries],
	);
	const memSamples = useMemo(
		() => projectSeries(memSeries, windowMs),
		[memSeries],
	);
	const heapSamples = useMemo(
		() => projectSeries(heapSeries, windowMs),
		[heapSeries],
	);

	const tileRefs = useRef<Array<HTMLDivElement | null>>([]);
	useEffect(() => {
		const nodes = tileRefs.current.filter((n): n is HTMLDivElement => !!n);
		if (nodes.length === 0) return;
		nodes.forEach((n) => {
			n.style.opacity = "0";
			n.style.transform = "translateY(28px) scale(0.94)";
		});
		const handle = animate(nodes, {
			translateY: [28, 0],
			scale: [0.94, 1],
			opacity: [0, 1],
			duration: 720,
			delay: stagger(140),
			ease: "outBack(1.25)",
			onComplete: (target: Element) => {
				(target as HTMLElement).style.transform = "";
			},
		});
		return () => handle.cancel();
	}, []);

	const cpuBreach =
		cpuLimit !== undefined && cpuLimit > 0 && cpuPct >= cpuLimit * 0.9;
	const memBreach =
		memLimit !== undefined && memLimit > 0 && memMb >= memLimit * 0.9;

	return (
		<div
			className={cn(
				"rounded-[var(--ss-radius-md)] border bg-[var(--ds-bg-surface)] border-[var(--ds-border-subtle)] p-3",
				className,
			)}
		>
			<div className="grid grid-cols-2 lg:grid-cols-4 gap-3">
				<Tile
					registerRef={(el) => (tileRefs.current[0] = el)}
					label="CPU"
					color={cpuColor}
					fill={fillFromColor(cpuColor)}
					pulse={cpuBreach}
					valueNode={
						<span>
							<LiveCounter
								value={cpuPct}
								format={(n) => n.toFixed(1)}
								className="text-[var(--ds-text-primary)]"
							/>
							<span className="text-[var(--ds-text-secondary)] ml-1.5 text-base">
								%
							</span>
						</span>
					}
					subText={cpuLimit ? `limit ${cpuLimit}%` : undefined}
					samples={cpuSamples}
					maxValue={100}
					windowMs={windowMs}
				/>
				<Tile
					registerRef={(el) => (tileRefs.current[1] = el)}
					label="Memory"
					color={memColor}
					fill={fillFromColor(memColor)}
					pulse={memBreach}
					valueNode={
						<span>
							<LiveCounter
								value={memMb}
								format={(n) => n.toFixed(0)}
								className="text-[var(--ds-text-primary)]"
							/>
							<span className="text-[var(--ds-text-secondary)] ml-1.5 text-base">
								MB
							</span>
						</span>
					}
					subText={memLimit ? `limit ${memLimit} MB` : undefined}
					samples={memSamples}
					maxValue={memLimit ? memLimit * 1.1 : undefined}
					windowMs={windowMs}
				/>
				<Tile
					registerRef={(el) => (tileRefs.current[2] = el)}
					label="Heap"
					color={heapColor}
					fill={fillFromColor(heapColor)}
					valueNode={
						<span>
							<LiveCounter
								value={heapUsedMb}
								format={(n) => n.toFixed(0)}
								className="text-[var(--ds-text-primary)]"
							/>
							<span className="text-[var(--ds-text-secondary)] ml-1.5 text-base">
								/ {heapTotalMb.toFixed(0)} MB
							</span>
						</span>
					}
					subText={
						heapTotalMb > 0
							? `${((heapUsedMb / heapTotalMb) * 100).toFixed(0)}% used`
							: undefined
					}
					samples={heapSamples}
					maxValue={heapTotalMb > 0 ? heapTotalMb : undefined}
					windowMs={windowMs}
				/>
				<Tile
					registerRef={(el) => (tileRefs.current[3] = el)}
					label="Uptime"
					color="var(--ds-text-secondary)"
					fill="color-mix(in srgb, var(--ds-text-secondary) 6%, transparent)"
					valueNode={
						<span className="text-[var(--ds-text-primary)] tabular-nums">
							{formatUptime(uptimeSec)}
						</span>
					}
					subText="since daemon start"
				/>
			</div>
		</div>
	);
}

function startBreachLoop(ref: React.MutableRefObject<HTMLDivElement | null>): () => void {
	let cancelled = false;
	let handle: AnimHandle | null = null;
	const loop = () => {
		if (cancelled || !ref.current) return;
		handle = animate(ref.current, {
			"--breach": [0, 1],
			duration: 420,
			ease: "outCubic",
			onComplete: () => {
				if (cancelled || !ref.current) return;
				handle = animate(ref.current, {
					"--breach": [1, 0],
					duration: 560,
					ease: "outCubic",
					onComplete: () => {
						if (cancelled) return;
						loop();
					},
				});
			},
		});
	};
	loop();
	return () => {
		cancelled = true;
		handle?.cancel();
		const node = ref.current;
		if (node) node.style.removeProperty("--breach");
	};
}

function useBreachPulse(
	ref: React.MutableRefObject<HTMLDivElement | null>,
	pulse: boolean | undefined,
) {
	useEffect(() => {
		if (!pulse) return;
		if (!ref.current) return;
		return startBreachLoop(ref);
	}, [pulse]);
}

function TileSeries({
	samples,
	windowMs,
	color,
	fill,
	maxValue,
}: {
	samples: ReadonlyArray<{ ts: number; v: number }> | undefined;
	windowMs: number | undefined;
	color: string;
	fill: string;
	maxValue: number | undefined;
}) {
	if (samples && samples.length >= 2) {
		return (
			<div className="mt-auto">
				<StreamingSparkline
					samples={samples}
					width={320}
					height={64}
					windowMs={windowMs ?? 60_000}
					color={color}
					fillColor={fill}
					maxValue={maxValue}
					className="w-full"
				/>
			</div>
		);
	}
	return (
		<div className="mt-auto h-[64px] flex items-end">
			<span className="text-[10px] font-mono text-[var(--ds-text-muted)]">
				— no series —
			</span>
		</div>
	);
}

function Tile({
	label,
	valueNode,
	subText,
	color,
	fill,
	samples,
	maxValue,
	windowMs,
	pulse,
	registerRef,
}: {
	label: string;
	valueNode: React.ReactNode;
	subText?: string | undefined;
	color: string;
	fill: string;
	samples?: ReadonlyArray<{ ts: number; v: number }>;
	maxValue?: number | undefined;
	windowMs?: number;
	pulse?: boolean;
	registerRef: (el: HTMLDivElement | null) => void;
}) {
	const ref = useRef<HTMLDivElement | null>(null);
	const handleRef = (el: HTMLDivElement | null) => {
		ref.current = el;
		registerRef(el);
	};

	useBreachPulse(ref, pulse);

	return (
		<div
			ref={handleRef}
			className="flex flex-col gap-2 rounded-[var(--ss-radius-md)] border bg-[var(--ds-bg-surface)] border-[var(--ds-border-subtle)] px-4 py-3 min-h-[140px] system-pulse__tile"
			data-breach={pulse ? "true" : undefined}
		>
			<div className="flex items-baseline justify-between">
				<Eyebrow as="span">{label}</Eyebrow>
				{subText ? (
					<span className="text-[10px] font-mono text-[var(--ds-text-muted)] tabular-nums">
						{subText}
					</span>
				) : null}
			</div>
			<span
				className="text-[1.9rem] leading-none font-semibold tracking-tight font-mono"
				style={toneTextStyle(color)}
			>
				{valueNode}
			</span>
			<TileSeries
				samples={samples}
				windowMs={windowMs}
				color={color}
				fill={fill}
				maxValue={maxValue}
			/>
		</div>
	);
}
