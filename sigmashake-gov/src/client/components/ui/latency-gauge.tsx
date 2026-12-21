import { useEffect, useMemo, useRef } from "react";
import { cn } from "../../lib/utils";
import { registerRAF } from "../graph/raf-coordinator";
import { Eyebrow } from "./section-header";

interface LatencyGaugeProps {
	value: number;
	max: number;
	warnAt?: number;
	critAt?: number;
	marker50?: number;
	marker99?: number;
	label?: string;
	display?: string;
	displayFormat?: (animatedValue: number) => string;
	scaleLabels?: ((ratio: number) => string) | undefined;
	mode?: "needle" | "ring";
	size?: number;
	className?: string;
	revLights?: boolean;
	revLightCount?: number;
}

const ARC_START = 135;
const ARC_END = 405;
const ARC_SWEEP = ARC_END - ARC_START;

interface ZonePalette {
	green: string;
	amber: string;
	red: string;
}
const DIAL_ZONES: ZonePalette = {
	green: "var(--ss-decision-allow)",
	amber: "var(--ss-decision-ask)",
	red: "var(--ss-decision-block)",
};
const RING_ZONES: ZonePalette = {
	green: "var(--ds-decision-allow)",
	amber: "var(--ds-decision-ask)",
	red: "var(--ds-decision-block)",
};

function ink(edgePct: number): string {
	return `color-mix(in srgb, var(--ss-text-header) ${edgePct}%, var(--ss-bg-elevated))`;
}

function polar(cx: number, cy: number, r: number, angleDeg: number) {
	const rad = (angleDeg - 90) * (Math.PI / 180);
	return { x: cx + r * Math.cos(rad), y: cy + r * Math.sin(rad) };
}

function arcPath(
	cx: number,
	cy: number,
	r: number,
	startDeg: number,
	endDeg: number,
): string {
	const start = polar(cx, cy, r, startDeg);
	const end = polar(cx, cy, r, endDeg);
	const sweep = endDeg - startDeg;
	const largeArc = sweep > 180 ? 1 : 0;
	return `M ${start.x.toFixed(2)} ${start.y.toFixed(2)} A ${r} ${r} 0 ${largeArc} 1 ${end.x.toFixed(2)} ${end.y.toFixed(2)}`;
}

function valueToAngle(value: number, max: number): number {
	const ratio = Math.max(0, Math.min(1, value / Math.max(max, 1e-9)));
	return ARC_START + ratio * ARC_SWEEP;
}

function lerpColor(a: string, b: string, t: number): string {
	const pct = Math.round(Math.max(0, Math.min(1, t)) * 100);
	return `color-mix(in srgb, ${b} ${pct}%, ${a})`;
}

function smoothZoneColor(
	ratio: number,
	warn: number,
	crit: number,
	zones: ZonePalette = DIAL_ZONES,
): string {
	const band = 0.04;
	if (ratio < warn - band) return zones.green;
	if (ratio < warn + band)
		return lerpColor(
			zones.green,
			zones.amber,
			(ratio - (warn - band)) / (band * 2),
		);
	if (ratio < crit - band) return zones.amber;
	if (ratio < crit + band)
		return lerpColor(
			zones.amber,
			zones.red,
			(ratio - (crit - band)) / (band * 2),
		);
	return zones.red;
}

function prefersReducedMotion(): boolean {
	if (typeof window === "undefined" || !window.matchMedia) return false;
	return window.matchMedia("(prefers-reduced-motion: reduce)").matches;
}

interface Geo {
	size: number;
	cx: number;
	cy: number;
	r: number;
}

function gaugeViewBox(size: number, hasScaleLabels: boolean) {
	const labelPad = hasScaleLabels
		? Math.ceil(size * 0.2)
		: Math.ceil(size * 0.08);
	return {
		vbX: -labelPad,
		vbY: -labelPad,
		vbW: size + labelPad * 2,
		vbH: size + labelPad * 2,
	};
}

