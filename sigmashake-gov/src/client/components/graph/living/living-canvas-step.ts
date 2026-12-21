import {
	ATTRACT_EASE_HALF_LIFE_MS,
	ATTRACT_POLL_MS,
	ATTRACT_RETARGET_MS,
	attractShouldRun,
	attractTarget,
	cancelPanInertia,
	easeViewport,
	fitToPoints,
	FOLLOW_HUD_PAD_PX,
	FOLLOW_TIGHT_MIN_SPAN,
	followViewport,
	panBy,
	pickAttractFocus,
	resetViewport,
	stepPanInertia,
	stepZoomGoal,
	viewportNearTarget,
	zoomAt,
} from "./living-viewport";
import {
	ATTRACT_FRAME_MS,
	BLOOM_HOLD_MS,
	collectAgentFollowPoints,
	collectAllNodePoints,
	collectEmbedBeamCandidates,
	collectFollowPoints,
	EMBED_FOLLOW_HUD_PAD_PX,
	EMBED_FOLLOW_MIN_SPAN,
	EMBED_TIGHT_HUD_PAD_PX,
	EMBED_TIGHT_MIN_SPAN,
	ENGINE_MAX_DT_MS,
	FS_MORE_MARK,
	LABEL_FONT,
	LABEL_PILL_PAD_X,
	LABEL_WIDTH_CACHE_MAX,
	LAYOUT_REFRESH_FRAMES,
	LIVING_IDLE_MS,
	MAX_DT_MS,
	MOTION_HOLD_MS,
	MOTION_PROBE_MS,
	MOTION_SPEED_EPS_PX_S,
	nextFollowAgentOnDespawn,
	PHYSICS_STEP_BUDGET_MS,
	pickEmbedFollowAgent,
	REDUCED_IDLE_FRAME_MS,
	REDUCED_MOTION_FRAME_MS,
	REDUCED_SETTLE_DT_MS,
	REDUCED_SETTLE_FRAMES,
	REDUCED_SETTLE_MIN_GAP_MS,
	SEARCH_FIT_PADDING_PX,
	shouldRunFollowCamera,
	SUMMARY_INTERVAL_MS,
	truncateLabel,
	VIEWPORT_EASE_HALF_LIFE_MS,
	VIEWPORT_SNAP_PX_EPS,
	VIEWPORT_SNAP_SCALE_EPS,
} from "./living-canvas-shared";
import {
	LIVING_PHYSICS_MAX_STEPS,
	livingIdleShouldDraw,
	livingPhysicsSteps,
	nextLivingEmptyFlag,
	reapFloatNumbers,
	spawnFloatNumber,
} from "./living-render";
import { type LayoutEngine } from "./living-layout-engine";
import { type LivingCanvasCtx } from "./living-canvas-kit";
import { type LivingEdge, type LivingNode } from "./living-graph-model";
import { type LivingFrame } from "./living-canvas-state";
import { LivingPhysics } from "./living-physics";
import { nextDriftFast, QUALITY_FRAME_MS, slowDriftAt30 } from "./living-quality";
import { clearFx, reapFx, stepHoverFade } from "./living-fx";
import { cycleOffsetDeg } from "./living-palette";
import { drawLayered } from "./living-canvas-layered";
import { drawOrganic } from "./living-canvas-organic";
import { matchNodes } from "./living-search";
import { setBackingSize } from "./living-backing-store";

type Frame = LivingFrame;

const NO_NODES: readonly LivingNode[] = [];
const NO_EDGES: readonly LivingEdge[] = [];

function readyCanvas(lc: LivingCanvasCtx): HTMLCanvasElement | null {
	const { canvasRef, modelRef, layoutRef, physicsRef, bugsRef, paletteRef, sizeRef } = lc;
	const { w, h } = sizeRef.current;
	const missing =
		!modelRef.current ||
		!layoutRef.current ||
		!physicsRef.current ||
		!bugsRef.current ||
		!paletteRef.current ||
		w <= 0 ||
		h <= 0;
	return missing ? null : canvasRef.current;
}

function reducedFrameDue(lc: LivingCanvasCtx, wall: number): boolean {
	if (wall - lc.lastReducedPaintMsRef.current < REDUCED_MOTION_FRAME_MS) {
		return false;
	}
	lc.lastReducedPaintMsRef.current = wall;
	return true;
}

