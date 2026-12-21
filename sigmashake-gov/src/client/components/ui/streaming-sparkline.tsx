import { useEffect, useRef } from "react";
import { cn } from "../../lib/utils";
import { registerRAF } from "../graph/raf-coordinator";

interface Sample {
	ts: number;
	v: number;
}

interface StreamingSparklineProps {
	value?: number;
	samples?: ReadonlyArray<Sample>;
	maxValue?: number | undefined;
	width?: number;
	height?: number;
	windowMs?: number;
	color?: string;
	fillColor?: string;
	className?: string;
}

const HOLD_AFTER_MS = 200;

function prefersReducedMotion(): boolean {
	if (typeof window === "undefined" || !window.matchMedia) return false;
	return window.matchMedia("(prefers-reduced-motion: reduce)").matches;
}

function externalVisible(ext: ReadonlyArray<Sample>, cutoff: number, now: number): Sample[] {
	const visible: Sample[] = [];
	for (const s of ext) {
		if (s.ts >= cutoff) visible.push(s);
	}
	const lastExt = ext[ext.length - 1];
	if (lastExt !== undefined) {
		if (visible.length === 0) visible.push({ ts: cutoff, v: lastExt.v });
		if (visible[visible.length - 1]!.ts < now - HOLD_AFTER_MS) {
			visible.push({ ts: now, v: lastExt.v });
		}
	}
	return visible;
}

function ringVisible(
	buf: Sample[],
	cutoff: number,
	now: number,
	lastValue: number,
): Sample[] {
	while (buf.length > 1 && buf[1]!.ts < cutoff) buf.shift();
	if (buf.length === 0 || buf[buf.length - 1]!.ts < now - 200) {
		buf.push({ ts: now, v: lastValue });
	}
	return buf.filter((s) => s.ts >= cutoff);
}

interface SparkGeometry {
	cutoff: number;
	windowMs: number;
	width: number;
	height: number;
	maxValue: number | undefined;
}

function sparkPoints(
	visible: Sample[],
	g: SparkGeometry,
): { line: string; fill: string } {
	if (visible.length < 2) return { line: "", fill: "" };
	const localMax = g.maxValue ?? Math.max(1, ...visible.map((s) => s.v));
	const pts: string[] = [];
	for (const s of visible) {
		const x = ((s.ts - g.cutoff) / g.windowMs) * g.width;
		const y = g.height - (s.v / localMax) * (g.height - 2) - 1;
		pts.push(`${x.toFixed(1)},${y.toFixed(1)}`);
	}
	const line = pts.join(" ");
	const first = pts[0]!.split(",");
	const last = pts[pts.length - 1]!.split(",");
	return {
		line,
		fill: `${first[0]},${g.height} ${line} ${last[0]},${g.height}`,
	};
}

interface DrawRefs {
	polylineRef: React.MutableRefObject<SVGPolylineElement | null>;
	fillRef: React.MutableRefObject<SVGPolygonElement | null>;
	samplesRef: React.MutableRefObject<Sample[]>;
	externalRef: React.MutableRefObject<ReadonlyArray<Sample> | null>;
	lastValueRef: React.MutableRefObject<number>;
}

function drawSparkline(refs: DrawRefs, windowMs: number, g: Omit<SparkGeometry, "cutoff" | "windowMs">) {
	const now = Date.now();
	const cutoff = now - windowMs;

	const ext = refs.externalRef.current;
	const visible = ext
		? externalVisible(ext, cutoff, now)
		: ringVisible(refs.samplesRef.current, cutoff, now, refs.lastValueRef.current);

	const pts = sparkPoints(visible, { ...g, cutoff, windowMs });
	refs.polylineRef.current?.setAttribute("points", pts.line);
	refs.fillRef.current?.setAttribute("points", pts.fill);
}

function pushScalar(ring: Sample[], value: number): void {
	ring.push({ ts: Date.now(), v: value });
	if (ring.length > 600) {
		ring.splice(0, ring.length - 600);
	}
}

export function StreamingSparkline({
	value,
	samples,
	maxValue,
	width = 320,
	height = 64,
	windowMs = 60_000,
	color = "var(--ds-text-primary)",
	fillColor = "color-mix(in srgb, var(--ds-text-primary) 12%, transparent)",
	className,
}: StreamingSparklineProps) {
	const polylineRef = useRef<SVGPolylineElement | null>(null);
	const fillRef = useRef<SVGPolygonElement | null>(null);
	const samplesRef = useRef<Sample[]>([]);
	const externalRef = useRef<ReadonlyArray<Sample> | null>(samples ?? null);
	const lastValueRef = useRef<number>(value ?? 0);
	const reduced = useRef(prefersReducedMotion());
	const drawRef = useRef<() => void>(() => {});

	useEffect(() => {
		externalRef.current = samples ?? null;
		drawRef.current();
	}, [samples]);

	useEffect(() => {
		if (samples !== undefined) return;
		if (value === undefined) return;
		if (value !== lastValueRef.current) {
			lastValueRef.current = value;
			pushScalar(samplesRef.current, value);
			drawRef.current();
		}
	}, [value, samples]);

	useEffect(() => {
		const refs: DrawRefs = {
			polylineRef,
			fillRef,
			samplesRef,
			externalRef,
			lastValueRef,
		};
		const draw = () => drawSparkline(refs, windowMs, { width, height, maxValue });

		drawRef.current = draw;
		if (reduced.current) {
			const id = window.setInterval(draw, 500);
			return () => {
				clearInterval(id);
				drawRef.current = () => {};
			};
		}
		const [unregister] = registerRAF(draw);
		return () => {
			unregister();
			drawRef.current = () => {};
		};
	}, [width, height, windowMs, maxValue]);

	return (
		<svg
			width="100%"
			height={height}
			viewBox={`0 0 ${width} ${height}`}
			className={cn("block", className)}
			preserveAspectRatio="none"
		>
			<polygon ref={fillRef} fill={fillColor} stroke="none" />
			<polyline
				ref={polylineRef}
				fill="none"
				stroke={color}
				strokeWidth={1.5}
				strokeLinejoin="round"
				strokeLinecap="round"
			/>
		</svg>
	);
}
