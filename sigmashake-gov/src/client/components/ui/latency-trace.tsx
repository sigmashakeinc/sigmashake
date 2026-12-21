import { useEffect, useMemo, useRef, useState } from "react";
import type { EvalBurst } from "../../core/eval-burst";
import {
	computeLatencyTraceLayout,
	type LatencyTraceLayout,
} from "../../lib/latency-trace-layout";
import { cn } from "../../lib/utils";
import { registerRAF } from "../graph/raf-coordinator";
import { LatencyGauge } from "./latency-gauge";
import { StreamingSparkline } from "./streaming-sparkline";
import { Eyebrow } from "./section-header";
import { DECISION_COLOR, toneTextStyle } from "./tone";

const REDRAW_THROTTLE_MS = 500;

export function latencyTraceShouldRedraw(
	dirty: boolean,
	nowMs: number,
	lastDrawMs: number,
	throttleMs: number,
): boolean {
	return dirty || nowMs - lastDrawMs >= throttleMs;
}

const SCATTER_DECISIONS = ["allow", "block", "ask", "log", "force", "shadow"] as const;

const INHERITED_INK = "currentColor";

export interface ScatterPalette {
	dots: Record<string, string>;
	label: string;
	grid: string;
}

export function resolveScatterPalette(
	read: (name: string) => string,
): ScatterPalette {
	const role = (name: string): string => read(name).trim() || INHERITED_INK;
	const dots: Record<string, string> = {};
	for (const decision of SCATTER_DECISIONS) {
		dots[decision] = role(`--ds-decision-${decision}`);
	}
	return {
		dots,
		label: role("--ds-text-muted"),
		grid: role("--ds-line-faint"),
	};
}

export function scatterDotFill(palette: ScatterPalette, decision: string): string {
	return palette.dots[decision] ?? palette.dots.shadow ?? INHERITED_INK;
}

function readCanvasRole(canvas: HTMLCanvasElement): (name: string) => string {
	return (name) => {
		if (typeof getComputedStyle !== "function") return "";
		try {
			return getComputedStyle(canvas).getPropertyValue(name);
		} catch {
			return "";
		}
	};
}

export interface LatencyTraceProps {
	latency:
		| {
				p50_ns: number;
				p95_ns: number;
				p99_ns: number;
				max_ns?: number;
				samples?: number;
		  }
		| null
		| undefined;
	bursts: ReadonlyArray<EvalBurst>;
	gaugeMaxMs?: number;
	windowMs?: number;
	trendWindowSec?: number;
	gaugeSize?: number;
	compact?: boolean;
	className?: string;
}

interface Dot {
	ts: number;
	durationNs: number;
	decision: string;
}

function fmtNs(ns: number): string {
	if (!Number.isFinite(ns) || ns <= 0) return "—";
	if (ns < 1_000) return `${ns} ns`;
	if (ns < 1_000_000) return `${(ns / 1000).toFixed(1)} µs`;
	return `${(ns / 1_000_000).toFixed(2)} ms`;
}

function observeLayout(
	el: HTMLElement,
	gaugeSize: number,
	setLayout: (layout: LatencyTraceLayout) => void,
): () => void {
	let raf = 0;
	let lastW = 0;
	let lastH = 0;
	const applyFromRect = (rect: { width: number; height: number }) => {
		const w = Math.round(rect.width / 4) * 4;
		const h = Math.round(rect.height / 4) * 4;
		if (w === lastW && h === lastH) return;
		lastW = w;
		lastH = h;
		setLayout(computeLatencyTraceLayout(w, h, gaugeSize));
	};
	applyFromRect(el.getBoundingClientRect());
	const ro = new ResizeObserver((entries) => {
		const entry = entries[0];
		if (!entry) return;
		if (raf) cancelAnimationFrame(raf);
		raf = requestAnimationFrame(() => {
			applyFromRect(entry.contentRect);
		});
	});
	ro.observe(el);
	return () => {
		if (raf) cancelAnimationFrame(raf);
		ro.disconnect();
	};
}

function useResponsiveLayout(
	outerRef: React.RefObject<HTMLDivElement | null>,
	gaugeSize: number,
): LatencyTraceLayout {
	const initialLayout = useMemo(
		() => computeLatencyTraceLayout(gaugeSize * 2, gaugeSize * 2, gaugeSize),
		[gaugeSize],
	);
	const [layout, setLayout] = useState<LatencyTraceLayout>(initialLayout);

	useEffect(() => {
		const el = outerRef.current;
		if (!el || typeof ResizeObserver === "undefined") return;
		return observeLayout(el, gaugeSize, setLayout);
	}, [gaugeSize]);

	return layout;
}