function frameMayRun(lc: LivingCanvasCtx, wall: number): boolean {
	if (lc.pausedRef.current) return false;
	if (typeof document !== "undefined" && document.hidden) return false;
	return !lc.reducedRef.current || reducedFrameDue(lc, wall);
}

function effectsBusy(lc: LivingCanvasCtx): boolean {
	const { fxRef, hoverFadeBusyRef, panInertiaRef, zoomGoalRef } = lc;
	const fx = fxRef.current;
	const otherBusy =
		fx.liveRipples + fx.liveParticles > 0 ||
		panInertiaRef.current.active ||
		zoomGoalRef.current.active ||
		hoverFadeBusyRef.current;
	return otherBusy;
}

function sceneMoving(lc: LivingCanvasCtx, wall: number, reduced: boolean): boolean {
	const {
		attractMovingRef,
		dirtyRef,
		lastActivityMsRef,
		motionUntilRef,
		reducedSettleDueRef,
		viewportTargetRef,
	} = lc;
	const quiet = wall - lastActivityMsRef.current >= LIVING_IDLE_MS;
	const moving =
		!quiet ||
		effectsBusy(lc) ||
		dirtyRef.current ||
		(reduced && reducedSettleDueRef.current) ||
		wall < motionUntilRef.current ||
		(viewportTargetRef.current !== null && !attractMovingRef.current);
	return moving;
}

function drawCadence(lc: LivingCanvasCtx, frameTs: number, wall: number, reduced: boolean): number {
	const { attractMovingRef, gentleUntilRef } = lc;
	const moving = sceneMoving(lc, wall, reduced);
	const gentle = !moving && wall < gentleUntilRef.current;
	const slow = !moving && (gentle || attractMovingRef.current);
	const idle = !moving && !slow;
	return cadenceMsFor(lc, frameTs, reduced, idle, slow);
}

function cadenceMsFor(
	lc: LivingCanvasCtx,
	frameTs: number,
	reduced: boolean,
	idle: boolean,
	slow: boolean,
): number {
	const { headroomRef, lastFrameMsRef, tierRef } = lc;
	if (
		!livingIdleShouldDraw(
			frameTs,
			lastFrameMsRef.current,
			idle,
			reduced ? REDUCED_IDLE_FRAME_MS : undefined,
		)
	) {
		return -1;
	}
	const slowFps30 = slow && slowDriftAt30(tierRef.current, headroomRef.current.full);
	if (slowFps30 && frameTs - lastFrameMsRef.current < ATTRACT_FRAME_MS) {
		return -1;
	}
	const cadenceMs = idle ? 0 : slowFps30 ? ATTRACT_FRAME_MS : QUALITY_FRAME_MS;
	return cadenceMs;
}

function applyPendingBacking(lc: LivingCanvasCtx): void {
	const { backingPendingRef, canvasRef, sizeRef } = lc;
	if (backingPendingRef.current) {
		backingPendingRef.current = false;
		const sz = sizeRef.current;
		const canvas = canvasRef.current;
		if (canvas) {
			setBackingSize(canvas, Math.round(sz.w * sz.dpr), Math.round(sz.h * sz.dpr));
		}
	}
}

function sampleFrame(lc: LivingCanvasCtx, frameTs: number, prev: number, cadenceMs: number): void {
	const { frameCadenceMsRef, frameSampleMsRef, lastDrawCadenceMsRef } = lc;
	frameSampleMsRef.current =
		cadenceMs > 0 && cadenceMs === lastDrawCadenceMsRef.current && prev > 0 ? frameTs - prev : 0;
	frameCadenceMsRef.current = cadenceMs;
	lastDrawCadenceMsRef.current = cadenceMs;
}

function bindFrame(lc: LivingCanvasCtx): Frame | null {
	const { frameRef, layoutRef, modelRef, physicsRef, bugsRef, sizeRef } = lc;
	const canvas = readyCanvas(lc);
	if (!canvas) return null;
	const ctx = canvas.getContext("2d");
	const model = modelRef.current;
	const layout = layoutRef.current;
	const physics = physicsRef.current;
	const bugs = bugsRef.current;
	if (!ctx || !model || !layout || !physics || !bugs) return null;
	const { w, h } = sizeRef.current;
	const f = frameRef.current ?? {
		ctx,
		model,
		layout,
		physics,
		bugs,
		w,
		h,
		wall: 0,
		reduced: false,
		dt: 0,
		now: 0,
		organic: false,
		nodes: NO_NODES,
		edges: NO_EDGES,
		graphChanged: false,
	};
	f.ctx = ctx;
	f.model = model;
	f.layout = layout;
	f.physics = physics;
	f.bugs = bugs;
	f.w = w;
	f.h = h;
	frameRef.current = f;
	return f;
}

