import { DRAG_CLICK_THRESHOLD_PX, nextFollowAgentOnClick } from "./living-canvas-shared";
import {
	cancelPanInertia,
	centerOnPoint,
	FOCUS_MIN_SCALE,
	panBy,
	releasePanInertia,
	resetViewport,
	sampleDragVelocity,
	screenToWorld,
	worldToScreen,
} from "./living-viewport";
import { type LivingCanvasCtx } from "./living-canvas-kit";
import { type LivingNode } from "./living-graph-model";
import { findBurstByKey } from "./useLivingFeed";
import { useCallback } from "react";

function updateTooltip(lc: LivingCanvasCtx, node: LivingNode | null): void {
	const { engineRef, tooltipRef, viewportRef } = lc;
	const el = tooltipRef.current;
	if (!el) return;
	if (!node) {
		el.style.opacity = "0";
		el.style.transform = "translate3d(-9999px, -9999px, 0)";
		return;
	}
	const p = engineRef.current?.get(node.id);
	if (!p) return;
	el.textContent = `${node.kind} · ${node.label}${
		node.lastDecision ? ` · ${node.lastDecision}` : ""
	}`;
	const screen = worldToScreen(viewportRef.current, p.x, p.y);
	el.style.opacity = "1";
	el.style.transform = `translate3d(${Math.round(
		screen.x + 12,
	)}px, ${Math.round(screen.y - 10)}px, 0)`;
}

function cancelAttract(lc: LivingCanvasCtx): void {
	const { attractMovingRef, lastCanvasInputMsRef, viewportTargetRef } = lc;
	lastCanvasInputMsRef.current = performance.now();
	if (attractMovingRef.current) {
		viewportTargetRef.current = null;
		attractMovingRef.current = false;
	}
}

function pointerDown(lc: LivingCanvasCtx, e: React.PointerEvent<HTMLCanvasElement>): void {
	const { canvasRef, dragStateRef, lastActivityMsRef, panInertiaRef, zoomGoalRef } = lc;
	if (e.pointerType === "mouse" && e.button !== 0) return;
	const canvas = canvasRef.current;
	if (!canvas) return;
	lastActivityMsRef.current = performance.now();
	cancelAttract(lc);
	cancelPanInertia(panInertiaRef.current, lastActivityMsRef.current);
	zoomGoalRef.current.active = false;
	canvas.setPointerCapture(e.pointerId);
	dragStateRef.current = {
		x: e.clientX,
		y: e.clientY,
		moved: false,
		pointerId: e.pointerId,
	};
}

function dragPan(
	lc: LivingCanvasCtx,
	canvas: HTMLCanvasElement,
	e: React.PointerEvent<HTMLCanvasElement>,
): boolean {
	const {
		dragStateRef,
		hoverIdRef,
		lastActivityMsRef,
		lastUserInputAtRef,
		panInertiaRef,
		viewportRef,
		viewportTargetRef,
	} = lc;
	const drag = dragStateRef.current;
	if (!drag || drag.pointerId !== e.pointerId) return false;
	const totalDx = e.clientX - drag.x;
	const totalDy = e.clientY - drag.y;
	if (!drag.moved && Math.hypot(totalDx, totalDy) < DRAG_CLICK_THRESHOLD_PX) {
		return false;
	}
	drag.moved = true;
	viewportRef.current = panBy(viewportRef.current, e.movementX, e.movementY);
	viewportTargetRef.current = null;
	sampleDragVelocity(panInertiaRef.current, e.movementX, e.movementY, lastActivityMsRef.current);
	lastUserInputAtRef.current = performance.now();
	canvas.style.cursor = "grabbing";
	if (hoverIdRef.current !== null) {
		hoverIdRef.current = null;
		updateTooltip(lc, null);
	}
	return true;
}

function pointerMove(lc: LivingCanvasCtx, e: React.PointerEvent<HTMLCanvasElement>): void {
	const { canvasRef, hitTest, hoverIdRef, lastActivityMsRef, viewportRef } = lc;
	const canvas = canvasRef.current;
	if (!canvas) return;
	lastActivityMsRef.current = performance.now();
	cancelAttract(lc);
	if (dragPan(lc, canvas, e)) return;
	const rect = canvas.getBoundingClientRect();
	const world = screenToWorld(viewportRef.current, e.clientX - rect.left, e.clientY - rect.top);
	const hit = hitTest(world.x, world.y);
	const nextId = hit ? hit.id : null;
	if (nextId !== hoverIdRef.current) {
		hoverIdRef.current = nextId;
		canvas.style.cursor = nextId ? "pointer" : "default";
	}
	updateTooltip(lc, hit);
}

