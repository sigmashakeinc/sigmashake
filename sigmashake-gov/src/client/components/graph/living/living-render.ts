import type { Decision } from "../../../core/types";
import { DECISION_COLORS } from "../types";
import type {
	LivingEdgeKind,
	LivingGraphMode,
	LivingNodeKind,
	LivingTreeRole,
} from "./living-graph-model";

export const BLOOM_RISE_MS = 400;
export const BLOOM_OVERSHOOT = 0.18;
export const TRAIL_HALF_LIFE_MS = 190;
export const BEAM_RISE_FRAC = 0.18;
export const BEAM_TRAVEL_FRAC = 0.28;
export const BEAM_MAX_WIDTH_PX = 3;
export const BEAM_GLOW_WIDTH_MUL = 4.2;
export const BEAM_GLOW_ALPHA_MUL = 0.3;
export const FLASH_RING_GROW_PX = 18;

export function clamp01(v: number): number {
	if (Number.isNaN(v)) return 0;
	if (v <= 0) return 0;
	if (v >= 1) return 1;
	return v;
}

function finite(v: number, fallback: number): number {
	return Number.isFinite(v) ? v : fallback;
}

const BLOOM_PEAK_T = 0.62;

export function bloomScale(
	ageMs: number,
	riseMs: number = BLOOM_RISE_MS,
	overshoot: number = BLOOM_OVERSHOOT,
): number {
	const rise = finite(riseMs, BLOOM_RISE_MS);
	if (rise <= 0) return 1;
	const t = clamp01(finite(ageMs, 0) / rise);
	if (t >= 1) return 1;
	const peak = 1 + Math.max(0, finite(overshoot, BLOOM_OVERSHOOT));
	if (t < BLOOM_PEAK_T) {
		const a = 1 - t / BLOOM_PEAK_T;
		return peak * (1 - a * a);
	}
	const b = 1 - (t - BLOOM_PEAK_T) / (1 - BLOOM_PEAK_T);
	return peak - (peak - 1) * (1 - b * b);
}

export function nodeGlowRadius(
	r: number,
	vitality: number,
	bloom: number,
	compact: boolean = false,
): number {
	const base = Math.max(1, finite(r, 1));
	const v = clamp01(vitality);
	const b = Math.max(0, finite(bloom, 1));
	const mul = compact ? DISC_LEAF_GLOW_MUL : 1;
	return Math.max(3, base * (2.1 + 1.7 * v) * b * mul);
}

export const DISC_LEAF_GLOW_MUL = 0.6;
export const DISC_LEAF_DOT_SCALE = 0.95;

export function nodeGlowAlpha(
	vitality: number,
	heat: number,
	active: boolean,
	fade: number = 1,
	dormant: boolean = false,
): number {
	if (dormant && !active) return 0;
	return (
		clamp01(
			(active ? 0.3 : 0) + 0.14 + 0.42 * clamp01(vitality) + 0.34 * clamp01(heat),
		) * clamp01(fade)
	);
}

export function nodeBodyAlpha(
	vitality: number,
	heat: number,
	active: boolean,
	fade: number = 1,
	dormant: boolean = false,
): number {
	const f = clamp01(fade);
	if (active) return f;
	if (dormant) {
		return (
			clamp01(DORMANT_BODY_ALPHA_FLOOR + 0.14 * clamp01(vitality)) * f
		);
	}
	return clamp01(0.34 + 0.36 * clamp01(vitality) + 0.3 * clamp01(heat)) * f;
}

export const DORMANT_BODY_ALPHA_FLOOR = 0.15;

export function edgeAlpha(
	kind: LivingEdgeKind,
	weight: number,
	endVitality: number,
): number {
	const w = Math.max(0, finite(weight, 0));
	const base = kind === "contains" ? BRANCH_BASE_ALPHA : 0.07 + Math.log2(1 + w) * 0.035;
	return Math.min(0.5, clamp01(base + 0.3 * clamp01(endVitality)));
}

export const BRANCH_BASE_ALPHA = 0.09;
export const BRANCH_TRUNK_BLOOM_PX = 2.0;
export const BRANCH_TRUNK_CORE_PX = 0.85;
export const BRANCH_BLOOM_PX = 1.3;
export const BRANCH_CORE_PX = 0.55;

export function beamProgress(elapsedMs: number, lifeMs: number): number {
	const life = finite(lifeMs, 0);
	if (life <= 0) return 1;
	return clamp01(finite(elapsedMs, 0) / life);
}

