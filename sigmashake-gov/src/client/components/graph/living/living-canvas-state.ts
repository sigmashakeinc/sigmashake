import { type ActionCaption, createFxPools, createHoverFade, type CurvePoint } from "./living-fx";
import {
	type BatchPlan,
	createBatchPlan,
	createCullRect,
	createFloatPool,
	createIngestCursor,
	createTrailDirty,
	type FloatPool,
	type LivingGraphMode,
	readStoredLivingGraphMode,
} from "./living-render";
import {
	type BubbleSlot,
	type BubbleTextEntry,
	type FollowAgentId,
	LABEL_FONT,
	type LivingCanvasResolvedProps,
	type Palette,
	prefersReducedMotion,
	readStoredFollowEnabled,
} from "./living-canvas-shared";
import { type EvalBurst } from "../../../core/eval-burst";
import { type LayoutEngine } from "./living-layout-engine";
import {
	type LivingEdge,
	LivingGraphModel,
	type LivingNode,
	type LivingNodeKind,
} from "./living-graph-model";
import { LivingLayout } from "./living-layout";
import {
	type LivingPaletteId,
	type PaletteSpec,
	readStoredAttract,
	readStoredHueCycle,
	readStoredLivingPalette,
} from "./living-palette";
import { LivingPhysics } from "./living-physics";
import { OrganismSystem } from "./organisms";
import {
	createHeadroomGate,
	createQualityGovernor,
	QUALITY_FRAME_MS,
	type QualityTier,
} from "./living-quality";
import {
	createPanInertia,
	createZoomGoal,
	identityViewport,
	type ViewportTransform,
} from "./living-viewport";
import { useId, useRef, useState } from "react";
import { useMotionPreference } from "./motion-preference";

export function useLivingCanvasState(p: LivingCanvasResolvedProps) {
	const { defaultMode, defaultAttract, frameAll } = p;
	const initialModeRef = useRef<LivingGraphMode | null>(null);
	if (initialModeRef.current === null) {
		initialModeRef.current = defaultMode ?? readStoredLivingGraphMode();
	}
	const initialMode: LivingGraphMode = initialModeRef.current;
	const [paletteId, setPaletteId] = useState<LivingPaletteId>(() => readStoredLivingPalette());
	const [hueCycle, setHueCycle] = useState<boolean>(() => readStoredHueCycle());
	const [attract, setAttract] = useState<boolean>(() => readStoredAttract(defaultAttract));
	const [caption, setCaption] = useState<ActionCaption | null>(null);

	const [summary, setSummary] = useState("loading governed activity");
	const [isEmpty, setIsEmpty] = useState(true);

	const [searchQuery, setSearchQuery] = useState("");
	const [emphasisKinds, setEmphasisKinds] = useState<ReadonlySet<LivingNodeKind>>(new Set());
	const { preference: motionPreference, setPreference: setMotionPreference } =
		useMotionPreference();
	const [mediaReduced, setMediaReduced] = useState(() => prefersReducedMotion());
	const [mode, setMode] = useState<LivingGraphMode>(() => initialModeRef.current ?? "organic");
	const [followEnabled, setFollowEnabled] = useState<boolean>(() =>
		frameAll ? true : readStoredFollowEnabled(),
	);
	const [followedAgentLabel, setFollowedAgentLabel] = useState<string | null>(null);

	const searchInputId = useId();
	const paletteSelectId = useId();
	return {
		initialModeRef,
		initialMode,
		paletteId,
		setPaletteId,
		hueCycle,
		setHueCycle,
		attract,
		setAttract,
		caption,
		setCaption,
		summary,
		setSummary,
		isEmpty,
		setIsEmpty,
		searchQuery,
		setSearchQuery,
		emphasisKinds,
		setEmphasisKinds,
		motionPreference,
		setMotionPreference,
		mediaReduced,
		setMediaReduced,
		mode,
		setMode,
		followEnabled,
		setFollowEnabled,
		followedAgentLabel,
		setFollowedAgentLabel,
		searchInputId,
		paletteSelectId,
	};
}

export type LivingCanvasState = ReturnType<typeof useLivingCanvasState>;

