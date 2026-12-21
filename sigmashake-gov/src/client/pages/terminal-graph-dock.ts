export type GraphDock = "left" | "right" | "top" | "bottom";

export const GRAPH_DOCKS: readonly GraphDock[] = ["left", "right", "top", "bottom"];

export const TERMINAL_GRAPH_DOCK_KEY = "ssg.terminal.graphDock.v1";

export interface GraphDockStorage {
	getItem(key: string): string | null;
	setItem?(key: string, value: string): void;
	removeItem?(key: string): void;
}

export interface GraphDockRect {
	left: number;
	top: number;
	right: number;
	bottom: number;
	width: number;
	height: number;
}

export function parseGraphDock(raw: string | null | undefined): GraphDock {
	if (raw === "left" || raw === "right" || raw === "top" || raw === "bottom") {
		return raw;
	}
	return "right";
}

export function loadGraphDock(storage: GraphDockStorage | null): GraphDock {
	if (storage === null) return "right";
	try {
		return parseGraphDock(storage.getItem(TERMINAL_GRAPH_DOCK_KEY));
	} catch {
		return "right";
	}
}

export function saveGraphDock(
	storage: GraphDockStorage | null,
	dock: GraphDock,
): void {
	if (storage === null || typeof storage.setItem !== "function") return;
	try {
		storage.setItem(TERMINAL_GRAPH_DOCK_KEY, dock);
	} catch {
	}
}

export function graphDockAxis(dock: GraphDock): "x" | "y" {
	return dock === "top" || dock === "bottom" ? "y" : "x";
}

export function graphDockSpan(
	dock: GraphDock,
	rect: {width: number; height: number},
): number {
	return graphDockAxis(dock) === "y" ? rect.height : rect.width;
}

export function graphMainFlexDirection(
	dock: GraphDock,
): "row" | "row-reverse" | "column" | "column-reverse" {
	if (dock === "left") return "row-reverse";
	if (dock === "top") return "column-reverse";
	if (dock === "bottom") return "column";
	return "row";
}

const DOCK_LINE = "1px solid var(--color-line-1)";

export function graphPanelDockStyle(
	dock: GraphDock,
	sizePx: number | null,
): Record<string, string> | undefined {
	const chrome: Record<string, string> =
		dock === "left"
			? {borderLeft: "none", borderRight: DOCK_LINE}
			: dock === "bottom"
				? {
						borderLeft: "none",
						borderTop: DOCK_LINE,
						width: "100%",
						maxWidth: "none",
						minWidth: "0",
					}
				: dock === "top"
					? {
							borderLeft: "none",
							borderBottom: DOCK_LINE,
							width: "100%",
							maxWidth: "none",
							minWidth: "0",
						}
					: {};
	if (sizePx === null) {
		return Object.keys(chrome).length === 0 ? undefined : chrome;
	}
	const px = `${Math.round(sizePx)}px`;
	if (graphDockAxis(dock) === "y") {
		return {
			...chrome,
			flex: `0 0 ${px}`,
			height: px,
			maxHeight: px,
			minHeight: px,
			width: "100%",
			maxWidth: "none",
			minWidth: "0",
		};
	}
	return {
		...chrome,
		flex: `0 0 ${px}`,
		width: px,
		maxWidth: px,
		minWidth: px,
	};
}

export function graphSplitterStyle(dock: GraphDock): Record<string, string> {
	if (dock === "left") {
		return {
			left: "auto",
			right: "0",
			top: "0",
			bottom: "0",
			width: "6px",
			height: "auto",
			cursor: "col-resize",
		};
	}
	if (dock === "bottom") {
		return {
			left: "0",
			right: "0",
			top: "0",
			bottom: "auto",
			width: "auto",
			height: "6px",
			cursor: "row-resize",
		};
	}
	if (dock === "top") {
		return {
			left: "0",
			right: "0",
			top: "auto",
			bottom: "0",
			width: "auto",
			height: "6px",
			cursor: "row-resize",
		};
	}
	return {cursor: "col-resize"};
}

export function graphSplitterOrientation(
	dock: GraphDock,
): "horizontal" | "vertical" {
	return graphDockAxis(dock) === "y" ? "horizontal" : "vertical";
}

