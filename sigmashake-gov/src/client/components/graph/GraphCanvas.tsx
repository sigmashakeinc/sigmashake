import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import type { EvalBurst } from "../../core/eval-burst";
import { shouldReduceMotion } from "../../lib/anima";
import { spring } from "../../lib/anima/easings";
import { playDecisionChime } from "../../lib/audio-chimes";
import {
	clientGlyph,
	drawCanvasUptime,
	drawClusterHalos,
	drawDecisionPulse,
	drawEdgeArrow,
	drawSessionLabel,
	drawSessionUptime,
	makeRng,
	toolGlyph,
} from "./effects";
import {
	decisionHue,
	GRAPH_THEME_FALLBACK,
	type GraphTheme,
	watchGraphTheme,
} from "./graph-theme";
import {
	applySpiralRotation,
	assignSpiralSlots,
	deriveSessionEdges,
	ROTATION_SPEED,
	sessionCentroids,
} from "./physics";
import { registerRAF } from "./raf-coordinator";
import { monoFont } from "../../lib/canvas-font";
import { Eyebrow } from "../ui/section-header";
import {
	EXIT_FADE_MS,
	formatTokenCount,
	type GraphEdge,
	type GraphNode,
	NODE_RADIUS_MIN,
	nodeColorForHeat,
	nodeHeatForBurst,
	nodeRadiusForBurst,
	sessionKeyOf,
} from "./types";

const SPAWN_DURATION_MS = 820;
const SPAWN_EASE = (t: number): number => Math.min(1, t);
const BLOCK_RIPPLE_DURATION_MS = 620;
const BLOCK_RIPPLE_EASE = (t: number): number => 1 - (1 - t) ** 3;
const PULSE_SPRING = spring({ stiffness: 120, damping: 22, mass: 1 });
const EDGE_FLOW_BASE_MS = 1800;

function pickDpr(panelCount: number): number {
	if (panelCount <= 2) return Math.min(window.devicePixelRatio, 2);
	if (panelCount <= 4) return Math.min(window.devicePixelRatio, 1.5);
	return Math.min(window.devicePixelRatio, 1);
}

function pickFrameSkip(panelCount: number): number {
	if (panelCount <= 2) return 1;
	if (panelCount <= 4) return 2;
	return 3;
}

function pickEdgeLodCount(panelCount: number): number {
	if (panelCount <= 2) return 24;
	if (panelCount <= 4) return 12;
	return 6;
}

function shouldDrawCosmetics(panelCount: number): boolean {
	return panelCount <= 4;
}
let g_batteryLow = false;
let g_batteryInited = false;
function initBatteryWatch(): void {
	if (g_batteryInited || typeof window === "undefined") return;
	g_batteryInited = true;
	interface BatteryManagerLike {
		level: number;
		charging: boolean;
		addEventListener(event: string, listener: () => void): void;
	}
	interface NavigatorBattery {
		getBattery?: () => Promise<BatteryManagerLike>;
	}
	const navBat = navigator as NavigatorBattery;
	if (typeof navBat.getBattery !== "function") return;
	navBat
		.getBattery()
		.then((bm) => {
			const update = (): void => {
				g_batteryLow = !bm.charging && bm.level < 0.2;
			};
			update();
			bm.addEventListener("chargingchange", update);
			bm.addEventListener("levelchange", update);
		})
		.catch(() => {
		});
}
function isLowPowerMode(): boolean {
	if (typeof window === "undefined") return false;
	if (window.matchMedia?.("(prefers-reduced-motion: reduce)").matches)
		return true;
	interface ConnectionLike {
		saveData?: boolean;
	}
	interface NavigatorConnection {
		connection?: ConnectionLike;
	}
	const conn = (navigator as NavigatorConnection).connection;
	if (conn?.saveData) return true;
	return g_batteryLow;
}
const FULLRATE_OVERRIDE =
	typeof window !== "undefined" &&
	new URLSearchParams(window.location.search).get("fullrate") === "1";
const ROTATION_ENABLED =
	typeof window !== "undefined" &&
	new URLSearchParams(window.location.search).get("rotate") !== "0";
const PROBE_ENABLED =
	typeof window !== "undefined" &&
	new URLSearchParams(window.location.search).get("probe") === "1";

interface GraphCanvasProps {
	bursts: readonly EvalBurst[];
	paused: boolean;
	selectedId: string | null;
	onSelect(id: string | null, anchor?: { x: number; y: number }): void;
	burstSeq: number;
	compact?: boolean;
	activePanelCount?: number;
	labelDensity?: "normal" | "large";
	onFrameTime?(emaMs: number): void;
}

function reconcile(
	prev: GraphNode[],
	bursts: readonly EvalBurst[],
	canvasW: number,
	canvasH: number,
): GraphNode[] {
	const prevById = new Map<string, GraphNode>();
	for (const n of prev) prevById.set(n.id, n);

	const incomingIds = new Set<string>();
	const next: GraphNode[] = [];
	for (let i = 0; i < bursts.length; i++) {
		const b = bursts[i];
		const id = b.audit_id ?? `${b.ts_ms}:${b.tool}:${i}`;
		incomingIds.add(id);
		const existing = prevById.get(id);
		if (existing) {
			existing.burst = b;
			existing.exitingAt = undefined;
			next.push(existing);
		} else {
			const rng = makeRng(b.ts_ms ^ i);
			const cx = canvasW * 0.6 + (rng() - 0.5) * 60;
			const cy = canvasH / 2 + (rng() - 0.5) * 40;
			const session = sessionKeyOf(b);
			next.push({
				id,
				burst: b,
				ts_ms: b.ts_ms,
				session,
				x: cx,
				y: cy,
				vx: 0,
				vy: 0,
				age: 0,
				tx: cx,
				ty: cy,
			});
		}
	}

	const now = performance.now();
	for (const n of prev) {
		if (incomingIds.has(n.id)) continue;
		if (n.exitingAt == null) n.exitingAt = now;
		if (now - n.exitingAt < EXIT_FADE_MS) next.push(n);
	}
	return next;
}

