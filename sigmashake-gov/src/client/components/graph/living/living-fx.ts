import type { Decision } from "../../../core/types";
import { bubbleTargetLabel } from "./living-render";

export const RIPPLE_POOL_MAX = 48;
export const PARTICLE_POOL_MAX = 200;
export const RIPPLE_LIFE_MS = 1100;
export const RIPPLE_REACH_PX = 34;
export const PARTICLE_LIFE_MS = 750;
export const PARTICLES_PER_HOP = 3;
export const PARTICLE_STAGGER_MS = 90;
export const PARTICLE_HOP_DELAY_MS = 380;
export const FX_RECENT_MS = 6000;

function finite(n: number, fallback: number): number {
	return Number.isFinite(n) ? n : fallback;
}

export interface Ripple {
	active: boolean;
	nodeId: string;
	decision: Decision;
	startedAt: number;
}

export interface Particle {
	active: boolean;
	fromId: string;
	toId: string;
	decision: Decision;
	startedAt: number;
	lifeMs: number;
}

export interface FxPools {
	readonly ripples: Ripple[];
	readonly particles: Particle[];
	liveRipples: number;
	liveParticles: number;
}

export function createFxPools(
	rippleCap: number = RIPPLE_POOL_MAX,
	particleCap: number = PARTICLE_POOL_MAX,
): FxPools {
	const ripples: Ripple[] = [];
	const particles: Particle[] = [];
	const rn = Math.max(1, Math.floor(finite(rippleCap, RIPPLE_POOL_MAX)));
	const pn = Math.max(1, Math.floor(finite(particleCap, PARTICLE_POOL_MAX)));
	for (let i = 0; i < rn; i++) {
		ripples.push({ active: false, nodeId: "", decision: "allow", startedAt: 0 });
	}
	for (let i = 0; i < pn; i++) {
		particles.push({
			active: false,
			fromId: "",
			toId: "",
			decision: "allow",
			startedAt: 0,
			lifeMs: PARTICLE_LIFE_MS,
		});
	}
	return { ripples, particles, liveRipples: 0, liveParticles: 0 };
}

function pickSlot(slots: ReadonlyArray<{ active: boolean; startedAt: number }>): number {
	let oldest = 0;
	let oldestAt = Number.POSITIVE_INFINITY;
	for (let i = 0; i < slots.length; i++) {
		const s = slots[i];
		if (!s) continue;
		if (!s.active) return i;
		if (s.startedAt < oldestAt) {
			oldestAt = s.startedAt;
			oldest = i;
		}
	}
	return oldest;
}

export function spawnRipple(
	pools: FxPools,
	nodeId: string,
	decision: Decision,
	atMs: number,
): boolean {
	if (!nodeId) return false;
	const idx = pickSlot(pools.ripples);
	const slot = pools.ripples[idx];
	if (!slot) return false;
	if (!slot.active) pools.liveRipples += 1;
	slot.active = true;
	slot.nodeId = nodeId;
	slot.decision = decision;
	slot.startedAt = finite(atMs, 0);
	return true;
}

export function spawnParticle(
	pools: FxPools,
	fromId: string,
	toId: string,
	decision: Decision,
	atMs: number,
	lifeMs: number = PARTICLE_LIFE_MS,
): boolean {
	if (!fromId || !toId || fromId === toId) return false;
	const idx = pickSlot(pools.particles);
	const slot = pools.particles[idx];
	if (!slot) return false;
	if (!slot.active) pools.liveParticles += 1;
	slot.active = true;
	slot.fromId = fromId;
	slot.toId = toId;
	slot.decision = decision;
	slot.startedAt = finite(atMs, 0);
	slot.lifeMs = Math.max(1, finite(lifeMs, PARTICLE_LIFE_MS));
	return true;
}

export function spawnCallFx(
	pools: FxPools,
	path: readonly string[],
	decision: Decision,
	atMs: number,
): void {
	const head = path[0];
	if (head) spawnRipple(pools, head, decision, atMs);
	for (let k = 0; k + 1 < path.length; k++) {
		const from = path[k];
		const to = path[k + 1];
		if (!from || !to) continue;
		for (let j = 0; j < PARTICLES_PER_HOP; j++) {
			spawnParticle(
				pools,
				from,
				to,
				decision,
				atMs + k * PARTICLE_HOP_DELAY_MS + j * PARTICLE_STAGGER_MS,
			);
		}
	}
}

export function reapFx(pools: FxPools, nowMs: number): number {
	const now = finite(nowMs, 0);
	let ripples = 0;
	for (let i = 0; i < pools.ripples.length; i++) {
		const r = pools.ripples[i];
		if (!r || !r.active) continue;
		if (now - r.startedAt >= RIPPLE_LIFE_MS) r.active = false;
		else ripples++;
	}
	let particles = 0;
	for (let i = 0; i < pools.particles.length; i++) {
		const p = pools.particles[i];
		if (!p || !p.active) continue;
		if (now - p.startedAt >= p.lifeMs) p.active = false;
		else particles++;
	}
	pools.liveRipples = ripples;
	pools.liveParticles = particles;
	return ripples + particles;
}

