import { useCallback, useEffect, useRef } from "react";
import {
	GRID_COLS,
	GRID_ROW_HEIGHT_PX,
	PANEL_CONSTRAINTS,
	type PanelId,
	type PanelLayout,
} from "./types";

export type GestureMode = "drag" | "resize";

export interface CommitPayload {
	id: PanelId;
	x: number;
	y: number;
	w: number;
	h: number;
}

export interface UseDragResizeOptions {
	gridRef: React.RefObject<HTMLElement | null>;
	getPanel: (id: PanelId) => PanelLayout | undefined;
	onCommit: (payload: CommitPayload) => void;
	enabled: boolean;
}

interface ActiveGesture {
	id: PanelId;
	mode: GestureMode;
	startPointerX: number;
	startPointerY: number;
	startPanel: PanelLayout;
	element: HTMLElement;
	cellWidthPx: number;
	cellHeightPx: number;
	pointerId: number;
	startRectW: number;
	startRectH: number;
}

export interface UseDragResizeReturn {
	onDragPointerDown: (
		e: React.PointerEvent<HTMLElement>,
		id: PanelId,
		element: HTMLElement,
	) => void;
	onResizePointerDown: (
		e: React.PointerEvent<HTMLElement>,
		id: PanelId,
		element: HTMLElement,
	) => void;
	onPanelKeyDown: (e: React.KeyboardEvent<HTMLElement>, id: PanelId) => void;
	isGesturing: () => boolean;
}

function cellMetrics(grid: HTMLElement): {
	cellWidthPx: number;
	cellHeightPx: number;
} {
	const style = getComputedStyle(grid);
	const rect = grid.getBoundingClientRect();
	const gap = parseFloat(style.rowGap || style.gap || "0") || 0;
	const totalGapW = gap * (GRID_COLS - 1);
	const colWidth = (rect.width - totalGapW) / GRID_COLS;
	return {
		cellWidthPx: colWidth + gap,
		cellHeightPx: GRID_ROW_HEIGHT_PX + gap,
	};
}

function releaseGesture(g: ActiveGesture): void {
	g.element.style.transform = "";
	g.element.style.width = "";
	g.element.style.height = "";
	g.element.style.zIndex = "";
	g.element.classList.remove("grid-panel--dragging");
	g.element.classList.remove("grid-panel--resizing");
	try {
		g.element.releasePointerCapture(g.pointerId);
	} catch {
	}
}

function applyPointerMove(g: ActiveGesture, e: PointerEvent): void {
	const dx = e.clientX - g.startPointerX;
	const dy = e.clientY - g.startPointerY;
	if (g.mode === "drag") {
		g.element.style.transform = `translate3d(${dx}px, ${dy}px, 0)`;
		return;
	}
	const constraint = PANEL_CONSTRAINTS[g.startPanel.id];
	const minPxW = constraint.minW * g.cellWidthPx - g.cellWidthPx + 40;
	const minPxH = constraint.minH * g.cellHeightPx - g.cellHeightPx + 40;
	const newWidth = Math.max(minPxW, g.startRectW + dx);
	const newHeight = Math.max(minPxH, g.startRectH + dy);
	g.element.style.width = `${newWidth}px`;
	g.element.style.height = `${newHeight}px`;
}

function snapDrag(g: ActiveGesture, dx: number, dy: number): CommitPayload {
	const deltaCols = Math.round(dx / g.cellWidthPx);
	const deltaRows = Math.round(dy / g.cellHeightPx);
	let nx = g.startPanel.x + deltaCols;
	let ny = g.startPanel.y + deltaRows;
	if (nx < 0) nx = 0;
	if (nx + g.startPanel.w > GRID_COLS) nx = GRID_COLS - g.startPanel.w;
	if (ny < 0) ny = 0;
	return {
		id: g.id,
		x: nx,
		y: ny,
		w: g.startPanel.w,
		h: g.startPanel.h,
	};
}