export function useLivingEngines(initialMode: LivingGraphMode) {
	const modelRef = useRef<LivingGraphModel | null>(null);
	if (modelRef.current === null) {
		modelRef.current = new LivingGraphModel({ mode: initialMode });
	}
	const layoutRef = useRef<LivingLayout | null>(null);
	if (layoutRef.current === null) layoutRef.current = new LivingLayout();
	const bugsRef = useRef<OrganismSystem | null>(null);
	if (bugsRef.current === null) bugsRef.current = new OrganismSystem();
	const physicsRef = useRef<LivingPhysics | null>(null);
	if (physicsRef.current === null) physicsRef.current = new LivingPhysics();

	return { modelRef, layoutRef, bugsRef, physicsRef };
}

function useLivingFrameRefs(p: LivingCanvasResolvedProps, st: LivingCanvasState) {
	const { bursts, selectedNodeId, onSelect, onStats } = p;
	const containerRef = useRef<HTMLDivElement | null>(null);
	const canvasRef = useRef<HTMLCanvasElement | null>(null);
	const tooltipRef = useRef<HTMLDivElement | null>(null);
	const trailRef = useRef<HTMLCanvasElement | null>(null);

	const { modelRef, layoutRef, bugsRef, physicsRef } = useLivingEngines(st.initialMode);

	const sizeRef = useRef({ w: 0, h: 0, dpr: 1 });
	const dirtyRef = useRef(true);
	const frameCountRef = useRef(0);
	const lastFrameMsRef = useRef(0);
	const lastActivityMsRef = useRef(typeof performance !== "undefined" ? performance.now() : 0);
	const breatheMsRef = useRef(0);
	const hoverIdRef = useRef<string | null>(null);
	const selectedIdRef = useRef<string | null>(selectedNodeId ?? null);
	const pausedRef = useRef(false);
	const reducedRef = useRef(false);
	const ingestCursorRef = useRef(createIngestCursor());
	const wasReplayingRef = useRef(false);
	const burstsRef = useRef<readonly EvalBurst[]>(bursts);
	const onSelectRef = useRef(onSelect);
	const nowOverrideRef = useRef<number | null>(null);
	const paletteRef = useRef<Palette | null>(null);
	const iconTableRef = useRef<Array<HTMLCanvasElement | null | undefined>>([]);
	const glowTableRef = useRef<Array<HTMLCanvasElement | null | undefined>>([]);
	const labelsRef = useRef(new Map<string, string>());
	const labelWidthsRef = useRef(new Map<string, number>());
	const labelHalfWidthsRef = useRef(new Map<string, number>());
	const labelBoxesRef = useRef<number[]>([]);
	const liveBeamsRef = useRef(0);
	const floatPoolRef = useRef<FloatPool | null>(null);
	if (floatPoolRef.current === null) floatPoolRef.current = createFloatPool();
	const bubblesRef = useRef<BubbleSlot[]>([]);
	const bubbleCountRef = useRef(0);
	const bubbleTextRef = useRef(new Map<string, BubbleTextEntry>());
	const onStatsRef = useRef(onStats);
	const lastStatsMsRef = useRef(0);
	const osTableRef = useRef<Array<HTMLCanvasElement | null | undefined>>([]);
	const cullRef = useRef(createCullRect());
	const branchPlanRef = useRef<BatchPlan>(createBatchPlan());
	const dotPlanRef = useRef<BatchPlan>(createBatchPlan());
	const batchedRef = useRef(new Uint8Array(0));
	const trailDirtyRef = useRef(createTrailDirty());
	const trailBoxRef = useRef(new Float64Array(4));
	const trailFadeDebtRef = useRef(0);
	const chipsRef = useRef<Array<{ id: string; label: string; w: number }>>([]);
	const parentsRef = useRef(new Set<string>());
	const lastSummaryMsRef = useRef(0);
	const lastReducedPaintMsRef = useRef(0);
	return {
		containerRef,
		canvasRef,
		tooltipRef,
		trailRef,
		sizeRef,
		dirtyRef,
		frameCountRef,
		lastFrameMsRef,
		lastActivityMsRef,
		breatheMsRef,
		hoverIdRef,
		selectedIdRef,
		pausedRef,
		reducedRef,
		ingestCursorRef,
		wasReplayingRef,
		burstsRef,
		onSelectRef,
		nowOverrideRef,
		paletteRef,
		iconTableRef,
		glowTableRef,
		labelsRef,
		labelWidthsRef,
		labelHalfWidthsRef,
		labelBoxesRef,
		liveBeamsRef,
		floatPoolRef,
		bubblesRef,
		bubbleCountRef,
		bubbleTextRef,
		onStatsRef,
		lastStatsMsRef,
		osTableRef,
		cullRef,
		branchPlanRef,
		dotPlanRef,
		batchedRef,
		trailDirtyRef,
		trailBoxRef,
		trailFadeDebtRef,
		chipsRef,
		parentsRef,
		lastSummaryMsRef,
		lastReducedPaintMsRef,
		modelRef,
		layoutRef,
		bugsRef,
		physicsRef,
	};
}