interface ScatterCfg {
	windowMs: number;
	fadeMs: number;
	tailMinAlpha: number;
	yMinNs: number;
	yMaxNs: number;
	logMin: number;
	logMax: number;
}

function scatterCfg(windowMs: number, gaugeMaxMs: number): ScatterCfg {
	const yMinNs = 1_000;
	const yMaxNs = gaugeMaxMs * 1_000_000;
	return {
		windowMs,
		fadeMs: 8_000,
		tailMinAlpha: 0.25,
		yMinNs,
		yMaxNs,
		logMin: Math.log10(yMinNs),
		logMax: Math.log10(yMaxNs),
	};
}

function drawScatterGrid(
	ctx: CanvasRenderingContext2D,
	cssW: number,
	cssH: number,
	cfg: ScatterCfg,
	palette: ScatterPalette,
): void {
	ctx.strokeStyle = palette.grid;
	ctx.lineWidth = 1;
	ctx.setLineDash([2, 4]);
	const gridLines: Array<{ ns: number; label: string }> = [
		{ ns: 100_000, label: "100µs" },
		{ ns: 1_000_000, label: "1ms" },
		{ ns: 10_000_000, label: "10ms" },
	];
	ctx.font = "9px ui-monospace, SFMono-Regular, Menlo, monospace";
	ctx.textBaseline = "middle";
	ctx.fillStyle = palette.label;
	for (const g of gridLines) {
		if (g.ns < cfg.yMinNs || g.ns > cfg.yMaxNs) continue;
		const ratio = (Math.log10(g.ns) - cfg.logMin) / (cfg.logMax - cfg.logMin);
		const y = cssH - ratio * cssH;
		ctx.beginPath();
		ctx.moveTo(0, y);
		ctx.lineTo(cssW - 28, y);
		ctx.stroke();
		ctx.fillText(g.label, cssW - 26, y);
	}
	ctx.setLineDash([]);
}

function dotAlpha(age: number, cfg: ScatterCfg): number {
	const { fadeMs, tailMinAlpha, windowMs } = cfg;
	if (age <= fadeMs) return 1 - (age / fadeMs) * (1 - tailMinAlpha);
	const tailSpan = windowMs - fadeMs;
	return tailSpan > 0
		? Math.max(0, tailMinAlpha * (1 - (age - fadeMs) / tailSpan))
		: 0;
}

function drawDots(
	ctx: CanvasRenderingContext2D,
	dots: Dot[],
	cssW: number,
	cssH: number,
	cfg: ScatterCfg,
	now: number,
	cutoff: number,
	palette: ScatterPalette,
): void {
	ctx.globalCompositeOperation = "source-over";
	for (const d of dots) {
		const x = ((d.ts - cutoff) / cfg.windowMs) * cssW;
		const ns = Math.max(cfg.yMinNs, Math.min(cfg.yMaxNs, d.durationNs));
		const yRatio = (Math.log10(ns) - cfg.logMin) / (cfg.logMax - cfg.logMin);
		const y = cssH - yRatio * cssH;
		const alpha = dotAlpha(now - d.ts, cfg);
		if (alpha <= 0) continue;
		ctx.globalAlpha = alpha;
		ctx.fillStyle = scatterDotFill(palette, d.decision);
		ctx.beginPath();
		ctx.arc(x, y, 2.5, 0, Math.PI * 2);
		ctx.fill();
	}
	ctx.globalAlpha = 1;
}

function drawAxisCues(
	ctx: CanvasRenderingContext2D,
	cssW: number,
	cssH: number,
	windowMs: number,
	palette: ScatterPalette,
): void {
	ctx.fillStyle = palette.label;
	ctx.font = "9px ui-monospace, SFMono-Regular, Menlo, monospace";
	ctx.textBaseline = "bottom";
	ctx.textAlign = "left";
	ctx.fillText(`← ${Math.round(windowMs / 1000)} s ago`, 4, cssH - 2);
	ctx.textAlign = "right";
	ctx.fillText("now →", cssW - 4, cssH - 2);
	ctx.textAlign = "left";
}

interface PaintState {
	dpr: number;
	cssW: number;
	cssH: number;
	lastDrawMs: number;
}