function gaugeRatio(value: number, max: number): number {
	return Math.max(0, Math.min(1, value / Math.max(max, 1e-9)));
}

function gaugePaths(
	g: Geo,
	warnAngle: number,
	critAngle: number,
	fillAngle: number,
) {
	const { cx, cy, r } = g;
	return {
		trackPath: arcPath(cx, cy, r, ARC_START, ARC_END),
		innerTrackPath: arcPath(cx, cy, r - 8, ARC_START, ARC_END),
		greenPath: arcPath(cx, cy, r, ARC_START, warnAngle),
		amberPath: arcPath(cx, cy, r, warnAngle, critAngle),
		redPath: arcPath(cx, cy, r, critAngle, ARC_END),
		fillPath: arcPath(cx, cy, r, ARC_START, Math.max(ARC_START + 0.01, fillAngle)),
	};
}

function tickAngles(mode: "needle" | "ring") {
	if (mode !== "needle") return { major: [] as number[], minor: [] as number[] };
	const major: number[] = [];
	for (let i = 0; i <= 10; i++) {
		major.push(ARC_START + (i / 10) * ARC_SWEEP);
	}
	const minor: number[] = [];
	const n = 40;
	for (let i = 0; i <= n; i++) {
		if (i % 4 === 0) continue;
		minor.push(ARC_START + (i / n) * ARC_SWEEP);
	}
	return { major, minor };
}

function ledPositionsFor(
	g: Geo,
	revLights: boolean,
	revLightCount: number,
	mode: "needle" | "ring",
): Array<{ x: number; y: number }> {
	if (!revLights || mode !== "needle") return [];
	const count = Math.max(4, revLightCount);
	const radius = g.r - 11;
	const out: Array<{ x: number; y: number }> = [];
	for (let i = 0; i < count; i++) {
		const t = (i + 0.5) / count;
		const angle = ARC_START + t * ARC_SWEEP;
		out.push(polar(g.cx, g.cy, radius, angle));
	}
	return out;
}

function needleShape(g: Geo) {
	const { size, cx, cy, r } = g;
	const needleTipX = cx + r - 6;
	const needleBaseX = cx + size * 0.04;
	const needleHalfWidth = Math.max(2, size * 0.016);
	const counterBaseX = cx - size * 0.04;
	const counterTipX = cx - r * 0.24;
	const counterHalf = Math.max(1.4, size * 0.012);
	return {
		needlePoints: `${needleTipX},${cy} ${needleBaseX},${cy - needleHalfWidth} ${needleBaseX},${cy + needleHalfWidth}`,
		counterPoints: `${counterTipX},${cy} ${counterBaseX},${cy - counterHalf} ${counterBaseX},${cy + counterHalf}`,
	};
}

function lcdShape(g: Geo) {
	const { size, cx, cy } = g;
	const lcdW = size * 0.48;
	const lcdH = size * 0.17;
	const lcdY = cy + size * 0.16;
	return { lcdW, lcdH, lcdX: cx - lcdW / 2, lcdY, lcdTextY: lcdY + lcdH * 0.68 };
}

interface GaugeRefs {
	needleGroupRef: React.MutableRefObject<SVGGElement | null>;
	needlePolyRef: React.MutableRefObject<SVGPolygonElement | null>;
	needleCounterRef: React.MutableRefObject<SVGPolygonElement | null>;
	needleHubRef: React.MutableRefObject<SVGCircleElement | null>;
	trailGroupRef: React.MutableRefObject<SVGGElement | null>;
	trailPolyRef: React.MutableRefObject<SVGPolygonElement | null>;
	displayTextRef: React.MutableRefObject<SVGTextElement | null>;
	fillArcRef: React.MutableRefObject<SVGPathElement | null>;
	ledRefs: React.MutableRefObject<Array<SVGCircleElement | null>>;
	targetValueRef: React.MutableRefObject<number>;
	gaugeMaxRef: React.MutableRefObject<number>;
	warnRef: React.MutableRefObject<number>;
	critRef: React.MutableRefObject<number>;
}