export function beamAlpha(p: number, riseFrac: number = BEAM_RISE_FRAC): number {
	const t = clamp01(p);
	if (t <= 0 || t >= 1) return 0;
	const rise = Math.min(0.9, Math.max(0.01, finite(riseFrac, BEAM_RISE_FRAC)));
	if (t < rise) return clamp01(t / rise);
	return clamp01(Math.pow((1 - t) / (1 - rise), 1.6));
}

export function beamWidthPx(
	p: number,
	maxPx: number = BEAM_MAX_WIDTH_PX,
): number {
	const max = Math.max(0.1, finite(maxPx, BEAM_MAX_WIDTH_PX));
	return max * (0.7 + 0.3 * (1 - clamp01(p)));
}

export function beamGlowWidthPx(
	p: number,
	maxPx: number = BEAM_MAX_WIDTH_PX,
): number {
	return beamWidthPx(p, maxPx) * BEAM_GLOW_WIDTH_MUL;
}

export function beamTargetBoost(
	p: number,
	travelFrac: number = BEAM_TRAVEL_FRAC,
): number {
	const t = clamp01(p);
	const travel = Math.min(0.99, Math.max(0.01, finite(travelFrac, BEAM_TRAVEL_FRAC)));
	if (t < travel || t >= 1) return 0;
	const after = (t - travel) / (1 - travel);
	const inv = 1 - after;
	return inv * inv;
}

export function beamHeadT(
	p: number,
	travelFrac: number = BEAM_TRAVEL_FRAC,
): number {
	const travel = Math.min(1, Math.max(0.01, finite(travelFrac, BEAM_TRAVEL_FRAC)));
	return clamp01(clamp01(p) / travel);
}

export function flashRingRadius(
	p: number,
	baseR: number,
	growPx: number = FLASH_RING_GROW_PX,
): number {
	const t = clamp01(p);
	const eased = 1 - (1 - t) * (1 - t);
	return Math.max(1, finite(baseR, 1)) + Math.max(0, finite(growPx, 0)) * eased;
}

export function flashRingAlpha(p: number): number {
	const t = clamp01(p);
	if (t <= 0 || t >= 1) return 0;
	const inv = 1 - t;
	return clamp01(inv * inv);
}

export function beamColor(decision: Decision): string {
	return DECISION_COLORS[decision] ?? DECISION_COLORS.log;
}

export const LASER_CHARGE_MS = 150;
export const LASER_CHARGE_MAX_R_PX = 7;

export type LaserPhase = "charge" | "fire" | "done";

export function laserPhase(
	elapsedMs: number,
	chargeMs: number,
	lifeMs: number,
): LaserPhase {
	const life = Math.max(0, finite(lifeMs, 0));
	if (life <= 0) return "done";
	const e = finite(elapsedMs, 0);
	if (e < 0) return "charge";
	if (e >= life) return "done";
	const charge = Math.min(life, Math.max(0, finite(chargeMs, 0)));
	return e < charge ? "charge" : "fire";
}

export function laserChargeT(elapsedMs: number, chargeMs: number): number {
	const charge = Math.max(0, finite(chargeMs, 0));
	if (charge <= 0) return 1;
	return clamp01(finite(elapsedMs, 0) / charge);
}

export function laserChargeRadiusPx(
	t: number,
	maxPx: number = LASER_CHARGE_MAX_R_PX,
): number {
	const tt = clamp01(t);
	const max = Math.max(0.5, finite(maxPx, LASER_CHARGE_MAX_R_PX));
	return Math.max(0.5, max * (0.25 + 0.75 * tt * tt));
}

export function beamFireProgress(
	elapsedMs: number,
	chargeMs: number,
	lifeMs: number,
): number {
	const life = Math.max(0, finite(lifeMs, 0));
	if (life <= 0) return 1;
	const charge = Math.min(life, Math.max(0, finite(chargeMs, 0)));
	const span = life - charge;
	if (span <= 0) return 1;
	return clamp01((finite(elapsedMs, 0) - charge) / span);
}

export function trailFadeAlpha(
	dtMs: number,
	halfLifeMs: number = TRAIL_HALF_LIFE_MS,
): number {
	const hl = Math.max(1, finite(halfLifeMs, TRAIL_HALF_LIFE_MS));
	const dt = Math.max(0, finite(dtMs, 0));
	return clamp01(1 - Math.pow(0.5, dt / hl));
}