function syncBackingStore(
	canvas: HTMLCanvasElement,
	ctx: CanvasRenderingContext2D,
	st: PaintState,
	dpr: number,
	cssW: number,
	cssH: number,
): void {
	if (cssW === st.cssW && cssH === st.cssH && dpr === st.dpr) return;
	canvas.width = Math.floor(cssW * dpr);
	canvas.height = Math.floor(cssH * dpr);
	ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
	st.cssW = cssW;
	st.cssH = cssH;
	st.dpr = dpr;
}

interface ScatterRefs {
	dotsRef: React.MutableRefObject<Dot[]>;
	dirtyRef: React.MutableRefObject<boolean>;
}

function dropExpired(dots: Dot[], cutoff: number): void {
	while (dots.length && dots[0]!.ts < cutoff) dots.shift();
}

function paintScatter(
	canvas: HTMLCanvasElement,
	ctx: CanvasRenderingContext2D,
	st: PaintState,
	refs: ScatterRefs,
	cfg: ScatterCfg,
): void {
	const nowMono = performance.now();
	if (!latencyTraceShouldRedraw(refs.dirtyRef.current, nowMono, st.lastDrawMs, REDRAW_THROTTLE_MS)) {
		return;
	}
	refs.dirtyRef.current = false;
	st.lastDrawMs = nowMono;

	const dpr = window.devicePixelRatio || 1;
	const cssW = canvas.clientWidth;
	const cssH = canvas.clientHeight;
	if (cssW === 0 || cssH === 0) return;
	syncBackingStore(canvas, ctx, st, dpr, cssW, cssH);

	ctx.clearRect(0, 0, cssW, cssH);
	const palette = resolveScatterPalette(readCanvasRole(canvas));
	drawScatterGrid(ctx, cssW, cssH, cfg, palette);

	const now = Date.now();
	const cutoff = now - cfg.windowMs;
	dropExpired(refs.dotsRef.current, cutoff);
	drawDots(ctx, refs.dotsRef.current, cssW, cssH, cfg, now, cutoff, palette);
	drawAxisCues(ctx, cssW, cssH, cfg.windowMs, palette);
}

function registerWhileVisible(
	draw: () => void,
	dirtyRef: React.MutableRefObject<boolean>,
): () => void {
	let unregister: (() => void) | null = null;
	const sync = () => {
		const hidden = typeof document !== "undefined" && document.hidden;
		if (hidden) {
			if (unregister) {
				unregister();
				unregister = null;
			}
			return;
		}
		if (!unregister) {
			dirtyRef.current = true;
			[unregister] = registerRAF(draw);
		}
	};
	sync();
	const onVisibilityChange = () => sync();
	document.addEventListener("visibilitychange", onVisibilityChange);

	return () => {
		document.removeEventListener("visibilitychange", onVisibilityChange);
		if (unregister) unregister();
	};
}

function foldBursts(
	bursts: ReadonlyArray<EvalBurst>,
	windowMs: number,
	dots: Dot[],
	lastBurstTsRef: React.MutableRefObject<number>,
): void {
	const lastSeen = lastBurstTsRef.current;
	let maxTs = lastSeen;
	for (const b of bursts) {
		if (b.ts_ms <= lastSeen) continue;
		dots.push({
			ts: b.ts_ms,
			durationNs: b.duration_ns,
			decision: b.decision,
		});
		if (b.ts_ms > maxTs) maxTs = b.ts_ms;
	}
	lastBurstTsRef.current = maxTs;
	dropExpired(dots, Date.now() - windowMs * 2);
}

function useScatter(
	bursts: ReadonlyArray<EvalBurst>,
	layout: LatencyTraceLayout,
	windowMs: number,
	gaugeMaxMs: number,
) {
	const canvasRef = useRef<HTMLCanvasElement | null>(null);
	const dotsRef = useRef<Dot[]>([]);
	const lastBurstTsRef = useRef<number>(0);
	const dirtyRef = useRef(true);

	useEffect(() => {
		if (bursts.length === 0) return;
		foldBursts(bursts, windowMs, dotsRef.current, lastBurstTsRef);
		dirtyRef.current = true;
	}, [bursts, windowMs]);

	useEffect(() => {
		dirtyRef.current = true;
	}, [layout]);

	useEffect(() => {
		const canvas = canvasRef.current;
		if (!canvas) return;
		const ctx = canvas.getContext("2d");
		if (!ctx) return;

		const st: PaintState = { dpr: 0, cssW: 0, cssH: 0, lastDrawMs: 0 };
		const cfg = scatterCfg(windowMs, gaugeMaxMs);
		const refs: ScatterRefs = { dotsRef, dirtyRef };
		return registerWhileVisible(() => paintScatter(canvas, ctx, st, refs, cfg), dirtyRef);
	}, [windowMs, gaugeMaxMs]);

	return { canvasRef, dotsRef };
}

