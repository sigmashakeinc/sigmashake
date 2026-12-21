import {
	applyTrailWorldTransform,
	applyWorldTransform,
	BEAM_DRAW_LIFE_MS,
	BEAM_STATIC_PROGRESS,
	blitTrailBox,
	BRANCH_ALPHA_MAX,
	BUBBLE_GAP_PX,
	BUBBLE_H,
	BUBBLE_PAD_X,
	BUBBLE_RADIUS_PX,
	BUBBLE_TAIL_H,
	BUBBLE_TAIL_W,
	BUBBLE_TEXT_CACHE_MAX,
	bubbleColorFor,
	bubbleTextFor,
	clearTrailResidue,
	CULL_NODE_EXTRA_PX,
	CULL_PAD_PX,
	decisionColorSlot,
	DIM_ALPHA_FACTOR,
	fadeTrailBox,
	FLOAT_CRIT_FONT,
	FLOAT_FONT,
	FLOAT_PAIR_GAP_PX,
	flushBranchBatch,
	flushDotBatch,
	GLOW_HOT_HEAT,
	GLOW_HOT_VITALITY,
	GLOW_MIN_SCREEN_PX,
	HOST_CLASS_IDX,
	ICON_KINDS,
	ICON_MIN_PX,
	ICON_SIZE_SLOTS,
	keepsDecisionHue,
	LABEL_FONT,
	LABEL_PILL_H,
	LABEL_PILL_PAD_X,
	leafDotColor,
	newBubbleSlot,
	ORGANIC_EDGE_BOW,
	OS_GLYPHS,
	OS_MIN_PX,
	type Palette,
	TRAIL_FADE_MIN_ALPHA,
	TRAIL_LIVE_ORGANIC_MS,
} from "./living-canvas-shared";
import {
	addTrailDirty,
	batchAlphaBucket,
	batchGroup,
	BEAM_GLOW_ALPHA_MUL,
	beamAlpha,
	beamColor,
	beamFireProgress,
	beamGlowWidthPx,
	beamHeadT,
	beamTargetBoost,
	beamWidthPx,
	bloomScale,
	BRANCH_BLOOM_PX,
	BRANCH_CORE_PX,
	bubbleAlpha,
	bubbleScale,
	bubbleShakeOffsetPx,
	clamp01,
	collectTrailExpired,
	cullBoxVisible,
	cullDiscVisible,
	DISC_LEAF_DOT_SCALE,
	edgeAlpha,
	flashRingAlpha,
	flashRingRadius,
	floatAlpha,
	floatProgress,
	floatRiseOffsetPx,
	floatScale,
	hueForNode,
	labelBoxFits,
	labelCap,
	LASER_CHARGE_MS,
	laserChargeRadiusPx,
	laserChargeT,
	laserPhase,
	nodeBodyAlpha,
	nodeGlowAlpha,
	nodeGlowRadius,
	pushBatchItem,
	pushLabelBox,
	resetBatchPlan,
	resetTrailDirty,
	setVisibleWorldRect,
	shouldLabel,
	shouldLabelTree,
	trailDirtyUnion,
	trailDrawBox,
	trailFadeAlpha,
} from "./living-render";
import {
	DORMANT_DOT_MIN_PX,
	DORMANT_DOT_SCALE,
	dormantDrawsAsDot,
	nodeGlowAllowed,
	qualityFlags,
} from "./living-quality";
import { type LivingCanvasCtx } from "./living-canvas-kit";
import { decisionHue, type LivingEdge, type LivingNode } from "./living-graph-model";
import { LivingPhysics } from "./living-physics";
import { canvasTextFill } from "../../../lib/red-tone";
import { clientGlyph } from "../effects";
import { drawSigmabotSprite, lookIndexForAgent, readySigmabotSprite } from "./living-sigmabots";
import { iconKindFor, osGlyphFor } from "./icons";
import { isEmphasized } from "./living-search";

type QualityFlags = ReturnType<typeof qualityFlags>;
type CullRect = ReturnType<typeof setVisibleWorldRect>;

function fadeOrganicTrail(
	lc: LivingCanvasCtx,
	tctx: CanvasRenderingContext2D,
	trail: HTMLCanvasElement,
	trailLive: boolean,
	wallNow: number,
	dtMs: number,
	w: number,
	h: number,
): void {
	const { trailBoxRef, trailDirtyRef, trailFadeDebtRef } = lc;

	const dirty = trailDirtyRef.current;
	const dirtyBox = trailBoxRef.current;
	collectTrailExpired(dirty, wallNow);
	clearTrailResidue(
		tctx,
		trail,
		dirty,
		trailLive && trailDirtyUnion(dirty, wallNow, dirtyBox) ? dirtyBox : null,
		w,
		h,
	);
	const liveBox = trailLive && trailDrawBox(dirty, wallNow, dirtyBox);
	if (liveBox) {
		const debt = trailFadeDebtRef.current + dtMs;
		const fadeA = trailFadeAlpha(debt);
		if (fadeA >= TRAIL_FADE_MIN_ALPHA) {
			fadeTrailBox(tctx, trail, dirtyBox, w, h, fadeA);
			trailFadeDebtRef.current = 0;
		} else {
			trailFadeDebtRef.current = debt;
		}
	} else {
		trailFadeDebtRef.current = 0;
	}
}

