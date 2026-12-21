import { type LivingCanvasCtx } from "./living-canvas-kit";
import { qualityFlags, type QualityTier } from "./living-quality";
import {
	createFrameGate,
	livingFrameShouldPause,
	livingSurfaceFocused,
	resetTrailDirty,
} from "./living-render";
import { registerRAF } from "../raf-coordinator";
import { stepLivingFrame } from "./living-canvas-step";
import { useCallback, useEffect } from "react";

function applyQualityTier(lc: LivingCanvasCtx, next: QualityTier): void {
	const {
		applyDprRef,
		containerRef,
		dirtyRef,
		tierRef,
		trailClearedRef,
		trailDirtyRef,
		trailLiveUntilRef,
		trailRef,
	} = lc;
	const prevTier = tierRef.current;
	if (next === prevTier) return;
	tierRef.current = next;
	containerRef.current?.setAttribute("data-living-quality", String(next));
	if (!qualityFlags(next).trails) {
		const trail = trailRef.current;
		const tctx = trail ? trail.getContext("2d") : null;
		if (trail && tctx) {
			tctx.setTransform(1, 0, 0, 1, 0, 0);
			tctx.clearRect(0, 0, trail.width, trail.height);
		}
		trailClearedRef.current = true;
		trailLiveUntilRef.current = 0;
		resetTrailDirty(trailDirtyRef.current);
	}
	applyDprRef.current?.();
	dirtyRef.current = true;
}

function runTimedFrame(
	lc: LivingCanvasCtx,
	stepFrame: (frameTs: number) => void,
	applyQuality: (next: QualityTier) => void,
	tsArg?: number,
): void {
	const {
		frameCadenceMsRef,
		frameSampleMsRef,
		governorRef,
		headroomRef,
		lastRafTsRef,
		reducedRef,
	} = lc;
	const t0 = performance.now();
	const ts = typeof tsArg === "number" && Number.isFinite(tsArg) ? tsArg : t0;
	lastRafTsRef.current = ts;
	frameSampleMsRef.current = 0;
	stepFrame(ts);
	const intervalMs = frameSampleMsRef.current;
	if (intervalMs <= 0 || reducedRef.current) return;
	const gov = governorRef.current;
	const costMs = performance.now() - t0;
	headroomRef.current.sample(ts, costMs);
	if (gov.sample(ts, intervalMs, costMs, true, frameCadenceMsRef.current)) {
		applyQuality(gov.tier);
	}
}

function isFramedWindow(): boolean {
	try {
		return window.self !== window.top;
	} catch {
		return true;
	}
}

function resumeLoop(
	lc: LivingCanvasCtx,
	runFrame: (tsArg?: number) => void,
): () => void {
	const {
		governorRef,
		headroomRef,
		lastDrawCadenceMsRef,
		lastFrameMsRef,
		lastRafTsRef,
		reducedRef,
	} = lc;
	lastFrameMsRef.current = 0;
	lastRafTsRef.current = 0;
	governorRef.current.resetWindow();
	headroomRef.current.reset();
	lastDrawCadenceMsRef.current = 0;
	const [unregister] = registerRAF(runFrame, {
		unthrottled: () => !reducedRef.current,
	});
	return unregister;
}

function watchSurface(
	canvas: HTMLCanvasElement | null,
	gate: { sync: () => void },
	intersecting: { current: boolean },
	focused: { current: boolean },
	framed: boolean,
): () => void {
	const onVisibility = (): void => gate.sync();
	const syncFocus = (): void => {
		focused.current = livingSurfaceFocused(document, framed);
		gate.sync();
	};
	const onBlur = (): void => {
		queueMicrotask(syncFocus);
	};
	document.addEventListener("visibilitychange", onVisibility);
	document.addEventListener("focusin", syncFocus);
	window.addEventListener("focus", syncFocus);
	window.addEventListener("blur", onBlur);
	let io: IntersectionObserver | null = null;
	if (canvas && typeof IntersectionObserver !== "undefined") {
		io = new IntersectionObserver(
			(entries) => {
				const entry = entries[entries.length - 1];
				intersecting.current = entry ? entry.isIntersecting : true;
				gate.sync();
			},
			{ threshold: 0 },
		);
		io.observe(canvas);
	}
	return () => {
		document.removeEventListener("visibilitychange", onVisibility);
		document.removeEventListener("focusin", syncFocus);
		window.removeEventListener("focus", syncFocus);
		window.removeEventListener("blur", onBlur);
		if (io) io.disconnect();
	};
}

function startLoop(
	lc: LivingCanvasCtx,
	runFrame: (tsArg?: number) => void,
): () => void {
	const { canvasRef, pausedRef } = lc;
	const intersecting = { current: true };
	const framed = isFramedWindow();
	const focused = {
		current:
			typeof document !== "undefined"
				? livingSurfaceFocused(document, framed)
				: true,
	};
	const gate = createFrameGate({
		isHidden: () =>
			pausedRef.current ||
			livingFrameShouldPause({
				hidden:
					typeof document !== "undefined" &&
					document.visibilityState === "hidden",
				intersecting: intersecting.current,
				focused: focused.current,
			}),
		start: () => resumeLoop(lc, runFrame),
	});
	gate.sync();
	if (typeof document === "undefined") return () => gate.dispose();
	const stopWatching = watchSurface(
		canvasRef.current,
		gate,
		intersecting,
		focused,
		framed,
	);
	return () => {
		stopWatching();
		gate.dispose();
	};
}

export function useLivingFrameLoop(
	lc: LivingCanvasCtx,
	paused: boolean | undefined,
) {
	const stepFrame = useCallback((frameTs: number): void => {
		stepLivingFrame(lc, frameTs);
	}, [lc]);

	const applyQuality = useCallback(
		(next: QualityTier): void => applyQualityTier(lc, next),
		[lc],
	);

	const runFrame = useCallback(
		(tsArg?: number): void => runTimedFrame(lc, stepFrame, applyQuality, tsArg),
		[lc, stepFrame, applyQuality],
	);

	useEffect(
		() => startLoop(lc, runFrame),
		[runFrame, paused],
	);
}