export const TRAIL_SCALE = 0.5;
export const TRAIL_EPOCHS = 8;

export interface TrailDirty {
	box: Float64Array;
	epoch: Int32Array;
	pending: Float64Array;
}

const TRAIL_SLOTS = TRAIL_EPOCHS + 1;

export function createTrailDirty(): TrailDirty {
	return {
		box: new Float64Array(TRAIL_SLOTS * 4),
		epoch: new Int32Array(TRAIL_SLOTS).fill(-1),
		pending: new Float64Array(4),
	};
}

export function resetTrailDirty(d: TrailDirty): void {
	d.epoch.fill(-1);
	d.pending.fill(0);
}

function addTrailPending(
	d: TrailDirty,
	x0: number,
	y0: number,
	x1: number,
	y1: number,
): void {
	const p = d.pending;
	if (!((p[2] as number) > (p[0] as number))) {
		p[0] = x0;
		p[1] = y0;
		p[2] = x1;
		p[3] = y1;
		return;
	}
	if (x0 < (p[0] as number)) p[0] = x0;
	if (y0 < (p[1] as number)) p[1] = y0;
	if (x1 > (p[2] as number)) p[2] = x1;
	if (y1 > (p[3] as number)) p[3] = y1;
}

export function collectTrailExpired(d: TrailDirty, nowMs: number): boolean {
	const cur = trailEpochOf(nowMs);
	for (let s = 0; s < TRAIL_SLOTS; s++) {
		const e = d.epoch[s] as number;
		if (e < 0 || (e <= cur && e >= cur - TRAIL_EPOCHS)) continue;
		const o = s * 4;
		addTrailPending(
			d,
			d.box[o] as number,
			d.box[o + 1] as number,
			d.box[o + 2] as number,
			d.box[o + 3] as number,
		);
		d.epoch[s] = -1;
	}
	return (d.pending[2] as number) > (d.pending[0] as number);
}

function trailEpochOf(nowMs: number): number {
	return Math.floor(Math.max(0, finite(nowMs, 0)) / TRAIL_HALF_LIFE_MS);
}

export function addTrailDirty(
	d: TrailDirty,
	nowMs: number,
	x0: number,
	y0: number,
	x1: number,
	y1: number,
): void {
	if (!(x1 > x0) || !(y1 > y0)) return;
	const e = trailEpochOf(nowMs);
	const s = e % TRAIL_SLOTS;
	const o = s * 4;
	if (d.epoch[s] !== e) {
		if ((d.epoch[s] as number) >= 0) {
			addTrailPending(
				d,
				d.box[o] as number,
				d.box[o + 1] as number,
				d.box[o + 2] as number,
				d.box[o + 3] as number,
			);
		}
		d.epoch[s] = e;
		d.box[o] = x0;
		d.box[o + 1] = y0;
		d.box[o + 2] = x1;
		d.box[o + 3] = y1;
		return;
	}
	if (x0 < (d.box[o] as number)) d.box[o] = x0;
	if (y0 < (d.box[o + 1] as number)) d.box[o + 1] = y0;
	if (x1 > (d.box[o + 2] as number)) d.box[o + 2] = x1;
	if (y1 > (d.box[o + 3] as number)) d.box[o + 3] = y1;
}

export function trailDirtyUnion(
	d: TrailDirty,
	nowMs: number,
	out: Float64Array,
): boolean {
	const cur = trailEpochOf(nowMs);
	let any = false;
	for (let s = 0; s < TRAIL_SLOTS; s++) {
		const e = d.epoch[s] as number;
		if (e < 0 || e > cur || e < cur - TRAIL_EPOCHS) continue;
		const o = s * 4;
		if (!any) {
			out[0] = d.box[o] as number;
			out[1] = d.box[o + 1] as number;
			out[2] = d.box[o + 2] as number;
			out[3] = d.box[o + 3] as number;
			any = true;
			continue;
		}
		if ((d.box[o] as number) < (out[0] as number)) out[0] = d.box[o] as number;
		if ((d.box[o + 1] as number) < (out[1] as number)) out[1] = d.box[o + 1] as number;
		if ((d.box[o + 2] as number) > (out[2] as number)) out[2] = d.box[o + 2] as number;
		if ((d.box[o + 3] as number) > (out[3] as number)) out[3] = d.box[o + 3] as number;
	}
	return any;
}