function startFrame(
	lc: LivingCanvasCtx,
	f: Frame,
	wall: number,
	reduced: boolean,
	dt: number,
	now: number,
): void {
	f.wall = wall;
	f.reduced = reduced;
	f.dt = dt;
	f.now = now;
	f.organic = lc.modeRef.current === "organic";
	f.nodes = NO_NODES;
	f.edges = NO_EDGES;
	f.graphChanged = false;
}

function openFrame(lc: LivingCanvasCtx, frameTs: number): Frame | null {
	const { frameCountRef, lastFrameMsRef, nowOverrideRef, reducedRef, wallRef } = lc;
	const f = bindFrame(lc);
	if (!f) return null;
	const wall = performance.now();
	if (!frameMayRun(lc, wall)) return null;
	const reduced = reducedRef.current;
	frameCountRef.current++;
	wallRef.current = wall;
	const cadenceMs = drawCadence(lc, frameTs, wall, reduced);
	if (cadenceMs < 0) return null;
	const prev = lastFrameMsRef.current;
	lastFrameMsRef.current = frameTs;
	const dt = prev === 0 ? 16 : Math.max(0, Math.min(MAX_DT_MS, frameTs - prev));
	startFrame(lc, f, wall, reduced, dt, nowOverrideRef.current ?? Date.now());
	applyPendingBacking(lc);
	sampleFrame(lc, frameTs, prev, cadenceMs);
	return f;
}

function stopEffectsForReducedMotion(lc: LivingCanvasCtx, f: Frame): void {
	const {
		attractMovingRef,
		fxRef,
		hoverFadeBusyRef,
		panInertiaRef,
		viewportRef,
		viewportTargetRef,
		zoomGoalRef,
	} = lc;
	const { wall } = f;

	const fx = fxRef.current;
	if (fx.liveRipples + fx.liveParticles > 0) clearFx(fx);
	cancelPanInertia(panInertiaRef.current, wall);
	if (attractMovingRef.current) {
		viewportTargetRef.current = null;
		attractMovingRef.current = false;
	}
	hoverFadeBusyRef.current = false;
	const goal = zoomGoalRef.current;
	if (goal.active) {
		goal.active = false;
		viewportRef.current = zoomAt(
			viewportRef.current,
			goal.sx,
			goal.sy,
			goal.scale / viewportRef.current.scale,
			goal.minZoom,
		);
	}
}

function stepHueCycle(lc: LivingCanvasCtx, f: Frame): void {
	const { hueCycleRef, hueCycleStartRef, paletteSpecRef, refreshPalette } = lc;
	const { reduced, wall } = f;

	const wantOffset =
		hueCycleRef.current && !reduced ? cycleOffsetDeg(wall - hueCycleStartRef.current) : 0;
	if (wantOffset !== paletteSpecRef.current.hueOffset) {
		paletteSpecRef.current = {
			id: paletteSpecRef.current.id,
			hueOffset: wantOffset,
		};
		refreshPalette(false);
	}
}

function stepViewerEffects(lc: LivingCanvasCtx, f: Frame): void {
	const { fxRef, hoverFadeBusyRef, hoverFadeRef, hoverIdRef } = lc;
	const { dt, reduced, wall } = f;
	if (reduced) {
		stopEffectsForReducedMotion(lc, f);
	} else {
		reapFx(fxRef.current, wall);
		hoverFadeBusyRef.current = stepHoverFade(hoverFadeRef.current, hoverIdRef.current, dt);
	}
	stepHueCycle(lc, f);
}

function stepPanGlide(lc: LivingCanvasCtx, f: Frame): void {
	const { attractMovingRef, panInertiaRef, viewportRef, viewportTargetRef } = lc;
	const { dt, wall } = f;

	const inertia = panInertiaRef.current;
	if (inertia.active) {
		if (viewportTargetRef.current && !attractMovingRef.current) {
			cancelPanInertia(inertia, wall);
		} else {
			stepPanInertia(inertia, dt);
			viewportRef.current = panBy(viewportRef.current, inertia.dx, inertia.dy);
		}
	}
}

