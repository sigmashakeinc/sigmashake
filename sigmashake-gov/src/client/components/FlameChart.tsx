import { useCallback, useEffect, useRef, useState } from "react";

export interface ProfileCallFrame {
	functionName: string;
	scriptId: string;
	url: string;
	lineNumber: number;
	columnNumber: number;
}

export interface ProfileNode {
	id: number;
	callFrame: ProfileCallFrame;
	hitCount: number;
	children?: number[];
	deoptReason?: string;
}

export interface CdpProfile {
	nodes: ProfileNode[];
	startTime: number;
	endTime: number;
	samples?: number[];
	timeDeltas?: number[];
}

interface Rect {
	x: number;
	width: number;
	depth: number;
	node: ProfileNode;
	subtreeHits: number;
}

const ROW_HEIGHT = 18;
const MIN_FRACTION = 0.0005;

type FrameKind = "gc" | "none" | "runtime" | "user" | "other";

function frameKind(url: string, fn: string): FrameKind {
	if (fn === "(garbage collector)" || fn === "(idle)") return "gc";
	if (!url) return "none";
	if (url.startsWith("node:") || url.startsWith("bun:")) return "runtime";
	if (
		url.startsWith("file:") ||
		url.startsWith("/") ||
		url.includes(".ts") ||
		url.includes(".js")
	)
		return "user";
	return "other";
}

const mix = (token: string) =>
	`color-mix(in srgb, var(${token}) 28%, var(--ds-bg-canvas))`;

const FRAME_BG: Record<FrameKind, string> = {
	gc: mix("--ds-decision-block"),
	none: mix("--ds-text-muted"),
	runtime: mix("--ds-decision-force"),
	user: mix("--ds-decision-ask"),
	other: mix("--ds-text-muted"),
};

const FRAME_FG: Record<FrameKind, string> = {
	gc: "var(--ds-text-primary)",
	none: "var(--ds-text-muted)",
	runtime: "var(--ds-decision-force)",
	user: "var(--ds-decision-ask)",
	other: "var(--ds-text-muted)",
};

function nodeBg(url: string, fn: string): string {
	return FRAME_BG[frameKind(url, fn)];
}

function nodeFg(url: string, fn: string): string {
	return FRAME_FG[frameKind(url, fn)];
}

function computeHits(
	id: number,
	nodeMap: Map<number, ProfileNode>,
	subtreeHitsMap: Map<number, number>,
): number {
	const node = nodeMap.get(id);
	if (!node) return 0;
	let total = node.hitCount ?? 0;
	for (const c of node.children ?? [])
		total += computeHits(c, nodeMap, subtreeHitsMap);
	subtreeHitsMap.set(id, total);
	return total;
}

function collectRects(
	id: number,
	depth: number,
	xOffset: number,
	startTotal: number,
	nodeMap: Map<number, ProfileNode>,
	subtreeHitsMap: Map<number, number>,
	rects: Rect[],
): void {
	const node = nodeMap.get(id);
	if (!node) return;
	const hits = subtreeHitsMap.get(id) ?? 0;
	const fraction = hits / startTotal;
	if (fraction < MIN_FRACTION) return;

	rects.push({ x: xOffset, width: fraction, depth, node, subtreeHits: hits });

	let childX = xOffset;
	for (const childId of node.children ?? []) {
		const childHits = subtreeHitsMap.get(childId) ?? 0;
		const childFraction = childHits / startTotal;
		collectRects(
			childId,
			depth + 1,
			childX,
			startTotal,
			nodeMap,
			subtreeHitsMap,
			rects,
		);
		childX += childFraction;
	}
}

function buildRects(profile: CdpProfile, zoomId: number | null): Rect[] {
	const nodeMap = new Map<number, ProfileNode>();
	for (const n of profile.nodes) nodeMap.set(n.id, n);

	const subtreeHitsMap = new Map<number, number>();

	const root = profile.nodes[0];
	if (!root) return [];
	computeHits(root.id, nodeMap, subtreeHitsMap);

	const startId = zoomId ?? root.id;
	const startTotal = subtreeHitsMap.get(startId) ?? 0;
	if (startTotal === 0) return [];

	const rects: Rect[] = [];
	collectRects(startId, 0, 0, startTotal, nodeMap, subtreeHitsMap, rects);
	return rects;
}

function fmtUs(us: number): string {
	if (us < 1000) return `${us}µs`;
	if (us < 1_000_000) return `${(us / 1000).toFixed(1)}ms`;
	return `${(us / 1_000_000).toFixed(2)}s`;
}

interface TooltipState {
	clientX: number;
	clientY: number;
	rect: Rect;
	totalDuration: number;
}

interface FlameRectProps {
	rect: Rect;
	index: number;
	width: number;
	isZoomed: boolean;
	totalDuration: number;
	onClick: (rect: Rect) => void;
	onMove: (t: TooltipState) => void;
}