interface Springs {
	pos: number;
	vel: number;
	trailPos: number;
	trailVel: number;
	displayPos: number;
}

interface WriteCache {
	needleTransform: string;
	trailTransform: string;
	color: string;
	ledRatio: number;
	fillD: string;
	displayText: string;
}

const STIFF = 210;
const DAMP = 22;
const TRAIL_STIFF = 55;
const TRAIL_DAMP = 13;

export const GAUGE_MAX_DT_S = 0.25;
const GAUGE_MIN_DT_S = 0.001;
const GAUGE_SUBSTEP_MAX_S = 0.02;

export type GaugeSpringState = Springs;

export function stepGaugeSpring(
	s: GaugeSpringState,
	target: number,
	rawDtS: number,
): GaugeSpringState {
	const dt = Math.min(GAUGE_MAX_DT_S, Math.max(GAUGE_MIN_DT_S, rawDtS));
	const substeps = Math.max(2, Math.ceil(dt / GAUGE_SUBSTEP_MAX_S));
	const h = dt / substeps;
	let { pos, vel, trailPos, trailVel } = s;
	for (let i = 0; i < substeps; i++) {
		const a = -STIFF * (pos - target) - DAMP * vel;
		vel += a * h;
		pos += vel * h;
		const ta = -TRAIL_STIFF * (trailPos - pos) - TRAIL_DAMP * trailVel;
		trailVel += ta * h;
		trailPos += trailVel * h;
	}
	const displayPos =
		s.displayPos + (target - s.displayPos) * (1 - Math.exp(-dt * 8));
	return { pos, vel, trailPos, trailVel, displayPos };
}

function advanceSprings(
	sp: Springs,
	target: number,
	scale: number,
	dt: number,
	reduced: boolean,
): void {
	if (reduced) {
		sp.pos = target;
		sp.trailPos = target;
		sp.displayPos = target;
		sp.vel = 0;
		sp.trailVel = 0;
		return;
	}
	Object.assign(sp, stepGaugeSpring(sp, target, dt));

	if (Math.abs(sp.pos - target) < scale * 1e-5 && Math.abs(sp.vel) < 1e-4) {
		sp.pos = target;
		sp.vel = 0;
	}
	if (Math.abs(sp.displayPos - target) < scale * 1e-5) {
		sp.displayPos = target;
	}
}

function writeColor(refs: GaugeRefs, cache: WriteCache, color: string): void {
	if (color === cache.color) return;
	refs.needlePolyRef.current?.setAttribute("fill", color);
	refs.needleCounterRef.current?.setAttribute("fill", color);
	refs.needleHubRef.current?.setAttribute("stroke", color);
	refs.trailPolyRef.current?.setAttribute("fill", color);
	cache.color = color;
}

function writeRotations(
	refs: GaugeRefs,
	cache: WriteCache,
	g: Geo,
	liveAngle: number,
	trailAngle: number,
): void {
	const needleTransform = `rotate(${(liveAngle - 90).toFixed(3)} ${g.cx} ${g.cy})`;
	if (refs.needleGroupRef.current && needleTransform !== cache.needleTransform) {
		refs.needleGroupRef.current.setAttribute("transform", needleTransform);
		cache.needleTransform = needleTransform;
	}
	const trailTransform = `rotate(${(trailAngle - 90).toFixed(3)} ${g.cx} ${g.cy})`;
	if (refs.trailGroupRef.current && trailTransform !== cache.trailTransform) {
		refs.trailGroupRef.current.setAttribute("transform", trailTransform);
		cache.trailTransform = trailTransform;
	}
}

function writeDisplay(
	refs: GaugeRefs,
	cache: WriteCache,
	displayFormat: ((n: number) => string) | undefined,
	displayPos: number,
): void {
	if (!refs.displayTextRef.current || !displayFormat) return;
	const text = displayFormat(displayPos);
	if (text !== cache.displayText) {
		refs.displayTextRef.current.textContent = text;
		cache.displayText = text;
	}
}

