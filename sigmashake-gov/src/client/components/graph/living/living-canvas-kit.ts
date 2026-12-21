import {
	GLOBE_COLOR_BASE,
	GLOBE_SLOT_CACHE_MAX,
	GLOW_HUE_SLOTS,
	GLOW_RADIUS_SLOTS,
	HIT_PAD_PX,
	ICON_COLOR_SLOTS,
	ICON_KINDS,
	ICON_MIN_PX,
	ICON_SIZE_SLOTS,
	OS_GLYPHS,
	OS_MIN_PX,
	OS_SIZE_SLOTS,
	type Palette,
} from "./living-canvas-shared";
import { getBadgeSprite, getGlowSprite, getOsBadgeSprite, GLOW_DEFAULT_SAT } from "./icons";
import { type LayoutEngine } from "./living-layout-engine";
import { type Decision } from "../../../core/types";
import { type LivingCanvasRefs } from "./living-canvas-state";
import { type LivingNode } from "./living-graph-model";
import {
	createFxPools,
	curvePoint,
	particleAlpha,
	particleT,
	rippleAlpha,
	rippleProgress,
	rippleRadius,
	rippleWidth,
} from "./living-fx";
import { globeSlotFor, isIdentitySpec, isProtectedHue, remapGlowHue } from "./living-palette";
import { qualityFlags } from "./living-quality";

function badgeRingColor(palette: Palette, kindIdx: number, colorIdx: number): string {
	if (colorIdx === 1) return palette.deny;
	if (colorIdx === 2) return palette.ask;
	if (colorIdx === 3) return palette.accent;
	const classColor = palette.classColors[kindIdx] ?? palette.dim;
	if (colorIdx >= GLOBE_COLOR_BASE) {
		return palette.globeColors[colorIdx - GLOBE_COLOR_BASE] ?? classColor;
	}
	return classColor;
}

function buildBadgeSprite(
	r: LivingCanvasRefs,
	kindIdx: number,
	sizeSlot: number,
	colorIdx: number,
): HTMLCanvasElement | null {
	const palette = r.paletteRef.current;
	const kind = ICON_KINDS[kindIdx];
	if (!kind || !palette) return null;
	const ring = badgeRingColor(palette, kindIdx, colorIdx);
	const icon = colorIdx === 3 ? palette.fg : ring;
	return getBadgeSprite(
		kind,
		ICON_MIN_PX + sizeSlot,
		ring,
		icon,
		palette.disc,
		r.sizeRef.current.dpr,
	);
}

export function createSpriteAt(r: LivingCanvasRefs) {
	const { iconTableRef } = r;
	return (kindIdx: number, sizePx: number, colorIdx: number) => {
		const sizeSlot = Math.max(0, Math.min(ICON_SIZE_SLOTS - 1, Math.round(sizePx) - ICON_MIN_PX));
		const idx = (kindIdx * ICON_SIZE_SLOTS + sizeSlot) * ICON_COLOR_SLOTS + colorIdx;
		const table = iconTableRef.current;
		const cached = table[idx];
		if (cached !== undefined) return cached;
		const built = buildBadgeSprite(r, kindIdx, sizeSlot, colorIdx);
		table[idx] = built;
		return built;
	};
}

export function createGlowAt(r: LivingCanvasRefs) {
	const { glowTableRef, paletteRef } = r;
	return (hueDeg: number, radiusPx: number, satSlot = 0) => {
		const hueSlot = Math.max(
			0,
			Math.min(
				GLOW_HUE_SLOTS - 1,
				Math.floor((((hueDeg % 360) + 360) % 360) / (360 / GLOW_HUE_SLOTS)),
			),
		);
		const radiusSlot = Math.max(1, Math.min(GLOW_RADIUS_SLOTS - 1, Math.round(radiusPx / 2)));
		const sat = satSlot > 0 ? 1 : 0;
		const idx = (sat * GLOW_HUE_SLOTS + hueSlot) * GLOW_RADIUS_SLOTS + radiusSlot;
		const table = glowTableRef.current;
		const cached = table[idx];
		if (cached !== undefined) return cached;
		const built = getGlowSprite(
			hueSlot * (360 / GLOW_HUE_SLOTS),
			radiusSlot * 2,
			sat > 0 ? (paletteRef.current?.glowSat ?? GLOW_DEFAULT_SAT) : GLOW_DEFAULT_SAT,
		);
		table[idx] = built;
		return built;
	};
}