function stampOrganicTrail(
	lc: LivingCanvasCtx,
	tctx: CanvasRenderingContext2D,
	trail: HTMLCanvasElement,
	physics: LivingPhysics,
	nodes: readonly LivingNode[],
	wallNow: number,
	trailLiveIn: boolean,
	w: number,
	h: number,
): boolean {
	const { glowAtP, trailClearedRef, trailDirtyRef, trailLiveUntilRef, viewportRef } = lc;

	let trailLive = trailLiveIn;
	const vp = viewportRef.current;
	const dirty = trailDirtyRef.current;
	tctx.globalCompositeOperation = "lighter";
	applyTrailWorldTransform(tctx, trail, w, h, vp);
	let stamped = 0;
	let sx0 = Number.POSITIVE_INFINITY;
	let sy0 = Number.POSITIVE_INFINITY;
	let sx1 = Number.NEGATIVE_INFINITY;
	let sy1 = Number.NEGATIVE_INFINITY;
	for (let i = 0; i < nodes.length; i++) {
		const n = nodes[i];
		if (!n || n.kind !== "agent") continue;
		const a = physics.actor(n.id);
		if (!a) continue;
		const r = Math.max(4, a.r * 1.6);
		const sprite = glowAtP(
			hueForNode("agent", n.lastDecision),
			r,
			keepsDecisionHue(n.lastDecision),
		);
		if (!sprite) continue;
		tctx.globalAlpha = clamp01(0.22 + 0.4 * a.vitality);
		tctx.drawImage(sprite, a.x - r, a.y - r, r * 2, r * 2);
		stamped++;
		sx0 = Math.min(sx0, (a.x - r) * vp.scale + vp.tx);
		sy0 = Math.min(sy0, (a.y - r) * vp.scale + vp.ty);
		sx1 = Math.max(sx1, (a.x + r) * vp.scale + vp.tx);
		sy1 = Math.max(sy1, (a.y + r) * vp.scale + vp.ty);
	}
	tctx.globalCompositeOperation = "source-over";
	tctx.globalAlpha = 1;
	if (stamped > 0) {
		addTrailDirty(dirty, wallNow, sx0, sy0, sx1, sy1);
		trailLiveUntilRef.current = wallNow + TRAIL_LIVE_ORGANIC_MS;
		trailClearedRef.current = false;
		trailLive = true;
	} else if (!trailLive && !trailClearedRef.current) {
		tctx.setTransform(1, 0, 0, 1, 0, 0);
		tctx.clearRect(0, 0, trail.width, trail.height);
		resetTrailDirty(dirty);
		trailClearedRef.current = true;
	}
	return trailLive;
}

function organicTrailLayer(
	lc: LivingCanvasCtx,
	physics: LivingPhysics,
	nodes: readonly LivingNode[],
	flags: QualityFlags,
	reduced: boolean,
	dtMs: number,
	w: number,
	h: number,
): boolean {
	const { trailDirtyRef, trailLiveUntilRef, trailRef, wallRef } = lc;

	const trailsOn = !reduced && flags.trails;
	const trail = trailRef.current;
	const tctx = trail ? trail.getContext("2d") : null;
	const wallNow = wallRef.current;
	let trailLive = wallNow < trailLiveUntilRef.current;
	const dirty = trailDirtyRef.current;
	if (tctx && trail) {
		if (reduced) {
			tctx.setTransform(1, 0, 0, 1, 0, 0);
			tctx.globalCompositeOperation = "source-over";
			tctx.globalAlpha = 1;
			tctx.clearRect(0, 0, trail.width, trail.height);
			resetTrailDirty(dirty);
		} else if (trailsOn) {
			fadeOrganicTrail(lc, tctx, trail, trailLive, wallNow, dtMs, w, h);
			trailLive = stampOrganicTrail(lc, tctx, trail, physics, nodes, wallNow, trailLive, w, h);
		}
	}
	return trailLive;
}

function organicMainPass(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	flags: QualityFlags,
	reduced: boolean,
	trailLive: boolean,
	w: number,
	h: number,
	dpr: number,
): CullRect {
	const { cullRef, trailBoxRef, trailDirtyRef, trailRef, viewportRef, wallRef } = lc;

	const trailsOn = !reduced && flags.trails;
	const trail = trailRef.current;
	const wallNow = wallRef.current;
	const vp = viewportRef.current;
	const dirty = trailDirtyRef.current;
	const dirtyBox = trailBoxRef.current;
	ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
	ctx.globalCompositeOperation = "source-over";
	ctx.globalAlpha = 1;
	ctx.clearRect(0, 0, w, h);
	if (trail && trailsOn && trailLive) {
		if (trailDrawBox(dirty, wallNow, dirtyBox)) {
			blitTrailBox(ctx, trail, dirtyBox, w, h);
		}
	}

	applyWorldTransform(ctx, dpr, vp);
	const cull = setVisibleWorldRect(cullRef.current, vp, w, h, CULL_PAD_PX);
	return cull;
}

type PhysPoint = NonNullable<ReturnType<LivingPhysics["get"]>>;
type PhysActor = NonNullable<ReturnType<LivingPhysics["actor"]>>;
type ActorBeam = NonNullable<PhysActor["beam"]>;
type ModelNow = NonNullable<LivingCanvasCtx["modelRef"]["current"]>;
type ExpressionNow = ReturnType<ModelNow["agentExpressions"]>[number];
type BubbleSlotNow = ReturnType<typeof newBubbleSlot>;
type BubbleTextNow = NonNullable<ReturnType<LivingCanvasCtx["bubbleTextRef"]["current"]["get"]>>;
type FloatPoolNow = NonNullable<LivingCanvasCtx["floatPoolRef"]["current"]>;
type FloatSlot = NonNullable<FloatPoolNow["slots"][number]>;
type PlanNow = LivingCanvasCtx["dotPlanRef"]["current"];

function emphasisMulFor(lc: LivingCanvasCtx, n: LivingNode, searchActive: boolean): number {
	const { emphasisKindsRef, searchMatchesRef } = lc;
	return isEmphasized(n, emphasisKindsRef.current, searchMatchesRef.current, searchActive)
		? 1
		: DIM_ALPHA_FACTOR;
}

function searchIsActive(lc: LivingCanvasCtx): boolean {
	return lc.searchQueryRef.current.trim().length > 0;
}

function nodeIconSize(r: number, bloom: number): number {
	return Math.max(
		ICON_MIN_PX,
		Math.min(ICON_MIN_PX + ICON_SIZE_SLOTS - 1, Math.round(r * 2.3 * bloom)),
	);
}

function kindIndexOf(lc: LivingCanvasCtx, n: LivingNode): number {
	const kindIdx = ICON_KINDS.indexOf(iconKindFor(n, lc.parentsRef.current.has(n.id)));
	return kindIdx < 0 ? 0 : kindIdx;
}