function stepZoomEase(lc: LivingCanvasCtx, f: Frame): void {
	const { viewportRef, zoomGoalRef } = lc;
	const { dt } = f;

	if (zoomGoalRef.current.active) {
		viewportRef.current = stepZoomGoal(zoomGoalRef.current, viewportRef.current, dt);
	}
}

function stepViewportTarget(lc: LivingCanvasCtx, f: Frame): void {
	const { viewportTargetRef, viewportRef, attractMovingRef } = lc;
	const target = viewportTargetRef.current;
	if (!target) return;
	if (f.reduced) {
		viewportRef.current = target;
		viewportTargetRef.current = null;
		return;
	}
	const attract = attractMovingRef.current;
	const eased = easeViewport(
		viewportRef.current,
		target,
		f.dt,
		attract ? ATTRACT_EASE_HALF_LIFE_MS : VIEWPORT_EASE_HALF_LIFE_MS,
	);
	viewportRef.current = eased;
	if (
		viewportNearTarget(
			eased,
			target,
			attract ? VIEWPORT_SNAP_SCALE_EPS * 5 : VIEWPORT_SNAP_SCALE_EPS,
			attract ? VIEWPORT_SNAP_PX_EPS * 8 : VIEWPORT_SNAP_PX_EPS,
		)
	) {
		viewportRef.current = target;
		viewportTargetRef.current = null;
		attractMovingRef.current = false;
	}
}

function stepViewport(lc: LivingCanvasCtx, f: Frame): void {
	stepPanGlide(lc, f);
	stepZoomEase(lc, f);
	stepViewportTarget(lc, f);
}

function tickModel(lc: LivingCanvasCtx, f: Frame): void {
	const { dirtyRef, frameCountRef, labelsRef } = lc;
	f.model.tick(f.now);
	f.nodes = f.model.nodes();
	f.edges = f.model.edges();
	f.graphChanged = dirtyRef.current || labelsRef.current.size !== f.nodes.length;
	const needLayout = f.graphChanged || frameCountRef.current % LAYOUT_REFRESH_FRAMES === 0;
	if (needLayout) {
		dirtyRef.current = false;
		refreshDerived(lc, f);
	}
}

function refreshDerived(lc: LivingCanvasCtx, f: Frame): void {
	const { chipsRef, rawLabelsRef } = lc;
	const labelsChanged = f.graphChanged || labelsDiffer(rawLabelsRef.current, f.nodes);
	if (labelsChanged) {
		rebuildLabelCaches(lc, f);
	}
	if (f.organic) chipsRef.current.length = 0;
	else updateLayeredLayout(lc, f);
}

function labelsDiffer(
	rawLabels: ReadonlyMap<string, string>,
	nodes: readonly LivingNode[],
): boolean {
	for (let i = 0; i < nodes.length; i++) {
		const n = nodes[i];
		if (n && rawLabels.get(n.id) !== n.label) return true;
	}
	return false;
}

function measuredLabelWidth(
	ctx: CanvasRenderingContext2D,
	measure: LivingCanvasCtx["labelMeasureRef"]["current"],
	text: string,
): number {
	let tw = measure.widths.get(text);
	if (tw === undefined) {
		tw = ctx.measureText(text).width;
		measure.widths.set(text, tw);
	}
	return tw;
}

function rebuildLabelCaches(lc: LivingCanvasCtx, f: Frame): void {
	const {
		labelHalfWidthsRef,
		labelMeasureRef,
		labelsRef,
		labelWidthsRef,
		parentsRef,
		rawLabelsRef,
	} = lc;
	const { ctx, nodes } = f;
	const labels = labelsRef.current;
	const widths = labelWidthsRef.current;
	const halfWidths = labelHalfWidthsRef.current;
	const parents = parentsRef.current;
	const rawLabels = rawLabelsRef.current;
	labels.clear();
	widths.clear();
	halfWidths.clear();
	parents.clear();
	rawLabels.clear();
	const measure = labelMeasureRef.current;
	if (measure.font !== LABEL_FONT || measure.widths.size > LABEL_WIDTH_CACHE_MAX) {
		measure.font = LABEL_FONT;
		measure.widths.clear();
	}
	ctx.font = LABEL_FONT;
	for (let i = 0; i < nodes.length; i++) {
		const n = nodes[i];
		if (!n) continue;
		const text = truncateLabel(n.label);
		labels.set(n.id, text);
		rawLabels.set(n.id, n.label);
		const tw = measuredLabelWidth(ctx, measure, text);
		widths.set(n.id, tw);
		halfWidths.set(n.id, (tw + LABEL_PILL_PAD_X * 2) / 2);
		if (n.parentId) parents.add(n.parentId);
	}
}