interface CanvasRefs {
	onFrameTimeRef: { current: GraphCanvasProps["onFrameTime"] };
	labelDensityRef: { current: "normal" | "large" };
	canvasRef: React.RefObject<HTMLCanvasElement | null>;
	nodesRef: { current: GraphNode[] };
	edgesRef: { current: GraphEdge[] };
	hoverIdRef: { current: string | null };
	hoverStripRef: React.RefObject<HTMLDivElement | null>;
	lastReconcileRef: { current: number };
	activeAnimUntilRef: { current: number };
	lastDrawRef: { current: number };
	byIdRef: { current: Map<string, GraphNode> };
	recentSetRef: { current: Set<string> };
	glowSetRef: { current: Set<string> };
	glyphSetRef: { current: Set<string> };
	rafSlotRef: { current: number };
	panelPhaseRef: { current: number };
	themeRef: { current: GraphTheme };
	canvasStartRef: { current: number };
	centroidThrottleRef: {
		current: {
			frame: number;
			cache: ReturnType<typeof sessionCentroids> | null;
		};
	};
}

function useCanvasRefs(
	onFrameTime: GraphCanvasProps["onFrameTime"],
	labelDensity: "normal" | "large",
): CanvasRefs {
	const onFrameTimeRef = useRef<typeof onFrameTime>(onFrameTime);
	onFrameTimeRef.current = onFrameTime;
	const labelDensityRef = useRef<"normal" | "large">(labelDensity);
	labelDensityRef.current = labelDensity;
	const canvasRef = useRef<HTMLCanvasElement>(null);
	const nodesRef = useRef<GraphNode[]>([]);
	const edgesRef = useRef<GraphEdge[]>([]);
	const hoverIdRef = useRef<string | null>(null);
	const hoverStripRef = useRef<HTMLDivElement>(null);
	const lastReconcileRef = useRef<number>(0);
	const activeAnimUntilRef = useRef<number>(0);
	const lastDrawRef = useRef<number>(0);
	const byIdRef = useRef(new Map<string, GraphNode>());
	const recentSetRef = useRef(new Set<string>());
	const glowSetRef = useRef(new Set<string>());
	const glyphSetRef = useRef(new Set<string>());
	const rafSlotRef = useRef<number>(0);
	const panelPhaseRef = useRef<number>(0);
	const themeRef = useRef<GraphTheme>(GRAPH_THEME_FALLBACK);
	const canvasStartRef = useRef<number>(Date.now());
	const centroidThrottleRef = useRef<{
		frame: number;
		cache: ReturnType<typeof sessionCentroids> | null;
	}>({ frame: 0, cache: null });
	return {
		onFrameTimeRef,
		labelDensityRef,
		canvasRef,
		nodesRef,
		edgesRef,
		hoverIdRef,
		hoverStripRef,
		lastReconcileRef,
		activeAnimUntilRef,
		lastDrawRef,
		byIdRef,
		recentSetRef,
		glowSetRef,
		glyphSetRef,
		rafSlotRef,
		panelPhaseRef,
		themeRef,
		canvasStartRef,
		centroidThrottleRef,
	};
}

type Size = { w: number; h: number };

function useMeasuredSize(
	canvasRef: React.RefObject<HTMLCanvasElement | null>,
	setSize: (size: Size) => void,
): void {
	useLayoutEffect(() => {
		const el = canvasRef.current?.parentElement;
		if (!el) return;
		const rect = el.getBoundingClientRect();
		if (rect.width > 0 && rect.height > 0) {
			setSize({ w: Math.max(40, rect.width), h: Math.max(40, rect.height) });
		}
		const ro = new ResizeObserver((entries) => {
			for (const entry of entries) {
				const { width, height } = entry.contentRect;
				if (width <= 0 || height <= 0) continue;
				setSize({ w: Math.max(40, width), h: Math.max(40, height) });
			}
		});
		ro.observe(el);
		return () => ro.disconnect();
	}, []);
}

function snapNodesToSpiral(nodes: GraphNode[], size: Size): void {
	assignSpiralSlots(nodes, size.w / 2, size.h / 2);
	const reconcileRot =
		ROTATION_ENABLED && !shouldReduceMotion()
			? performance.now() * ROTATION_SPEED
			: 0;
	for (const n of nodes) {
		if (n.slotR == null || n.slotPhi == null) continue;
		if (n.exitingAt != null) continue;
		n.x = size.w / 2 + n.slotR * Math.cos(n.slotPhi + reconcileRot);
		n.y = size.h / 2 + n.slotR * Math.sin(n.slotPhi + reconcileRot);
		n.vx = 0;
		n.vy = 0;
	}
}

function chimeForNewNodes(
	nodes: readonly GraphNode[],
	prevById: ReadonlyMap<string, GraphNode>,
): void {
	if (shouldReduceMotion()) return;
	for (let k = 0; k < nodes.length; k++) {
		const node = nodes[k];
		if (!node || prevById.has(node.id)) continue;
		playDecisionChime(node.burst.decision);
	}
}

function markAnimationActive(refs: CanvasRefs): void {
	const ACTIVITY_FRESH_MS_LOCAL = 1500;
	const newestNodeTs = refs.nodesRef.current.reduce(
		(m, n) => (n.ts_ms > m ? n.ts_ms : m),
		0,
	);
	const animEnd = Math.max(
		performance.now() + SPAWN_DURATION_MS,
		performance.now() + EXIT_FADE_MS,
		newestNodeTs + ACTIVITY_FRESH_MS_LOCAL,
	);
	refs.activeAnimUntilRef.current = animEnd;
	refs.lastReconcileRef.current = performance.now();
}