function pushBranch(plan: PlanNow, physics: LivingPhysics, n: LivingNode, cull: CullRect): void {
	if (!n.parentId) return;
	if (physics.isDiscLeaf(n.id)) return;
	const a = physics.get(n.parentId);
	const b = physics.get(n.id);
	if (!a || !b) return;
	const alpha = edgeAlpha("contains", 1, Math.max(a.vitality, b.vitality));
	if (alpha <= 0.003) return;
	const bowPad = (Math.abs(b.x - a.x) + Math.abs(b.y - a.y)) * ORGANIC_EDGE_BOW + 2;
	if (
		!cullBoxVisible(
			cull,
			Math.min(a.x, b.x) - bowPad,
			Math.min(a.y, b.y) - bowPad,
			Math.max(a.x, b.x) + bowPad,
			Math.max(a.y, b.y) + bowPad,
		)
	) {
		return;
	}
	const trunk = (n.depth ?? 0) <= 1;
	pushBatchItem(plan, trunk ? 1 : 0, batchAlphaBucket(alpha, BRANCH_ALPHA_MAX), a.x, a.y, b.x, b.y);
}

function organicBranches(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	physics: LivingPhysics,
	nodes: readonly LivingNode[],
	palette: Palette,
	flags: QualityFlags,
	cull: CullRect,
): void {
	const { branchPlanRef } = lc;
	ctx.lineCap = "round";
	const branchPlan = branchPlanRef.current;
	resetBatchPlan(branchPlan);
	for (let i = 0; i < nodes.length; i++) {
		const n = nodes[i];
		if (!n) continue;
		pushBranch(branchPlan, physics, n, cull);
	}
	flushBranchBatch(ctx, branchPlan, palette, flags.branchBloom);
}

function relationInFocus(
	e: LivingEdge,
	hoverId: string | null,
	selectedId: string | null,
	searchMatchesNow: ReadonlySet<string>,
	searchActiveNow: boolean,
): boolean {
	if (e.from === hoverId || e.to === hoverId) return true;
	if (e.from === selectedId || e.to === selectedId) return true;
	return searchActiveNow && (searchMatchesNow.has(e.from) || searchMatchesNow.has(e.to));
}

function strokeRelation(
	ctx: CanvasRenderingContext2D,
	a: PhysPoint,
	b: PhysPoint,
	palette: Palette,
): void {
	const dx = b.x - a.x;
	const dy = b.y - a.y;
	ctx.beginPath();
	ctx.moveTo(a.x, a.y);
	ctx.quadraticCurveTo(
		(a.x + b.x) / 2 - dy * ORGANIC_EDGE_BOW,
		(a.y + b.y) / 2 + dx * ORGANIC_EDGE_BOW,
		b.x,
		b.y,
	);
	ctx.strokeStyle = palette.accent;
	ctx.globalAlpha = 0.55 * 0.4;
	ctx.lineWidth = BRANCH_BLOOM_PX;
	ctx.stroke();
	ctx.globalAlpha = 0.55;
	ctx.lineWidth = BRANCH_CORE_PX;
	ctx.stroke();
}

function organicRelations(
	ctx: CanvasRenderingContext2D,
	physics: LivingPhysics,
	edges: readonly LivingEdge[],
	palette: Palette,
	hoverId: string | null,
	selectedId: string | null,
	searchMatchesNow: ReadonlySet<string>,
	searchActiveNow: boolean,
): void {
	const focusActive = hoverId !== null || selectedId !== null || searchActiveNow;
	if (!focusActive) return;
	for (let i = 0; i < edges.length; i++) {
		const e = edges[i];
		if (!e || e.kind === "contains") continue;
		if (!relationInFocus(e, hoverId, selectedId, searchMatchesNow, searchActiveNow)) {
			continue;
		}
		const a = physics.get(e.from);
		const b = physics.get(e.to);
		if (!a || !b) continue;
		strokeRelation(ctx, a, b, palette);
	}
}

function glowAllowedFor(
	flags: QualityFlags,
	n: LivingNode,
	p: PhysPoint,
	active: boolean,
): boolean {
	return nodeGlowAllowed(
		flags,
		active,
		flags.glowAll || n.heat >= GLOW_HOT_HEAT || p.vitality >= GLOW_HOT_VITALITY,
	);
}

function drawNodeGlow(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	physics: LivingPhysics,
	n: LivingNode,
	p: PhysPoint,
	flags: QualityFlags,
	reduced: boolean,
	active: boolean,
	searchActive: boolean,
): void {
	const { glowAtP, viewportRef } = lc;
	if (!glowAllowedFor(flags, n, p, active)) return;
	const alpha =
		nodeGlowAlpha(p.vitality, n.heat, active, p.fade, p.dormant) *
		emphasisMulFor(lc, n, searchActive);
	if (alpha <= 0.003) return;
	const bloom = reduced ? 1 : bloomScale(p.age);
	const gr = nodeGlowRadius(p.r, p.vitality, bloom, physics.isDiscLeaf(n.id));
	if (gr * viewportRef.current.scale * 2 < GLOW_MIN_SCREEN_PX) return;
	const glow = glowAtP(hueForNode(n.kind, n.lastDecision), gr, keepsDecisionHue(n.lastDecision));
	if (!glow) return;
	ctx.globalAlpha = alpha;
	ctx.drawImage(glow, p.x - gr, p.y - gr, gr * 2, gr * 2);
}

function organicGlow(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	physics: LivingPhysics,
	nodes: readonly LivingNode[],
	flags: QualityFlags,
	reduced: boolean,
	cull: CullRect,
): void {
	const { hoverIdRef, selectedIdRef } = lc;
	const hoverId = hoverIdRef.current;
	const selectedId = selectedIdRef.current;
	const searchActive = searchIsActive(lc);
	ctx.globalCompositeOperation = "lighter";
	for (let i = 0; i < nodes.length; i++) {
		const n = nodes[i];
		if (!n) continue;
		const p = physics.get(n.id);
		if (!p) continue;
		if (!cullDiscVisible(cull, p.x, p.y, p.r * 5 + CULL_NODE_EXTRA_PX)) {
			continue;
		}
		const active = n.id === hoverId || n.id === selectedId;
		drawNodeGlow(lc, ctx, physics, n, p, flags, reduced, active, searchActive);
	}
	ctx.globalCompositeOperation = "source-over";
}