export function trailDrawBox(
	d: TrailDirty,
	nowMs: number,
	out: Float64Array,
): boolean {
	const live = trailDirtyUnion(d, nowMs, out);
	const p = d.pending;
	if (!((p[2] as number) > (p[0] as number))) return live;
	if (!live) {
		out[0] = p[0] as number;
		out[1] = p[1] as number;
		out[2] = p[2] as number;
		out[3] = p[3] as number;
		return true;
	}
	if ((p[0] as number) < (out[0] as number)) out[0] = p[0] as number;
	if ((p[1] as number) < (out[1] as number)) out[1] = p[1] as number;
	if ((p[2] as number) > (out[2] as number)) out[2] = p[2] as number;
	if ((p[3] as number) > (out[3] as number)) out[3] = p[3] as number;
	return true;
}

const KIND_HUE: Readonly<Record<LivingNodeKind, number>> = Object.freeze({
	agent: 38,
	tool: 186,
	fs: 210,
	net: 168,
	rule: 276,
	host: 196,
});

const DECISION_HUE_OVERRIDE: Readonly<Partial<Record<Decision, number>>> =
	Object.freeze({ block: 4, ask: 38, force: 271 });

export function hueForNode(kind: LivingNodeKind, decision?: Decision): number {
	if (decision) {
		const override = DECISION_HUE_OVERRIDE[decision];
		if (override !== undefined) return override;
	}
	return KIND_HUE[kind] ?? 196;
}

export function labelCap(nodeCount: number, scale: number): number {
	const s = Math.min(2.5, Math.max(0.5, finite(scale, 1)));
	const cap = Math.round(26 * s * s);
	return Math.max(0, Math.min(Math.max(0, Math.floor(finite(nodeCount, 0))), Math.min(72, Math.max(8, cap))));
}

export const LABEL_TOOL_RECENT_MS = 20_000;
export const LABEL_LEAF_RECENT_MS = 6_000;
export const LABEL_TOOL_ZOOM = 0.9;

export function shouldLabel(
	kind: LivingNodeKind,
	active: boolean,
	idleMs: number,
	_scale: number,
): boolean {
	if (active) return true;
	if (kind === "host" || kind === "agent" || kind === "tool") return true;
	const idle = Math.max(0, finite(idleMs, Number.POSITIVE_INFINITY));
	return idle <= LABEL_LEAF_RECENT_MS;
}

export function shouldLabelTree(
	role: LivingTreeRole | undefined,
	active: boolean,
	idleMs: number,
	dormant: boolean,
): boolean {
	if (active) return true;
	if (role === "repo" || role === "dir") return true;
	if (dormant) return false;
	const idle = Math.max(0, finite(idleMs, Number.POSITIVE_INFINITY));
	return idle <= LABEL_LEAF_RECENT_MS;
}

export function labelBoxFits(
	flat: readonly number[],
	count: number,
	x0: number,
	y0: number,
	x1: number,
	y1: number,
): boolean {
	if (!allFinite(x0, y0, x1, y1)) return false;
	const n = Math.max(0, Math.floor(finite(count, 0)));
	for (let i = 0; i < n; i++) {
		if (overlapsStoredBox(flat, i * 4, x0, y0, x1, y1)) return false;
	}
	return true;
}

function overlapsStoredBox(
	flat: readonly number[],
	j: number,
	x0: number,
	y0: number,
	x1: number,
	y1: number,
): boolean {
	const ox0 = flat[j] ?? 0;
	const oy0 = flat[j + 1] ?? 0;
	const ox1 = flat[j + 2] ?? 0;
	const oy1 = flat[j + 3] ?? 0;
	return x0 < ox1 && x1 > ox0 && y0 < oy1 && y1 > oy0;
}

function allFinite(x0: number, y0: number, x1: number, y1: number): boolean {
	return (
		Number.isFinite(x0) &&
		Number.isFinite(y0) &&
		Number.isFinite(x1) &&
		Number.isFinite(y1)
	);
}

export function pushLabelBox(
	flat: number[],
	count: number,
	x0: number,
	y0: number,
	x1: number,
	y1: number,
): number {
	const n = Math.max(0, Math.floor(finite(count, 0)));
	const j = n * 4;
	flat[j] = x0;
	flat[j + 1] = y0;
	flat[j + 2] = x1;
	flat[j + 3] = y1;
	return n + 1;
}

