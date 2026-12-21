import {
	AMBIENT_BATCH,
	applyTrailWorldTransform,
	applyWorldTransform,
	blitTrailBox,
	clearTrailResidue,
	CULL_NODE_EXTRA_PX,
	CULL_PAD_PX,
	decisionColorSlot,
	DIM_ALPHA_FACTOR,
	EDGE_BOW,
	fadeTrailBox,
	GLOBE_COLOR_BASE,
	GLOW_HOT_HEAT,
	ICON_KINDS,
	ICON_MIN_PX,
	ICON_SIZE_SLOTS,
	LABEL_FONT,
	LABEL_PILL_H,
	LABEL_PILL_PAD_X,
	LOD_HALO_MAX_NODES,
	LOD_LABELS_MAX_NODES,
	LOD_TAILS_MAX_ORGANISMS,
	type Palette,
	TAIL_BATCH_HUES,
	tailBatchOf,
	TRAIL_FADE_ALPHA,
	TRAIL_LIVE_LAYERED_MS,
} from "./living-canvas-shared";
import { type LivingCanvasCtx } from "./living-canvas-kit";
import { type LivingEdge, type LivingNode } from "./living-graph-model";
import { LivingLayout } from "./living-layout";
import { OrganismSystem } from "./organisms";
import {
	addTrailDirty,
	bloomScale,
	collectTrailExpired,
	cullBoxVisible,
	cullDiscVisible,
	resetTrailDirty,
	setVisibleWorldRect,
	trailDirtyUnion,
	trailDrawBox,
} from "./living-render";
import { drawSigmabotSprite, lookIndexForAgent, readySigmabotSprite } from "./living-sigmabots";
import { iconKindFor } from "./icons";
import { isEmphasized } from "./living-search";
import { nodeGlowAllowed, qualityFlags } from "./living-quality";
import { toolGlyph } from "../effects";

type LayeredOrganisms = OrganismSystem["items"];
type QualityFlags = ReturnType<typeof qualityFlags>;
type CullRect = ReturnType<typeof setVisibleWorldRect>;
type PointLike = NonNullable<ReturnType<LivingLayout["get"]>>;

function stampOrganisms(
	lc: LivingCanvasCtx,
	tctx: CanvasRenderingContext2D,
	organisms: LayeredOrganisms,
	wallNow: number,
): boolean {
	const { glowAtP, trailDirtyRef, viewportRef } = lc;
	const vp = viewportRef.current;
	let stamped = 0;
	let sx0 = Number.POSITIVE_INFINITY;
	let sy0 = Number.POSITIVE_INFINITY;
	let sx1 = Number.NEGATIVE_INFINITY;
	let sy1 = Number.NEGATIVE_INFINITY;
	for (let i = 0; i < organisms.length; i++) {
		const o = organisms[i];
		if (!o || !o.alive || o.alpha <= 0.01) continue;
		const r = Math.max(3, o.size * 2.4);
		const sprite = glowAtP(o.hue, r, true);
		if (!sprite) continue;
		tctx.globalAlpha = o.alpha * 0.45;
		tctx.drawImage(sprite, o.x - r, o.y - r, r * 2, r * 2);
		stamped++;
		sx0 = Math.min(sx0, (o.x - r) * vp.scale + vp.tx);
		sy0 = Math.min(sy0, (o.y - r) * vp.scale + vp.ty);
		sx1 = Math.max(sx1, (o.x + r) * vp.scale + vp.tx);
		sy1 = Math.max(sy1, (o.y + r) * vp.scale + vp.ty);
	}
	tctx.globalCompositeOperation = "source-over";
	tctx.globalAlpha = 1;
	if (stamped === 0) return false;
	addTrailDirty(trailDirtyRef.current, wallNow, sx0, sy0, sx1, sy1);
	return true;
}