function applyReconcile(
	refs: CanvasRefs,
	bursts: readonly EvalBurst[],
	size: Size,
): void {
	refs.centroidThrottleRef.current.frame = 0;

	const prevById = new Map<string, GraphNode>();
	for (const n of refs.nodesRef.current) prevById.set(n.id, n);

	refs.nodesRef.current = reconcile(
		refs.nodesRef.current,
		bursts,
		size.w,
		size.h,
	);

	snapNodesToSpiral(refs.nodesRef.current, size);

	refs.edgesRef.current = deriveSessionEdges(
		refs.nodesRef.current,
		Number.POSITIVE_INFINITY,
	);

	chimeForNewNodes(refs.nodesRef.current, prevById);
	markAnimationActive(refs);
}

function useReconcile(
	refs: CanvasRefs,
	bursts: readonly EvalBurst[],
	size: Size,
): void {
	useEffect(() => {
		if (size.w <= 0 || size.h <= 0) return;
		applyReconcile(refs, bursts, size);
	}, [bursts, size.w, size.h]);
}

interface LoopState {
	lastTs: number;
	lowPowerToggle: number;
	frameEmaMs: number;
	lastFrameReportTs: number;
}

const FRAME_EMA_ALPHA = 0.1;
const IDLE_TICK_MS = 500;

interface DrawEnv {
	canvas: HTMLCanvasElement;
	ctx: CanvasRenderingContext2D;
	refs: CanvasRefs;
	loop: LoopState;
	size: Size;
	paused: boolean;
	selectedId: string | null;
	compact: boolean;
	activePanelCount: number;
}

function skipForLowPower(loop: LoopState): boolean {
	if (!FULLRATE_OVERRIDE && isLowPowerMode()) {
		loop.lowPowerToggle ^= 1;
		return loop.lowPowerToggle === 1;
	}
	if (loop.lowPowerToggle !== 0) loop.lowPowerToggle = 0;
	return false;
}

function skipForPanelTier(
	panelPhaseRef: { current: number },
	activePanelCount: number,
): boolean {
	if (FULLRATE_OVERRIDE) return false;
	const skip = pickFrameSkip(activePanelCount);
	if (skip <= 1) return false;
	panelPhaseRef.current = (panelPhaseRef.current + 1) % skip;
	return panelPhaseRef.current !== 0;
}

function frameIsDue(refs: CanvasRefs, rotationActive: boolean): boolean {
	const pNow = performance.now();
	const hasActiveAnim = pNow < refs.activeAnimUntilRef.current;
	const hadRecentReconcile = pNow - refs.lastReconcileRef.current < 200;
	const needsIdleTick = pNow - refs.lastDrawRef.current > IDLE_TICK_MS;
	if (
		!rotationActive &&
		!hasActiveAnim &&
		!hadRecentReconcile &&
		!needsIdleTick
	) {
		return false;
	}
	refs.lastDrawRef.current = pNow;
	return true;
}

function sizeCanvasBuffer(env: DrawEnv): void {
	const { canvas, ctx, size, activePanelCount } = env;
	const dpr = typeof window !== "undefined" ? pickDpr(activePanelCount) : 1;
	const w = size.w;
	const h = size.h;
	if (canvas.width !== w * dpr || canvas.height !== h * dpr) {
		canvas.width = w * dpr;
		canvas.height = h * dpr;
		canvas.style.width = `${w}px`;
		canvas.style.height = `${h}px`;
		ctx.scale(dpr, dpr);
	}
}

function paintBackground(env: DrawEnv): void {
	const { ctx, size, refs } = env;
	const w = size.w;
	const h = size.h;
	ctx.fillStyle = refs.themeRef.current.surface;
	ctx.fillRect(0, 0, w, h);
}

function tallySessions(nodes: readonly GraphNode[]): {
	sessionLatest: Map<string, GraphNode>;
	sessionCount: Map<string, number>;
	sessionEarliestTs: Map<string, number>;
} {
	const sessionLatest = new Map<string, GraphNode>();
	const sessionCount = new Map<string, number>();
	for (const n of nodes) {
		if (n.exitingAt != null) continue;
		sessionCount.set(n.session, (sessionCount.get(n.session) ?? 0) + 1);
		sessionLatest.set(n.session, n);
	}
	const sessionEarliestTs = new Map<string, number>();
	for (const n of nodes) {
		if (n.exitingAt != null) continue;
		const prev = sessionEarliestTs.get(n.session);
		if (prev === undefined || n.ts_ms < prev) {
			sessionEarliestTs.set(n.session, n.ts_ms);
		}
	}
	return { sessionLatest, sessionCount, sessionEarliestTs };
}

function drawSessionLabels(
	ctx: CanvasRenderingContext2D,
	nodes: readonly GraphNode[],
	centroids: ReturnType<typeof sessionCentroids>,
	theme: GraphTheme,
): void {
	const { sessionLatest, sessionCount, sessionEarliestTs } =
		tallySessions(nodes);
	const wallNowForTimers = Date.now();
	for (const [session, centroid] of centroids) {
		const latest = sessionLatest.get(session);
		const count = sessionCount.get(session) ?? 0;
		if (!latest || count === 0) continue;
		const haloR = 50 + Math.min(centroid.n, 12) * 7;
		drawSessionLabel(
			ctx,
			centroid.x,
			centroid.y - haloR - 34,
			session,
			latest.burst.tool,
			count,
			latest.burst.decision,
			theme,
		);
		const earliest = sessionEarliestTs.get(session);
		if (earliest !== undefined) {
			const elapsedMs = Math.max(0, wallNowForTimers - earliest);
			drawSessionUptime(
				ctx,
				centroid.x,
				centroid.y + haloR + 12,
				elapsedMs,
				theme,
			);
		}
	}
}