export const BUBBLE_POP_MS = 220;
export const BUBBLE_POP_OVERSHOOT = 0.16;
export const BUBBLE_FADE_MS = 260;
export const BUBBLE_SHAKE_MS = 250;
export const BUBBLE_SHAKE_PX = 2.5;
const BUBBLE_SHAKE_CYCLES = 3;
export const BUBBLE_TARGET_MAX_CHARS = 18;

export function bubbleScale(ageMs: number): number {
	return bloomScale(ageMs, BUBBLE_POP_MS, BUBBLE_POP_OVERSHOOT);
}

export function bubbleAlpha(
	nowMs: number,
	sinceMs: number,
	activeUntilMs: number,
	fadeMs: number = BUBBLE_FADE_MS,
): number {
	const since = finite(sinceMs, 0);
	const until = finite(activeUntilMs, since);
	const t = finite(nowMs, since);
	if (t < since || t >= until) return 0;
	const fade = Math.max(1, finite(fadeMs, BUBBLE_FADE_MS));
	const rise = clamp01((t - since) / BUBBLE_POP_MS);
	const left = until - t;
	const out = left >= fade ? 1 : clamp01(left / fade);
	return clamp01(Math.min(rise, out));
}

export function bubbleShakeOffsetPx(
	ageMs: number,
	blocked: boolean,
	shakeMs: number = BUBBLE_SHAKE_MS,
	ampPx: number = BUBBLE_SHAKE_PX,
): number {
	if (!blocked) return 0;
	const dur = Math.max(1, finite(shakeMs, BUBBLE_SHAKE_MS));
	const age = finite(ageMs, dur);
	if (age < 0 || age >= dur) return 0;
	const t = age / dur;
	const amp = Math.max(0, finite(ampPx, BUBBLE_SHAKE_PX));
	return amp * (1 - t) * Math.sin(t * Math.PI * 2 * BUBBLE_SHAKE_CYCLES);
}

export function bubbleTargetLabel(
	path: string | undefined,
	maxChars: number = BUBBLE_TARGET_MAX_CHARS,
): string {
	if (!path) return "";
	const cut = Math.max(path.lastIndexOf("/"), path.lastIndexOf("\\"));
	const base = cut >= 0 ? path.slice(cut + 1) : path;
	const max = Math.max(1, Math.floor(finite(maxChars, BUBBLE_TARGET_MAX_CHARS)));
	if (base.length <= max) return base;
	return `…${base.slice(base.length - (max - 1))}`;
}

export const FLOAT_LIFE_MS = 1100;
export const FLOAT_RISE_PX = 28;
export const FLOAT_POOL_MAX = 48;
export const FLOAT_CRIT_LINES = 100;
export const FLOAT_CRIT_SCALE = 1.5;

export interface FloatNumber {
	active: boolean;
	nodeId: string;
	added: number;
	removed: number;
	startedAt: number;
	lifeMs: number;
}

export interface FloatPool {
	readonly slots: FloatNumber[];
	live: number;
}

export function createFloatPool(cap: number = FLOAT_POOL_MAX): FloatPool {
	const n = Math.max(1, Math.floor(finite(cap, FLOAT_POOL_MAX)));
	const slots: FloatNumber[] = [];
	for (let i = 0; i < n; i++) {
		slots.push({
			active: false,
			nodeId: "",
			added: 0,
			removed: 0,
			startedAt: 0,
			lifeMs: FLOAT_LIFE_MS,
		});
	}
	return { slots, live: 0 };
}

function findFreeSlot(slots: readonly FloatNumber[]): FloatNumber | undefined {
	for (let i = 0; i < slots.length; i++) {
		const slot = slots[i];
		if (slot && !slot.active) return slot;
	}
	return undefined;
}

function findOldestSlot(slots: readonly FloatNumber[]): FloatNumber | undefined {
	let target: FloatNumber | undefined;
	let oldest = Number.POSITIVE_INFINITY;
	for (let i = 0; i < slots.length; i++) {
		const slot = slots[i];
		if (slot && slot.startedAt < oldest) {
			oldest = slot.startedAt;
			target = slot;
		}
	}
	return target;
}