type TrendPoint = { ts: number; v: number };

function pushTrendSample(arr: TrendPoint[], ns: number, now: number, cutoff: number): void {
	const v = ns / 1_000_000;
	if (arr.length === 0) arr.push({ ts: cutoff, v });
	arr.push({ ts: now, v });
	while (arr.length > 1 && arr[0]!.ts < cutoff) arr.shift();
}

function useTrendSamples(
	latency: LatencyTraceProps["latency"],
	trendWindowSec: number,
) {
	const trendRef = useRef<{
		p50: TrendPoint[];
		p95: TrendPoint[];
		p99: TrendPoint[];
	}>({ p50: [], p95: [], p99: [] });

	useEffect(() => {
		if (!latency) return;
		const trend = trendRef.current;
		const now = Date.now();
		const cutoff = now - trendWindowSec * 1000;
		pushTrendSample(trend.p50, latency.p50_ns, now, cutoff);
		pushTrendSample(trend.p95, latency.p95_ns, now, cutoff);
		pushTrendSample(trend.p99, latency.p99_ns, now, cutoff);
	}, [latency, trendWindowSec]);

	// biome-ignore lint/correctness/useExhaustiveDependencies: trendRef.current is mutated by the [latency] effect above; re-bake keys off `latency`, not the ref.
	return useMemo(() => {
		const t = trendRef.current;
		return {
			p50: [...t.p50],
			p95: [...t.p95],
			p99: [...t.p99],
		};
	}, [latency]);
}

interface GaugeColumnProps {
	layout: LatencyTraceLayout;
	gaugeMaxMs: number;
	p50Ms: number;
	p95Ms: number;
	p99Ms: number;
}

function GaugeColumn({ layout, gaugeMaxMs, p50Ms, p95Ms, p99Ms }: GaugeColumnProps) {
	return (
		<div
			className="flex items-stretch justify-center overflow-hidden min-h-0 min-w-0"
			style={{ maxWidth: layout.gaugeColumnMaxWidth }}
		>
			<LatencyGauge
				value={p95Ms}
				max={gaugeMaxMs}
				warnAt={Math.min(0.85, 0.5 / gaugeMaxMs)}
				critAt={Math.min(0.92, 2 / gaugeMaxMs)}
				marker50={p50Ms}
				marker99={p99Ms}
				displayFormat={(v) => fmtNs(v * 1_000_000)}
				scaleLabels={
					layout.gaugeSize >= 130
						? (r) => fmtNs(r * gaugeMaxMs * 1_000_000)
						: undefined
				}
				size={layout.gaugeSize}
				label="p95 latency"
			/>
		</div>
	);
}

function ScatterColumn({
	layout,
	dotCount,
	canvasRef,
}: {
	layout: LatencyTraceLayout;
	dotCount: number;
	canvasRef: React.RefObject<HTMLCanvasElement | null>;
}) {
	return (
		<div className="flex flex-col gap-1 min-w-0 min-h-0 flex-1">
			{layout.showScatterHeader ? (
				<div className="flex items-center justify-between gap-3 shrink-0 min-w-0">
					<Eyebrow as="span" className="truncate min-w-0">
						live trace · 30 s scatter
					</Eyebrow>
					<span className="text-[10px] font-mono text-[var(--color-fg-4)] shrink min-w-0 truncate text-right">
						{dotCount} live · log-Y
					</span>
				</div>
			) : null}
			{layout.showLegend ? (
				<div className="shrink-0">
					<DecisionLegend />
				</div>
			) : null}
			<canvas
				ref={canvasRef}
				data-testid="latency-scatter-canvas"
				className="block w-full flex-1 min-h-0 rounded-sm bg-[var(--color-surface-0)] border border-[var(--color-line-0)]"
				style={{ minHeight: layout.scatterMinHeight }}
			/>
		</div>
	);
}

