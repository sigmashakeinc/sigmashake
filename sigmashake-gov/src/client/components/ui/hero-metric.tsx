import { cva, type VariantProps } from "../../lib/cva";
import { useEffect, useMemo, useRef } from "react";
import { animate } from "../../lib/anima";
import { cn } from "../../lib/utils";
import { LiveCounter } from "./live-counter";
import { Sparkline } from "./sparkline";
import { StreamingSparkline } from "./streaming-sparkline";
import { Eyebrow } from "./section-header";
import { TONE_COLOR, TONE_TEXT_CLASS } from "./tone";

const heroVariants = cva(
	"hero-metric relative flex flex-col gap-2 rounded-[var(--ss-radius-md)] border bg-[var(--ds-bg-surface)] border-[var(--ds-border-subtle)] px-4 py-3 overflow-hidden",
	{
		variants: {
			tone: {
				neutral: "hero-metric--neutral",
				amber: "hero-metric--amber",
				green: "hero-metric--green",
				red: "hero-metric--red",
				blue: "hero-metric--blue",
				purple: "hero-metric--purple",
				gray: "hero-metric--gray",
			},
		},
		defaultVariants: { tone: "neutral" },
	},
);

const TONE_STROKE: Record<string, string> = {
	neutral: TONE_COLOR.neutral,
	amber: TONE_COLOR.amber,
	green: TONE_COLOR.green,
	red: TONE_COLOR.red,
	blue: TONE_COLOR.blue,
	purple: TONE_COLOR.purple,
	gray: TONE_COLOR.gray,
};

const TONE_FILL: Record<string, string> = {
	neutral: "color-mix(in srgb, var(--ds-text-primary) 10%, transparent)",
	amber: "color-mix(in srgb, var(--ds-decision-ask) 14%, transparent)",
	green: "color-mix(in srgb, var(--ds-decision-allow) 14%, transparent)",
	red: "color-mix(in srgb, var(--ds-decision-block) 14%, transparent)",
	blue: "color-mix(in srgb, var(--ds-decision-force) 14%, transparent)",
	purple: "color-mix(in srgb, var(--ds-decision-log) 14%, transparent)",
	gray: "color-mix(in srgb, var(--ds-text-muted) 10%, transparent)",
};

const TONE_VALUE_CLASS: Record<string, string> = TONE_TEXT_CLASS;

interface BurstLite {
	ts_ms: number;
	decision: string;
}

export interface HeroMetricProps
	extends Omit<React.HTMLAttributes<HTMLDivElement>, "filter">,
		VariantProps<typeof heroVariants> {
	label: string;
	value: number;
	series?: number[];
	burstRing?: ReadonlyArray<BurstLite>;
	filter?: (b: BurstLite) => boolean;
	sparkWindowMs?: number;
	sub?: string | undefined;
	format?: ((n: number) => string) | undefined;
	href?: string;
	pending?: boolean;
}

const SPARK_BUCKET_MS = 1000;
const EMA_ALPHA = 0.35;

export function deriveRateSamples(
	ring: ReadonlyArray<BurstLite>,
	filter: ((b: BurstLite) => boolean) | undefined,
	windowMs: number,
): ReadonlyArray<{ ts: number; v: number }> {
	const now = Date.now();
	const cutoff = now - windowMs;
	const buckets = Math.max(2, Math.floor(windowMs / SPARK_BUCKET_MS));
	const counts = new Array<number>(buckets).fill(0);

	for (const b of ring) {
		if (filter && !filter(b)) continue;
		if (b.ts_ms < cutoff || b.ts_ms > now) continue;
		const idx = buckets - 1 - Math.floor((now - b.ts_ms) / SPARK_BUCKET_MS);
		if (idx >= 0 && idx < buckets) counts[idx]!++;
	}

	const out: { ts: number; v: number }[] = new Array(buckets);
	let ema = counts[0]!;
	for (let i = 0; i < buckets; i++) {
		ema = EMA_ALPHA * counts[i]! + (1 - EMA_ALPHA) * ema;
		out[i] = { ts: cutoff + (i + 1) * SPARK_BUCKET_MS, v: ema };
	}
	return out;
}