function pointerUp(lc: LivingCanvasCtx, e: React.PointerEvent<HTMLCanvasElement>): void {
	const {
		canvasRef,
		dragStateRef,
		hoverIdRef,
		justPannedRef,
		lastActivityMsRef,
		panInertiaRef,
		reducedRef,
	} = lc;
	const canvas = canvasRef.current;
	const drag = dragStateRef.current;
	if (canvas && drag && drag.pointerId === e.pointerId) {
		if (canvas.hasPointerCapture(e.pointerId)) {
			canvas.releasePointerCapture(e.pointerId);
		}
		justPannedRef.current = drag.moved;
		if (drag.moved && !reducedRef.current) {
			const t = performance.now();
			if (releasePanInertia(panInertiaRef.current, t)) {
				lastActivityMsRef.current = t;
			}
		}
	}
	dragStateRef.current = null;
	if (canvas) canvas.style.cursor = hoverIdRef.current ? "pointer" : "default";
}

function pointerLeave(lc: LivingCanvasCtx): void {
	const { dragStateRef, hoverIdRef, lastActivityMsRef } = lc;
	if (dragStateRef.current) return;
	hoverIdRef.current = null;
	lastActivityMsRef.current = performance.now();
	updateTooltip(lc, null);
}

function doubleClick(lc: LivingCanvasCtx, e: React.MouseEvent<HTMLCanvasElement>): void {
	const {
		attractMovingRef,
		burstsRef,
		canvasRef,
		engineRef,
		hitTest,
		lastActivityMsRef,
		lastUserInputAtRef,
		onSelectRef,
		panInertiaRef,
		sizeRef,
		viewportRef,
		viewportTargetRef,
		zoomGoalRef,
	} = lc;
	const canvas = canvasRef.current;
	if (!canvas) return;
	const rect = canvas.getBoundingClientRect();
	const world = screenToWorld(viewportRef.current, e.clientX - rect.left, e.clientY - rect.top);
	const hit = hitTest(world.x, world.y);
	if (!hit) return;
	const p = engineRef.current?.get(hit.id);
	if (!p) return;
	const { w, h } = sizeRef.current;
	viewportTargetRef.current = centerOnPoint(
		p.x,
		p.y,
		w,
		h,
		Math.max(viewportRef.current.scale, FOCUS_MIN_SCALE),
	);
	attractMovingRef.current = false;
	cancelPanInertia(panInertiaRef.current, performance.now());
	zoomGoalRef.current.active = false;
	lastUserInputAtRef.current = performance.now();
	lastActivityMsRef.current = lastUserInputAtRef.current;
	const anchor = { x: rect.left + w / 2, y: rect.top + h / 2 };
	onSelectRef.current(hit, findBurstByKey(burstsRef.current, hit.lastBurstKey), anchor);
}

function click(
	lc: LivingCanvasCtx,
	e: React.MouseEvent<HTMLCanvasElement>,
	enterFollowAgent: (node: LivingNode) => void,
): void {
	const {
		burstsRef,
		canvasRef,
		exitFollowAgent,
		followedAgentIdRef,
		hitTest,
		justPannedRef,
		onSelectRef,
		viewportRef,
	} = lc;
	if (justPannedRef.current) {
		justPannedRef.current = false;
		return;
	}
	const canvas = canvasRef.current;
	if (!canvas) return;
	const rect = canvas.getBoundingClientRect();
	const world = screenToWorld(viewportRef.current, e.clientX - rect.left, e.clientY - rect.top);
	const hit = hitTest(world.x, world.y);
	if (nextFollowAgentOnClick(followedAgentIdRef.current, hit) !== followedAgentIdRef.current) {
		if (hit && hit.kind === "agent") enterFollowAgent(hit);
		else exitFollowAgent();
	}
	if (!hit) {
		onSelectRef.current(null, null);
		return;
	}
	const burst = findBurstByKey(burstsRef.current, hit.lastBurstKey);
	onSelectRef.current(hit, burst, { x: e.clientX, y: e.clientY });
}