function writeRingFill(
	refs: GaugeRefs,
	cache: WriteCache,
	g: Geo,
	liveAngle: number,
): void {
	if (!refs.fillArcRef.current) return;
	const ang = Math.max(ARC_START + 0.01, liveAngle);
	const fillD = arcPath(g.cx, g.cy, g.r, ARC_START, ang);
	if (fillD !== cache.fillD) {
		refs.fillArcRef.current.setAttribute("d", fillD);
		cache.fillD = fillD;
	}
}

function writeLeds(
	refs: GaugeRefs,
	cache: WriteCache,
	liveRatio: number,
	warn: number,
	crit: number,
): void {
	const roundedRatio = Math.round(liveRatio * 1000) / 1000;
	if (roundedRatio === cache.ledRatio) return;
	cache.ledRatio = roundedRatio;
	const leds = refs.ledRefs.current;
	const n = leds.length;
	if (n === 0) return;
	const slot = 1 / n;
	for (let i = 0; i < n; i++) {
		const led = leds[i];
		if (!led) continue;
		const ledRatio = (i + 0.5) / n;
		const d = liveRatio - ledRatio;
		const alpha = Math.max(0, Math.min(1, 0.5 + d / slot));
		led.setAttribute("fill", smoothZoneColor(ledRatio, warn, crit));
		led.setAttribute("opacity", alpha.toFixed(3));
	}
}

interface AnimatorOpts {
	geo: Geo;
	mode: "needle" | "ring";
	revLights: boolean;
	displayFormat: ((n: number) => string) | undefined;
}

function writeFrame(
	refs: GaugeRefs,
	cache: WriteCache,
	sp: Springs,
	o: AnimatorOpts,
): void {
	const maxV = refs.gaugeMaxRef.current;
	const liveRatio = gaugeRatio(sp.pos, maxV);
	const liveAngle = ARC_START + liveRatio * ARC_SWEEP;
	const trailAngle = ARC_START + gaugeRatio(sp.trailPos, maxV) * ARC_SWEEP;
	const warn = refs.warnRef.current;
	const crit = refs.critRef.current;

	writeRotations(refs, cache, o.geo, liveAngle, trailAngle);
	writeColor(refs, cache, smoothZoneColor(liveRatio, warn, crit));
	writeDisplay(refs, cache, o.displayFormat, sp.displayPos);
	if (o.mode === "ring") writeRingFill(refs, cache, o.geo, liveAngle);
	if (o.revLights && o.mode === "needle") {
		writeLeds(refs, cache, liveRatio, warn, crit);
	}
}

function startGaugeAnimator(refs: GaugeRefs, o: AnimatorOpts): () => void {
	const reduced = prefersReducedMotion();
	let lastT = performance.now();
	const start = refs.targetValueRef.current;
	const sp: Springs = {
		pos: start,
		vel: 0,
		trailPos: start,
		trailVel: 0,
		displayPos: start,
	};
	const cache: WriteCache = {
		needleTransform: "",
		trailTransform: "",
		color: "",
		ledRatio: -1,
		fillD: "",
		displayText: "",
	};

	const step = () => {
		const now = performance.now();
		const rawDt = (now - lastT) / 1000;
		lastT = now;
		const scale = Math.max(refs.gaugeMaxRef.current, 1e-9);
		advanceSprings(sp, refs.targetValueRef.current, scale, rawDt, reduced);
		writeFrame(refs, cache, sp, o);
	};

	const [unregister] = registerRAF(step);
	return unregister;
}