function stampLayeredTrail(
	lc: LivingCanvasCtx,
	tctx: CanvasRenderingContext2D,
	trail: HTMLCanvasElement,
	organisms: LayeredOrganisms,
	w: number,
	h: number,
	wallNow: number,
	trailLiveIn: boolean,
): boolean {
	const { trailBoxRef, trailClearedRef, trailDirtyRef, trailLiveUntilRef, viewportRef } = lc;

	let trailLive = trailLiveIn;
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
		fadeTrailBox(tctx, trail, dirtyBox, w, h, TRAIL_FADE_ALPHA);
	}
	tctx.globalCompositeOperation = "lighter";
	applyTrailWorldTransform(tctx, trail, w, h, viewportRef.current);
	if (stampOrganisms(lc, tctx, organisms, wallNow)) {
		trailLiveUntilRef.current = wallNow + TRAIL_LIVE_LAYERED_MS;
		trailClearedRef.current = false;
		return true;
	}
	if (!trailLive && !trailClearedRef.current) {
		tctx.setTransform(1, 0, 0, 1, 0, 0);
		tctx.clearRect(0, 0, trail.width, trail.height);
		resetTrailDirty(dirty);
		trailClearedRef.current = true;
	}
	return trailLive;
}

function layeredTrailLayer(
	lc: LivingCanvasCtx,
	organisms: LayeredOrganisms,
	flags: QualityFlags,
	reduced: boolean,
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
			trailLive = stampLayeredTrail(lc, tctx, trail, organisms, w, h, wallNow, trailLive);
		}
	}
	return trailLive;
}

