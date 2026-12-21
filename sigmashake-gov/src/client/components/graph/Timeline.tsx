import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { EvalBurst } from "../../core/eval-burst";
import { ClickSpark } from "../bits";
import { type PlaybackState } from "./types";
import { Button } from "../ui/button";
import { DECISION_COLOR } from "../ui/tone";

interface TimelineProps {
	playback: PlaybackState;
	bursts: readonly EvalBurst[];
	rangeStart: number;
	rangeEnd: number;
	loading: boolean;
	onPlayhead(ts_ms: number): void;
	onLive(): void;
	onPause(): void;
	onResume(): void;
	on24h(): void;
}

const COLS = 200;
const BAR_W = 0.9;
const TRACK_H = 40;
const BAR_MAX_H = 32;
const LIVE_SMOOTH_MS = 480;
const BAR_TRANSITION =
	"transform 220ms cubic-bezier(0.22, 1, 0.36, 1), opacity 220ms ease-out, fill 320ms ease-out";

interface Bucket {
	allow: number;
	block: number;
	ask: number;
	other: number;
}

function bucketBursts(
	bursts: readonly EvalBurst[],
	rangeStart: number,
	rangeEnd: number,
	span: number,
): Bucket[] {
	const buckets: Bucket[] = [];
	for (let i = 0; i < COLS; i++) {
		buckets.push({ allow: 0, block: 0, ask: 0, other: 0 });
	}
	for (const b of bursts) {
		const t = b.ts_ms;
		if (t < rangeStart || t > rangeEnd) continue;
		const idx = Math.floor(((t - rangeStart) / span) * (COLS - 1));
		const bucket = buckets[idx]!;
		if (b.decision === "allow") bucket.allow++;
		else if (b.decision === "block" || b.decision === "force") bucket.block++;
		else if (b.decision === "ask") bucket.ask++;
		else bucket.other++;
	}
	return buckets;
}

function bucketColor(b: Bucket): string {
	if (b.block > 0) return DECISION_COLOR.block;
	if (b.ask > 0) return DECISION_COLOR.ask;
	if (b.other > 0 && b.allow === 0) return DECISION_COLOR.log;
	return DECISION_COLOR.allow;
}

const LIVE_EDGE_TOLERANCE = 0.98;

function useWindowDrag(
	draggingRef: { current: boolean },
	handlePointer: (clientX: number) => void,
): void {
	useEffect(() => {
		const move = (e: PointerEvent) => {
			if (!draggingRef.current) return;
			handlePointer(e.clientX);
		};
		const up = () => {
			draggingRef.current = false;
		};
		window.addEventListener("pointermove", move);
		window.addEventListener("pointerup", up);
		return () => {
			window.removeEventListener("pointermove", move);
			window.removeEventListener("pointerup", up);
		};
	}, [draggingRef, handlePointer]);
}

function modeClass(mode: PlaybackState["mode"]): string {
	if (mode === "live") return "text-[var(--ds-decision-allow)]";
	if (mode === "paused") return "text-[var(--ds-decision-ask)]";
	return "text-[var(--ds-decision-log)]";
}

interface ControlsProps {
	playback: PlaybackState;
	loading: boolean;
	isLive: boolean;
	onLive(): void;
	onPause(): void;
	onResume(): void;
	on24h(): void;
}