function useGaugeRefs(value: number, max: number, warnAt: number, critAt: number): GaugeRefs {
	const refs: GaugeRefs = {
		needleGroupRef: useRef<SVGGElement | null>(null),
		needlePolyRef: useRef<SVGPolygonElement | null>(null),
		needleCounterRef: useRef<SVGPolygonElement | null>(null),
		needleHubRef: useRef<SVGCircleElement | null>(null),
		trailGroupRef: useRef<SVGGElement | null>(null),
		trailPolyRef: useRef<SVGPolygonElement | null>(null),
		displayTextRef: useRef<SVGTextElement | null>(null),
		fillArcRef: useRef<SVGPathElement | null>(null),
		ledRefs: useRef<Array<SVGCircleElement | null>>([]),
		targetValueRef: useRef<number>(value),
		gaugeMaxRef: useRef<number>(max),
		warnRef: useRef<number>(warnAt),
		critRef: useRef<number>(critAt),
	};

	useEffect(() => {
		refs.targetValueRef.current = value;
		refs.gaugeMaxRef.current = max;
		refs.warnRef.current = warnAt;
		refs.critRef.current = critAt;
	}, [value, max, warnAt, critAt]);

	return refs;
}

type GaugeMode = "needle" | "ring";

function DialBase({ g }: { g: Geo }) {
	const { cx, cy, r } = g;
	return (
		<>
			<circle
				cx={cx}
				cy={cy}
				r={r + 12}
				fill="var(--ds-bg-surface)"
				stroke="var(--ds-border-subtle)"
				strokeWidth={1}
			/>
			<circle
				cx={cx}
				cy={cy}
				r={r + 5}
				fill="none"
				stroke={ink(3)}
				strokeWidth={1}
			/>
			<circle cx={cx} cy={cy} r={r - 2} fill="var(--ds-bg-canvas)" />
		</>
	);
}

type GaugePaths = ReturnType<typeof gaugePaths>;

function ZoneArcs({ paths, zones }: { paths: GaugePaths; zones: ZonePalette }) {
	return (
		<>
			<path
				d={paths.greenPath}
				fill="none"
				stroke={zones.green}
				strokeWidth={5}
				strokeLinecap="round"
				opacity={0.78}
			/>
			<path
				d={paths.amberPath}
				fill="none"
				stroke={zones.amber}
				strokeWidth={5}
				strokeLinecap="round"
				opacity={0.82}
			/>
			<path
				d={paths.redPath}
				fill="none"
				stroke={zones.red}
				strokeWidth={5}
				strokeLinecap="round"
				opacity={0.9}
			/>
		</>
	);
}

function TickMarks({
	g,
	minor,
	major,
}: {
	g: Geo;
	minor: number[];
	major: number[];
}) {
	const { cx, cy, r } = g;
	return (
		<>
			{minor.map((a, i) => {
				const inner = polar(cx, cy, r - 4, a);
				const outer = polar(cx, cy, r + 2, a);
				return (
					<line
						key={`mi-${i}`}
						x1={inner.x}
						y1={inner.y}
						x2={outer.x}
						y2={outer.y}
						stroke={ink(50)}
						strokeWidth={0.9}
						strokeLinecap="round"
						opacity={0.7}
					/>
				);
			})}
			{major.map((a, i) => {
				const inner = polar(cx, cy, r - 8, a);
				const outer = polar(cx, cy, r + 4, a);
				return (
					<line
						key={`ma-${i}`}
						x1={inner.x}
						y1={inner.y}
						x2={outer.x}
						y2={outer.y}
						stroke={ink(78)}
						strokeWidth={1.8}
						strokeLinecap="round"
					/>
				);
			})}
		</>
	);
}

function RevLeds({
	g,
	positions,
	ledRefs,
	fill,
}: {
	g: Geo;
	positions: Array<{ x: number; y: number }>;
	ledRefs: GaugeRefs["ledRefs"];
	fill: string;
}) {
	return (
		<>
			{positions.map((p, i) => (
				<circle
					key={i}
					ref={(el) => {
						ledRefs.current[i] = el;
					}}
					cx={p.x}
					cy={p.y}
					r={Math.max(1.6, g.size * 0.013)}
					fill={fill}
					opacity={0}
				/>
			))}
		</>
	);
}