export interface LivingFrame {
	ctx: CanvasRenderingContext2D;
	model: LivingGraphModel;
	layout: LivingLayout;
	physics: LivingPhysics;
	bugs: OrganismSystem;
	w: number;
	h: number;
	wall: number;
	reduced: boolean;
	dt: number;
	now: number;
	organic: boolean;
	nodes: readonly LivingNode[];
	edges: readonly LivingEdge[];
	graphChanged: boolean;
}

function useLivingCadenceRefs() {
	const rawLabelsRef = useRef(new Map<string, string>());
	const labelMeasureRef = useRef({
		font: LABEL_FONT,
		widths: new Map<string, number>(),
	});
	const lastRafTsRef = useRef(0);
	const frameSampleMsRef = useRef(0);
	const frameCadenceMsRef = useRef(QUALITY_FRAME_MS);
	const lastDrawCadenceMsRef = useRef(0);
	const motionUntilRef = useRef(0);
	const gentleUntilRef = useRef(0);
	const fastDriftRef = useRef(false);
	const reducedSettleDueRef = useRef(false);
	const reducedSettleAtRef = useRef(0);
	const motionProbeRef = useRef({
		atMs: 0,
		count: 0,
		prev: new Float64Array(0),
	});
	const physicsStepCostRef = useRef(0);
	const trailLiveUntilRef = useRef(0);
	const trailClearedRef = useRef(true);
	const governorRef = useRef(createQualityGovernor());
	const headroomRef = useRef(createHeadroomGate());
	const tierRef = useRef<QualityTier>(0);
	const frameRef = useRef<LivingFrame | null>(null);
	const backgroundRef = useRef(false);
	const applyDprRef = useRef<(() => void) | null>(null);
	const backingPendingRef = useRef(false);
	return {
		rawLabelsRef,
		labelMeasureRef,
		lastRafTsRef,
		frameSampleMsRef,
		frameCadenceMsRef,
		lastDrawCadenceMsRef,
		motionUntilRef,
		gentleUntilRef,
		fastDriftRef,
		reducedSettleDueRef,
		reducedSettleAtRef,
		motionProbeRef,
		physicsStepCostRef,
		trailLiveUntilRef,
		trailClearedRef,
		governorRef,
		headroomRef,
		tierRef,
		frameRef,
		backgroundRef,
		applyDprRef,
		backingPendingRef,
	};
}

function useLivingViewerRefs(st: LivingCanvasState) {
	const { hueCycle, attract } = st;
	const paletteSpecRef = useRef<PaletteSpec>({
		id: readStoredLivingPalette(),
		hueOffset: 0,
	});
	const hueCycleRef = useRef(hueCycle);
	hueCycleRef.current = hueCycle;
	const attractRef = useRef(attract);
	attractRef.current = attract;
	const hueCycleStartRef = useRef(0);
	const globeSlotCacheRef = useRef(new Map<string, number>());
	const fxRef = useRef(createFxPools());
	const fxPointRef = useRef<CurvePoint>({ x: 0, y: 0 });
	const panInertiaRef = useRef(createPanInertia());
	const zoomGoalRef = useRef(createZoomGoal());
	const hoverFadeRef = useRef(createHoverFade());
	const wallRef = useRef(0);
	const lastCanvasInputMsRef = useRef(typeof performance !== "undefined" ? performance.now() : 0);
	const attractMovingRef = useRef(false);
	const attractNextPollMsRef = useRef(0);
	const attractNextRetargetMsRef = useRef(0);
	const attractRetargetCountRef = useRef(0);
	const attractFocusIdRef = useRef<string | null>(null);
	const hoverFadeBusyRef = useRef(false);
	return {
		paletteSpecRef,
		hueCycleRef,
		attractRef,
		hueCycleStartRef,
		globeSlotCacheRef,
		fxRef,
		fxPointRef,
		panInertiaRef,
		zoomGoalRef,
		hoverFadeRef,
		wallRef,
		lastCanvasInputMsRef,
		attractMovingRef,
		attractNextPollMsRef,
		attractNextRetargetMsRef,
		attractRetargetCountRef,
		attractFocusIdRef,
		hoverFadeBusyRef,
	};
}