export function clearFx(pools: FxPools): void {
	for (let i = 0; i < pools.ripples.length; i++) {
		const r = pools.ripples[i];
		if (r) r.active = false;
	}
	for (let i = 0; i < pools.particles.length; i++) {
		const p = pools.particles[i];
		if (p) p.active = false;
	}
	pools.liveRipples = 0;
	pools.liveParticles = 0;
}

function clamp01(n: number): number {
	return !(n > 0) ? 0 : n > 1 ? 1 : n;
}

export function rippleProgress(ageMs: number): number {
	return clamp01(finite(ageMs, 0) / RIPPLE_LIFE_MS);
}

export function rippleRadius(t: number, nodeRadius: number): number {
	const e = 1 - (1 - clamp01(t)) * (1 - clamp01(t));
	return Math.max(2, finite(nodeRadius, 6)) + 4 + e * RIPPLE_REACH_PX;
}

export function rippleAlpha(t: number): number {
	const k = 1 - clamp01(t);
	return 0.75 * k * k;
}

export function rippleWidth(t: number): number {
	return 0.7 + 1.9 * (1 - clamp01(t));
}

export function particleT(ageMs: number, lifeMs: number): number {
	const age = finite(ageMs, -1);
	if (age < 0 || age >= lifeMs) return -1;
	const t = clamp01(age / Math.max(1, lifeMs));
	return t * t * (3 - 2 * t);
}

export function particleAlpha(t: number): number {
	const k = clamp01(t);
	return Math.min(1, k * 6, (1 - k) * 4) * 0.9;
}

export interface CurvePoint {
	x: number;
	y: number;
}

export function curvePoint(
	out: CurvePoint,
	ax: number,
	ay: number,
	bx: number,
	by: number,
	bow: number,
	t: number,
): CurvePoint {
	const dx = bx - ax;
	const dy = by - ay;
	const cx = (ax + bx) / 2 - dy * bow;
	const cy = (ay + by) / 2 + dx * bow;
	const u = 1 - t;
	out.x = u * u * ax + 2 * u * t * cx + t * t * bx;
	out.y = u * u * ay + 2 * u * t * cy + t * t * by;
	return out;
}

export const HOVER_FADE_HALF_LIFE_MS = 70;

export interface HoverFade {
	id: string | null;
	a: number;
	prevId: string | null;
	prevA: number;
}

export function createHoverFade(): HoverFade {
	return { id: null, a: 0, prevId: null, prevA: 0 };
}

export function stepHoverFade(
	state: HoverFade,
	hoverId: string | null,
	dtMs: number,
	halfLifeMs: number = HOVER_FADE_HALF_LIFE_MS,
): boolean {
	if (hoverId !== state.id) retargetHover(state, hoverId);
	const k = 1 - Math.pow(0.5, Math.max(0, dtMs) / Math.max(1e-6, halfLifeMs));
	const goal = state.id !== null ? 1 : 0;
	state.a += (goal - state.a) * k;
	if (state.a > 0.98) state.a = 1;
	if (state.a < 0.02 && goal === 0) state.a = 0;
	fadePrevious(state, k);
	return fadeIsMoving(state);
}

function fadeIsMoving(state: HoverFade): boolean {
	return (
		(state.id !== null && state.a < 1) ||
		(state.id === null && state.a > 0) ||
		state.prevId !== null
	);
}

function retargetHover(state: HoverFade, hoverId: string | null): void {
	const resume = hoverId !== null && hoverId === state.prevId ? state.prevA : 0;
	if (state.id !== null && state.a > 0.02) {
		state.prevId = state.id;
		state.prevA = state.a;
	} else if (resume > 0) {
		state.prevId = null;
		state.prevA = 0;
	}
	state.id = hoverId;
	state.a = resume;
}

function fadePrevious(state: HoverFade, k: number): void {
	if (state.prevId === null) return;
	state.prevA -= state.prevA * k;
	if (state.prevA < 0.02) {
		state.prevId = null;
		state.prevA = 0;
	}
}

export const CAPTION_TOOL_MAX_CHARS = 24;
export const CAPTION_TARGET_MAX_CHARS = 48;

export interface ActionCaption {
	readonly tool: string;
	readonly target: string;
	readonly decision: Decision;
	readonly text: string;
}

function cleanText(raw: string): string {
	let out = "";
	for (let i = 0; i < raw.length; i++) {
		const c = raw.charCodeAt(i);
		out += c < 32 || c === 127 ? " " : raw[i];
	}
	return out.replace(/\s+/g, " ").trim();
}

export function truncateEnd(text: string, max: number): string {
	const m = Math.max(1, Math.floor(finite(max, 1)));
	if (text.length <= m) return text;
	return `${text.slice(0, m - 1)}…`;
}

export function formatActionCaption(
	toolLabel: string,
	targetLabel: string | undefined,
	decision: Decision,
): ActionCaption {
	const tool = truncateEnd(cleanText(toolLabel), CAPTION_TOOL_MAX_CHARS);
	const target = targetLabel
		? bubbleTargetLabel(cleanText(targetLabel), CAPTION_TARGET_MAX_CHARS)
		: "";
	return {
		tool,
		target,
		decision,
		text: target.length > 0 ? `${tool} › ${target}` : tool,
	};
}