interface ScaleLabelsProps {
	g: Geo;
	scaleLabels: (ratio: number) => string;
	warnAt: number;
	critAt: number;
	warnAngle: number;
	critAngle: number;
}

function ScaleLabels({ g, scaleLabels, warnAt, critAt, warnAngle, critAngle }: ScaleLabelsProps) {
	const { cx, cy, r, size } = g;
	return (
		<>
			<ScaleLabel
				cx={cx}
				cy={cy}
				r={r}
				angle={warnAngle}
				text={scaleLabels(warnAt)}
				size={size}
			/>
			<ScaleLabel
				cx={cx}
				cy={cy}
				r={r}
				angle={critAngle}
				text={scaleLabels(critAt)}
				size={size}
			/>
			<ScaleLabel
				cx={cx}
				cy={cy}
				r={r}
				angle={ARC_END}
				text={scaleLabels(1)}
				size={size}
			/>
		</>
	);
}

function LcdBezel({ g }: { g: Geo }) {
	const { size } = g;
	const { lcdW, lcdH, lcdX, lcdY } = lcdShape(g);
	return (
		<rect
			x={lcdX}
			y={lcdY}
			width={lcdW}
			height={lcdH}
			rx={size * 0.022}
			ry={size * 0.022}
			fill="var(--ds-bg-canvas)"
			stroke="var(--ds-border-subtle)"
			strokeWidth={1}
		/>
	);
}

function NeedleAssembly({
	g,
	refs,
	fillColor,
}: {
	g: Geo;
	refs: GaugeRefs;
	fillColor: string;
}) {
	const { size, cx, cy } = g;
	const { needlePoints, counterPoints } = needleShape(g);
	return (
		<>
			<g ref={refs.trailGroupRef} opacity={0.28}>
				<polygon ref={refs.trailPolyRef} points={needlePoints} fill={fillColor} />
			</g>

			<g ref={refs.needleGroupRef}>
				<polygon
					ref={refs.needlePolyRef}
					points={needlePoints}
					fill={fillColor}
					stroke={ink(2)}
					strokeWidth={0.6}
				/>
				<polygon
					ref={refs.needleCounterRef}
					points={counterPoints}
					fill={fillColor}
					opacity={0.7}
				/>
			</g>

			<circle
				cx={cx}
				cy={cy}
				r={size * 0.06}
				fill={ink(70)}
				stroke={ink(2)}
				strokeWidth={1}
			/>
			<circle
				ref={refs.needleHubRef}
				cx={cx}
				cy={cy}
				r={size * 0.036}
				fill={ink(3)}
				stroke={fillColor}
				strokeWidth={1.4}
			/>
			<circle cx={cx} cy={cy} r={size * 0.012} fill={ink(97)} opacity={0.9} />
		</>
	);
}

function Readout({
	g,
	mode,
	value,
	display,
	displayFormat,
	displayTextRef,
}: {
	g: Geo;
	mode: GaugeMode;
	value: number;
	display: string | undefined;
	displayFormat: ((n: number) => string) | undefined;
	displayTextRef: GaugeRefs["displayTextRef"];
}) {
	const { size, cx, cy } = g;
	const hasReadout = displayFormat || display !== undefined;
	if (!hasReadout) return null;
	const text = displayFormat ? displayFormat(value) : display;
	const ref = displayFormat ? displayTextRef : undefined;
	if (mode === "needle") {
		return (
			<text
				ref={ref}
				x={cx}
				y={lcdShape(g).lcdTextY}
				textAnchor="middle"
				dominantBaseline="middle"
				className="font-mono tabular-nums"
				fontSize={size * 0.1}
				fontWeight={600}
				fill="var(--ss-text-header)"
			>
				{text}
			</text>
		);
	}
	return (
		<text
			ref={ref}
			x={cx}
			y={cy + 4}
			textAnchor="middle"
			className="font-mono tabular-nums"
			fontSize={size * 0.13}
			fill="var(--color-fg-0)"
		>
			{text}
		</text>
	);
}