function prepareBatched(lc: LivingCanvasCtx, count: number): Uint8Array {
	const { batchedRef } = lc;
	let batched = batchedRef.current;
	if (batched.length < count) {
		batched = new Uint8Array(Math.max(count, batched.length * 2));
		batchedRef.current = batched;
	} else {
		batched.fill(0, 0, count);
	}
	return batched;
}

function organicDotPrepass(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	physics: LivingPhysics,
	nodes: readonly LivingNode[],
	palette: Palette,
	flags: QualityFlags,
	reduced: boolean,
	cull: CullRect,
): void {
	const { dotPlanRef, hoverIdRef, selectedIdRef } = lc;
	const hoverId = hoverIdRef.current;
	const selectedId = selectedIdRef.current;
	const searchActive = searchIsActive(lc);
	ctx.font = LABEL_FONT;
	ctx.textAlign = "center";
	ctx.textBaseline = "middle";
	const batched = prepareBatched(lc, nodes.length);
	const dotPlan = dotPlanRef.current;
	resetBatchPlan(dotPlan);
	for (let i = 0; i < nodes.length; i++) {
		const n = nodes[i];
		if (!n) continue;
		const p = physics.get(n.id);
		if (!p) continue;
		if (!cullDiscVisible(cull, p.x, p.y, p.r * 5 + CULL_NODE_EXTRA_PX)) {
			batched[i] = 1;
			continue;
		}
		if (n.kind === "agent") continue;
		if (n.id === hoverId || n.id === selectedId) continue;
		if (pushDotNode(lc, dotPlan, palette, physics, flags, reduced, n, p, searchActive)) {
			batched[i] = 1;
		}
	}
	flushDotBatch(ctx, dotPlan);
}

function pushDotNode(
	lc: LivingCanvasCtx,
	plan: PlanNow,
	palette: Palette,
	physics: LivingPhysics,
	flags: QualityFlags,
	reduced: boolean,
	n: LivingNode,
	p: PhysPoint,
	searchActive: boolean,
): boolean {
	if (physics.isDiscLeaf(n.id)) {
		return pushLeafDot(lc, plan, palette, reduced, n, p, searchActive);
	}
	if (!dormantDrawsAsDot(flags, p.dormant, false, false, n.tree === "repo")) {
		return false;
	}
	return pushDormantDot(lc, plan, palette, reduced, n, p, searchActive);
}

function pushDormantDot(
	lc: LivingCanvasCtx,
	plan: PlanNow,
	palette: Palette,
	reduced: boolean,
	n: LivingNode,
	p: PhysPoint,
	searchActive: boolean,
): boolean {
	const popBloom = reduced ? 1 : bloomScale(p.age);
	const spriteSize = nodeIconSize(p.r, popBloom);
	const dormantGroup = batchGroup(
		plan,
		leafDotColor(palette, decisionColorSlot(n), kindIndexOf(lc, n)),
	);
	if (dormantGroup < 0) return false;
	pushBatchItem(
		plan,
		dormantGroup,
		batchAlphaBucket(
			nodeBodyAlpha(p.vitality, n.heat, false, p.fade, true) * emphasisMulFor(lc, n, searchActive),
		),
		p.x,
		p.y,
		Math.max(DORMANT_DOT_MIN_PX, spriteSize * DORMANT_DOT_SCALE),
		0,
	);
	return true;
}

function pushLeafDot(
	lc: LivingCanvasCtx,
	plan: PlanNow,
	palette: Palette,
	reduced: boolean,
	n: LivingNode,
	p: PhysPoint,
	searchActive: boolean,
): boolean {
	const bloom = reduced ? 1 : bloomScale(p.age);
	const alpha =
		nodeBodyAlpha(p.vitality, n.heat, false, p.fade, p.dormant) *
		emphasisMulFor(lc, n, searchActive);
	const dotR = Math.max(1.5, p.r * bloom * DISC_LEAF_DOT_SCALE);
	const group = batchGroup(
		plan,
		p.dormant ? palette.dim : leafDotColor(palette, decisionColorSlot(n), kindIndexOf(lc, n)),
	);
	if (group < 0) return false;
	pushBatchItem(plan, group, batchAlphaBucket(alpha), p.x, p.y, dotR, 0);
	return true;
}

function drawRepoRing(
	ctx: CanvasRenderingContext2D,
	palette: Palette,
	p: PhysPoint,
	bloom: number,
	emphasisMul: number,
): void {
	const ring = (p.r + 9) * bloom;
	ctx.globalAlpha = clamp01(0.28 + 0.42 * p.vitality) * emphasisMul * p.fade;
	ctx.strokeStyle = palette.classColors[HOST_CLASS_IDX] ?? palette.accent;
	ctx.lineWidth = 1.2;
	ctx.beginPath();
	ctx.arc(p.x, p.y, Math.max(2, ring), 0, Math.PI * 2);
	ctx.stroke();
}

function drawActorBot(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	n: LivingNode,
	p: PhysPoint,
	size: number,
	alpha: number,
	reduced: boolean,
	nowMs: number,
	dpr: number,
): boolean {
	const lookIdx = lookIndexForAgent(n.id);
	const bot = readySigmabotSprite(lookIdx, size, dpr);
	if (!bot) return false;
	ctx.globalAlpha = alpha;
	const drewBot = drawSigmabotSprite(ctx, bot, p.x, p.y, size, lookIdx, nowMs, reduced);
	if (drewBot) {
		applyWorldTransform(ctx, dpr, lc.viewportRef.current);
	}
	return drewBot;
}

function drawIconBody(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	n: LivingNode,
	p: PhysPoint,
	size: number,
	colorSlot: number,
	active: boolean,
	emphasisMul: number,
	reduced: boolean,
	nowMs: number,
	dpr: number,
): void {
	const alpha = nodeBodyAlpha(p.vitality, n.heat, active, p.fade, p.dormant) * emphasisMul;
	if (n.kind === "agent" && drawActorBot(lc, ctx, n, p, size, alpha, reduced, nowMs, dpr)) {
		return;
	}
	const sprite = lc.spriteAt(kindIndexOf(lc, n), size, colorSlot);
	if (!sprite) return;
	ctx.globalAlpha = alpha;
	ctx.drawImage(sprite, p.x - size / 2, p.y - size / 2, size, size);
}