function updateLayeredLayout(lc: LivingCanvasCtx, f: Frame): void {
	const { chipsRef, labelHalfWidthsRef } = lc;
	const { ctx, layout, nodes, edges, w, h } = f;
	const chips = chipsRef.current;
	chips.length = 0;
	ctx.font = LABEL_FONT;
	layout.update(nodes, edges, w, h, labelHalfWidthsRef.current);
	layout.forEach((id) => {
		if (id.indexOf(FS_MORE_MARK) < 0) return;
		const count = layout.syntheticCount(id);
		const label = count !== undefined ? `+${count}` : "+more";
		chips.push({ id, label, w: ctx.measureText(label).width });
	});
}

function drainLineDeltas(lc: LivingCanvasCtx, f: Frame): void {
	const { floatPoolRef } = lc;
	const { model, now } = f;
	const pool = floatPoolRef.current;
	if (!pool) return;
	const deltas = model.drainLineDeltas();
	for (let i = 0; i < deltas.length; i++) {
		const d = deltas[i];
		if (!d) continue;
		spawnFloatNumber(pool, d.fileId, d.added, d.removed, now);
	}
	reapFloatNumbers(pool, now);
}

function settleReducedWorld(lc: LivingCanvasCtx, f: Frame): void {
	const { labelHalfWidthsRef, reducedSettleAtRef, reducedSettleDueRef } = lc;
	const { physics, nodes, edges, w, h, wall, graphChanged } = f;
	if (graphChanged) reducedSettleDueRef.current = true;
	if (
		reducedSettleDueRef.current &&
		wall - reducedSettleAtRef.current >= REDUCED_SETTLE_MIN_GAP_MS
	) {
		reducedSettleDueRef.current = false;
		reducedSettleAtRef.current = wall;
		for (let i = 0; i < REDUCED_SETTLE_FRAMES; i++) {
			physics.update(nodes, edges, w, h, labelHalfWidthsRef.current, REDUCED_SETTLE_DT_MS);
		}
	}
	physics.update(nodes, edges, w, h, labelHalfWidthsRef.current, 0);
}

function maxPhysicsSteps(stepCost: number): number {
	if (stepCost <= 0) return LIVING_PHYSICS_MAX_STEPS;
	return Math.max(
		1,
		Math.min(LIVING_PHYSICS_MAX_STEPS, Math.floor(PHYSICS_STEP_BUDGET_MS / stepCost)),
	);
}

function advancePhysics(lc: LivingCanvasCtx, f: Frame): void {
	const { labelHalfWidthsRef, physicsStepCostRef } = lc;
	const { physics, nodes, edges, w, h, dt } = f;
	const stepCost = physicsStepCostRef.current;
	const maxSteps = maxPhysicsSteps(stepCost);
	const steps = livingPhysicsSteps(dt, maxSteps);
	const stepDt = Math.min(ENGINE_MAX_DT_MS, dt / steps);
	const t0 = performance.now();
	for (let i = 0; i < steps; i++) {
		physics.update(nodes, edges, w, h, labelHalfWidthsRef.current, stepDt);
	}
	const perStep = (performance.now() - t0) / steps;
	physicsStepCostRef.current = stepCost > 0 ? stepCost * 0.8 + perStep * 0.2 : perStep;
}

function stepWorld(lc: LivingCanvasCtx, f: Frame): void {
	const { breatheMsRef } = lc;
	const { layout, bugs, edges, now, dt, reduced } = f;
	if (f.organic) {
		drainLineDeltas(lc, f);
		if (reduced) settleReducedWorld(lc, f);
		else advancePhysics(lc, f);
		return;
	}
	if (!reduced) breatheMsRef.current += dt;
	layout.step(dt, breatheMsRef.current / 1000);
	bugs.ensureAmbient(edges, now);
	bugs.step(dt, layout, reduced);
}

function maxNodeMove2(
	prevPos: Float64Array,
	nodes: readonly LivingNode[],
	engine: LayoutEngine,
): number {
	let maxMove2 = 0;
	for (let i = 0; i < nodes.length; i++) {
		const n = nodes[i];
		if (!n) continue;
		const pt = engine.get(n.id);
		if (!pt) continue;
		const dx = pt.x - (prevPos[i * 2] as number);
		const dy = pt.y - (prevPos[i * 2 + 1] as number);
		const d2 = dx * dx + dy * dy;
		if (d2 > maxMove2) maxMove2 = d2;
		prevPos[i * 2] = pt.x;
		prevPos[i * 2 + 1] = pt.y;
	}
	return maxMove2;
}