export function createGlowAtP(r: LivingCanvasRefs, glowAt: ReturnType<typeof createGlowAt>) {
	const { paletteSpecRef } = r;
	return (hueDeg: number, radiusPx: number, protect: boolean) => {
		const spec = paletteSpecRef.current;
		if (isIdentitySpec(spec)) return glowAt(hueDeg, radiusPx, 0);
		const keep = protect && isProtectedHue(hueDeg);
		return glowAt(
			keep ? hueDeg : remapGlowHue(spec, hueDeg, false),
			radiusPx,
			keep || spec.id === "theme" ? 0 : 1,
		);
	};
}

export function createGlobeSlotOf(r: LivingCanvasRefs) {
	const { globeSlotCacheRef } = r;
	return (node: LivingNode): number => {
		const cache = globeSlotCacheRef.current;
		const key = node.label || node.id;
		let slot = cache.get(key);
		if (slot === undefined) {
			if (cache.size > GLOBE_SLOT_CACHE_MAX) cache.clear();
			slot = globeSlotFor(key);
			cache.set(key, slot);
		}
		return slot;
	};
}

export function createOsSpriteAt(r: LivingCanvasRefs) {
	const { osTableRef, paletteRef, sizeRef } = r;
	return (glyphIdx: number, sizePx: number) => {
		const sizeSlot = Math.max(0, Math.min(OS_SIZE_SLOTS - 1, Math.round(sizePx) - OS_MIN_PX));
		const idx = glyphIdx * OS_SIZE_SLOTS + sizeSlot;
		const table = osTableRef.current;
		const cached = table[idx];
		if (cached !== undefined) return cached;
		const palette = paletteRef.current;
		const glyph = OS_GLYPHS[glyphIdx];
		let built: HTMLCanvasElement | null = null;
		if (glyph && palette) {
			built = getOsBadgeSprite(glyph, OS_MIN_PX + sizeSlot, palette.dim, sizeRef.current.dpr);
		}
		table[idx] = built;
		return built;
	};
}

export function createDrawFx(r: LivingCanvasRefs) {
	const { paletteRef, fxRef, wallRef } = r;
	return (ctx: CanvasRenderingContext2D, engine: LayoutEngine, bow: number): void => {
		const palette = paletteRef.current;
		const pools = fxRef.current;
		if (!palette || pools.liveRipples + pools.liveParticles === 0) return;
		const wall = wallRef.current;
		ctx.globalCompositeOperation = "lighter";
		ctx.lineCap = "round";
		drawRipples(ctx, engine, palette, pools, wall);
		drawParticles(r, ctx, engine, palette, pools, wall, bow);
		ctx.globalCompositeOperation = "source-over";
		ctx.globalAlpha = 1;
	};
}

function drawRipples(
	ctx: CanvasRenderingContext2D,
	engine: LayoutEngine,
	palette: Palette,
	pools: ReturnType<typeof createFxPools>,
	wall: number,
): void {
	const ripples = pools.ripples;
	for (let i = 0; i < ripples.length; i++) {
		const r = ripples[i];
		if (!r || !r.active) continue;
		const t = rippleProgress(wall - r.startedAt);
		const alpha = rippleAlpha(t);
		if (alpha <= 0.01) continue;
		const p = engine.get(r.nodeId);
		if (!p) continue;
		ctx.globalAlpha = alpha;
		ctx.strokeStyle = palette.verdict[r.decision] ?? palette.accent;
		ctx.lineWidth = rippleWidth(t);
		ctx.beginPath();
		ctx.arc(p.x, p.y, rippleRadius(t, p.r), 0, Math.PI * 2);
		ctx.stroke();
	}
}

function setParticleFill(
	ctx: CanvasRenderingContext2D,
	palette: Palette,
	decision: Decision,
	fill: string,
): string {
	const color = palette.verdict[decision] ?? palette.accent;
	if (color !== fill) ctx.fillStyle = color;
	return color;
}

function drawParticleDots(
	ctx: CanvasRenderingContext2D,
	pt: { x: number; y: number },
	a: { x: number; y: number },
	b: { x: number; y: number },
	bow: number,
	t: number,
): void {
	const alpha = particleAlpha(t);
	curvePoint(pt, a.x, a.y, b.x, b.y, bow, t);
	ctx.globalAlpha = alpha;
	ctx.beginPath();
	ctx.arc(pt.x, pt.y, 2.2, 0, Math.PI * 2);
	ctx.fill();
	curvePoint(pt, a.x, a.y, b.x, b.y, bow, Math.max(0, t - 0.08));
	ctx.globalAlpha = alpha * 0.45;
	ctx.beginPath();
	ctx.arc(pt.x, pt.y, 1.5, 0, Math.PI * 2);
	ctx.fill();
}