function drawLeafDotBody(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	palette: Palette,
	n: LivingNode,
	p: PhysPoint,
	bloom: number,
	colorSlot: number,
	emphasisMul: number,
): void {
	const dotR = Math.max(1.5, p.r * bloom * DISC_LEAF_DOT_SCALE);
	ctx.globalAlpha = nodeBodyAlpha(p.vitality, n.heat, false, p.fade, p.dormant) * emphasisMul;
	ctx.fillStyle = p.dormant ? palette.dim : leafDotColor(palette, colorSlot, kindIndexOf(lc, n));
	ctx.beginPath();
	ctx.arc(p.x, p.y, dotR, 0, Math.PI * 2);
	ctx.fill();
}

function drawActorBadges(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	palette: Palette,
	n: LivingNode,
	p: PhysPoint,
	size: number,
	emphasisMul: number,
): void {
	if (n.harness) {
		ctx.globalAlpha = clamp01(0.5 + 0.45 * p.vitality) * emphasisMul * p.fade;
		ctx.fillStyle = palette.fg;
		ctx.fillText(clientGlyph(n.harness), p.x - size * 0.52, p.y - size * 0.46);
	}
	const glyphIdx = OS_GLYPHS.indexOf(osGlyphFor(n.os));
	const osPx = Math.max(OS_MIN_PX, Math.round(size * 0.42));
	const osSprite = lc.osSpriteAt(glyphIdx < 0 ? 3 : glyphIdx, osPx);
	if (!osSprite) return;
	ctx.globalAlpha = clamp01(0.42 + 0.4 * p.vitality) * emphasisMul * p.fade;
	ctx.drawImage(osSprite, p.x + size * 0.34, p.y + size * 0.16, osPx, osPx);
}

function drawOrganicBody(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	physics: LivingPhysics,
	palette: Palette,
	n: LivingNode,
	p: PhysPoint,
	active: boolean,
	reduced: boolean,
	nowMs: number,
	dpr: number,
	searchActive: boolean,
): void {
	const emphasisMul = emphasisMulFor(lc, n, searchActive);
	const bloom = reduced ? 1 : bloomScale(p.age);
	if (n.tree === "repo") drawRepoRing(ctx, palette, p, bloom, emphasisMul);
	const size = nodeIconSize(p.r, bloom);
	const colorSlot = active ? 3 : decisionColorSlot(n);
	if (!active && physics.isDiscLeaf(n.id)) {
		drawLeafDotBody(lc, ctx, palette, n, p, bloom, colorSlot, emphasisMul);
	} else {
		drawIconBody(lc, ctx, n, p, size, colorSlot, active, emphasisMul, reduced, nowMs, dpr);
	}
	if (n.kind === "agent") {
		drawActorBadges(lc, ctx, palette, n, p, size, emphasisMul);
	}
}

function organicBodies(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	physics: LivingPhysics,
	nodes: readonly LivingNode[],
	palette: Palette,
	reduced: boolean,
	nowMs: number,
	dpr: number,
): void {
	const { batchedRef, hoverIdRef, selectedIdRef } = lc;
	const hoverId = hoverIdRef.current;
	const selectedId = selectedIdRef.current;
	const searchActive = searchIsActive(lc);
	const batched = batchedRef.current;
	for (let i = 0; i < nodes.length; i++) {
		if (batched[i] === 1) continue;
		const n = nodes[i];
		if (!n) continue;
		const p = physics.get(n.id);
		if (!p) continue;
		const active = n.id === hoverId || n.id === selectedId;
		drawOrganicBody(lc, ctx, physics, palette, n, p, active, reduced, nowMs, dpr, searchActive);
	}
}

function bubbleTextEntryFor(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	model: ModelNow,
	e: ExpressionNow,
): BubbleTextNow {
	const textCache = lc.bubbleTextRef.current;
	let entry = textCache.get(e.agentId);
	if (!entry || entry.sinceMs !== e.sinceMs) {
		const targetNode = e.targetId !== undefined ? model.nodeById(e.targetId) : undefined;
		const text = bubbleTextFor(e, targetNode?.path ?? targetNode?.label);
		entry = {
			sinceMs: e.sinceMs,
			text,
			textW: ctx.measureText(text).width,
		};
		textCache.set(e.agentId, entry);
	}
	return entry;
}

function layoutBubble(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	physics: LivingPhysics,
	palette: Palette,
	model: ModelNow,
	e: ExpressionNow,
	reduced: boolean,
	nowMs: number,
	index: number,
): BubbleSlotNow | null {
	const a = physics.actor(e.agentId);
	if (!a) return null;
	const alpha = bubbleAlpha(nowMs, e.sinceMs, e.activeUntilMs);
	if (alpha <= 0.01) return null;
	const age = nowMs - e.sinceMs;
	const entry = bubbleTextEntryFor(lc, ctx, model, e);
	const bubbles = lc.bubblesRef.current;
	const slot = bubbles[index] ?? newBubbleSlot();
	bubbles[index] = slot;
	const shake = reduced ? 0 : bubbleShakeOffsetPx(age, e.decision === "block");
	slot.agentId = e.agentId;
	slot.text = entry.text;
	slot.w = entry.textW + BUBBLE_PAD_X * 2;
	slot.tipX = a.x + shake;
	slot.tipY = a.y - a.r - BUBBLE_GAP_PX;
	slot.alpha = alpha * a.fade;
	slot.scale = reduced ? 1 : bubbleScale(age);
	slot.color = bubbleColorFor(palette, e.decision);
	slot.blocked = e.decision === "block";
	return slot;
}

