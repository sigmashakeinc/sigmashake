import { type LivingCanvasRefs } from "./living-canvas-state";
import {
	cancelPanInertia,
	MIN_ZOOM,
	minZoomForExtent,
	pushZoomGoal,
	zoomAt,
} from "./living-viewport";
import { resetTrailDirty, TRAIL_SCALE } from "./living-render";
import {
	collectAllNodePoints,
	collectFollowPoints,
	WHEEL_ZOOM_SENSITIVITY,
} from "./living-canvas-shared";
import { isBackgroundSurface, qualityDpr } from "./living-quality";
import { setBackingSize } from "./living-backing-store";
import { useEffect, useLayoutEffect } from "react";

function applyCanvasSize(
	r: LivingCanvasRefs,
	el: HTMLDivElement,
	w: number,
	h: number,
	deferBacking: boolean,
): void {
	const {
		backgroundRef,
		tierRef,
		sizeRef,
		iconTableRef,
		osTableRef,
		reducedSettleAtRef,
		dirtyRef,
	} = r;
	backgroundRef.current = isBackgroundSurface(el);
	const dpr = qualityDpr(
		Math.min(typeof window === "undefined" ? 1 : window.devicePixelRatio || 1, 2),
		tierRef.current,
		backgroundRef.current,
	);
	if (sizeRef.current.dpr !== dpr) {
		iconTableRef.current.length = 0;
		osTableRef.current.length = 0;
	}
	const sameCss = sizeRef.current.w === w && sizeRef.current.h === h;
	sizeRef.current = { w, h, dpr };
	applyBackingSize(r, w, h, dpr, deferBacking && sameCss);
	applyTrailSize(r, w, h);
	reducedSettleAtRef.current = 0;
	dirtyRef.current = true;
}

function applyBackingSize(
	r: LivingCanvasRefs,
	w: number,
	h: number,
	dpr: number,
	deferred: boolean,
): void {
	const { canvasRef, backingPendingRef } = r;
	const canvas = canvasRef.current;
	if (!canvas) return;
	const bw = Math.round(w * dpr);
	const bh = Math.round(h * dpr);
	if (deferred) {
		backingPendingRef.current = canvas.width !== bw || canvas.height !== bh;
	} else {
		backingPendingRef.current = false;
		setBackingSize(canvas, bw, bh);
	}
}

function applyTrailSize(r: LivingCanvasRefs, w: number, h: number): void {
	const { trailRef, trailClearedRef, trailLiveUntilRef, trailDirtyRef } = r;
	let trail = trailRef.current;
	if (!trail && typeof document !== "undefined") {
		trail = document.createElement("canvas");
		trailRef.current = trail;
	}
	if (!trail) return;
	const tw = Math.max(1, Math.round(w * TRAIL_SCALE));
	const th = Math.max(1, Math.round(h * TRAIL_SCALE));
	if (trail.width === tw && trail.height === th) return;
	trail.width = tw;
	trail.height = th;
	trailClearedRef.current = true;
	trailLiveUntilRef.current = 0;
	resetTrailDirty(trailDirtyRef.current);
}

export function useLivingSizing(r: LivingCanvasRefs) {
	const { containerRef, applyDprRef } = r;
	useLayoutEffect(() => {
		const el = containerRef.current;
		if (!el) return undefined;
		let lastW = 0;
		let lastH = 0;
		const apply = (w: number, h: number, deferBacking = false): void => {
			if (w <= 0 || h <= 0) return;
			lastW = w;
			lastH = h;
			applyCanvasSize(r, el, w, h, deferBacking);
		};
		applyDprRef.current = () => {
			if (lastW > 0 && lastH > 0) apply(lastW, lastH, true);
		};
		const rect = el.getBoundingClientRect();
		apply(rect.width, rect.height);
		const ro = new ResizeObserver((entries) => {
			for (const entry of entries) {
				apply(entry.contentRect.width, entry.contentRect.height);
			}
		});
		ro.observe(el);
		return () => {
			applyDprRef.current = null;
			ro.disconnect();
		};
	}, []);
}

function wheelMinZoom(r: LivingCanvasRefs, sceneW: number, sceneH: number): number {
	const { modelRef, physicsRef, modeRef, frameAllRef } = r;
	const model = modelRef.current;
	const physics = physicsRef.current;
	return modeRef.current === "organic" && model && physics
		? minZoomForExtent(
				frameAllRef.current
					? collectAllNodePoints(model.nodes(), physics)
					: collectFollowPoints(model.nodes(), physics),
				sceneW,
				sceneH,
			)
		: MIN_ZOOM;
}

export function useLivingWheelZoom(r: LivingCanvasRefs) {
	const {
		canvasRef,
		sizeRef,
		reducedRef,
		viewportRef,
		zoomGoalRef,
		viewportTargetRef,
		attractMovingRef,
		panInertiaRef,
		lastUserInputAtRef,
		lastActivityMsRef,
		lastCanvasInputMsRef,
	} = r;
	useEffect(() => {
		const canvas = canvasRef.current;
		if (!canvas) return undefined;
		const onWheel = (e: WheelEvent): void => {
			e.preventDefault();
			const rect = canvas.getBoundingClientRect();
			const sx = e.clientX - rect.left;
			const sy = e.clientY - rect.top;
			const factor = Math.exp(-e.deltaY * WHEEL_ZOOM_SENSITIVITY);
			const { w: sceneW, h: sceneH } = sizeRef.current;
			const minZoom = wheelMinZoom(r, sceneW, sceneH);
			if (reducedRef.current) {
				viewportRef.current = zoomAt(viewportRef.current, sx, sy, factor, minZoom);
			} else {
				pushZoomGoal(zoomGoalRef.current, viewportRef.current.scale, sx, sy, factor, minZoom);
			}
			viewportTargetRef.current = null;
			attractMovingRef.current = false;
			cancelPanInertia(panInertiaRef.current, performance.now());
			lastUserInputAtRef.current = performance.now();
			lastActivityMsRef.current = lastUserInputAtRef.current;
			lastCanvasInputMsRef.current = lastUserInputAtRef.current;
		};
		canvas.addEventListener("wheel", onWheel, { passive: false });
		return () => canvas.removeEventListener("wheel", onWheel);
	}, []);
}