function drawParticles(
	r: LivingCanvasRefs,
	ctx: CanvasRenderingContext2D,
	engine: LayoutEngine,
	palette: Palette,
	pools: ReturnType<typeof createFxPools>,
	wall: number,
	bow: number,
): void {
	const { tierRef, fxPointRef } = r;
	const stride = qualityFlags(tierRef.current).particleStride;
	const particles = pools.particles;
	const particleEnd = stride === 0 ? 0 : particles.length;
	const pt = fxPointRef.current;
	let fill = "";
	let seen = 0;
	for (let i = 0; i < particleEnd; i++) {
		const q = particles[i];
		if (!q || !q.active) continue;
		if (stride === 2 && (seen++ & 1) === 1) continue;
		const t = particleT(wall - q.startedAt, q.lifeMs);
		if (t < 0) continue;
		const a = engine.get(q.fromId);
		const b = engine.get(q.toId);
		if (!a || !b) continue;
		fill = setParticleFill(ctx, palette, q.decision, fill);
		drawParticleDots(ctx, pt, a, b, bow, t);
	}
}

function strokeHoverRing(
	ctx: CanvasRenderingContext2D,
	engine: LayoutEngine,
	id: string,
	alpha: number,
	extra: number,
): void {
	const p = engine.get(id);
	if (!p) return;
	ctx.globalAlpha = alpha;
	ctx.beginPath();
	ctx.arc(p.x, p.y, p.r + 7 + extra, 0, Math.PI * 2);
	ctx.stroke();
}

export function createDrawHoverRing(r: LivingCanvasRefs) {
	const { hoverFadeRef, hoverIdRef } = r;
	return (
		ctx: CanvasRenderingContext2D,
		engine: LayoutEngine,
		palette: Palette,
		reduced: boolean,
	): void => {
		const fade = hoverFadeRef.current;
		const hoverId = hoverIdRef.current;
		ctx.strokeStyle = palette.accent;
		ctx.lineWidth = 1.4;
		if (reduced) {
			if (hoverId) strokeHoverRing(ctx, engine, hoverId, 0.9, 0);
			return;
		}
		if (fade.id !== null) {
			strokeHoverRing(ctx, engine, fade.id, 0.9 * fade.a, (1 - fade.a) * 5);
		}
		if (fade.prevId !== null) {
			strokeHoverRing(ctx, engine, fade.prevId, 0.9 * fade.prevA, (1 - fade.prevA) * 5);
		}
	};
}

export function createHitTest(r: LivingCanvasRefs) {
	const { engineRef, modelRef } = r;
	return (px: number, py: number): LivingNode | null => {
		const model = modelRef.current;
		const engine = engineRef.current;
		if (!model || !engine) return null;
		const nodes = model.nodes();
		let best: LivingNode | null = null;
		let bestD = Number.POSITIVE_INFINITY;
		for (let i = 0; i < nodes.length; i++) {
			const n = nodes[i];
			if (!n) continue;
			const p = engine.get(n.id);
			if (!p) continue;
			const dx = px - p.x;
			const dy = py - p.y;
			const d2 = dx * dx + dy * dy;
			const reach = p.r + HIT_PAD_PX;
			if (d2 <= reach * reach && d2 < bestD) {
				bestD = d2;
				best = n;
			}
		}
		return best;
	};
}

export function createDrawKit(r: LivingCanvasRefs) {
	const spriteAt = createSpriteAt(r);
	const glowAt = createGlowAt(r);
	const glowAtP = createGlowAtP(r, glowAt);
	const globeSlotOf = createGlobeSlotOf(r);
	const osSpriteAt = createOsSpriteAt(r);
	const drawFx = createDrawFx(r);
	const drawHoverRing = createDrawHoverRing(r);
	const hitTest = createHitTest(r);
	return {
		spriteAt,
		glowAt,
		glowAtP,
		globeSlotOf,
		osSpriteAt,
		drawFx,
		drawHoverRing,
		hitTest,
	};
}

export type LivingDrawKit = ReturnType<typeof createDrawKit>;

export type LivingCanvasCtx = LivingCanvasRefs &
	LivingDrawKit & {
		refreshPalette: (clearBots: boolean) => void;
		exitFollowAgent: () => void;
		setSummary: (update: (cur: string) => string) => void;
		setIsEmpty: (next: boolean) => void;
	};