function reserveBubbleBox(
	labelBoxes: number[],
	labelBoxCount: number,
	slot: BubbleSlotNow,
): number {
	const bw = slot.w;
	const bh = BUBBLE_H + BUBBLE_TAIL_H;
	const bx0 = slot.tipX - bw / 2;
	const by0 = slot.tipY - bh;
	if (!labelBoxFits(labelBoxes, labelBoxCount, bx0, by0, bx0 + bw, by0 + bh)) {
		return labelBoxCount;
	}
	return pushLabelBox(labelBoxes, labelBoxCount, bx0, by0, bx0 + bw, by0 + bh);
}

function organicBubbleGeometry(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	physics: LivingPhysics,
	palette: Palette,
	reduced: boolean,
	nowMs: number,
	labelBoxCountIn: number,
): number {
	const { bubbleCountRef, bubbleTextRef, labelBoxesRef, modelRef } = lc;
	let labelBoxCount = labelBoxCountIn;
	const labelBoxes = labelBoxesRef.current;
	let bubbleCount = 0;
	const model = modelRef.current;
	if (model) {
		const expressions = model.agentExpressions(nowMs);
		const textCache = bubbleTextRef.current;
		if (textCache.size > BUBBLE_TEXT_CACHE_MAX) textCache.clear();
		for (let i = 0; i < expressions.length; i++) {
			const e = expressions[i];
			if (!e) continue;
			const slot = layoutBubble(lc, ctx, physics, palette, model, e, reduced, nowMs, bubbleCount);
			if (!slot) continue;
			bubbleCount++;
			labelBoxCount = reserveBubbleBox(labelBoxes, labelBoxCount, slot);
		}
	}
	bubbleCountRef.current = bubbleCount;
	return labelBoxCount;
}

function labelTierOf(n: LivingNode): number {
	if (n.kind === "agent") return 0;
	return n.tree === "repo" || n.tree === "dir" ? 1 : 2;
}

function isNodeNamed(
	n: LivingNode,
	p: PhysPoint,
	active: boolean,
	idleMs: number,
	scale: number,
): boolean {
	return n.kind === "agent"
		? shouldLabel(n.kind, active, idleMs, scale)
		: shouldLabelTree(n.tree, active, idleMs, p.dormant);
}

function paintLabelPill(
	ctx: CanvasRenderingContext2D,
	palette: Palette,
	p: PhysPoint,
	active: boolean,
	emphasisMul: number,
	bx0: number,
	ly: number,
	pw: number,
): void {
	ctx.globalAlpha = (active ? 0.92 : 0.7) * emphasisMul * p.fade;
	ctx.fillStyle = palette.pill;
	ctx.beginPath();
	ctx.roundRect(bx0, ly, pw, LABEL_PILL_H, 4);
	ctx.fill();
	if (active) {
		ctx.strokeStyle = palette.accent;
		ctx.lineWidth = 1;
		ctx.stroke();
	}
}

function paintLabelText(
	ctx: CanvasRenderingContext2D,
	palette: Palette,
	n: LivingNode,
	p: PhysPoint,
	text: string,
	active: boolean,
	emphasisMul: number,
	bx0: number,
	ly: number,
	pw: number,
): void {
	const role = n.tree;
	ctx.globalAlpha = (active ? 0.95 : clamp01(0.5 + 0.4 * p.vitality)) * emphasisMul * p.fade;
	ctx.fillStyle = active
		? palette.fg
		: role === "repo"
			? canvasTextFill(palette.classColors[HOST_CLASS_IDX] ?? palette.fg, palette.fg)
			: palette.dim;
	ctx.fillText(text, bx0 + pw / 2, ly + LABEL_PILL_H / 2 + 0.5);
}

function drawNodeLabel(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	physics: LivingPhysics,
	palette: Palette,
	n: LivingNode,
	p: PhysPoint,
	text: string,
	active: boolean,
	reduced: boolean,
	cull: CullRect,
	labelBoxCount: number,
	searchActive: boolean,
): number {
	const labelBoxes = lc.labelBoxesRef.current;
	const emphasisMul = emphasisMulFor(lc, n, searchActive);
	const bloom = reduced ? 1 : bloomScale(p.age);
	const size = nodeIconSize(p.r, bloom);
	const tw = lc.labelWidthsRef.current.get(n.id) ?? 0;
	const pw = tw + LABEL_PILL_PAD_X * 2;
	const beside = physics.isDiscLeaf(n.id);
	const ly = beside ? p.y - LABEL_PILL_H / 2 : p.y + size * 0.5 + 6;
	const bx0 = beside ? p.x + size * 0.5 + 4 : p.x - pw / 2;
	const bx1 = bx0 + pw;
	if (!cullBoxVisible(cull, bx0, ly, bx1, ly + LABEL_PILL_H)) return -1;
	if (!labelBoxFits(labelBoxes, labelBoxCount, bx0, ly, bx1, ly + LABEL_PILL_H)) {
		return -1;
	}
	const next = pushLabelBox(labelBoxes, labelBoxCount, bx0, ly, bx1, ly + LABEL_PILL_H);
	paintLabelPill(ctx, palette, p, active, emphasisMul, bx0, ly, pw);
	paintLabelText(ctx, palette, n, p, text, active, emphasisMul, bx0, ly, pw);
	return next;
}

function namedLabelText(
	lc: LivingCanvasCtx,
	n: LivingNode,
	p: PhysPoint,
	active: boolean,
	nowMs: number,
	labelBoxCount: number,
	limit: number,
): string | undefined {
	const scale = lc.viewportRef.current.scale;
	if (!isNodeNamed(n, p, active, nowMs - n.lastSeenMs, scale)) return undefined;
	if (labelBoxCount >= limit) return undefined;
	return lc.labelsRef.current.get(n.id);
}

function labelTierPass(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	physics: LivingPhysics,
	nodes: readonly LivingNode[],
	palette: Palette,
	reduced: boolean,
	nowMs: number,
	cull: CullRect,
	tier: number,
	labelBoxCountIn: number,
	limit: number,
	searchActive: boolean,
): number {
	const { hoverIdRef, selectedIdRef } = lc;
	const hoverId = hoverIdRef.current;
	const selectedId = selectedIdRef.current;
	let labelBoxCount = labelBoxCountIn;
	for (let i = 0; i < nodes.length; i++) {
		const n = nodes[i];
		if (!n) continue;
		if (labelTierOf(n) !== tier) continue;
		const p = physics.get(n.id);
		if (!p) continue;
		const active = n.id === hoverId || n.id === selectedId;
		const text = namedLabelText(lc, n, p, active, nowMs, labelBoxCount, limit);
		if (!text) continue;
		const next = drawNodeLabel(
			lc,
			ctx,
			physics,
			palette,
			n,
			p,
			text,
			active,
			reduced,
			cull,
			labelBoxCount,
			searchActive,
		);
		if (next >= 0) labelBoxCount = next;
	}
	return labelBoxCount;
}