function TrendRows({
	latency,
	trendSamples,
	trendWindowSec,
}: {
	latency: LatencyTraceProps["latency"];
	trendSamples: { p50: TrendPoint[]; p95: TrendPoint[]; p99: TrendPoint[] };
	trendWindowSec: number;
}) {
	return (
		<div
			data-testid="latency-trend-rows"
			className="grid grid-cols-1 gap-1.5 pt-2 border-t border-[var(--color-line-0)]"
		>
			<TrendRow
				label="p50 · median"
				value={fmtNs(latency?.p50_ns ?? 0)}
				color="var(--ds-text-primary)"
				fill="color-mix(in srgb, var(--ds-text-primary) 14%, transparent)"
				samples={trendSamples.p50}
				windowMs={trendWindowSec * 1000}
			/>
			<TrendRow
				label="p95 · 95th"
				value={fmtNs(latency?.p95_ns ?? 0)}
				color="var(--ds-text-secondary)"
				fill="color-mix(in srgb, var(--ds-text-secondary) 14%, transparent)"
				samples={trendSamples.p95}
				windowMs={trendWindowSec * 1000}
			/>
			<TrendRow
				label="p99 · 99th"
				value={fmtNs(latency?.p99_ns ?? 0)}
				color="var(--ds-text-muted)"
				fill="color-mix(in srgb, var(--ds-text-muted) 14%, transparent)"
				samples={trendSamples.p99}
				windowMs={trendWindowSec * 1000}
			/>
		</div>
	);
}

function percentileMs(ns: number | undefined): number {
	return ns === undefined ? 0 : ns / 1_000_000;
}

export function LatencyTrace({
	latency,
	bursts,
	gaugeMaxMs = 10,
	windowMs = 30_000,
	trendWindowSec = 60,
	gaugeSize = 200,
	className,
}: LatencyTraceProps) {
	const outerRef = useRef<HTMLDivElement | null>(null);
	const layout = useResponsiveLayout(outerRef, gaugeSize);
	const { canvasRef, dotsRef } = useScatter(bursts, layout, windowMs, gaugeMaxMs);
	const trendSamples = useTrendSamples(latency, trendWindowSec);

	return (
		<div
			ref={outerRef}
			data-lt-variant={layout.variant}
			className={cn(
				"flex h-full min-h-0 flex-col gap-3 overflow-hidden rounded-sm border bg-[var(--color-surface-1)] border-[var(--color-line-1)] p-3",
				className,
			)}
		>
			<div className="grid gap-3 min-h-0 flex-1 grid-cols-[auto_1fr]">
				<GaugeColumn
					layout={layout}
					gaugeMaxMs={gaugeMaxMs}
					p50Ms={percentileMs(latency?.p50_ns)}
					p95Ms={percentileMs(latency?.p95_ns)}
					p99Ms={percentileMs(latency?.p99_ns)}
				/>
				<ScatterColumn
					layout={layout}
					dotCount={dotsRef.current.length}
					canvasRef={canvasRef}
				/>
			</div>

			{layout.showTrendRows ? (
				<TrendRows
					latency={latency}
					trendSamples={trendSamples}
					trendWindowSec={trendWindowSec}
				/>
			) : null}
		</div>
	);
}

function DecisionLegend() {
	const entries: ReadonlyArray<{ key: string; color: string }> = [
		{ key: "allow", color: DECISION_COLOR.allow },
		{ key: "ask", color: DECISION_COLOR.ask },
		{ key: "block", color: DECISION_COLOR.block },
		{ key: "force", color: DECISION_COLOR.force },
		{ key: "log", color: DECISION_COLOR.log },
		{ key: "shadow", color: DECISION_COLOR.shadow },
	];
	return (
		<div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[10px] font-mono text-[var(--color-fg-4)]">
			{entries.map((e) => (
				<span key={e.key} className="inline-flex items-center gap-1">
					<span
						className="inline-block h-1.5 w-1.5 rounded-full"
						style={{ background: e.color }}
					/>
					<span className="uppercase tracking-wide">{e.key}</span>
				</span>
			))}
		</div>
	);
}

function TrendRow({
	label,
	value,
	color,
	fill,
	samples,
	windowMs,
}: {
	label: string;
	value: string;
	color: string;
	fill: string;
	samples: ReadonlyArray<{ ts: number; v: number }>;
	windowMs: number;
}) {
	return (
		<div className="grid grid-cols-[72px_minmax(0,1fr)_92px] items-center gap-2">
			<Eyebrow as="span" className="text-right truncate min-w-0">{label}</Eyebrow>
			<StreamingSparkline
				samples={samples}
				width={1200}
				height={28}
				windowMs={windowMs}
				color={color}
				fillColor={fill}
				className="w-full h-7"
			/>
			<span
				className="text-[11px] font-mono tabular-nums text-right truncate min-w-0"
				style={toneTextStyle(color)}
				title={value}
			>
				{value}
			</span>
		</div>
	);
}