function snapResize(g: ActiveGesture, dx: number, dy: number): CommitPayload {
	const constraint = PANEL_CONSTRAINTS[g.startPanel.id];
	const deltaCols = Math.round(dx / g.cellWidthPx);
	const deltaRows = Math.round(dy / g.cellHeightPx);
	let nw = g.startPanel.w + deltaCols;
	let nh = g.startPanel.h + deltaRows;
	if (nw < constraint.minW) nw = constraint.minW;
	if (nh < constraint.minH) nh = constraint.minH;
	if (g.startPanel.x + nw > GRID_COLS) nw = GRID_COLS - g.startPanel.x;
	return {
		id: g.id,
		x: g.startPanel.x,
		y: g.startPanel.y,
		w: nw,
		h: nh,
	};
}

function snapToGrid(g: ActiveGesture, dx: number, dy: number): CommitPayload {
	return g.mode === "drag" ? snapDrag(g, dx, dy) : snapResize(g, dx, dy);
}

function isSameRect(a: CommitPayload, b: PanelLayout): boolean {
	return a.x === b.x && a.y === b.y && a.w === b.w && a.h === b.h;
}

interface GestureRefs {
	gestureRef: React.MutableRefObject<ActiveGesture | null>;
	optsRef: React.MutableRefObject<UseDragResizeOptions>;
}

function finishGesture(e: PointerEvent, refs: GestureRefs, abort: () => void): void {
	const g = refs.gestureRef.current;
	if (!g || e.pointerId !== g.pointerId) return;
	const dx = e.clientX - g.startPointerX;
	const dy = e.clientY - g.startPointerY;
	const finalRect = snapToGrid(g, dx, dy);
	abort();
	if (!isSameRect(finalRect, g.startPanel)) refs.optsRef.current.onCommit(finalRect);
}

function onGesturePointerMove(e: PointerEvent, refs: GestureRefs) {
	const g = refs.gestureRef.current;
	if (!g || e.pointerId !== g.pointerId) return;
	applyPointerMove(g, e);
}

function onGesturePointerCancel(e: PointerEvent, refs: GestureRefs, abort: () => void) {
	const g = refs.gestureRef.current;
	if (!g || e.pointerId !== g.pointerId) return;
	abort();
}

function onGestureKeyDown(e: KeyboardEvent, refs: GestureRefs, abort: () => void) {
	if (e.key === "Escape" && refs.gestureRef.current) {
		abort();
	}
}

function onGestureVisibility(refs: GestureRefs, abort: () => void) {
	if (document.visibilityState === "hidden" && refs.gestureRef.current) abort();
}

function useGestureListeners(refs: GestureRefs, abort: () => void) {
	const { gestureRef } = refs;
	useEffect(() => {
		const listeners: Array<[string, EventListener]> = [
			["pointermove", (e) => onGesturePointerMove(e as PointerEvent, refs)],
			["pointerup", (e) => finishGesture(e as PointerEvent, refs, abort)],
			["pointercancel", (e) => onGesturePointerCancel(e as PointerEvent, refs, abort)],
			["keydown", (e) => onGestureKeyDown(e as KeyboardEvent, refs, abort)],
			["visibilitychange", () => onGestureVisibility(refs, abort)],
		];
		for (const [name, fn] of listeners) document.addEventListener(name, fn);

		return () => {
			for (const [name, fn] of listeners) document.removeEventListener(name, fn);
			if (gestureRef.current) abort();
		};
	}, [abort]);
}

function arrowStep(key: string): { dx: number; dy: number } | null {
	switch (key) {
		case "ArrowLeft":
			return { dx: -1, dy: 0 };
		case "ArrowRight":
			return { dx: 1, dy: 0 };
		case "ArrowUp":
			return { dx: 0, dy: -1 };
		case "ArrowDown":
			return { dx: 0, dy: 1 };
		default:
			return null;
	}
}