function drawClusterOverlays(
	env: DrawEnv,
	nodes: GraphNode[],
	reduced: boolean,
): void {
	const { ctx, refs } = env;
	const ct = refs.centroidThrottleRef.current;
	if (ct.frame++ % 6 === 0 || ct.cache === null) {
		ct.cache = sessionCentroids(nodes);
	}
	const centroids = ct.cache;
	drawClusterHalos(ctx, centroids);
	if (!reduced) drawSessionLabels(ctx, nodes, centroids, refs.themeRef.current);
}

function nodeAlphaAt(n: GraphNode, now: number): number {
	if (n.exitingAt == null) return 1;
	return Math.max(0, 1 - (now - n.exitingAt) / EXIT_FADE_MS);
}

function fillRecentSet(
	recentSet: Set<string>,
	nodes: readonly GraphNode[],
	paused: boolean,
	edgeLod: number,
): void {
	recentSet.clear();
	if (paused) {
		for (const n of nodes) recentSet.add(n.id);
		return;
	}
	let recentCount = 0;
	for (let k = nodes.length - 1; k >= 0 && recentCount < edgeLod; k--) {
		const n = nodes[k];
		if (!n || n.exitingAt != null) continue;
		recentSet.add(n.id);
		recentCount++;
	}
}

function drawOldEdges(
	ctx: CanvasRenderingContext2D,
	edges: readonly GraphEdge[],
	byId: ReadonlyMap<string, GraphNode>,
	recentSet: ReadonlySet<string>,
	now: number,
	theme: GraphTheme,
): void {
	for (let ei = 0; ei < edges.length; ei++) {
		const e = edges[ei]!;
		const a = byId.get(e.source);
		const b = byId.get(e.target);
		if (!a || !b) continue;
		if (recentSet.has(a.id) || recentSet.has(b.id)) continue;
		const edgeAlpha = Math.max(nodeAlphaAt(a, now), nodeAlphaAt(b, now));
		if (edgeAlpha <= 0) continue;
		ctx.globalAlpha = edgeAlpha;
		ctx.strokeStyle = `${decisionHue(theme, b.burst.decision)}aa`;
		ctx.beginPath();
		ctx.moveTo(a.x, a.y);
		ctx.lineTo(b.x, b.y);
		ctx.stroke();
	}
	ctx.globalAlpha = 1;
}

function formatEdgeDuration(deltaMs: number): string {
	if (deltaMs < 1000) return `${deltaMs}ms`;
	if (deltaMs < 60_000) return `${(deltaMs / 1000).toFixed(1)}s`;
	return `${Math.floor(deltaMs / 60_000)}m${Math.floor((deltaMs % 60_000) / 1000)}s`;
}

function drawFlowDot(
	ctx: CanvasRenderingContext2D,
	a: GraphNode,
	b: GraphNode,
	edgeProgress: number,
	ei: number,
	now: number,
	edgeAlpha: number,
	decisionColor: string,
): void {
	const flowT = Math.min(
		edgeProgress,
		(now / EDGE_FLOW_BASE_MS + ei * 0.618033) % 1,
	);
	const fx = a.x + (b.x - a.x) * flowT;
	const fy = a.y + (b.y - a.y) * flowT;
	ctx.save();
	ctx.globalAlpha = edgeAlpha * Math.sin(flowT * Math.PI) * 0.9;
	ctx.fillStyle = decisionColor;
	ctx.beginPath();
	ctx.arc(fx, fy, 2.5, 0, Math.PI * 2);
	ctx.fill();
	ctx.restore();
}

interface EdgeOrnamentPass {
	now: number;
	cosmetics: boolean;
	isLarge: boolean;
	font: string;
	theme: GraphTheme;
}

function drawRecentEdge(
	ctx: CanvasRenderingContext2D,
	a: GraphNode,
	b: GraphNode,
	ei: number,
	edgeAlpha: number,
	pass: EdgeOrnamentPass,
): void {
	const { now, cosmetics, isLarge, font, theme } = pass;
	const decisionColor = decisionHue(theme, b.burst.decision);
	const edgeProgress = SPAWN_EASE(b.age);
	const endX = a.x + (b.x - a.x) * edgeProgress;
	const endY = a.y + (b.y - a.y) * edgeProgress;
	ctx.globalAlpha = edgeAlpha;
	ctx.strokeStyle = `${decisionColor}aa`;
	ctx.beginPath();
	ctx.moveTo(a.x, a.y);
	ctx.lineTo(endX, endY);
	ctx.stroke();
	ctx.globalAlpha = 1;
	if (cosmetics) {
		drawFlowDot(ctx, a, b, edgeProgress, ei, now, edgeAlpha, decisionColor);
		drawEdgeArrow(ctx, a.x, a.y, endX, endY, decisionColor, edgeAlpha);
	}
	const durLabel = formatEdgeDuration(b.ts_ms - a.ts_ms);
	const mx = (a.x + endX) / 2;
	const my = (a.y + endY) / 2;
	ctx.save();
	ctx.globalAlpha = edgeAlpha * edgeProgress;
	ctx.font = font;
	ctx.fillStyle = theme.fgDim;
	ctx.textAlign = "center";
	ctx.textBaseline = "middle";
	ctx.fillText(`${ei + 1} · ${durLabel}`, mx, my - (isLarge ? 8 : 7));
	ctx.restore();
}

function drawRecentEdges(
	ctx: CanvasRenderingContext2D,
	edges: readonly GraphEdge[],
	byId: ReadonlyMap<string, GraphNode>,
	recentSet: ReadonlySet<string>,
	pass: EdgeOrnamentPass,
): void {
	for (let ei = 0; ei < edges.length; ei++) {
		const e = edges[ei]!;
		const a = byId.get(e.source);
		const b = byId.get(e.target);
		if (!a || !b) continue;
		if (!recentSet.has(a.id) && !recentSet.has(b.id)) continue;
		const edgeAlpha = Math.max(
			nodeAlphaAt(a, pass.now),
			nodeAlphaAt(b, pass.now),
		);
		if (edgeAlpha <= 0) continue;
		drawRecentEdge(ctx, a, b, ei, edgeAlpha, pass);
	}
	ctx.globalAlpha = 1;
}