function organicLabels(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	physics: LivingPhysics,
	nodes: readonly LivingNode[],
	palette: Palette,
	reduced: boolean,
	nowMs: number,
	cull: CullRect,
	labelBoxCountIn: number,
): void {
	const cap = labelCap(nodes.length, lc.viewportRef.current.scale);
	const limit = labelBoxCountIn + cap;
	const searchActive = searchIsActive(lc);
	let labelBoxCount = labelBoxCountIn;
	for (let tier = 0; tier < 3; tier++) {
		labelBoxCount = labelTierPass(
			lc,
			ctx,
			physics,
			nodes,
			palette,
			reduced,
			nowMs,
			cull,
			tier,
			labelBoxCount,
			limit,
			searchActive,
		);
	}
}

function drawBeamCharge(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	a: PhysActor,
	beam: ActorBeam,
	elapsed: number,
	charge: number,
): void {
	const t = laserChargeT(elapsed, charge);
	const cr = laserChargeRadiusPx(t);
	const spark = lc.glowAtP(decisionHue(beam.decision), cr * 2, true);
	if (!spark) return;
	ctx.globalAlpha = clamp01(0.35 + 0.6 * t);
	ctx.drawImage(spark, a.x - cr, a.y - cr, cr * 2, cr * 2);
}

function drawBeamImpact(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	beam: ActorBeam,
	target: PhysPoint,
	p: number,
	reduced: boolean,
): void {
	const boost = reduced ? 0.6 : beamTargetBoost(p);
	if (boost > 0.01) {
		const fr = Math.max(4, target.r * (2.6 + 2.4 * boost));
		const flash = lc.glowAtP(decisionHue(beam.decision), fr, true);
		if (flash) {
			ctx.globalAlpha = clamp01(0.55 * boost);
			ctx.drawImage(flash, target.x - fr, target.y - fr, fr * 2, fr * 2);
		}
	}
	const ringR = flashRingRadius(p, target.r + 3);
	const ringA = flashRingAlpha(p);
	if (ringA > 0.003) {
		ctx.globalAlpha = ringA;
		ctx.lineWidth = 1.6;
		ctx.beginPath();
		ctx.arc(target.x, target.y, ringR, 0, Math.PI * 2);
		ctx.stroke();
	}
}

function drawBeamFire(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	palette: Palette,
	a: PhysActor,
	beam: ActorBeam,
	target: PhysPoint,
	elapsed: number,
	charge: number,
	life: number,
	reduced: boolean,
): number {
	const p = reduced ? BEAM_STATIC_PROGRESS : beamFireProgress(elapsed, charge, life);
	const alpha = beamAlpha(p);
	if (alpha <= 0.003) return 0;
	const headT = beamHeadT(p);
	const hx = a.x + (target.x - a.x) * headT;
	const hy = a.y + (target.y - a.y) * headT;
	ctx.strokeStyle = palette.verdict[beam.decision] ?? beamColor(beam.decision);
	ctx.beginPath();
	ctx.moveTo(a.x, a.y);
	ctx.lineTo(hx, hy);
	ctx.globalAlpha = alpha * BEAM_GLOW_ALPHA_MUL;
	ctx.lineWidth = beamGlowWidthPx(p);
	ctx.stroke();
	ctx.globalAlpha = alpha;
	ctx.lineWidth = beamWidthPx(p);
	ctx.stroke();
	if (headT >= 1) drawBeamImpact(lc, ctx, beam, target, p, reduced);
	return 1;
}

function drawActorBeam(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	physics: LivingPhysics,
	palette: Palette,
	n: LivingNode,
	reduced: boolean,
	clock: number,
): number {
	const a = physics.actor(n.id);
	if (!a || !a.beam) return 0;
	const target = physics.get(a.beam.to);
	if (!target) return 0;
	const life = a.beam.lifeMs > 0 ? a.beam.lifeMs : BEAM_DRAW_LIFE_MS;
	const charge = a.beam.chargeMs > 0 ? a.beam.chargeMs : LASER_CHARGE_MS;
	const elapsed = clock - a.beam.startedAt;
	const phase = reduced ? "fire" : laserPhase(elapsed, charge, life);
	if (phase === "done") return 0;
	if (phase === "charge") {
		drawBeamCharge(lc, ctx, a, a.beam, elapsed, charge);
		return 1;
	}
	return drawBeamFire(lc, ctx, palette, a, a.beam, target, elapsed, charge, life, reduced);
}

function organicBeams(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	physics: LivingPhysics,
	nodes: readonly LivingNode[],
	palette: Palette,
	reduced: boolean,
	clock: number,
): void {
	ctx.globalCompositeOperation = "lighter";
	ctx.lineCap = "round";
	let liveBeams = 0;
	for (let i = 0; i < nodes.length; i++) {
		const n = nodes[i];
		if (!n || n.kind !== "agent") continue;
		liveBeams += drawActorBeam(lc, ctx, physics, palette, n, reduced, clock);
	}
	ctx.globalCompositeOperation = "source-over";
	lc.liveBeamsRef.current = liveBeams;
}

function drawFloatRemoved(
	ctx: CanvasRenderingContext2D,
	palette: Palette,
	f: FloatSlot,
	p: PhysPoint,
	removedY: number,
	scale: number,
): void {
	const removedText = `−${f.removed}`;
	const removedW = ctx.measureText(removedText).width;
	ctx.fillStyle = palette.deny;
	ctx.fillRect(p.x - removedW / 2, removedY + Math.ceil(5 * scale), removedW, 2);
	ctx.fillStyle = canvasTextFill(palette.deny, palette.fg);
	ctx.fillText(removedText, p.x, removedY);
}

