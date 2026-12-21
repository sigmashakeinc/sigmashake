import { after } from "../../../lib/timers";
import { type ActionCaption, clearFx } from "./living-fx";
import {
	CAPTION_MIN_GAP_MS,
	type LivingCanvasResolvedProps,
	readPalette,
	truncateLabel,
	writeStoredFollowEnabled,
} from "./living-canvas-shared";
import { type LivingCanvasRefs, type LivingCanvasState } from "./living-canvas-state";
import {
	createFloatPool,
	type LivingGraphMode,
	resetIngestCursor,
	writeStoredLivingGraphMode,
} from "./living-render";
import { type LivingNode } from "./living-graph-model";
import {
	type LivingPaletteId,
	writeStoredAttract,
	writeStoredHueCycle,
	writeStoredLivingPalette,
} from "./living-palette";
import { clearSigmabotSpriteCaches } from "./living-sigmabots";
import { clearLivingSpriteCaches } from "./icons";
import { livingBurstKey } from "./useLivingFeed";
import { resolveMotion } from "./motion-preference";
import { decorativeMotionAllowed } from "../../bits/lib/dom-guards";
import { useCallback, useEffect, useRef } from "react";

export function useLivingFollow(st: LivingCanvasState, r: LivingCanvasRefs) {
	const { setEmphasisKinds, setFollowEnabled, setFollowedAgentLabel, setMode } = st;
	const {
		bubbleCountRef,
		bubbleTextRef,
		burstsRef,
		chipsRef,
		dirtyRef,
		engineRef,
		floatPoolRef,
		followEnabledRef,
		followedAgentIdRef,
		fxRef,
		ingestCursorRef,
		labelBoxesRef,
		labelsRef,
		lastUserInputAtRef,
		layoutRef,
		modeRef,
		modelRef,
		nowOverrideRef,
		physicsRef,
		reducedSettleAtRef,
	} = r;

	const exitFollowAgent = useCallback((): void => {
		if (followedAgentIdRef.current === null) return;
		followedAgentIdRef.current = null;
		setFollowedAgentLabel(null);
	}, []);

	const enterFollowAgent = useCallback((node: LivingNode): void => {
		followedAgentIdRef.current = node.id;
		setFollowedAgentLabel(truncateLabel(node.label));
		if (!followEnabledRef.current) {
			followEnabledRef.current = true;
			writeStoredFollowEnabled(true);
			setFollowEnabled(true);
		}
		lastUserInputAtRef.current = Number.NEGATIVE_INFINITY;
	}, []);

	const handleSetMode = useCallback(
		(next: LivingGraphMode): void => {
			if (modeRef.current === next) return;
			modeRef.current = next;
			engineRef.current = next === "organic" ? physicsRef.current : layoutRef.current;
			const model = modelRef.current;
			if (model) {
				model.setMode(next);
				const now = nowOverrideRef.current ?? Date.now();
				model.ingest(burstsRef.current, now);
				resetIngestCursor(ingestCursorRef.current, burstsRef.current, livingBurstKey);
			}
			layoutRef.current?.reset();
			physicsRef.current?.reset();
			exitFollowAgent();
			labelsRef.current.clear();
			labelBoxesRef.current.length = 0;
			chipsRef.current.length = 0;
			bubbleCountRef.current = 0;
			bubbleTextRef.current.clear();
			floatPoolRef.current = createFloatPool();
			clearFx(fxRef.current);
			reducedSettleAtRef.current = 0;
			dirtyRef.current = true;
			setEmphasisKinds(new Set());
			writeStoredLivingGraphMode(next);
			setMode(next);
		},
		[exitFollowAgent],
	);

	const handleToggleFollow = useCallback((): void => {
		setFollowEnabled((prev) => {
			const next = !prev;
			writeStoredFollowEnabled(next);
			if (!next) exitFollowAgent();
			return next;
		});
	}, [exitFollowAgent]);
	return {
		exitFollowAgent,
		enterFollowAgent,
		handleSetMode,
		handleToggleFollow,
	};
}