function fillGlowAndGlyphSets(
	glowSet: Set<string>,
	glyphSet: Set<string>,
	nodes: readonly GraphNode[],
	paused: boolean,
	glyphBudget: number,
): void {
	glowSet.clear();
	glyphSet.clear();
	let recencyIdx = 0;
	for (let k = nodes.length - 1; k >= 0; k--) {
		const n = nodes[k];
		if (!n || n.exitingAt != null) continue;
		if (!paused && recencyIdx < 3) glowSet.add(n.id);
		if (recencyIdx < glyphBudget) glyphSet.add(n.id);
		recencyIdx++;
	}
}

interface NodePass {
	now: number;
	paused: boolean;
	compact: boolean;
	cosmetics: boolean;
	reduced: boolean;
	selId: string | null;
	hoverId: string | null;
	isLargeLabel: boolean;
	recentSet: ReadonlySet<string>;
	glowSet: ReadonlySet<string>;
	glyphSet: ReadonlySet<string>;
	theme: GraphTheme;
}

function drawSpawnPulse(
	ctx: CanvasRenderingContext2D,
	n: GraphNode,
	spawnT: number,
	theme: GraphTheme,
): void {
	if (n.burst.decision === "allow") {
		drawDecisionPulse(ctx, n.x, n.y, spawnT, theme.decisions.allow, 14, 0.3);
	} else if (n.burst.decision === "ask") {
		drawDecisionPulse(ctx, n.x, n.y, spawnT, theme.decisions.ask, 14, 0.45);
	}
}

function drawBlockRipple(
	ctx: CanvasRenderingContext2D,
	n: GraphNode,
	r: number,
	spawnT: number,
	color: string,
): void {
	if (n.burst.decision !== "block" && n.burst.decision !== "force") return;
	const ageMs = spawnT * SPAWN_DURATION_MS;
	if (ageMs >= BLOCK_RIPPLE_DURATION_MS) return;
	const rt = ageMs / BLOCK_RIPPLE_DURATION_MS;
	const rippleR = r + 16 * BLOCK_RIPPLE_EASE(rt);
	const rippleA = Math.max(0, 1 - rt) * 0.75;
	ctx.beginPath();
	ctx.arc(n.x, n.y, rippleR, 0, Math.PI * 2);
	ctx.strokeStyle =
		color +
		Math.floor(rippleA * 255)
			.toString(16)
			.padStart(2, "0");
	ctx.lineWidth = 1.5;
	ctx.stroke();
}

function toolLabelFor(tool: string, toolMax: number): string {
	const rawTool = tool.length > toolMax ? tool.slice(0, toolMax) : tool;
	const tg = toolGlyph(tool);
	return tg === "·" ? rawTool : `${tg} ${rawTool}`;
}

function drawTokenBadge(
	ctx: CanvasRenderingContext2D,
	n: GraphNode,
	r: number,
	a: number,
	pass: NodePass,
): void {
	const inTok = n.burst.input_tokens ?? 0;
	const outTok = n.burst.output_tokens ?? 0;
	if (!(inTok > 0 || outTok > 0)) return;
	const isLargeLabel = pass.isLargeLabel;
	ctx.globalAlpha = a;
	ctx.font = monoFont(isLargeLabel ? 10 : 8);
	ctx.fillStyle = pass.theme.fgDim;
	ctx.textAlign = "center";
	ctx.fillText(
		`↓${formatTokenCount(inTok)} ↑${formatTokenCount(outTok)}`,
		n.x,
		n.y + r + (isLargeLabel ? 25 : 21),
	);
	ctx.globalAlpha = a;
}

function drawNodeText(
	ctx: CanvasRenderingContext2D,
	n: GraphNode,
	r: number,
	a: number,
	pass: NodePass,
): void {
	const isLargeLabel = pass.isLargeLabel;
	ctx.font = monoFont(isLargeLabel ? 11 : 9);
	ctx.textAlign = "center";
	ctx.fillStyle = pass.theme.fg;
	ctx.fillText(
		clientGlyph(n.burst.client),
		n.x,
		n.y - r - (isLargeLabel ? 4 : 3),
	);
	const toolLabel = toolLabelFor(n.burst.tool, isLargeLabel ? 16 : 12);
	ctx.fillStyle = pass.theme.fgDim;
	ctx.fillText(toolLabel, n.x, n.y + r + (isLargeLabel ? 13 : 11));
	drawTokenBadge(ctx, n, r, a, pass);
	ctx.textAlign = "left";
}

function nodeDrawRadius(n: GraphNode, compact: boolean, spawnScale: number): number {
	const targetRadius = compact ? NODE_RADIUS_MIN : nodeRadiusForBurst(n.burst);
	n.displayedRadius = targetRadius;
	const baseRadius = n.displayedRadius;
	return compact
		? baseRadius * spawnScale
		: (baseRadius + 2 * Math.min(1, n.age)) * spawnScale;
}

function drawDiscHalo(
	ctx: CanvasRenderingContext2D,
	n: GraphNode,
	radius: number,
	color: string,
): void {
	ctx.beginPath();
	ctx.arc(n.x, n.y, radius, 0, Math.PI * 2);
	ctx.fillStyle = `${color}33`;
	ctx.fill();
}