export function graphPanelSizeFromPointer(
	dock: GraphDock,
	rect: GraphDockRect,
	clientX: number,
	clientY: number,
	grabOffsetPx = 0,
): number {
	let size: number;
	if (dock === "left") size = clientX - rect.left;
	else if (dock === "bottom") size = rect.bottom - clientY;
	else if (dock === "top") size = clientY - rect.top;
	else size = rect.right - clientX;
	return size - grabOffsetPx;
}

export function graphSplitterGrabOffset(
	dock: GraphDock,
	rect: GraphDockRect,
	panelSpanPx: number,
	clientX: number,
	clientY: number,
): number {
	return graphPanelSizeFromPointer(dock, rect, clientX, clientY) - panelSpanPx;
}

const NUDGE_AXIS = {
	x: { first: "ArrowLeft", second: "ArrowRight", growsOn: "right" },
	y: { first: "ArrowUp", second: "ArrowDown", growsOn: "bottom" },
} as const;

export function graphPanelNudgeDirection(
	dock: GraphDock,
	key: string,
): -1 | 1 | null {
	const axis = NUDGE_AXIS[graphDockAxis(dock)];
	if (key !== axis.first && key !== axis.second) return null;
	const firstSign: 1 | -1 = dock === axis.growsOn ? 1 : -1;
	if (key === axis.first) return firstSign;
	return firstSign === 1 ? -1 : 1;
}

export function graphDockFromArrow(key: string): GraphDock | null {
	if (key === "ArrowLeft") return "left";
	if (key === "ArrowRight") return "right";
	if (key === "ArrowUp") return "top";
	if (key === "ArrowDown") return "bottom";
	return null;
}

export const GRAPH_DOCK_DROP_BAND = 0.28;

export function dockFromDropPoint(
	rect: GraphDockRect,
	x: number,
	y: number,
): GraphDock | null {
	if (!isInsideUsableRect(rect, x, y)) return null;
	const xBand = rect.width * GRAPH_DOCK_DROP_BAND;
	const yBand = rect.height * GRAPH_DOCK_DROP_BAND;
	const edges: [GraphDock, number, number][] = [
		["left", x - rect.left, xBand],
		["right", rect.right - x, xBand],
		["top", y - rect.top, yBand],
		["bottom", rect.bottom - y, yBand],
	];
	let nearest = Number.POSITIVE_INFINITY;
	let dock: GraphDock | null = null;
	for (const [edge, dist, band] of edges) {
		if (dist <= band && dist < nearest) {
			nearest = dist;
			dock = edge;
		}
	}
	return dock;
}

function isInsideUsableRect(rect: GraphDockRect, x: number, y: number): boolean {
	if (rect.width <= 0 || rect.height <= 0) return false;
	return x >= rect.left && x <= rect.right && y >= rect.top && y <= rect.bottom;
}

export function graphDockLabel(dock: GraphDock): string {
	if (dock === "left") return "Left side";
	if (dock === "right") return "Right side";
	if (dock === "top") return "Top pane";
	return "Bottom pane";
}

export function dropZoneStyle(
	dock: GraphDock,
	active: boolean,
): Record<string, string> {
	const zone: Record<string, string> = {
		position: "absolute",
		display: "flex",
		alignItems: "center",
		justifyContent: "center",
		boxSizing: "border-box",
		borderRadius: "var(--radius-1)",
		fontSize: "var(--text-xs)",
		fontWeight: "650",
		color: "var(--color-fg-0)",
		border: active
			? "2px solid var(--ds-link)"
			: "1px dashed color-mix(in srgb, var(--color-fg-0) 45%, transparent)",
		background: active
			? "color-mix(in srgb, var(--ds-link) 28%, transparent)"
			: "color-mix(in srgb, var(--color-surface-0) 55%, transparent)",
	};
	if (dock === "left") {
		zone.top = "var(--space-2)";
		zone.left = "var(--space-2)";
		zone.width = "calc(28% - 8px)";
		zone.height = "calc(100% - 16px)";
	} else if (dock === "right") {
		zone.top = "var(--space-2)";
		zone.right = "var(--space-2)";
		zone.width = "calc(28% - 8px)";
		zone.height = "calc(100% - 16px)";
	} else if (dock === "top") {
		zone.top = "var(--space-2)";
		zone.left = "var(--space-2)";
		zone.width = "calc(100% - 16px)";
		zone.height = "calc(28% - 8px)";
	} else {
		zone.bottom = "var(--space-2)";
		zone.left = "var(--space-2)";
		zone.width = "calc(100% - 16px)";
		zone.height = "calc(28% - 8px)";
	}
	return zone;
}