export function spawnFloatNumber(
	pool: FloatPool,
	nodeId: string,
	added: number,
	removed: number,
	atMs: number,
	lifeMs: number = FLOAT_LIFE_MS,
): boolean {
	const a = Math.max(0, Math.floor(finite(added, 0)));
	const r = Math.max(0, Math.floor(finite(removed, 0)));
	if (a === 0 && r === 0) return false;
	if (!nodeId) return false;
	const slots = pool.slots;
	const target = findFreeSlot(slots) ?? findOldestSlot(slots);
	if (!target) return false;
	const wasActive = target.active;
	target.active = true;
	target.nodeId = nodeId;
	target.added = a;
	target.removed = r;
	target.startedAt = finite(atMs, 0);
	target.lifeMs = Math.max(1, finite(lifeMs, FLOAT_LIFE_MS));
	if (!wasActive) pool.live += 1;
	return true;
}

export function reapFloatNumbers(pool: FloatPool, nowMs: number): number {
	const now = finite(nowMs, 0);
	let live = 0;
	const slots = pool.slots;
	for (let i = 0; i < slots.length; i++) {
		const slot = slots[i];
		if (!slot || !slot.active) continue;
		if (now - slot.startedAt >= slot.lifeMs) {
			slot.active = false;
			continue;
		}
		live++;
	}
	pool.live = live;
	return live;
}

export function floatProgress(
	elapsedMs: number,
	lifeMs: number = FLOAT_LIFE_MS,
): number {
	const life = finite(lifeMs, FLOAT_LIFE_MS);
	if (life <= 0) return 1;
	return clamp01(finite(elapsedMs, 0) / life);
}

export function floatRiseOffsetPx(
	p: number,
	risePx: number = FLOAT_RISE_PX,
): number {
	const t = clamp01(p);
	const rise = finite(risePx, FLOAT_RISE_PX);
	return rise * (1 - (1 - t) * (1 - t));
}

export function floatAlpha(p: number): number {
	const t = clamp01(p);
	if (t <= 0 || t >= 1) return 0;
	if (t < FLOAT_FADE_IN_FRAC) return clamp01(t / FLOAT_FADE_IN_FRAC);
	const out = (1 - t) / (1 - FLOAT_FADE_IN_FRAC);
	return clamp01(out * out);
}

const FLOAT_FADE_IN_FRAC = 0.12;

export function floatScale(added: number, removed: number): number {
	const total =
		Math.max(0, finite(added, 0)) + Math.max(0, finite(removed, 0));
	return total >= FLOAT_CRIT_LINES ? FLOAT_CRIT_SCALE : 1;
}

export interface CullRect {
	x0: number;
	y0: number;
	x1: number;
	y1: number;
}

export function createCullRect(): CullRect {
	return { x0: 0, y0: 0, x1: 0, y1: 0 };
}

export function setVisibleWorldRect(
	out: CullRect,
	vp: { scale: number; tx: number; ty: number },
	w: number,
	h: number,
	padPx: number,
): CullRect {
	const s = vp.scale;
	if (!(s > 0) || !Number.isFinite(s)) {
		out.x0 = out.y0 = Number.NEGATIVE_INFINITY;
		out.x1 = out.y1 = Number.POSITIVE_INFINITY;
		return out;
	}
	const pad = Math.max(0, finite(padPx, 0));
	out.x0 = (-pad - finite(vp.tx, 0)) / s;
	out.y0 = (-pad - finite(vp.ty, 0)) / s;
	out.x1 = (Math.max(0, finite(w, 0)) + pad - finite(vp.tx, 0)) / s;
	out.y1 = (Math.max(0, finite(h, 0)) + pad - finite(vp.ty, 0)) / s;
	return out;
}

export function cullDiscVisible(
	rect: CullRect,
	x: number,
	y: number,
	r: number,
): boolean {
	return !(
		x + r < rect.x0 ||
		x - r > rect.x1 ||
		y + r < rect.y0 ||
		y - r > rect.y1
	);
}

export function cullBoxVisible(
	rect: CullRect,
	bx0: number,
	by0: number,
	bx1: number,
	by1: number,
): boolean {
	return !(
		bx1 < rect.x0 ||
		bx0 > rect.x1 ||
		by1 < rect.y0 ||
		by0 > rect.y1
	);
}

export const BATCH_ALPHA_BUCKETS = 32;
export const BATCH_MAX_GROUPS = 16;

export function batchAlphaBucket(alpha: number, max: number = 1): number {
	const m = Math.max(1e-6, finite(max, 1));
	const t = clamp01(finite(alpha, 0) / m);
	return Math.round(t * (BATCH_ALPHA_BUCKETS - 1));
}