function drawNodeAura(
	ctx: CanvasRenderingContext2D,
	n: GraphNode,
	r: number,
	spawnT: number,
	color: string,
	highlighted: boolean,
	pass: NodePass,
): void {
	if (highlighted) drawDiscHalo(ctx, n, r + 6, color);
	if (pass.cosmetics) {
		drawSpawnPulse(ctx, n, spawnT, pass.theme);
		drawBlockRipple(ctx, n, r, spawnT, color);
	}
	if (!pass.reduced && pass.glowSet.has(n.id)) {
		drawDiscHalo(ctx, n, r + 2, color);
	}
}

function drawNodeBody(
	ctx: CanvasRenderingContext2D,
	n: GraphNode,
	r: number,
	color: string,
	decisionColor: string,
): void {
	ctx.beginPath();
	ctx.arc(n.x, n.y, Math.max(0.1, r), 0, Math.PI * 2);
	ctx.fillStyle = color;
	ctx.fill();
	ctx.strokeStyle = decisionColor;
	ctx.lineWidth = 1.5;
	ctx.beginPath();
	ctx.arc(n.x, n.y, Math.max(0.1, r), 0, Math.PI * 2);
	ctx.stroke();
}

function drawOneNode(
	ctx: CanvasRenderingContext2D,
	n: GraphNode,
	a: number,
	pass: NodePass,
): void {
	const { compact, selId, hoverId } = pass;
	ctx.globalAlpha = a;
	const spawnT = Math.min(1, n.age);
	const spawnScale = SPAWN_EASE(spawnT);
	const r = nodeDrawRadius(n, compact, spawnScale);
	const decisionColor = decisionHue(pass.theme, n.burst.decision);
	const heat = nodeHeatForBurst(n.burst);
	const color = nodeColorForHeat(decisionColor, heat);
	const highlighted = n.id === selId || n.id === hoverId;
	drawNodeAura(ctx, n, r, spawnT, color, highlighted, pass);
	drawNodeBody(ctx, n, r, color, decisionColor);
	if (pass.glyphSet.has(n.id) && (pass.paused || pass.recentSet.has(n.id))) {
		drawNodeText(ctx, n, r, a, pass);
	}
	if (highlighted) {
		ctx.font = monoFont(11);
		ctx.fillStyle = pass.theme.fg;
		ctx.fillText(n.burst.tool, n.x + r + 6, n.y + 3);
	}
}

function drawNodes(
	ctx: CanvasRenderingContext2D,
	nodes: readonly GraphNode[],
	pass: NodePass,
): void {
	for (const n of nodes) {
		const a = nodeAlphaAt(n, pass.now);
		if (a <= 0) continue;
		drawOneNode(ctx, n, a, pass);
	}
	ctx.globalAlpha = 1;
}

function latestLiveNode(nodes: readonly GraphNode[]): GraphNode | null {
	for (let k = nodes.length - 1; k >= 0; k--) {
		const node = nodes[k]!;
		if (node.exitingAt == null) return node;
	}
	return null;
}

function alphaHex(alpha: number): string {
	return Math.floor(alpha * 255)
		.toString(16)
		.padStart(2, "0");
}

function drawWorkingIndicator(
	ctx: CanvasRenderingContext2D,
	nodes: readonly GraphNode[],
	now: number,
	theme: GraphTheme,
): void {
	if (nodes.length === 0) return;
	const latest = latestLiveNode(nodes);
	const wallNow = Date.now();
	const ageMs = latest ? wallNow - latest.ts_ms : Infinity;
	const ACTIVITY_FRESH_MS = 5000;
	if (!latest || ageMs > ACTIVITY_FRESH_MS) return;
	const activity = Math.max(0, 1 - ageMs / ACTIVITY_FRESH_MS);

	const cycleMs = 1100;
	const phase = (now % cycleMs) / cycleMs;
	const pulse = PULSE_SPRING.fn(phase);
	const rPulse = 14 + pulse * 8;
	const pulseAlphaFloat = Math.max(0, 1 - phase) * 0.85 * activity;
	const pulseAlphaHex = alphaHex(pulseAlphaFloat);
	ctx.beginPath();
	ctx.arc(latest.x, latest.y, rPulse, 0, Math.PI * 2);
	ctx.strokeStyle = `${theme.accent}${pulseAlphaHex}`;
	ctx.lineWidth = 2;
	ctx.stroke();

	const orbitMs = 800;
	const orbitPhase = (now % orbitMs) / orbitMs;
	const startAngle = orbitPhase * Math.PI * 2;
	const arcSpan = (100 / 360) * Math.PI * 2;
	const rOrbit = 22;
	const orbitAlpha = 0.85 * activity;
	const orbitAlphaHex = alphaHex(orbitAlpha);
	ctx.save();
	ctx.beginPath();
	ctx.arc(latest.x, latest.y, rOrbit, startAngle, startAngle + arcSpan);
	ctx.strokeStyle = `${theme.accent}${orbitAlphaHex}`;
	ctx.lineWidth = 2.5;
	ctx.lineCap = "round";
	ctx.stroke();
	ctx.restore();
}

function writeProbe(
	canvas: HTMLCanvasElement,
	nodes: readonly GraphNode[],
): void {
	let firstLive: GraphNode | undefined;
	let liveCount = 0;
	for (const n of nodes) {
		if (n.exitingAt != null) continue;
		liveCount++;
		if (!firstLive) firstLive = n;
	}
	canvas.dataset.probeCount = String(liveCount);
	canvas.dataset.probeX0 = (firstLive?.x ?? 0).toFixed(2);
	canvas.dataset.probeY0 = (firstLive?.y ?? 0).toFixed(2);
}

function reportFrameTime(
	loop: LoopState,
	cbRef: CanvasRefs["onFrameTimeRef"],
	dtMs: number,
	now: number,
): void {
	loop.frameEmaMs =
		loop.frameEmaMs === 0
			? dtMs
			: loop.frameEmaMs * (1 - FRAME_EMA_ALPHA) + dtMs * FRAME_EMA_ALPHA;
	const cb = cbRef.current;
	if (cb && now - loop.lastFrameReportTs > 250) {
		loop.lastFrameReportTs = now;
		cb(loop.frameEmaMs);
	}
}