export function useLivingMotion(
	p: LivingCanvasResolvedProps,
	st: LivingCanvasState,
	r: LivingCanvasRefs,
) {
	const { reducedMotion } = p;
	const { mediaReduced, motionPreference, setMediaReduced } = st;
	const { reducedRef } = r;

	const motion = resolveMotion({
		explicitProp: reducedMotion,
		preference: motionPreference,
		mediaQueryReduced: mediaReduced || !decorativeMotionAllowed(),
	});
	reducedRef.current = motion.reducedMotion;

	useEffect(() => {
		if (typeof window === "undefined" || !window.matchMedia) return undefined;
		const mql = window.matchMedia("(prefers-reduced-motion: reduce)");
		const onChange = (e: MediaQueryListEvent): void => setMediaReduced(e.matches);
		mql.addEventListener("change", onChange);
		return () => mql.removeEventListener("change", onChange);
	}, []);
	return { motion };
}

export function useLivingPaletteBridge(st: LivingCanvasState, r: LivingCanvasRefs) {
	const { hueCycle, paletteId, setAttract, setHueCycle, setPaletteId } = st;
	const {
		attractMovingRef,
		glowTableRef,
		hueCycleStartRef,
		iconTableRef,
		osTableRef,
		paletteRef,
		paletteSpecRef,
		viewportTargetRef,
	} = r;

	const refreshPalette = useCallback((clearBots: boolean): void => {
		paletteRef.current = readPalette(paletteSpecRef.current);
		iconTableRef.current.length = 0;
		glowTableRef.current.length = 0;
		osTableRef.current.length = 0;
		clearLivingSpriteCaches();
		if (clearBots) clearSigmabotSpriteCaches();
	}, []);

	useEffect(() => {
		refreshPalette(true);
		if (typeof document === "undefined") return undefined;
		const obs = new MutationObserver(() => refreshPalette(true));
		obs.observe(document.documentElement, {
			attributes: true,
			attributeFilter: ["data-theme", "class", "data-contrast"],
		});
		return () => obs.disconnect();
	}, [refreshPalette]);

	useEffect(() => {
		paletteSpecRef.current = { id: paletteId, hueOffset: 0 };
		hueCycleStartRef.current = typeof performance !== "undefined" ? performance.now() : 0;
		refreshPalette(false);
	}, [paletteId, hueCycle, refreshPalette]);

	const handleSetPalette = useCallback((next: LivingPaletteId): void => {
		writeStoredLivingPalette(next);
		setPaletteId(next);
	}, []);

	const handleToggleHueCycle = useCallback((): void => {
		setHueCycle((prev) => {
			writeStoredHueCycle(!prev);
			return !prev;
		});
	}, []);

	const handleToggleAttract = useCallback((): void => {
		setAttract((prev) => {
			writeStoredAttract(!prev);
			return !prev;
		});
		if (attractMovingRef.current) {
			viewportTargetRef.current = null;
			attractMovingRef.current = false;
		}
	}, []);
	return {
		refreshPalette,
		handleSetPalette,
		handleToggleHueCycle,
		handleToggleAttract,
	};
}

export function useLivingCaption(st: LivingCanvasState) {
	const { setCaption } = st;

	const captionAtRef = useRef(Number.NEGATIVE_INFINITY);
	const captionPendingRef = useRef<ActionCaption | null>(null);
	const captionTimerRef = useRef<(() => void) | null>(null);
	const commitCaption = useCallback((next: ActionCaption): void => {
		captionAtRef.current = performance.now();
		setCaption((cur) =>
			cur && cur.text === next.text && cur.decision === next.decision ? cur : next,
		);
	}, []);
	const showCaption = useCallback(
		(next: ActionCaption): void => {
			const wait = captionAtRef.current + CAPTION_MIN_GAP_MS - performance.now();
			if (wait <= 0) {
				captionPendingRef.current = null;
				commitCaption(next);
				return;
			}
			captionPendingRef.current = next;
			if (captionTimerRef.current === null) {
				captionTimerRef.current = after(wait, () => {
					captionTimerRef.current = null;
					const waiting = captionPendingRef.current;
					captionPendingRef.current = null;
					if (waiting) commitCaption(waiting);
				});
			}
		},
		[commitCaption],
	);
	useEffect(
		() => () => {
			if (captionTimerRef.current !== null) captionTimerRef.current();
			captionTimerRef.current = null;
		},
		[],
	);
	return { showCaption };
}