export function batchBucketAlpha(bucket: number, max: number = 1): number {
	return (
		(Math.max(0, Math.min(BATCH_ALPHA_BUCKETS - 1, bucket)) /
			(BATCH_ALPHA_BUCKETS - 1)) *
		finite(max, 1)
	);
}

export interface BatchPlan {
	n: number;
	cap: number;
	keys: Int32Array;
	vals: Float64Array;
	order: Int32Array;
	start: Int32Array;
	colors: string[];
}

export function createBatchPlan(): BatchPlan {
	return {
		n: 0,
		cap: 0,
		keys: new Int32Array(0),
		vals: new Float64Array(0),
		order: new Int32Array(0),
		start: new Int32Array(BATCH_MAX_GROUPS * BATCH_ALPHA_BUCKETS + 1),
		colors: [],
	};
}

export function resetBatchPlan(plan: BatchPlan): void {
	plan.n = 0;
	plan.colors.length = 0;
}

export function batchGroup(plan: BatchPlan, color: string): number {
	const colors = plan.colors;
	for (let i = 0; i < colors.length; i++) {
		if (colors[i] === color) return i;
	}
	if (colors.length >= BATCH_MAX_GROUPS) return -1;
	colors.push(color);
	return colors.length - 1;
}

export function pushBatchItem(
	plan: BatchPlan,
	group: number,
	bucket: number,
	v0: number,
	v1: number,
	v2: number,
	v3: number,
): void {
	if (plan.n >= plan.cap) {
		const cap = Math.max(64, plan.cap * 2);
		const keys = new Int32Array(cap);
		keys.set(plan.keys);
		const vals = new Float64Array(cap * 4);
		vals.set(plan.vals);
		plan.keys = keys;
		plan.vals = vals;
		plan.order = new Int32Array(cap);
		plan.cap = cap;
	}
	const i = plan.n++;
	plan.keys[i] = group * BATCH_ALPHA_BUCKETS + bucket;
	const o = i * 4;
	plan.vals[o] = v0;
	plan.vals[o + 1] = v1;
	plan.vals[o + 2] = v2;
	plan.vals[o + 3] = v3;
}

export function sortBatchPlan(plan: BatchPlan): void {
	const start = plan.start;
	start.fill(0);
	const n = plan.n;
	for (let i = 0; i < n; i++) {
		const k = plan.keys[i] as number;
		start[k + 1] = (start[k + 1] as number) + 1;
	}
	for (let k = 1; k < start.length; k++) {
		start[k] = (start[k] as number) + (start[k - 1] as number);
	}
	for (let i = 0; i < n; i++) {
		const k = plan.keys[i] as number;
		const slot = start[k] as number;
		plan.order[slot] = i;
		start[k] = slot + 1;
	}
	for (let k = start.length - 1; k > 0; k--) start[k] = start[k - 1] as number;
	start[0] = 0;
}

export type { LivingGraphMode } from "./living-graph-model";

export const LIVING_GRAPH_MODE_STORAGE_KEY = "ssg:ui:living-graph-mode:v1";

export const DEFAULT_LIVING_GRAPH_MODE: LivingGraphMode = "organic";

export function isLivingGraphMode(v: unknown): v is LivingGraphMode {
	return v === "organic" || v === "layered";
}

export function readStoredLivingGraphMode(): LivingGraphMode {
	if (typeof localStorage === "undefined") return DEFAULT_LIVING_GRAPH_MODE;
	try {
		const raw = localStorage.getItem(LIVING_GRAPH_MODE_STORAGE_KEY);
		return isLivingGraphMode(raw) ? raw : DEFAULT_LIVING_GRAPH_MODE;
	} catch {
		return DEFAULT_LIVING_GRAPH_MODE;
	}
}

export function writeStoredLivingGraphMode(mode: LivingGraphMode): void {
	if (typeof localStorage === "undefined") return;
	try {
		localStorage.setItem(LIVING_GRAPH_MODE_STORAGE_KEY, mode);
	} catch {
	}
}

export const LIVING_IDLE_FRAME_MS = 60;

export const LIVING_PHYSICS_STEP_MS = 16.7;
export const LIVING_PHYSICS_MAX_STEPS = 6;
const LIVING_PHYSICS_ONE_STEP_MS = 18;