interface NeedleFaceProps {
	g: Geo;
	refs: GaugeRefs;
	paths: GaugePaths;
	zones: ZonePalette;
	fillColor: string;
	ticks: { major: number[]; minor: number[] };
	ledPositions: Array<{ x: number; y: number }>;
	props: LatencyGaugeProps;
	warnAngle: number;
	critAngle: number;
}

function NeedleFace(p: NeedleFaceProps) {
	const { g, refs, props } = p;
	const { cx, cy, r } = g;
	const { marker50, marker99, max, scaleLabels, displayFormat, display } = props;
	const { warnAt = 0.7, critAt = 0.9, revLights = true } = props;
	return (
		<>
			<ZoneArcs paths={p.paths} zones={p.zones} />
			<TickMarks g={g} minor={p.ticks.minor} major={p.ticks.major} />

			{revLights ? (
				<RevLeds
					g={g}
					positions={p.ledPositions}
					ledRefs={refs.ledRefs}
					fill={p.zones.green}
				/>
			) : null}

			{marker50 !== undefined ? (
				<Tick cx={cx} cy={cy} r={r} angle={valueToAngle(marker50, max)} emphasis />
			) : null}
			{marker99 !== undefined ? (
				<Tick cx={cx} cy={cy} r={r} angle={valueToAngle(marker99, max)} emphasis />
			) : null}

			{scaleLabels ? (
				<ScaleLabels
					g={g}
					scaleLabels={scaleLabels}
					warnAt={warnAt}
					critAt={critAt}
					warnAngle={p.warnAngle}
					critAngle={p.critAngle}
				/>
			) : null}

			{displayFormat || display !== undefined ? (
				<LcdBezel g={g} />
			) : null}

			<NeedleAssembly g={g} refs={refs} fillColor={p.fillColor} />
		</>
	);
}

function TrackArcs({
	mode,
	paths,
}: {
	mode: GaugeMode;
	paths: GaugePaths;
}) {
	return (
		<>
			<path
				d={paths.trackPath}
				fill="none"
				stroke={mode === "ring" ? "var(--color-line-1)" : ink(30)}
				strokeWidth={mode === "ring" ? 12 : 3}
				strokeLinecap="round"
				opacity={mode === "ring" ? 1 : 0.35}
			/>
			{mode === "needle" ? (
				<path
					d={paths.innerTrackPath}
					fill="none"
					stroke={ink(18)}
					strokeWidth={1}
					strokeLinecap="round"
					opacity={0.55}
				/>
			) : null}
		</>
	);
}

function resolveGaugeProps(props: LatencyGaugeProps) {
	const {
		warnAt = 0.7,
		critAt = 0.9,
		mode = "needle",
		size = 180,
		revLights = true,
		revLightCount = 20,
	} = props;
	return { warnAt, critAt, mode, size, revLights, revLightCount };
}