function keyDown(lc: LivingCanvasCtx, e: React.KeyboardEvent<HTMLCanvasElement>): void {
	const { exitFollowAgent, hoverIdRef, onSelectRef } = lc;
	cancelAttract(lc);
	if (e.key === "Escape") {
		hoverIdRef.current = null;
		updateTooltip(lc, null);
		exitFollowAgent();
		onSelectRef.current(null, null);
	}
}

function resetView(lc: LivingCanvasCtx): void {
	const {
		attractMovingRef,
		lastCanvasInputMsRef,
		lastUserInputAtRef,
		panInertiaRef,
		viewportTargetRef,
		zoomGoalRef,
	} = lc;
	viewportTargetRef.current = resetViewport();
	lastUserInputAtRef.current = performance.now();
	lastCanvasInputMsRef.current = lastUserInputAtRef.current;
	attractMovingRef.current = false;
	cancelPanInertia(panInertiaRef.current, lastUserInputAtRef.current);
	zoomGoalRef.current.active = false;
}

function focusNodeById(lc: LivingCanvasCtx, id: string | null): void {
	const {
		attractMovingRef,
		burstsRef,
		canvasRef,
		engineRef,
		lastActivityMsRef,
		lastUserInputAtRef,
		modelRef,
		onSelectRef,
		panInertiaRef,
		sizeRef,
		viewportRef,
		viewportTargetRef,
		zoomGoalRef,
	} = lc;
	if (id === null) {
		onSelectRef.current(null, null);
		return;
	}
	const node = modelRef.current?.nodeById(id);
	if (!node) return;
	const canvas = canvasRef.current;
	const rect = canvas ? canvas.getBoundingClientRect() : null;
	const p = engineRef.current?.get(id);
	const { w, h } = sizeRef.current;
	if (p) {
		viewportTargetRef.current = centerOnPoint(
			p.x,
			p.y,
			w,
			h,
			Math.max(viewportRef.current.scale, FOCUS_MIN_SCALE),
		);
		attractMovingRef.current = false;
		cancelPanInertia(panInertiaRef.current, performance.now());
		zoomGoalRef.current.active = false;
	}
	lastUserInputAtRef.current = performance.now();
	lastActivityMsRef.current = lastUserInputAtRef.current;
	const anchor = rect ? { x: rect.left + w / 2, y: rect.top + h / 2 } : undefined;
	onSelectRef.current(node, findBurstByKey(burstsRef.current, node.lastBurstKey), anchor);
}

export function useLivingPointer(
	lc: LivingCanvasCtx,
	enterFollowAgent: (node: LivingNode) => void,
) {
	const handlePointerDown = useCallback(
		(e: React.PointerEvent<HTMLCanvasElement>): void => pointerDown(lc, e),
		[lc],
	);
	const handlePointerMove = useCallback(
		(e: React.PointerEvent<HTMLCanvasElement>): void => pointerMove(lc, e),
		[lc],
	);
	const handlePointerUp = useCallback(
		(e: React.PointerEvent<HTMLCanvasElement>): void => pointerUp(lc, e),
		[lc],
	);
	const handlePointerLeave = useCallback((): void => pointerLeave(lc), [lc]);
	const handleDoubleClick = useCallback(
		(e: React.MouseEvent<HTMLCanvasElement>): void => doubleClick(lc, e),
		[lc],
	);
	const handleClick = useCallback(
		(e: React.MouseEvent<HTMLCanvasElement>): void => click(lc, e, enterFollowAgent),
		[lc, enterFollowAgent],
	);
	const handleKeyDown = useCallback(
		(e: React.KeyboardEvent<HTMLCanvasElement>): void => keyDown(lc, e),
		[lc],
	);
	const handleResetView = useCallback((): void => resetView(lc), [lc]);
	const handleFocusNode = useCallback((id: string | null): void => focusNodeById(lc, id), [lc]);
	return {
		handlePointerDown,
		handlePointerMove,
		handlePointerUp,
		handlePointerLeave,
		handleDoubleClick,
		handleClick,
		handleKeyDown,
		handleResetView,
		handleFocusNode,
	};
}