function isAgentLive(physics: LivingPhysics, id: string): boolean {
	const a = physics.actor(id);
	return Boolean(a && (a.phase === "seek" || a.beam));
}

function anyAgentActive(nodes: readonly LivingNode[], physics: LivingPhysics): boolean {
	for (let i = 0; i < nodes.length; i++) {
		const n = nodes[i];
		if (!n) continue;
		if (n.kind === "agent" && isAgentLive(physics, n.id)) return true;
	}
	return false;
}

function sampleMotion(lc: LivingCanvasCtx, f: Frame): void {
	const { fastDriftRef, gentleUntilRef, motionProbeRef, motionUntilRef } = lc;
	const { physics, layout, bugs, nodes, wall, organic } = f;
	const probe = motionProbeRef.current;
	const elapsedMs = wall - probe.atMs;
	const engine = organic ? physics : layout;
	let changed = probe.count !== nodes.length;
	if (probe.prev.length < nodes.length * 2) {
		probe.prev = new Float64Array(nodes.length * 2 + 256);
		changed = true;
	}
	const maxMove2 = maxNodeMove2(probe.prev, nodes, engine);
	const agents = organic && anyAgentActive(nodes, physics);
	probe.count = nodes.length;
	probe.atMs = wall;
	const speedPxS = (Math.sqrt(maxMove2) / elapsedMs) * 1000;
	const fast = nextDriftFast(fastDriftRef.current, speedPxS);
	fastDriftRef.current = fast;
	if (changed || agents || fast || (!organic && bugs.alive() > 0)) {
		motionUntilRef.current = Math.max(motionUntilRef.current, wall + MOTION_HOLD_MS);
	} else if (speedPxS > MOTION_SPEED_EPS_PX_S) {
		gentleUntilRef.current = Math.max(gentleUntilRef.current, wall + MOTION_HOLD_MS);
	}
}

function probeMotion(lc: LivingCanvasCtx, f: Frame): void {
	const { bubbleCountRef, floatPoolRef, liveBeamsRef, motionProbeRef, motionUntilRef } = lc;
	const { wall } = f;
	if (f.reduced) return;
	if (f.graphChanged) {
		motionUntilRef.current = Math.max(motionUntilRef.current, wall + BLOOM_HOLD_MS);
	}
	if (wall - motionProbeRef.current.atMs >= MOTION_PROBE_MS) {
		sampleMotion(lc, f);
	}
	const floats = floatPoolRef.current;
	if (
		liveBeamsRef.current > 0 ||
		bubbleCountRef.current > 0 ||
		(floats !== null && floats.live > 0)
	) {
		motionUntilRef.current = Math.max(motionUntilRef.current, wall + MOTION_HOLD_MS);
	}
}

function searchFitTarget(lc: LivingCanvasCtx, f: Frame) {
	const { physics, layout, organic, w, h } = f;
	const engine = organic ? physics : layout;
	const matchPoints: Array<{ x: number; y: number; r: number }> = [];
	for (const id of lc.searchMatchesRef.current) {
		const p = engine.get(id);
		if (p) matchPoints.push({ x: p.x, y: p.y, r: p.r });
	}
	return fitToPoints(matchPoints, w, h, SEARCH_FIT_PADDING_PX) ?? resetViewport();
}

function updateSearch(lc: LivingCanvasCtx, f: Frame): void {
	const {
		searchQueryRef,
		lastSearchQueryRef,
		searchMatchesRef,
		preSearchViewportRef,
		viewportRef,
		viewportTargetRef,
	} = lc;
	if (searchQueryRef.current === lastSearchQueryRef.current) return;
	const prevActive = lastSearchQueryRef.current.trim().length > 0;
	lastSearchQueryRef.current = searchQueryRef.current;
	const nextActive = searchQueryRef.current.trim().length > 0;
	searchMatchesRef.current = matchNodes(f.nodes, searchQueryRef.current);
	if (nextActive && !prevActive) {
		preSearchViewportRef.current = viewportRef.current;
	}
	if (nextActive) {
		viewportTargetRef.current = searchFitTarget(lc, f);
	} else if (preSearchViewportRef.current) {
		viewportTargetRef.current = preSearchViewportRef.current;
		preSearchViewportRef.current = null;
	}
}

