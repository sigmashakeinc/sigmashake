import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { EvalBurst } from "../../core/eval-burst";
import {
	aggregateNetworkGraph,
	type NetworkGraphData,
	type NetworkNode,
} from "./network-graph-data";
import {
	decisionHue,
	GRAPH_THEME_FALLBACK,
	type GraphTheme,
	watchGraphTheme,
} from "./graph-theme";
import { burstSelectionId } from "./selection";
import { sessionKeyOf } from "./types";

export interface NetworkGraphProps {
	allBursts: readonly EvalBurst[];
	selectedId: string | null;
	onSelect(id: string | null, anchor?: { x: number; y: number }): void;
}

const SESSION_RADIUS_MIN = 5;
const SESSION_RADIUS_MAX = 15;
const TOOL_RADIUS_MIN = 3;
const TOOL_RADIUS_MAX = 10;
const HIT_PAD_PX = 6;

function radiusForCount(count: number, min: number, max: number): number {
	if (count <= 1) return min;
	const r = min + Math.log2(count) * 2;
	return Math.min(max, Math.max(min, r));
}

function latestBurstIdBySession(
	allBursts: readonly EvalBurst[],
): Map<string, string> {
	const out = new Map<string, string>();
	const lastTs = new Map<string, number>();
	for (const b of allBursts) {
		const key = sessionKeyOf(b);
		const prev = lastTs.get(key) ?? -1;
		if (b.ts_ms >= prev) {
			lastTs.set(key, b.ts_ms);
			out.set(key, burstSelectionId(b));
		}
	}
	return out;
}

type Size = { w: number; h: number };
type Pt = { x: number; y: number };

const MARGIN_PX = 28;

function makeProjector(size: Size): (n: Pt) => Pt {
	const scaleX = Math.max(1, size.w - MARGIN_PX * 2);
	const scaleY = Math.max(1, size.h - MARGIN_PX * 2);
	return (n) => ({
		x: MARGIN_PX + n.x * scaleX,
		y: MARGIN_PX + n.y * scaleY,
	});
}

function drawEdges(
	ctx: CanvasRenderingContext2D,
	data: NetworkGraphData,
	nodesById: ReadonlyMap<string, NetworkNode>,
	px: (n: Pt) => Pt,
	theme: GraphTheme,
): void {
	for (const edge of data.edges) {
		const s = nodesById.get(edge.source);
		const t = nodesById.get(edge.target);
		if (!s || !t) continue;
		const p1 = px(s);
		const p2 = px(t);
		ctx.beginPath();
		ctx.moveTo(p1.x, p1.y);
		ctx.lineTo(p2.x, p2.y);
		ctx.strokeStyle = decisionHue(theme, edge.lastDecision);
		ctx.globalAlpha = 0.22;
		ctx.lineWidth = Math.min(3, 0.6 + Math.log2(1 + edge.count) * 0.4);
		ctx.stroke();
	}
	ctx.globalAlpha = 1;
}

function drawToolNodes(
	ctx: CanvasRenderingContext2D,
	nodes: readonly NetworkNode[],
	px: (n: Pt) => Pt,
	theme: GraphTheme,
): void {
	for (const n of nodes) {
		if (n.kind !== "tool") continue;
		const p = px(n);
		const r = radiusForCount(n.count, TOOL_RADIUS_MIN, TOOL_RADIUS_MAX);
		ctx.beginPath();
		ctx.arc(p.x, p.y, r, 0, Math.PI * 2);
		ctx.fillStyle = theme.line;
		ctx.fill();
		ctx.lineWidth = 1;
		ctx.strokeStyle = decisionHue(theme, n.lastDecision);
		ctx.stroke();
	}
}