function useLivingViewportRefs(
	p: LivingCanvasResolvedProps,
	st: LivingCanvasState,
	frame: ReturnType<typeof useLivingFrameRefs>,
) {
	const { feedSettled, hideHud, frameAll } = p;
	const { mode, followEnabled } = st;
	const { physicsRef, layoutRef } = frame;
	const viewportRef = useRef<ViewportTransform>(identityViewport());
	const viewportTargetRef = useRef<ViewportTransform | null>(null);
	const preSearchViewportRef = useRef<ViewportTransform | null>(null);
	const lastUserInputAtRef = useRef<number>(Number.NEGATIVE_INFINITY);
	const dragStateRef = useRef<{
		x: number;
		y: number;
		moved: boolean;
		pointerId: number;
	} | null>(null);
	const justPannedRef = useRef(false);
	const searchQueryRef = useRef("");
	const lastSearchQueryRef = useRef("");
	const searchMatchesRef = useRef<ReadonlySet<string>>(new Set());
	const emphasisKindsRef = useRef<ReadonlySet<LivingNodeKind>>(new Set());

	const isEmptyRef = useRef(true);
	const feedSettledRef = useRef(feedSettled);
	feedSettledRef.current = feedSettled;

	const modeRef = useRef<LivingGraphMode>(mode);
	const engineRef = useRef<LayoutEngine | null>(null);
	modeRef.current = mode;
	engineRef.current = mode === "organic" ? physicsRef.current : layoutRef.current;
	const followEnabledRef = useRef<boolean>(followEnabled);
	followEnabledRef.current = followEnabled;
	const hideHudRef = useRef<boolean>(hideHud);
	hideHudRef.current = hideHud;
	const frameAllRef = useRef<boolean>(frameAll);
	frameAllRef.current = frameAll;
	const followedAgentIdRef = useRef<FollowAgentId>(null);
	return {
		viewportRef,
		viewportTargetRef,
		preSearchViewportRef,
		lastUserInputAtRef,
		dragStateRef,
		justPannedRef,
		searchQueryRef,
		lastSearchQueryRef,
		searchMatchesRef,
		emphasisKindsRef,
		isEmptyRef,
		feedSettledRef,
		modeRef,
		engineRef,
		followEnabledRef,
		hideHudRef,
		frameAllRef,
		followedAgentIdRef,
	};
}

export function useLivingCanvasRefs(p: LivingCanvasResolvedProps, st: LivingCanvasState) {
	const { nowMs, selectedNodeId, onSelect, onStats } = p;
	const { searchQuery, emphasisKinds } = st;
	const frame = useLivingFrameRefs(p, st);
	const cadence = useLivingCadenceRefs();
	const viewer = useLivingViewerRefs(st);
	const view = useLivingViewportRefs(p, st, frame);
	frame.selectedIdRef.current = selectedNodeId ?? null;
	frame.onSelectRef.current = onSelect;
	frame.onStatsRef.current = onStats;
	frame.nowOverrideRef.current = nowMs ?? null;
	view.searchQueryRef.current = searchQuery;
	view.emphasisKindsRef.current = emphasisKinds;
	return { ...frame, ...cadence, ...viewer, ...view };
}

export type LivingCanvasRefs = ReturnType<typeof useLivingCanvasRefs>;