export function livingPhysicsSteps(
	dtMs: number,
	maxSteps: number = LIVING_PHYSICS_MAX_STEPS,
): number {
	const dt = Math.max(0, finite(dtMs, 0));
	const cap = Math.max(1, Math.floor(finite(maxSteps, LIVING_PHYSICS_MAX_STEPS)));
	if (dt <= LIVING_PHYSICS_ONE_STEP_MS) return 1;
	return Math.min(cap, Math.ceil(dt / LIVING_PHYSICS_ONE_STEP_MS));
}

export interface IngestCursor {
	ts: number;
	keys: Set<string>;
}

export function createIngestCursor(): IngestCursor {
	return { ts: 0, keys: new Set() };
}

export function ingestTail<T extends { ts_ms: number }>(
	rows: readonly T[],
	cursor: IngestCursor,
	keyOf: (row: T) => string,
): T[] {
	let start = rows.length;
	while (start > 0) {
		const row = rows[start - 1];
		if (!row || row.ts_ms < cursor.ts) break;
		start--;
	}
	const out: T[] = [];
	for (let i = start; i < rows.length; i++) {
		const row = rows[i];
		if (!row) continue;
		if (row.ts_ms === cursor.ts && cursor.keys.has(keyOf(row))) continue;
		out.push(row);
	}
	return out;
}

export function advanceIngestCursor<T extends { ts_ms: number }>(
	cursor: IngestCursor,
	rows: readonly T[],
	keyOf: (row: T) => string,
): void {
	const newest = rows[rows.length - 1];
	if (!newest) return;
	if (newest.ts_ms > cursor.ts) {
		cursor.ts = newest.ts_ms;
		cursor.keys.clear();
	} else if (newest.ts_ms < cursor.ts) {
		return;
	}
	for (let i = rows.length - 1; i >= 0; i--) {
		const row = rows[i];
		if (!row || row.ts_ms !== cursor.ts) break;
		cursor.keys.add(keyOf(row));
	}
}

export function resetIngestCursor<T extends { ts_ms: number }>(
	cursor: IngestCursor,
	rows: readonly T[],
	keyOf: (row: T) => string,
): void {
	cursor.ts = 0;
	cursor.keys.clear();
	advanceIngestCursor(cursor, rows, keyOf);
}

export function livingFrameShouldPause(opts: {
	hidden: boolean;
	intersecting: boolean;
	focused: boolean;
}): boolean {
	return opts.hidden || !opts.intersecting || !opts.focused;
}

export function livingSurfaceFocused(
	doc:
		| {
				hasFocus(): boolean;
				activeElement: Element | null;
		  }
		| null
		| undefined,
	framed = false,
): boolean {
	if (!doc) return true;
	if (framed) return true;
	if (doc.hasFocus()) return true;
	const active = doc.activeElement;
	if (!active || active.tagName !== "IFRAME") return false;
	try {
		const child = (active as HTMLIFrameElement).contentDocument;
		if (child === null) return true;
		return child.hasFocus();
	} catch {
		return true;
	}
}

export function livingIdleShouldDraw(
	nowMs: number,
	lastDrawMs: number,
	idle: boolean,
	gapMs: number = LIVING_IDLE_FRAME_MS,
): boolean {
	if (!idle) return true;
	if (!Number.isFinite(nowMs) || !Number.isFinite(lastDrawMs)) return true;
	return nowMs - lastDrawMs >= gapMs;
}

export interface FrameGate {
	sync(): void;
	dispose(): void;
	running(): boolean;
}

export interface FrameGateOpts {
	isHidden(): boolean;
	start(): () => void;
}

export function createFrameGate(opts: FrameGateOpts): FrameGate {
	let stop: (() => void) | null = null;
	return {
		sync(): void {
			const hidden = opts.isHidden();
			if (hidden) {
				if (stop) {
					stop();
					stop = null;
				}
				return;
			}
			if (!stop) stop = opts.start();
		},
		dispose(): void {
			if (stop) {
				stop();
				stop = null;
			}
		},
		running(): boolean {
			return stop !== null;
		},
	};
}

export function livingFeedSettled(status: string): boolean {
	return status !== "idle" && status !== "loading";
}

export function nextLivingEmptyFlag(
	prevEmpty: boolean,
	nodeCount: number,
	throttleDue: boolean,
): boolean {
	if (nodeCount > 0) return false;
	return throttleDue ? true : prevEmpty;
}

export function showLivingEmptyOverlay(
	isEmpty: boolean,
	feedSettled: boolean,
): boolean {
	return isEmpty && feedSettled;
}