function drawSessionNodes(
	ctx: CanvasRenderingContext2D,
	nodes: readonly NetworkNode[],
	px: (n: Pt) => Pt,
	selectedId: string | null,
	latestBurstBySession: ReadonlyMap<string, string>,
	theme: GraphTheme,
): void {
	for (const n of nodes) {
		if (n.kind !== "session") continue;
		const p = px(n);
		const r = radiusForCount(n.count, SESSION_RADIUS_MIN, SESSION_RADIUS_MAX);
		const isSelected =
			selectedId != null && latestBurstBySession.get(n.sessionKey) === selectedId;
		ctx.beginPath();
		ctx.arc(p.x, p.y, r, 0, Math.PI * 2);
		ctx.fillStyle = decisionHue(theme, n.lastDecision);
		ctx.fill();
		if (isSelected) {
			ctx.lineWidth = 2;
			ctx.strokeStyle = theme.fg;
			ctx.stroke();
		}
	}
}

interface PaintInput {
	canvas: HTMLCanvasElement;
	size: Size;
	data: NetworkGraphData;
	nodesById: ReadonlyMap<string, NetworkNode>;
	selectedId: string | null;
	latestBurstBySession: ReadonlyMap<string, string>;
	theme: GraphTheme;
}

function paintNetwork(input: PaintInput): void {
	const {
		canvas,
		size,
		data,
		nodesById,
		selectedId,
		latestBurstBySession,
		theme,
	} = input;
	const ctx = canvas.getContext("2d");
	if (!ctx) return;
	const dpr = Math.min(window.devicePixelRatio || 1, 2);
	canvas.width = Math.round(size.w * dpr);
	canvas.height = Math.round(size.h * dpr);
	ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
	ctx.fillStyle = theme.surface;
	ctx.fillRect(0, 0, size.w, size.h);

	const px = makeProjector(size);
	drawEdges(ctx, data, nodesById, px, theme);
	drawToolNodes(ctx, data.nodes, px, theme);
	drawSessionNodes(ctx, data.nodes, px, selectedId, latestBurstBySession, theme);
}

function pickNode(
	nodes: readonly NetworkNode[],
	size: Size,
	x: number,
	y: number,
): NetworkNode | null {
	const scaleX = Math.max(1, size.w - MARGIN_PX * 2);
	const scaleY = Math.max(1, size.h - MARGIN_PX * 2);
	let best: NetworkNode | null = null;
	let bestD2 = Number.POSITIVE_INFINITY;
	for (const n of nodes) {
		const px = MARGIN_PX + n.x * scaleX;
		const py = MARGIN_PX + n.y * scaleY;
		const r =
			n.kind === "session"
				? radiusForCount(n.count, SESSION_RADIUS_MIN, SESSION_RADIUS_MAX)
				: radiusForCount(n.count, TOOL_RADIUS_MIN, TOOL_RADIUS_MAX);
		const dx = px - x;
		const dy = py - y;
		const d2 = dx * dx + dy * dy;
		const hit = (r + HIT_PAD_PX) * (r + HIT_PAD_PX);
		if (d2 <= hit && d2 < bestD2) {
			bestD2 = d2;
			best = n;
		}
	}
	return best;
}

function useContainerSize(
	containerRef: React.RefObject<HTMLDivElement | null>,
	setSize: (size: Size) => void,
): void {
	useLayoutEffect(() => {
		const el = containerRef.current;
		if (!el) return;
		const rect = el.getBoundingClientRect();
		if (rect.width > 0 && rect.height > 0) {
			setSize({ w: rect.width, h: rect.height });
		}
		const ro = new ResizeObserver((entries) => {
			for (const entry of entries) {
				const { width, height } = entry.contentRect;
				if (width <= 0 || height <= 0) continue;
				setSize({ w: width, h: height });
			}
		});
		ro.observe(el);
		return () => ro.disconnect();
	}, [containerRef, setSize]);
}

type PaintDeps = Omit<PaintInput, "canvas">;

function useNetworkPaint(
	canvasRef: React.RefObject<HTMLCanvasElement | null>,
	deps: PaintDeps,
): void {
	const { size, data, nodesById, selectedId, latestBurstBySession, theme } =
		deps;
	const rafRef = useRef<number | null>(null);
	useEffect(() => {
		const canvas = canvasRef.current;
		if (!canvas || size.w <= 0 || size.h <= 0) return undefined;

		const draw = (): void => {
			rafRef.current = null;
			paintNetwork({
				canvas,
				size,
				data,
				nodesById,
				selectedId,
				latestBurstBySession,
				theme,
			});
		};

		if (rafRef.current != null) cancelAnimationFrame(rafRef.current);
		rafRef.current = requestAnimationFrame(draw);
		return () => {
			if (rafRef.current != null) {
				cancelAnimationFrame(rafRef.current);
				rafRef.current = null;
			}
		};
	}, [data, nodesById, size, selectedId, latestBurstBySession, theme, canvasRef]);
}