function TimelineControls({
	playback,
	loading,
	isLive,
	onLive,
	onPause,
	onResume,
	on24h,
}: ControlsProps): React.ReactElement {
	return (
		<div className="flex flex-wrap items-center gap-2 whitespace-nowrap text-[11px] font-mono uppercase tracking-wider">
			<div className="shrink-0">
				<ClickSpark
					sparkColor={
						isLive ? "var(--color-decision-allow)" : "var(--color-decision-ask)"
					}
				>
					<Button
						variant="outline"
						size="sm"
						onClick={() => (isLive ? onPause() : onResume())}
						className={
							isLive
								? "text-[var(--ds-decision-allow)]"
								: "text-[var(--ds-decision-ask)]"
						}
						title={
							isLive
								? "Pause the live stream"
								: "Resume updates at this playhead"
						}
					>
						{isLive ? "⏸ pause" : "▶ resume"}
					</Button>
				</ClickSpark>
			</div>
			<div className="shrink-0">
				<ClickSpark sparkColor="var(--ds-color-primary)">
					<Button
						variant="outline"
						size="sm"
						onClick={onLive}
						disabled={isLive}
						title="Jump to live (now)"
					>
						⏭ live
					</Button>
				</ClickSpark>
			</div>
			<Button
				variant="outline"
				size="sm"
				onClick={on24h}
				className="shrink-0 text-[var(--ds-decision-log)]"
				title="Expand to last 24h — window covers now−24h through now. Backfills audit_log so the scrubber shows all recent evals."
			>
				◉ 24h
			</Button>
			<div className="flex-1" />
			<span className="text-[var(--color-fg-4)]">mode</span>
			<span className={modeClass(playback.mode)}>{playback.mode}</span>
			{loading && (
				<span className="text-[var(--color-fg-4)] animate-pulse">
					· backfilling
				</span>
			)}
			<span className="text-[var(--color-fg-4)]">
				· t={formatDelta(playback.playhead_ms)}
			</span>
		</div>
	);
}

function DensityBar({ bucket: b, index: i }: { bucket: Bucket; index: number }): React.ReactElement {
	const total = b.allow + b.block + b.ask + b.other;
	const h = Math.min(BAR_MAX_H, total * 3);
	const ratio = total === 0 ? 0 : h / BAR_MAX_H;
	return (
		<rect
			x={i + 0.05}
			y={TRACK_H - BAR_MAX_H}
			width={BAR_W}
			height={BAR_MAX_H}
			rx={0.3}
			fill={bucketColor(b)}
			style={{
				opacity: total === 0 ? 0 : 0.78,
				transform: `scaleY(${ratio})`,
				transformOrigin: "50% 100%",
				transformBox: "fill-box",
				transition: BAR_TRANSITION,
			}}
		/>
	);
}

function DensityTrack({ ticks }: { ticks: readonly Bucket[] }): React.ReactElement {
	return (
		<svg
			viewBox={`0 0 ${COLS} ${TRACK_H}`}
			preserveAspectRatio="none"
			className="absolute inset-0 w-full h-full pointer-events-none"
			aria-hidden
		>
			{[0.25, 0.5, 0.75].map((q) => (
				<line
					key={q}
					x1={q * COLS}
					x2={q * COLS}
					y1={0}
					y2={TRACK_H}
					stroke="var(--color-line-1)"
					strokeWidth={0.3}
					strokeDasharray="1,2"
					opacity={0.55}
				/>
			))}
			{ticks.map((b, i) => (
				<DensityBar key={i} bucket={b} index={i} />
			))}
		</svg>
	);
}

function Playhead({
	pctClamped,
	transition,
}: {
	pctClamped: number;
	transition: string;
}): React.ReactElement {
	return (
		<div
			className="absolute top-0 bottom-0 pointer-events-none"
			style={{
				left: `${pctClamped}%`,
				width: "1px",
				background: "var(--ds-link)",
				transition,
				willChange: "left",
			}}
		>
			<div className="absolute -top-0.5 -translate-x-1/2 w-2 h-2 rotate-45 bg-[var(--ds-link)]" />
		</div>
	);
}

function LiveEdge(): React.ReactElement {
	return (
		<div
			className="absolute top-0 right-0 bottom-0 w-[2px] bg-[var(--ds-decision-allow)] pulse-soft pointer-events-none"
			aria-hidden
		/>
	);
}

function RangeLabels({
	rangeStart,
	rangeEnd,
	hover,
	windowMs,
}: {
	rangeStart: number;
	rangeEnd: number;
	hover: { rel: number; ts: number } | null;
	windowMs: number;
}): React.ReactElement {
	return (
		<div className="flex items-center justify-between text-[10px] font-mono text-[var(--color-fg-4)]">
			<span>{formatAbs(rangeStart)}</span>
			<span
				className={`uppercase tracking-wider transition-colors ${
					hover ? "text-[var(--ds-text-secondary)]" : ""
				}`}
			>
				{hover
					? `↳ ${formatAbs(hover.ts)}`
					: `${formatWindow(windowMs)} window`}
			</span>
			<span>{formatAbs(rangeEnd)}</span>
		</div>
	);
}