function drawFloat(
	ctx: CanvasRenderingContext2D,
	palette: Palette,
	f: FloatSlot,
	p: PhysPoint,
	nowMs: number,
	curFont: string,
): string {
	const prog = floatProgress(nowMs - f.startedAt, f.lifeMs);
	const alpha = floatAlpha(prog);
	if (alpha <= 0.01) return curFont;
	const scale = floatScale(f.added, f.removed);
	const font = scale > 1 ? FLOAT_CRIT_FONT : FLOAT_FONT;
	if (font !== curFont) ctx.font = font;
	const baseY = p.y - p.r - 8 - floatRiseOffsetPx(prog) * scale;
	const both = f.added > 0 && f.removed > 0;
	ctx.globalAlpha = alpha;
	if (f.added > 0) {
		ctx.fillStyle = palette.ok;
		ctx.fillText(`+${f.added}`, p.x, both ? baseY - FLOAT_PAIR_GAP_PX * scale : baseY);
	}
	if (f.removed > 0) {
		const removedY = both ? baseY + FLOAT_PAIR_GAP_PX * scale : baseY;
		drawFloatRemoved(ctx, palette, f, p, removedY, scale);
	}
	return font;
}

function organicFloats(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	physics: LivingPhysics,
	palette: Palette,
	nowMs: number,
): void {
	const pool = lc.floatPoolRef.current;
	if (!pool || pool.live <= 0) return;
	ctx.textAlign = "center";
	ctx.textBaseline = "middle";
	let curFont = "";
	const slots = pool.slots;
	for (let i = 0; i < slots.length; i++) {
		const f = slots[i];
		if (!f || !f.active) continue;
		const p = physics.get(f.nodeId);
		if (!p) continue;
		curFont = drawFloat(ctx, palette, f, p, nowMs, curFont);
	}
	ctx.font = LABEL_FONT;
}

function organicBubbles(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	palette: Palette,
): void {
	const { bubbleCountRef, bubblesRef } = lc;

	const bubbles = bubblesRef.current;
	const bubbleCount = bubbleCountRef.current;
	for (let i = 0; i < bubbleCount; i++) {
		const b = bubbles[i];
		if (!b) continue;
		ctx.save();
		ctx.translate(b.tipX, b.tipY);
		ctx.scale(b.scale, b.scale);
		const w = b.w;
		const top = -(BUBBLE_TAIL_H + BUBBLE_H);
		ctx.beginPath();
		ctx.roundRect(-w / 2, top, w, BUBBLE_H, BUBBLE_RADIUS_PX);
		ctx.moveTo(-BUBBLE_TAIL_W / 2, top + BUBBLE_H - 0.5);
		ctx.lineTo(0, 0);
		ctx.lineTo(BUBBLE_TAIL_W / 2, top + BUBBLE_H - 0.5);
		ctx.closePath();
		ctx.globalAlpha = b.alpha * 0.92;
		ctx.fillStyle = palette.pill;
		ctx.fill();
		ctx.globalAlpha = b.alpha;
		ctx.strokeStyle = b.color;
		ctx.lineWidth = b.blocked ? 1.5 : 1;
		ctx.stroke();
		ctx.fillStyle = canvasTextFill(b.color, palette.fg);
		ctx.fillText(b.text, 0, top + BUBBLE_H / 2 + 0.5);
		ctx.restore();
	}
}

function organicOverlay(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	physics: LivingPhysics,
	palette: Palette,
	reduced: boolean,
): void {
	const { drawFx, drawHoverRing, hoverIdRef, selectedIdRef } = lc;

	const hoverId = hoverIdRef.current;
	const selectedId = selectedIdRef.current;
	drawFx(ctx, physics, 0);

	drawHoverRing(ctx, physics, palette, reduced);
	if (selectedId && selectedId !== hoverId) {
		const p = physics.get(selectedId);
		if (p) {
			ctx.globalAlpha = 0.8;
			ctx.strokeStyle = palette.fg;
			ctx.lineWidth = 1.2;
			ctx.beginPath();
			ctx.arc(p.x, p.y, p.r + 9, 0, Math.PI * 2);
			ctx.stroke();
		}
	}
	ctx.globalAlpha = 1;
}

export function drawOrganic(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	nodes: readonly LivingNode[],
	edges: readonly LivingEdge[],
	dtMs: number,
	reduced: boolean,
	nowMs: number,
): void {
	const {
		physicsRef,
		paletteRef,
		sizeRef,
		tierRef,
		hoverIdRef,
		selectedIdRef,
		searchMatchesRef,
		searchQueryRef,
	} = lc;
	const physics = physicsRef.current;
	const palette = paletteRef.current;
	if (!physics || !palette) return;
	const { w, h, dpr } = sizeRef.current;
	const clock = physics.clockMs();
	const flags = qualityFlags(tierRef.current);
	const trailLive = organicTrailLayer(lc, physics, nodes, flags, reduced, dtMs, w, h);
	const cull = organicMainPass(lc, ctx, flags, reduced, trailLive, w, h, dpr);
	organicBranches(lc, ctx, physics, nodes, palette, flags, cull);
	organicRelations(
		ctx,
		physics,
		edges,
		palette,
		hoverIdRef.current,
		selectedIdRef.current,
		searchMatchesRef.current,
		searchQueryRef.current.trim().length > 0,
	);
	organicGlow(lc, ctx, physics, nodes, flags, reduced, cull);
	organicDotPrepass(lc, ctx, physics, nodes, palette, flags, reduced, cull);
	organicBodies(lc, ctx, physics, nodes, palette, reduced, nowMs, dpr);
	const boxCount = organicBubbleGeometry(lc, ctx, physics, palette, reduced, nowMs, 0);
	organicLabels(lc, ctx, physics, nodes, palette, reduced, nowMs, cull, boxCount);
	organicBeams(lc, ctx, physics, nodes, palette, reduced, clock);
	organicFloats(lc, ctx, physics, palette, nowMs);
	organicBubbles(lc, ctx, palette);
	organicOverlay(lc, ctx, physics, palette, reduced);
}