function drawEdgesLayer(
	env: DrawEnv,
	nodes: readonly GraphNode[],
	now: number,
	cosmetics: boolean,
): void {
	const { ctx, refs, paused, activePanelCount } = env;
	const edges = refs.edgesRef.current;
	const edgeLod = pickEdgeLodCount(activePanelCount);
	const recentSet = refs.recentSetRef.current;
	fillRecentSet(recentSet, nodes, paused, edgeLod);

	const byId = refs.byIdRef.current;
	byId.clear();
	for (const n of nodes) byId.set(n.id, n);
	ctx.lineWidth = 2;
	ctx.lineCap = "round";
	ctx.lineJoin = "round";

	const theme = refs.themeRef.current;
	drawOldEdges(ctx, edges, byId, recentSet, now, theme);

	const edgeLabelIsLarge = refs.labelDensityRef.current === "large";
	drawRecentEdges(ctx, edges, byId, recentSet, {
		now,
		cosmetics,
		isLarge: edgeLabelIsLarge,
		font: monoFont(edgeLabelIsLarge ? 10 : 8),
		theme,
	});
}

function drawNodesLayer(
	env: DrawEnv,
	nodes: readonly GraphNode[],
	now: number,
	cosmetics: boolean,
	reduced: boolean,
): void {
	const { ctx, refs, paused, compact, selectedId } = env;
	const glyphBudget = refs.labelDensityRef.current === "large" ? 10 : 5;
	fillGlowAndGlyphSets(
		refs.glowSetRef.current,
		refs.glyphSetRef.current,
		nodes,
		paused,
		glyphBudget,
	);
	drawNodes(ctx, nodes, {
		now,
		paused,
		compact,
		cosmetics,
		reduced,
		selId: selectedId,
		hoverId: refs.hoverIdRef.current,
		isLargeLabel: refs.labelDensityRef.current === "large",
		recentSet: refs.recentSetRef.current,
		glowSet: refs.glowSetRef.current,
		glyphSet: refs.glyphSetRef.current,
		theme: refs.themeRef.current,
	});
}

function advanceNodes(
	nodes: GraphNode[],
	size: Size,
	rotationActive: boolean,
	dtMs: number,
): void {
	const rotOff = rotationActive ? performance.now() * ROTATION_SPEED : 0;
	applySpiralRotation(nodes, size.w / 2, size.h / 2, rotOff);

	for (const n of nodes) {
		if (n.age < 1) n.age = Math.min(1, n.age + dtMs / SPAWN_DURATION_MS);
	}
}

function passFrameGates(
	env: DrawEnv,
): { reduced: boolean; rotationActive: boolean } | null {
	const { refs, loop, activePanelCount } = env;
	if (skipForLowPower(loop)) return null;
	if (skipForPanelTier(refs.panelPhaseRef, activePanelCount)) return null;

	const reduced = shouldReduceMotion();
	const rotationActive = ROTATION_ENABLED && !reduced;
	if (!frameIsDue(refs, rotationActive)) return null;
	return { reduced, rotationActive };
}

function drawFrame(env: DrawEnv): void {
	const { canvas, ctx, refs, loop, size, compact, activePanelCount } = env;
	const frameStartTs = performance.now();

	const gates = passFrameGates(env);
	if (!gates) return;
	const { reduced, rotationActive } = gates;

	const now = frameStartTs;
	const dtMs = Math.min(50, now - loop.lastTs);
	loop.lastTs = now;

	const nodes = refs.nodesRef.current;
	advanceNodes(nodes, size, rotationActive, dtMs);

	sizeCanvasBuffer(env);
	paintBackground(env);

	if (!compact) drawClusterOverlays(env, nodes, reduced);

	const cosmetics = shouldDrawCosmetics(activePanelCount) && !reduced;
	drawEdgesLayer(env, nodes, now, cosmetics);
	drawNodesLayer(env, nodes, now, cosmetics, reduced);

	if (cosmetics) drawWorkingIndicator(ctx, nodes, now, refs.themeRef.current);

	if (!compact && size.w > 220) {
		drawCanvasUptime(
			ctx,
			size.w - 12,
			12,
			Date.now() - refs.canvasStartRef.current,
			refs.themeRef.current,
		);
	}

	if (PROBE_ENABLED) writeProbe(canvas, nodes);

	reportFrameTime(loop, refs.onFrameTimeRef, dtMs, now);
}

function useThemeWatch(refs: CanvasRefs): void {
	useEffect(
		() =>
			watchGraphTheme((theme) => {
				refs.themeRef.current = theme;
				refs.lastDrawRef.current = 0;
			}),
		[],
	);
}

function useDrawLoop(
	refs: CanvasRefs,
	opts: {
		paused: boolean;
		selectedId: string | null;
		size: Size;
		compact: boolean;
		activePanelCount: number;
	},
): void {
	const { paused, selectedId, size, compact, activePanelCount } = opts;
	useEffect(() => {
		const canvas = refs.canvasRef.current;
		if (!canvas) return;
		const ctx = canvas.getContext("2d");
		if (!ctx) return;

		initBatteryWatch();

		const env: DrawEnv = {
			canvas,
			ctx,
			refs,
			loop: {
				lastTs: performance.now(),
				lowPowerToggle: 0,
				frameEmaMs: 0,
				lastFrameReportTs: 0,
			},
			size,
			paused,
			selectedId,
			compact,
			activePanelCount,
		};
		const [unregister, slot] = registerRAF(() => drawFrame(env));
		refs.rafSlotRef.current = slot;
		refs.panelPhaseRef.current = slot;
		return unregister;
	}, [paused, selectedId, size.w, size.h, compact, activePanelCount]);
}