export function Timeline(props: TimelineProps): React.ReactElement {
	const {
		playback,
		bursts,
		rangeStart,
		rangeEnd,
		loading,
		onPlayhead,
		onLive,
		onPause,
		onResume,
		on24h,
	} = props;
	const ref = useRef<HTMLDivElement>(null);
	const draggingRef = useRef(false);
	const [hover, setHover] = useState<{ rel: number; ts: number } | null>(null);

	const span = Math.max(1, rangeEnd - rangeStart);
	const pct = ((playback.playhead_ms - rangeStart) / span) * 100;
	const pctClamped = Math.max(0, Math.min(100, pct));

	const ticks = useMemo<Bucket[]>(
		() => bucketBursts(bursts, rangeStart, rangeEnd, span),
		[bursts, rangeStart, rangeEnd, span],
	);

	const handlePointer = useCallback(
		(clientX: number) => {
			const el = ref.current;
			if (!el) return;
			const rect = el.getBoundingClientRect();
			const rel = Math.max(0, Math.min(1, (clientX - rect.left) / rect.width));
			if (rel >= LIVE_EDGE_TOLERANCE) {
				onLive();
				return;
			}
			const ts = rangeStart + rel * span;
			onPlayhead(ts);
		},
		[rangeStart, span, onPlayhead, onLive],
	);

	const updateHover = useCallback(
		(clientX: number) => {
			const el = ref.current;
			if (!el) return;
			const rect = el.getBoundingClientRect();
			const rel = Math.max(0, Math.min(1, (clientX - rect.left) / rect.width));
			setHover({ rel, ts: rangeStart + rel * span });
		},
		[rangeStart, span],
	);

	useWindowDrag(draggingRef, handlePointer);

	const isLive = playback.mode === "live";
	const playheadTransition = isLive
		? `left ${LIVE_SMOOTH_MS}ms linear`
		: "none";

	return (
		<div className="flex flex-col gap-2">
			<TimelineControls
				playback={playback}
				loading={loading}
				isLive={isLive}
				onLive={onLive}
				onPause={onPause}
				onResume={onResume}
				on24h={on24h}
			/>
			<div
				ref={ref}
				className="relative h-10 w-full rounded-sm border border-[var(--color-line-1)] bg-[var(--color-surface-1)] cursor-pointer overflow-hidden select-none"
				onPointerDown={(e) => {
					draggingRef.current = true;
					(e.target as Element).setPointerCapture?.(e.pointerId);
					handlePointer(e.clientX);
				}}
				onPointerMove={(e) => updateHover(e.clientX)}
				onPointerLeave={() => setHover(null)}
			>
				{loading && (
					<div
						className="absolute inset-0 pointer-events-none opacity-40 shimmer"
						aria-hidden
					/>
				)}
				<DensityTrack ticks={ticks} />
				{hover && (
					<div
						className="absolute top-0 bottom-0 w-px bg-[var(--ds-fill-2)] pointer-events-none"
						style={{ left: `${hover.rel * 100}%` }}
						aria-hidden
					/>
				)}
				<Playhead pctClamped={pctClamped} transition={playheadTransition} />
				{isLive && <LiveEdge />}
			</div>
			<RangeLabels
				rangeStart={rangeStart}
				rangeEnd={rangeEnd}
				hover={hover}
				windowMs={playback.window_ms}
			/>
		</div>
	);
}

function formatDelta(ts: number): string {
	const diff = Date.now() - ts;
	if (Math.abs(diff) < 1500) return "live";
	const s = Math.round(diff / 1000);
	if (s < 60) return `−${s}s`;
	const m = Math.floor(s / 60);
	if (m < 60) return `−${m}m${s % 60}s`;
	const h = Math.floor(m / 60);
	return `−${h}h${m % 60}m`;
}

function formatAbs(ts: number): string {
	const d = new Date(ts);
	return d.toLocaleTimeString([], {
		hour: "2-digit",
		minute: "2-digit",
		second: "2-digit",
	});
}

function formatWindow(ms: number): string {
	if (ms < 60_000) return `${Math.round(ms / 1000)}s`;
	if (ms < 3_600_000) return `${Math.round(ms / 60_000)}m`;
	return `${Math.round(ms / 3_600_000)}h`;
}