function layeredMainPass(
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

function layeredEdges(
	ctx: CanvasRenderingContext2D,
	layout: LivingLayout,
	edges: readonly LivingEdge[],
	palette: Palette,
	cull: CullRect,
): void {
	ctx.strokeStyle = palette.line;
	ctx.lineCap = "round";
	for (let i = 0; i < edges.length; i++) {
		const e = edges[i];
		if (!e) continue;
		const a = layout.get(e.from);
		const b = layout.get(e.to);
		if (!a || !b) continue;
		const bowPad = (Math.abs(b.x - a.x) + Math.abs(b.y - a.y)) * EDGE_BOW + 2;
		if (
			!cullBoxVisible(
				cull,
				Math.min(a.x, b.x) - bowPad,
				Math.min(a.y, b.y) - bowPad,
				Math.max(a.x, b.x) + bowPad,
				Math.max(a.y, b.y) + bowPad,
			)
		) {
			continue;
		}
		const contains = e.kind === "contains";
		ctx.globalAlpha = contains ? 0.16 : Math.min(0.28, 0.12 + Math.log2(1 + e.weight) * 0.05);
		ctx.lineWidth = contains ? 0.65 : 1;
		const dx = b.x - a.x;
		const dy = b.y - a.y;
		ctx.beginPath();
		ctx.moveTo(a.x, a.y);
		ctx.quadraticCurveTo(
			(a.x + b.x) / 2 - dy * EDGE_BOW,
			(a.y + b.y) / 2 + dx * EDGE_BOW,
			b.x,
			b.y,
		);
		ctx.stroke();
	}
}

function haloHueFor(decision: LivingNode["lastDecision"]): number {
	if (decision === "block" || decision === "force") return 4;
	return decision === "ask" ? 38 : 190;
}

function layeredHalo(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	n: LivingNode,
	p: PointLike,
	active: boolean,
	emphasisMul: number,
	flags: QualityFlags,
	reduced: boolean,
	drawHalos: boolean,
): void {
	const { breatheMsRef, glowAtP } = lc;

	if (!drawHalos) return;
	const hot = n.heat > (flags.glowAll ? 0.04 : GLOW_HOT_HEAT);
	if (!nodeGlowAllowed(flags, active, hot)) return;
	const haloR = p.r * 3 + 6;
	const glow = glowAtP(haloHueFor(n.lastDecision), haloR, true);
	if (!glow) return;
	const pulse = reduced ? 0.55 : 0.45 + 0.25 * Math.sin(breatheMsRef.current / 420 + p.x);
	ctx.globalAlpha = Math.min(0.75, (active ? 0.35 : 0) + n.heat * pulse) * emphasisMul;
	ctx.drawImage(glow, p.x - haloR, p.y - haloR, haloR * 2, haloR * 2);
}

function layeredColorSlot(
	lc: LivingCanvasCtx,
	n: LivingNode,
	active: boolean,
	iconKind: string,
): number {
	const baseSlot = active ? 3 : decisionColorSlot(n);
	const { globeSlotOf } = lc;
	return baseSlot === 0 && iconKind === "net" ? GLOBE_COLOR_BASE + globeSlotOf(n) : baseSlot;
}

function drawLayeredBot(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	n: LivingNode,
	p: PointLike,
	size: number,
	drawSize: number,
	alpha: number,
	reduced: boolean,
	nowMs: number,
	dpr: number,
): boolean {
	const lookIdx = lookIndexForAgent(n.id);
	const bot = readySigmabotSprite(lookIdx, size, dpr);
	if (!bot) return false;
	ctx.globalAlpha = alpha;
	const drewBot = drawSigmabotSprite(ctx, bot, p.x, p.y, drawSize, lookIdx, nowMs, reduced);
	if (drewBot) {
		applyWorldTransform(ctx, dpr, lc.viewportRef.current);
	}
	return drewBot;
}

function layeredIcon(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	n: LivingNode,
	p: PointLike,
	active: boolean,
	emphasisMul: number,
	reduced: boolean,
	nowMs: number,
	dpr: number,
): number {
	const { parentsRef, spriteAt } = lc;

	const parents = parentsRef.current;
	const iconKind = iconKindFor(n, parents.has(n.id));
	const kindIdx = ICON_KINDS.indexOf(iconKind);
	const size = Math.max(
		ICON_MIN_PX,
		Math.min(ICON_MIN_PX + ICON_SIZE_SLOTS - 1, Math.round(p.r * 2.3)),
	);
	const colorSlot = layeredColorSlot(lc, n, active, iconKind);
	const pop = reduced ? 1 : bloomScale(nowMs - n.firstSeenMs);
	const drawSize = size * pop;
	const alpha = (active ? 1 : 0.62 + n.heat * 0.38) * emphasisMul;
	if (
		n.kind === "agent" &&
		drawLayeredBot(lc, ctx, n, p, size, drawSize, alpha, reduced, nowMs, dpr)
	) {
		return size;
	}
	const sprite = spriteAt(kindIdx < 0 ? 0 : kindIdx, size, colorSlot);
	if (sprite) {
		ctx.globalAlpha = alpha;
		ctx.drawImage(sprite, p.x - drawSize / 2, p.y - drawSize / 2, drawSize, drawSize);
	}
	return size;
}

function layeredToolGlyph(
	ctx: CanvasRenderingContext2D,
	palette: Palette,
	n: LivingNode,
	p: PointLike,
	size: number,
	active: boolean,
	emphasisMul: number,
): void {
	if (n.kind === "tool" && (active || n.heat > 0.35)) {
		ctx.globalAlpha = (active ? 0.95 : 0.55) * emphasisMul;
		ctx.fillStyle = palette.fg;
		ctx.fillText(toolGlyph(n.label), p.x + size * 0.52, p.y - size * 0.46);
	}
}

function paintLayeredLabel(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	palette: Palette,
	n: LivingNode,
	p: PointLike,
	size: number,
	active: boolean,
	emphasisMul: number,
	text: string,
): void {
	const tw = lc.labelWidthsRef.current.get(n.id) ?? 0;
	const ly = p.y + size * 0.5 + 6;
	const pw = tw + LABEL_PILL_PAD_X * 2;
	ctx.globalAlpha = (active ? 0.92 : 0.82) * emphasisMul;
	ctx.fillStyle = palette.pill;
	ctx.beginPath();
	ctx.roundRect(p.x - pw / 2, ly, pw, LABEL_PILL_H, 4);
	ctx.fill();
	if (active) {
		ctx.strokeStyle = palette.accent;
		ctx.lineWidth = 1;
		ctx.stroke();
	}
	ctx.globalAlpha = (active ? 0.95 : 0.55 + n.heat * 0.35) * emphasisMul;
	ctx.fillStyle = active ? palette.fg : palette.dim;
	ctx.fillText(text, p.x, ly + LABEL_PILL_H / 2 + 0.5);
}

function layeredLabel(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	palette: Palette,
	n: LivingNode,
	p: PointLike,
	size: number,
	active: boolean,
	emphasisMul: number,
	nodeCount: number,
	drawLabels: boolean,
): void {
	if (!drawLabels) return;
	if (!(active || n.heat > 0.5 || nodeCount <= 28)) return;
	const text = lc.labelsRef.current.get(n.id);
	if (!text) return;
	paintLayeredLabel(lc, ctx, palette, n, p, size, active, emphasisMul, text);
}

function layeredNodes(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	layout: LivingLayout,
	nodes: readonly LivingNode[],
	palette: Palette,
	flags: QualityFlags,
	reduced: boolean,
	nowMs: number,
	dpr: number,
	cull: CullRect,
	drawHalos: boolean,
	drawLabels: boolean,
): void {
	const { emphasisKindsRef, hoverIdRef, searchMatchesRef, searchQueryRef, selectedIdRef } = lc;

	const hoverId = hoverIdRef.current;
	const selectedId = selectedIdRef.current;
	const emphasisKindsNow = emphasisKindsRef.current;
	const searchMatchesNow = searchMatchesRef.current;
	const searchActiveNow = searchQueryRef.current.trim().length > 0;
	ctx.font = LABEL_FONT;
	ctx.textAlign = "center";
	ctx.textBaseline = "middle";
	for (let i = 0; i < nodes.length; i++) {
		const n = nodes[i];
		if (!n) continue;
		const p = layout.get(n.id);
		if (!p) continue;
		if (!cullDiscVisible(cull, p.x, p.y, p.r * 5 + CULL_NODE_EXTRA_PX)) {
			continue;
		}
		const active = n.id === hoverId || n.id === selectedId;
		const emphasisMul = isEmphasized(n, emphasisKindsNow, searchMatchesNow, searchActiveNow)
			? 1
			: DIM_ALPHA_FACTOR;
		layeredHalo(lc, ctx, n, p, active, emphasisMul, flags, reduced, drawHalos);
		const size = layeredIcon(lc, ctx, n, p, active, emphasisMul, reduced, nowMs, dpr);
		layeredToolGlyph(ctx, palette, n, p, size, active, emphasisMul);
		layeredLabel(lc, ctx, palette, n, p, size, active, emphasisMul, nodes.length, drawLabels);
	}
}

function layeredChips(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	layout: LivingLayout,
	palette: Palette,
): void {
	const { chipsRef } = lc;

	const chips = chipsRef.current;
	for (let i = 0; i < chips.length; i++) {
		const c = chips[i];
		if (!c) continue;
		const p = layout.get(c.id);
		if (!p) continue;
		const pw = c.w + LABEL_PILL_PAD_X * 2;
		ctx.globalAlpha = 0.75;
		ctx.fillStyle = palette.disc;
		ctx.beginPath();
		ctx.roundRect(p.x - pw / 2, p.y - LABEL_PILL_H / 2, pw, LABEL_PILL_H, 7);
		ctx.fill();
		ctx.strokeStyle = palette.line;
		ctx.lineWidth = 1;
		ctx.stroke();
		ctx.globalAlpha = 0.7;
		ctx.fillStyle = palette.dim;
		ctx.fillText(c.label, p.x, p.y + 0.5);
	}
}

function appendTailPath(ctx: CanvasRenderingContext2D, o: LayeredOrganisms[number]): void {
	for (let k = 0; k < 8; k++) {
		const slot = (o.tailIdx + k) % 8;
		const x = o.tail[slot * 2] ?? o.x;
		const y = o.tail[slot * 2 + 1] ?? o.y;
		if (k === 0) ctx.moveTo(x, y);
		else ctx.lineTo(x, y);
	}
	ctx.lineTo(o.x, o.y);
}

function appendTailBatch(
	ctx: CanvasRenderingContext2D,
	organisms: LayeredOrganisms,
	batch: number,
): boolean {
	let opened = false;
	for (let i = 0; i < organisms.length; i++) {
		const o = organisms[i];
		if (!o || !o.alive || o.alpha <= 0.02) continue;
		if (tailBatchOf(o.kind, o.decision) !== batch) continue;
		if (!opened) {
			ctx.beginPath();
			opened = true;
		}
		appendTailPath(ctx, o);
	}
	return opened;
}

function layeredTails(
	ctx: CanvasRenderingContext2D,
	palette: Palette,
	organisms: LayeredOrganisms,
): void {
	ctx.lineWidth = 1.1;
	for (let batch = 0; batch < TAIL_BATCH_HUES.length; batch++) {
		if (!appendTailBatch(ctx, organisms, batch)) continue;
		ctx.globalAlpha = batch === AMBIENT_BATCH ? 0.08 : 0.28;
		ctx.strokeStyle = palette.tailColors[batch] ?? palette.dim;
		ctx.stroke();
	}
}

function layeredOrganismGlow(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	organisms: LayeredOrganisms,
): void {
	const { glowAtP } = lc;

	ctx.globalCompositeOperation = "lighter";
	for (let i = 0; i < organisms.length; i++) {
		const o = organisms[i];
		if (!o || !o.alive || o.alpha <= 0.01) continue;
		const halo = Math.max(6, o.size * 3.4);
		const haloSprite = glowAtP(o.hue, halo, true);
		if (haloSprite) {
			ctx.globalAlpha = Math.min(0.85, o.alpha * 0.85);
			ctx.drawImage(haloSprite, o.x - halo, o.y - halo, halo * 2, halo * 2);
		}
		const core = Math.max(2, o.size * 1.2);
		const coreSprite = glowAtP(o.hue, core, true);
		if (coreSprite) {
			ctx.globalAlpha = Math.min(1, o.alpha);
			ctx.drawImage(coreSprite, o.x - core, o.y - core, core * 2, core * 2);
		}
	}
	ctx.globalCompositeOperation = "source-over";
}

function layeredOrganisms(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	palette: Palette,
	organisms: LayeredOrganisms,
	drawTails: boolean,
): void {
	if (drawTails) layeredTails(ctx, palette, organisms);
	layeredOrganismGlow(lc, ctx, organisms);
}

function layeredOverlay(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	layout: LivingLayout,
	palette: Palette,
	reduced: boolean,
): void {
	const { drawFx, drawHoverRing, hoverIdRef, selectedIdRef } = lc;

	const hoverId = hoverIdRef.current;
	const selectedId = selectedIdRef.current;
	drawFx(ctx, layout, EDGE_BOW);

	drawHoverRing(ctx, layout, palette, reduced);
	if (selectedId && selectedId !== hoverId) {
		const p = layout.get(selectedId);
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

export function drawLayered(
	lc: LivingCanvasCtx,
	ctx: CanvasRenderingContext2D,
	nodes: readonly LivingNode[],
	edges: readonly LivingEdge[],
	reduced: boolean,
	nowMs: number,
): void {
	const { bugsRef, layoutRef, paletteRef, sizeRef, tierRef } = lc;

	const layout = layoutRef.current;
	const bugs = bugsRef.current;
	const palette = paletteRef.current;
	if (!layout || !bugs || !palette) return;
	const { w, h, dpr } = sizeRef.current;
	const organisms = bugs.items;
	const aliveCount = bugs.alive();
	const drawTails = !reduced && aliveCount <= LOD_TAILS_MAX_ORGANISMS;
	const drawLabels = nodes.length <= LOD_LABELS_MAX_NODES;
	const drawHalos = nodes.length <= LOD_HALO_MAX_NODES;
	const flags = qualityFlags(tierRef.current);
	const trailLive = layeredTrailLayer(lc, organisms, flags, reduced, w, h);
	const cull = layeredMainPass(lc, ctx, flags, reduced, trailLive, w, h, dpr);
	layeredEdges(ctx, layout, edges, palette, cull);
	layeredNodes(
		lc,
		ctx,
		layout,
		nodes,
		palette,
		flags,
		reduced,
		nowMs,
		dpr,
		cull,
		drawHalos,
		drawLabels,
	);
	layeredChips(lc, ctx, layout, palette);
	layeredOrganisms(lc, ctx, palette, organisms, drawTails);
	layeredOverlay(lc, ctx, layout, palette, reduced);
}