function attractIsOn(lc: LivingCanvasCtx, f: Frame): boolean {
	const {
		attractRef,
		dragStateRef,
		hideHudRef,
		lastCanvasInputMsRef,
		searchQueryRef,
		selectedIdRef,
	} = lc;
	const { reduced, wall } = f;
	return attractShouldRun({
		enabled: attractRef.current && !hideHudRef.current,
		reducedMotion: reduced,
		idleMs: wall - lastCanvasInputMsRef.current,
		dragging: dragStateRef.current !== null,
		hasSelection: selectedIdRef.current !== null || searchQueryRef.current.trim().length > 0,
	});
}

function pollAttract(lc: LivingCanvasCtx, f: Frame): void {
	const {
		attractFocusIdRef,
		attractMovingRef,
		attractNextPollMsRef,
		attractNextRetargetMsRef,
		attractRetargetCountRef,
		viewportRef,
		viewportTargetRef,
	} = lc;
	const { wall, nodes, physics, layout, organic, w, h } = f;
	if (wall < attractNextPollMsRef.current) return;
	attractNextPollMsRef.current = wall + ATTRACT_POLL_MS;
	const focusId = pickAttractFocus(nodes);
	if (focusId === null) return;
	if (focusId === attractFocusIdRef.current && wall < attractNextRetargetMsRef.current) {
		return;
	}
	const focus = (organic ? physics : layout).get(focusId);
	if (!focus) return;
	attractFocusIdRef.current = focusId;
	attractNextRetargetMsRef.current = wall + ATTRACT_RETARGET_MS;
	attractRetargetCountRef.current += 1;
	viewportTargetRef.current = attractTarget(
		viewportRef.current,
		focus.x,
		focus.y,
		w,
		h,
		attractRetargetCountRef.current,
	);
	attractMovingRef.current = true;
}

function clusterFollowTarget(lc: LivingCanvasCtx, f: Frame) {
	const { frameAllRef, hideHudRef, viewportRef } = lc;
	const { nodes, physics, w, h } = f;
	return followViewport(
		frameAllRef.current
			? collectAllNodePoints(nodes, physics)
			: collectFollowPoints(nodes, physics),
		w,
		h,
		viewportRef.current,
		hideHudRef.current
			? {
					neverCrop: true,
					hudPaddingPx: frameAllRef.current ? FOLLOW_HUD_PAD_PX : EMBED_FOLLOW_HUD_PAD_PX,
					minSpan: EMBED_FOLLOW_MIN_SPAN,
				}
			: { neverCrop: true },
	);
}

function exitFollowOnDespawn(
	lc: LivingCanvasCtx,
	followedId: string | null,
	followedActor: unknown,
): void {
	const { exitFollowAgent } = lc;
	if (followedId && nextFollowAgentOnDespawn(followedId, followedActor !== undefined) === null) {
		exitFollowAgent();
	}
}

function followCameraTarget(lc: LivingCanvasCtx, f: Frame) {
	const { followedAgentIdRef, frameAllRef, hideHudRef, viewportRef } = lc;
	const { nodes, physics, w, h } = f;
	const followedId = followedAgentIdRef.current;
	const followedActor = followedId ? physics.actor(followedId) : undefined;
	exitFollowOnDespawn(lc, followedId, followedActor);
	const activeFollowActor = followedAgentIdRef.current ? followedActor : undefined;
	const embedFollowId =
		!activeFollowActor && hideHudRef.current && !frameAllRef.current
			? pickEmbedFollowAgent(collectEmbedBeamCandidates(nodes, physics))
			: null;
	const embedFollowActor = embedFollowId ? physics.actor(embedFollowId) : undefined;
	if (activeFollowActor) {
		return followViewport(
			collectAgentFollowPoints(activeFollowActor, physics),
			w,
			h,
			viewportRef.current,
			{ minSpan: FOLLOW_TIGHT_MIN_SPAN },
		);
	}
	if (embedFollowActor) {
		return followViewport(
			collectAgentFollowPoints(embedFollowActor, physics),
			w,
			h,
			viewportRef.current,
			{
				minSpan: EMBED_TIGHT_MIN_SPAN,
				hudPaddingPx: EMBED_TIGHT_HUD_PAD_PX,
			},
		);
	}
	return clusterFollowTarget(lc, f);
}