function toneStyles(tone: string) {
	return {
		stroke: TONE_STROKE[tone] ?? TONE_STROKE.neutral!,
		fill: TONE_FILL[tone] ?? TONE_FILL.neutral!,
		valueClass: TONE_VALUE_CLASS[tone] ?? TONE_VALUE_CLASS.neutral!,
	};
}

function pulseTick(el: HTMLElement): void {
	animate(el, {
		"--tick": [0, 1],
		duration: 160,
		ease: "outCubic",
		onComplete: () => {
			animate(el, {
				"--tick": [1, 0],
				duration: 520,
				ease: "outCubic",
				onComplete: (target) => {
					(target as HTMLElement).style.removeProperty("--tick");
				},
			});
		},
	});
}

function useTickPulse(ref: React.RefObject<HTMLDivElement | null>, value: number) {
	const lastVal = useRef(value);
	useEffect(() => {
		if (lastVal.current === value) return;
		lastVal.current = value;
		const el = ref.current;
		if (!el) return;
		pulseTick(el);
	}, [value]);
}

function ValueDisplay({
	pending,
	value,
	format,
	valueClass,
}: {
	pending: boolean;
	value: number;
	format: ((n: number) => string) | undefined;
	valueClass: string;
}) {
	if (pending) {
		return (
			<span
				aria-busy="true"
				className={cn(
					"text-[2.4rem] leading-none font-semibold tracking-tight tabular-nums",
					"text-[var(--ds-text-muted)]",
				)}
			>
				—
			</span>
		);
	}
	return (
		<LiveCounter
			value={value}
			format={format}
			className={cn(
				"text-[2.4rem] leading-none font-semibold tracking-tight",
				valueClass,
			)}
		/>
	);
}

function SparkSlot({
	streamSamples,
	series,
	sparkWindowMs,
	stroke,
	fill,
}: {
	streamSamples: ReadonlyArray<{ ts: number; v: number }> | null;
	series: number[] | undefined;
	sparkWindowMs: number;
	stroke: string;
	fill: string;
}) {
	if (streamSamples !== null) {
		return (
			<StreamingSparkline
				samples={streamSamples}
				width={108}
				height={36}
				windowMs={sparkWindowMs}
				color={stroke}
				fillColor={fill}
				className="shrink-0"
			/>
		);
	}
	if (series && series.length >= 2) {
		return <Sparkline data={series} width={96} height={28} color={stroke} />;
	}
	return null;
}

export function HeroMetric({
	label,
	value,
	series,
	burstRing,
	filter,
	sparkWindowMs = 60_000,
	sub,
	tone,
	format,
	href,
	pending = false,
	className,
	...props
}: HeroMetricProps) {
	const { stroke, fill, valueClass } = toneStyles((tone ?? "neutral") as string);

	const ref = useRef<HTMLDivElement | null>(null);
	useTickPulse(ref, value);

	const streamSamples = useMemo(
		() =>
			burstRing ? deriveRateSamples(burstRing, filter, sparkWindowMs) : null,
		[burstRing, filter, sparkWindowMs],
	);

	const tile = (
		<div
			ref={ref}
			className={cn(
				heroVariants({ tone, className }),
				href && "is-link cursor-pointer",
			)}
			{...props}
		>
			<div className="flex items-center justify-between">
				<Eyebrow as="span">{label}</Eyebrow>
				{sub ? (
					<span className="text-[10px] font-mono text-[var(--ds-text-secondary)] tabular-nums">
						{sub}
					</span>
				) : null}
			</div>
			<div className="flex items-end justify-between gap-3">
				<ValueDisplay
					pending={pending}
					value={value}
					format={format}
					valueClass={valueClass}
				/>
				<SparkSlot
					streamSamples={streamSamples}
					series={series}
					sparkWindowMs={sparkWindowMs}
					stroke={stroke}
					fill={fill}
				/>
			</div>
		</div>
	);

	if (!href) return tile;
	return (
		<a href={href} className="contents" aria-label={`${label} — open Monitor`}>
			{tile}
		</a>
	);
}