export function LatencyGauge(props: LatencyGaugeProps) {
	const { value, max, label, displayFormat, display, scaleLabels, className } =
		props;
	const { warnAt, critAt, mode, size, revLights, revLightCount } =
		resolveGaugeProps(props);
	const hasScaleLabels = mode === "needle" && scaleLabels !== undefined;
	const { vbX, vbY, vbW, vbH } = gaugeViewBox(size, hasScaleLabels);
	const cx = size / 2;
	const cy = size / 2;
	const r = size * 0.42;
	const geo: Geo = { size, cx, cy, r };
	const ratio = gaugeRatio(value, max);

	const warnAngle = ARC_START + warnAt * ARC_SWEEP;
	const critAngle = ARC_START + critAt * ARC_SWEEP;
	const fillAngle = ARC_START + ratio * ARC_SWEEP;
	const paths = useMemo(
		() => gaugePaths({ size, cx, cy, r }, warnAngle, critAngle, fillAngle),
		[size, cx, cy, r, warnAngle, critAngle, fillAngle],
	);
	const zones = mode === "ring" ? RING_ZONES : DIAL_ZONES;
	const fillColor = smoothZoneColor(ratio, warnAt, critAt, zones);

	const ticks = useMemo(() => tickAngles(mode), [mode]);

	const refs = useGaugeRefs(value, max, warnAt, critAt);

	const ledPositions = useMemo(
		() => ledPositionsFor({ size, cx, cy, r }, revLights, revLightCount, mode),
		[revLights, revLightCount, mode, cx, cy, r],
	);

	if (refs.ledRefs.current.length !== ledPositions.length) {
		refs.ledRefs.current.length = ledPositions.length;
	}

	useEffect(
		() =>
			startGaugeAnimator(refs, {
				geo: { size, cx, cy, r },
				mode,
				revLights,
				displayFormat,
			}),
		[cx, cy, r, mode, revLights, displayFormat],
	);

	return (
		<div
			className={cn(
				"flex flex-col items-center justify-center gap-1 min-h-0 min-w-0",
				className,
			)}
		>
			<svg
				width={vbW}
				height={vbH}
				viewBox={`${vbX} ${vbY} ${vbW} ${vbH}`}
				preserveAspectRatio="xMidYMid meet"
				className="block max-w-full max-h-full min-h-0"
			>
				{mode === "needle" ? <DialBase g={geo} /> : null}

				<TrackArcs mode={mode} paths={paths} />

				{mode === "needle" ? (
					<NeedleFace
						g={geo}
						refs={refs}
						paths={paths}
						zones={zones}
						fillColor={fillColor}
						ticks={ticks}
						ledPositions={ledPositions}
						props={props}
						warnAngle={warnAngle}
						critAngle={critAngle}
					/>
				) : (
					<path
						ref={refs.fillArcRef}
						d={paths.fillPath}
						fill="none"
						stroke={fillColor}
						strokeWidth={12}
						strokeLinecap="round"
					/>
				)}

				<Readout
					g={geo}
					mode={mode}
					value={value}
					display={display}
					displayFormat={displayFormat}
					displayTextRef={refs.displayTextRef}
				/>
			</svg>
			{label ? (
				<Eyebrow as="span" className="shrink-0">
					{label}
				</Eyebrow>
			) : null}
		</div>
	);
}

function Tick({
	cx,
	cy,
	r,
	angle,
	emphasis = false,
}: {
	cx: number;
	cy: number;
	r: number;
	angle: number;
	emphasis?: boolean;
}) {
	const inner = polar(cx, cy, r - (emphasis ? 10 : 6), angle);
	const outer = polar(cx, cy, r + (emphasis ? 8 : 6), angle);
	return (
		<line
			x1={inner.x}
			y1={inner.y}
			x2={outer.x}
			y2={outer.y}
			stroke={emphasis ? ink(96) : ink(78)}
			strokeWidth={emphasis ? 2 : 1.5}
			strokeLinecap="round"
		/>
	);
}

function ScaleLabel({
	cx,
	cy,
	r,
	angle,
	text,
	size,
}: {
	cx: number;
	cy: number;
	r: number;
	angle: number;
	text: string;
	size: number;
}) {
	const pos = polar(cx, cy, r + Math.max(16, size * 0.1), angle);
	const anchor =
		angle >= 135 && angle < 215 ? "end" : angle >= 325 ? "start" : "middle";
	return (
		<text
			x={pos.x}
			y={pos.y}
			textAnchor={anchor}
			dominantBaseline="middle"
			className="font-mono tabular-nums"
			fontSize={size * 0.062}
			fontWeight={600}
			fill="var(--color-fg-2)"
			stroke="var(--color-surface-0)"
			strokeWidth={3}
			paintOrder="stroke"
		>
			{text}
		</text>
	);
}