function stepCamera(lc: LivingCanvasCtx, f: Frame): void {
	const { attractMovingRef, followEnabledRef, lastUserInputAtRef, viewportTargetRef } = lc;
	const { organic, wall } = f;
	const attractOn = attractIsOn(lc, f);
	if (attractOn) pollAttract(lc, f);
	if (!attractOn) attractMovingRef.current = false;
	if (
		!attractOn &&
		shouldRunFollowCamera(organic, followEnabledRef.current, lastUserInputAtRef.current, wall)
	) {
		const followTarget = followCameraTarget(lc, f);
		if (followTarget) viewportTargetRef.current = followTarget;
	}
}

function drawFrame(lc: LivingCanvasCtx, f: Frame): void {
	const { ctx, nodes, edges, dt, reduced, now } = f;
	if (f.organic) drawOrganic(lc, ctx, nodes, edges, dt, reduced, now);
	else drawLayered(lc, ctx, nodes, edges, reduced, now);
}

function pushFrameStats(lc: LivingCanvasCtx, f: Frame): void {
	const { lastStatsMsRef, onStatsRef } = lc;
	const { model, now, wall } = f;
	const statsCb = onStatsRef.current;
	if (statsCb && wall - lastStatsMsRef.current >= SUMMARY_INTERVAL_MS) {
		lastStatsMsRef.current = wall;
		statsCb(model.stats(now));
	}
}

function organicSummaryText(nodes: readonly LivingNode[], liveBeams: number): string {
	let agents = 0;
	let repos = 0;
	let dirs = 0;
	let files = 0;
	for (let i = 0; i < nodes.length; i++) {
		const n = nodes[i];
		if (!n) continue;
		if (n.kind === "agent") agents++;
		else if (n.tree === "repo") repos++;
		else if (n.tree === "dir") dirs++;
		else files++;
	}
	return `${agents} agents · ${repos} repositories · ${dirs} directories · ${files} files · ${liveBeams} live call beams`;
}

function layeredSummaryText(nodes: readonly LivingNode[], organisms: number): string {
	let agents = 0;
	let machines = 0;
	let tools = 0;
	let files = 0;
	let hosts = 0;
	let rules = 0;
	for (let i = 0; i < nodes.length; i++) {
		const n = nodes[i];
		if (!n) continue;
		if (n.kind === "agent") agents++;
		else if (n.kind === "host") machines++;
		else if (n.kind === "tool") tools++;
		else if (n.kind === "fs") files++;
		else if (n.kind === "net") hosts++;
		else rules++;
	}
	return `${agents} agents · ${machines} machines · ${tools} tools · ${files} files · ${hosts} hosts · ${rules} rules · ${organisms} active organisms`;
}

function summaryText(lc: LivingCanvasCtx, f: Frame): string {
	if (f.nodes.length === 0) {
		return lc.feedSettledRef.current
			? "waiting for governed activity"
			: "loading governed activity";
	}
	if (f.organic) return organicSummaryText(f.nodes, lc.liveBeamsRef.current);
	return layeredSummaryText(f.nodes, f.bugs.alive());
}

function updateSummary(lc: LivingCanvasCtx, f: Frame): void {
	const { nodes, wall } = f;
	const summaryDue =
		wall - lc.lastSummaryMsRef.current >= SUMMARY_INTERVAL_MS ||
		(lc.isEmptyRef.current && nodes.length > 0);
	const emptyNext = nextLivingEmptyFlag(lc.isEmptyRef.current, nodes.length, summaryDue);
	if (emptyNext !== lc.isEmptyRef.current) {
		lc.isEmptyRef.current = emptyNext;
		lc.setIsEmpty(emptyNext);
	}
	if (!summaryDue) return;
	lc.lastSummaryMsRef.current = wall;
	const next = summaryText(lc, f);
	lc.setSummary((cur) => (cur === next ? cur : next));
}

export function stepLivingFrame(lc: LivingCanvasCtx, frameTs: number): void {
	const f = openFrame(lc, frameTs);
	if (!f) return;
	stepViewerEffects(lc, f);
	stepViewport(lc, f);
	tickModel(lc, f);
	stepWorld(lc, f);
	probeMotion(lc, f);
	updateSearch(lc, f);
	stepCamera(lc, f);
	drawFrame(lc, f);
	pushFrameStats(lc, f);
	updateSummary(lc, f);
}