function pickNodeId(
	canvas: HTMLCanvasElement | null,
	nodes: readonly GraphNode[],
	clientX: number,
	clientY: number,
): string | null {
	if (!canvas) return null;
	const rect = canvas.getBoundingClientRect();
	const x = clientX - rect.left;
	const y = clientY - rect.top;
	let best: string | null = null;
	let bestD2 = 200;
	for (const n of nodes) {
		const dx = n.x - x;
		const dy = n.y - y;
		const d2 = dx * dx + dy * dy;
		if (d2 < bestD2) {
			bestD2 = d2;
			best = n.id;
		}
	}
	return best;
}

function hoverDurationLabel(b: EvalBurst): string {
	if (b.complete_duration_ms != null && b.complete_duration_ms > 0) {
		const ms = b.complete_duration_ms;
		return ms >= 1000 ? `${(ms / 1000).toFixed(1)}s` : `${ms.toFixed(0)}ms`;
	}
	const evalMs = b.duration_ns / 1_000_000;
	return evalMs < 1
		? `${(evalMs * 1000).toFixed(0)}µs`
		: `${evalMs.toFixed(1)}ms`;
}

function hoverStripText(b: EvalBurst): string {
	const durationStr = hoverDurationLabel(b);
	const tokenParts: string[] = [];
	if (b.input_tokens != null)
		tokenParts.push(`↓${formatTokenCount(b.input_tokens)}`);
	if (b.output_tokens != null)
		tokenParts.push(`↑${formatTokenCount(b.output_tokens)}`);
	const preview = b.input_preview
		? ` · "${b.input_preview.length > 45 ? `${b.input_preview.slice(0, 45)}…` : b.input_preview}"`
		: "";
	const tokens = tokenParts.length > 0 ? ` · ${tokenParts.join(" ")}` : "";
	return `${b.decision}  ${b.tool} · ${durationStr}${tokens}${preview}`;
}

function updateHoverStrip(
	strip: HTMLDivElement,
	node: GraphNode | undefined,
	clientX: number,
	clientY: number,
	theme: GraphTheme,
): void {
	if (!node) {
		strip.style.display = "none";
		return;
	}
	const b = node.burst;
	strip.textContent = hoverStripText(b);
	strip.style.borderColor = decisionHue(theme, b.decision);
	const sx = Math.min(clientX + 14, window.innerWidth - 420);
	const sy = Math.max(8, clientY - 36);
	strip.style.left = `${sx}px`;
	strip.style.top = `${sy}px`;
	strip.style.display = "block";
}

function handleCanvasMouseMove(
	refs: CanvasRefs,
	e: React.MouseEvent<HTMLCanvasElement>,
): void {
	const hoveredId = pickNodeId(
		refs.canvasRef.current,
		refs.nodesRef.current,
		e.clientX,
		e.clientY,
	);
	refs.hoverIdRef.current = hoveredId;
	const strip = refs.hoverStripRef.current;
	if (!strip) return;
	if (!hoveredId) {
		strip.style.display = "none";
		return;
	}
	const node = refs.nodesRef.current.find((n) => n.id === hoveredId);
	updateHoverStrip(strip, node, e.clientX, e.clientY, refs.themeRef.current);
}

function IdleOverlay(): React.ReactElement {
	return (
		<div className="absolute inset-0 flex flex-col items-center justify-center pointer-events-none px-4 text-center">
			<Eyebrow className="mb-2">graph · idle</Eyebrow>
			<p className="text-[11px] font-mono text-[var(--color-fg-4)] max-w-[260px]">
				Each dot = one tool call an AI agent made.
				<br />
				Color = the ssg rule decision · line = same agent's sequence.
			</p>
		</div>
	);
}

export function GraphCanvas(props: GraphCanvasProps): React.ReactElement {
	const {
		bursts,
		paused,
		selectedId,
		onSelect,
		compact = false,
		activePanelCount = 1,
		labelDensity = "normal",
		onFrameTime,
	} = props;
	const refs = useCanvasRefs(onFrameTime, labelDensity);
	const [size, setSize] = useState<Size>({ w: 0, h: 0 });

	useMeasuredSize(refs.canvasRef, setSize);
	useReconcile(refs, bursts, size);
	useThemeWatch(refs);
	useDrawLoop(refs, { paused, selectedId, size, compact, activePanelCount });

	return (
		<div className="relative w-full h-full rounded-sm border border-[var(--color-line-1)] overflow-hidden bg-[var(--color-surface-0)]">
			<canvas
				ref={refs.canvasRef}
				className="block w-full h-full cursor-crosshair"
				onMouseMove={(e) => handleCanvasMouseMove(refs, e)}
				onMouseLeave={() => {
					refs.hoverIdRef.current = null;
					if (refs.hoverStripRef.current)
						refs.hoverStripRef.current.style.display = "none";
				}}
				onClick={(e) => {
					onSelect(
						pickNodeId(
							refs.canvasRef.current,
							refs.nodesRef.current,
							e.clientX,
							e.clientY,
						),
						{ x: e.clientX, y: e.clientY },
					);
				}}
			/>
			{bursts.length === 0 && <IdleOverlay />}
			{createPortal(
				<div
					ref={refs.hoverStripRef}
					style={{
						display: "none",
						position: "fixed",
						zIndex: 45,
						fontSize: "11px",
						fontFamily: "var(--ss-font-code)",
						color: "var(--ds-text-primary)",
						minHeight: "var(--ss-row-h)",
						lineHeight: "var(--ss-row-h)",
						padding: "0 10px",
						background: "var(--ds-material-popover)",
						border: "1px solid",
						borderRadius: "var(--ss-radius-sm)",
						pointerEvents: "none",
						whiteSpace: "nowrap",
						maxWidth: "500px",
						overflow: "hidden",
						textOverflow: "ellipsis",
					}}
				/>,
				document.body,
			)}
		</div>
	);
}