function FlameRect({
	rect,
	index: i,
	width,
	isZoomed,
	totalDuration,
	onClick,
	onMove,
}: FlameRectProps) {
	const px = rect.x * width;
	const pw = Math.max(rect.width * width, 1);
	const py = rect.depth * ROW_HEIGHT + 1;
	const fn = rect.node.callFrame.functionName || "(anonymous)";
	const url = rect.node.callFrame.url;

	return (
		<g>
			<rect
				x={px}
				y={py}
				width={pw}
				height={ROW_HEIGHT - 1}
				fill={isZoomed ? "color-mix(in srgb, var(--ds-decision-ask) 55%, var(--ds-bg-canvas))" : nodeBg(url, fn)}
				stroke="var(--ds-bg-canvas)"
				strokeWidth={0.5}
				style={{ cursor: "pointer" }}
				onClick={() => onClick(rect)}
				onMouseMove={(e) =>
					onMove({
						clientX: e.clientX,
						clientY: e.clientY,
						rect,
						totalDuration,
					})
				}
			/>
			{pw > 24 && (
				<text
					x={px + 2}
					y={py + ROW_HEIGHT - 5}
					fontSize={9}
					fill={nodeFg(url, fn)}
					style={{ pointerEvents: "none", userSelect: "none" }}
					clipPath={`url(#fc-clip-${i})`}
				>
					{fn}
				</text>
			)}
			{pw > 24 && (
				<clipPath id={`fc-clip-${i}`}>
					<rect x={px} y={py} width={pw} height={ROW_HEIGHT} />
				</clipPath>
			)}
		</g>
	);
}

function FlameTooltip({
	tooltip,
	totalDuration,
}: {
	tooltip: TooltipState;
	totalDuration: number;
}) {
	return (
		<div
			className="fixed z-50 bg-[var(--ds-bg-surface)] border border-[var(--ds-border-subtle)] rounded-[var(--ss-radius-md)] p-2.5 text-xs shadow-[var(--ds-shadow-mid)] pointer-events-none"
			style={{
				left: tooltip.clientX + 14,
				top: tooltip.clientY - 8,
				maxWidth: 320,
			}}
		>
			<div className="font-mono text-[var(--ds-decision-ask)] truncate font-medium">
				{tooltip.rect.node.callFrame.functionName || "(anonymous)"}
			</div>
			{tooltip.rect.node.callFrame.url && (
				<div className="text-[var(--ds-text-muted)] truncate mt-0.5 text-[10px]">
					{tooltip.rect.node.callFrame.url}:
					{tooltip.rect.node.callFrame.lineNumber}
				</div>
			)}
			<div className="mt-1.5 space-y-0.5 text-[var(--ds-text-secondary)]">
				<div>
					Samples:{" "}
					<span className="text-[var(--ds-text-primary)] tabular-nums">
						{tooltip.rect.subtreeHits}
					</span>
				</div>
				<div>
					Time share:{" "}
					<span className="text-[var(--ds-text-primary)] tabular-nums">
						{(tooltip.rect.width * 100).toFixed(1)}%
					</span>
				</div>
				{totalDuration > 0 && (
					<div>
						Est. duration:{" "}
						<span className="text-[var(--ds-text-primary)] tabular-nums">
							{fmtUs(Math.round(tooltip.rect.width * totalDuration))}
						</span>
					</div>
				)}
			</div>
			{tooltip.rect.node.deoptReason && (
				<div className="text-[var(--ds-text-primary)] border-l-2 border-l-[var(--ds-decision-block)] pl-2 mt-1.5 text-[10px]">
					⚠ {tooltip.rect.node.deoptReason}
				</div>
			)}
			<div className="text-[var(--ds-text-muted)] mt-1.5 text-[10px]">
				Click to zoom · click again to reset
			</div>
		</div>
	);
}

function useElementWidth(containerRef: React.RefObject<HTMLDivElement | null>) {
	const [width, setWidth] = useState(800);

	useEffect(() => {
		const el = containerRef.current;
		if (!el) return;
		const observer = new ResizeObserver((entries) => {
			const w = entries[0]?.contentRect.width;
			if (w) setWidth(w);
		});
		observer.observe(el);
		setWidth(el.clientWidth || 800);
		return () => observer.disconnect();
	}, []);

	return width;
}

export function FlameChart({ profile }: { profile: CdpProfile }) {
	const containerRef = useRef<HTMLDivElement>(null);
	const width = useElementWidth(containerRef);
	const [zoomId, setZoomId] = useState<number | null>(null);
	const [tooltip, setTooltip] = useState<TooltipState | null>(null);

	const rects = buildRects(profile, zoomId);
	const maxDepth = rects.reduce((m, r) => Math.max(m, r.depth), 0);
	const svgHeight = (maxDepth + 1) * ROW_HEIGHT + 4;
	const totalDuration = profile.endTime - profile.startTime;

	const handleRectClick = useCallback((rect: Rect) => {
		setZoomId((prev) => (prev === rect.node.id ? null : rect.node.id));
		setTooltip(null);
	}, []);

	if (rects.length === 0) {
		return (
			<p className="text-xs text-[var(--ds-text-muted)] py-2">
				No samples — profile may be empty.
			</p>
		);
	}

	return (
		<div className="relative select-none">
			{zoomId !== null && (
				<button
					onClick={() => setZoomId(null)}
					className="mb-2 text-xs text-[var(--ds-decision-ask)] hover:underline"
					title="Reset zoom — return to the full flame chart view"
				>
					← Reset zoom
				</button>
			)}
			<div ref={containerRef} className="overflow-x-hidden">
				<svg
					width={width}
					height={svgHeight}
					onMouseLeave={() => setTooltip(null)}
				>
					{rects.map((rect, i) => (
						<FlameRect
							key={i}
							rect={rect}
							index={i}
							width={width}
							isZoomed={zoomId === rect.node.id}
							totalDuration={totalDuration}
							onClick={handleRectClick}
							onMove={setTooltip}
						/>
					))}
				</svg>
			</div>

			{tooltip && <FlameTooltip tooltip={tooltip} totalDuration={totalDuration} />}
		</div>
	);
}