function sessionBurstId(
	hit: NetworkNode,
	latestBurstBySession: ReadonlyMap<string, string>,
): string | undefined {
	return hit.kind === "session"
		? latestBurstBySession.get(hit.sessionKey)
		: undefined;
}

function overflowLabels(data: NetworkGraphData): string[] {
	const parts: string[] = [];
	if (data.overflowSessions > 0) {
		parts.push(`+${data.overflowSessions} more sessions`);
	}
	if (data.overflowTools > 0) {
		parts.push(`+${data.overflowTools} more tools`);
	}
	if (data.overflowEdges > 0) {
		parts.push(`+${data.overflowEdges} more edges`);
	}
	return parts;
}

export function NetworkGraph(props: NetworkGraphProps): React.ReactElement {
	const { allBursts, selectedId, onSelect } = props;

	const containerRef = useRef<HTMLDivElement>(null);
	const canvasRef = useRef<HTMLCanvasElement>(null);
	const [size, setSize] = useState({ w: 0, h: 0 });
	const [theme, setTheme] = useState<GraphTheme>(GRAPH_THEME_FALLBACK);

	useContainerSize(containerRef, setSize);
	useEffect(() => watchGraphTheme(setTheme), []);

	const data = useMemo(() => aggregateNetworkGraph(allBursts), [allBursts]);
	const latestBurstBySession = useMemo(
		() => latestBurstIdBySession(allBursts),
		[allBursts],
	);

	const nodesById = useMemo(() => {
		const m = new Map<string, NetworkNode>();
		for (const n of data.nodes) m.set(n.id, n);
		return m;
	}, [data.nodes]);

	useNetworkPaint(canvasRef, {
		size,
		data,
		nodesById,
		selectedId,
		latestBurstBySession,
		theme,
	});

	function pick(clientX: number, clientY: number): NetworkNode | null {
		const canvas = canvasRef.current;
		if (!canvas || size.w <= 0 || size.h <= 0) return null;
		const rect = canvas.getBoundingClientRect();
		return pickNode(data.nodes, size, clientX - rect.left, clientY - rect.top);
	}

	const handleClick = (e: React.MouseEvent<HTMLCanvasElement>): void => {
		const hit = pick(e.clientX, e.clientY);
		if (!hit) {
			onSelect(null);
			return;
		}
		const burstId = sessionBurstId(hit, latestBurstBySession);
		if (burstId) onSelect(burstId, { x: e.clientX, y: e.clientY });
	};

	const overflowParts = overflowLabels(data);

	return (
		<div className="flex-1 flex flex-col min-h-0 gap-1.5">
			<div className="flex items-center justify-between gap-2 text-[10px] font-mono uppercase tracking-wider text-[var(--color-fg-4)]">
				<span>
					network · loaded window · {data.totalSessions} session
					{data.totalSessions === 1 ? "" : "s"} · {data.totalTools} tool
					{data.totalTools === 1 ? "" : "s"}
				</span>
				{overflowParts.length > 0 && (
					<span title="Rendering caps keep the canvas responsive — the overflow is still in the loaded window, just not drawn.">
						{overflowParts.join(" · ")} (loaded window)
					</span>
				)}
			</div>
			<div
				ref={containerRef}
				className="relative flex-1 min-h-0 rounded-sm border border-[var(--color-line-1)] overflow-hidden bg-[var(--color-surface-0)]"
			>
				{data.nodes.length === 0 ? (
					<div className="absolute inset-0 flex items-center justify-center text-[11px] font-mono text-[var(--color-fg-4)] text-center px-4">
						No sessions in the loaded window.
					</div>
				) : (
					<canvas
						ref={canvasRef}
						className="block w-full h-full cursor-pointer"
						onClick={handleClick}
					/>
				)}
			</div>
		</div>
	);
}