function keyboardResize(
	id: PanelId,
	p: PanelLayout,
	step: { dx: number; dy: number },
): CommitPayload | null {
	const constraint = PANEL_CONSTRAINTS[id];
	let nw = p.w + step.dx;
	let nh = p.h + step.dy;
	if (nw < constraint.minW) nw = constraint.minW;
	if (nh < constraint.minH) nh = constraint.minH;
	if (p.x + nw > GRID_COLS) nw = GRID_COLS - p.x;
	if (nw === p.w && nh === p.h) return null;
	return { id, x: p.x, y: p.y, w: nw, h: nh };
}

function keyboardMove(
	id: PanelId,
	p: PanelLayout,
	step: { dx: number; dy: number },
): CommitPayload | null {
	let nx = p.x + step.dx;
	let ny = p.y + step.dy;
	if (nx < 0) nx = 0;
	if (nx + p.w > GRID_COLS) nx = GRID_COLS - p.w;
	if (ny < 0) ny = 0;
	if (nx === p.x && ny === p.y) return null;
	return { id, x: nx, y: ny, w: p.w, h: p.h };
}

function handlePanelKey(
	e: React.KeyboardEvent<HTMLElement>,
	id: PanelId,
	opts: UseDragResizeOptions,
): void {
	if (!opts.enabled) return;
	const p = opts.getPanel(id);
	if (!p) return;
	const step = arrowStep(e.key);
	if (!step) return;
	e.preventDefault();
	e.stopPropagation();
	const next = e.shiftKey ? keyboardResize(id, p, step) : keyboardMove(id, p, step);
	if (next) opts.onCommit(next);
}

function beginGesture(
	gestureRef: GestureRefs["gestureRef"],
	e: React.PointerEvent<HTMLElement>,
	id: PanelId,
	element: HTMLElement,
	mode: GestureMode,
	panel: PanelLayout,
	grid: HTMLElement,
): void {
	const { cellWidthPx, cellHeightPx } = cellMetrics(grid);
	const rect = element.getBoundingClientRect();

	gestureRef.current = {
		id,
		mode,
		startPointerX: e.clientX,
		startPointerY: e.clientY,
		startPanel: panel,
		element,
		cellWidthPx,
		cellHeightPx,
		pointerId: e.pointerId,
		startRectW: rect.width,
		startRectH: rect.height,
	};
	element.classList.add(
		mode === "drag" ? "grid-panel--dragging" : "grid-panel--resizing",
	);
	element.style.zIndex = "10";

	try {
		element.setPointerCapture(e.pointerId);
	} catch {
	}
}

export function useDragResize(opts: UseDragResizeOptions): UseDragResizeReturn {
	const gestureRef = useRef<ActiveGesture | null>(null);
	const optsRef = useRef(opts);
	optsRef.current = opts;

	const abort = useCallback(() => {
		const g = gestureRef.current;
		if (!g) return;
		releaseGesture(g);
		gestureRef.current = null;
	}, []);

	useGestureListeners({ gestureRef, optsRef }, abort);

	const startGesture = useCallback(
		(
			e: React.PointerEvent<HTMLElement>,
			id: PanelId,
			element: HTMLElement,
			mode: GestureMode,
		) => {
			if (!optsRef.current.enabled) return;
			if (gestureRef.current) return;
			const panel = optsRef.current.getPanel(id);
			const grid = optsRef.current.gridRef.current;
			if (!panel || !grid) return;

			e.preventDefault();
			e.stopPropagation();

			beginGesture(gestureRef, e, id, element, mode, panel, grid);
		},
		[],
	);

	const onDragPointerDown = useCallback<
		UseDragResizeReturn["onDragPointerDown"]
	>((e, id, element) => startGesture(e, id, element, "drag"), [startGesture]);
	const onResizePointerDown = useCallback<
		UseDragResizeReturn["onResizePointerDown"]
	>((e, id, element) => startGesture(e, id, element, "resize"), [startGesture]);

	const onPanelKeyDown = useCallback<UseDragResizeReturn["onPanelKeyDown"]>(
		(e, id) => handlePanelKey(e, id, optsRef.current),
		[],
	);

	const isGesturing = useCallback(() => gestureRef.current !== null, []);

	return {
		onDragPointerDown,
		onResizePointerDown,
		onPanelKeyDown,
		isGesturing,
	};
}
