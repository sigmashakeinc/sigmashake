import {
	BufferAttribute,
	CanvasTexture,
	DynamicDrawUsage,
	Group,
	InstancedBufferAttribute,
	InstancedBufferGeometry,
	LinearFilter,
	LinearMipmapLinearFilter,
	Mesh,
	NormalBlending,
	ShaderMaterial,
} from "three";

export const H_UNITS = 10;
export const SMOKE_AMOUNT_MIN = 0.5;
export const SMOKE_AMOUNT_MAX = 1.6;
export const SMOKE_AMOUNT_DEFAULT = 1.0;
export const SMOKE_END_S = 32.6;
export const SMOKE_STEP_S = 0.01;
export const SMOKE_SPRITE_SEED = 1212;
export const WARM_RANGE_H = 0.5;
export const WARM_STRENGTH = 0.7;
export const FIRE_X_H = 0.55;
export const FIRE_LEFT_X: ReadonlyArray<Knot> = [
	[8.4, 0.06],
	[12, 0.06],
	[13, -0.1],
	[14.2, -0.45],
	[32.6, -0.5],
];
export const FIRE_RIGHT_X: ReadonlyArray<Knot> = [
	[8.4, 0.2],
	[9, 0.31],
	[11, 0.31],
	[12, 0.5],
	[14.5, 0.62],
	[32.6, 0.65],
];
export const FIRE_BASE_Y_H = 0.08;
export const UNDER_RANGE_H = 0.6;
export const UNDER_RAMP_S: readonly [number, number] = [10, 12.5];
export const UNDER_Y_SQUASH = 0.8;
export const UNDER_GAIN = 0.6;
export const RELIEF_BY_KIND: Readonly<Record<SmokeKind, number>> = {ground: 1, steam: 0.7, trail: 1, vent: 0.3};
export const FIRE_Y_H = 0.24;
export const FIRE_SHARE = 0.8;
export const FIRE_AGE_S: readonly [number, number] = [0.8, 5];
export const GROUND_AO = 0.14;
export const WARM_WASH = 0.3;
export const WARM_WASH_S: readonly [number, number] = [10.5, 13.5];
export const WASH_X_H: readonly [number, number] = [-1.6, -0.6];
export const WASH_Y_H: readonly [number, number] = [0.5, 1.4];
export const EXPOSURE_CURVE: ReadonlyArray<Knot> = [
	[10.4, 1],
	[11, 0.8],
	[12, 0.7],
	[13, 0.64],
	[15, 0.55],
	[32.6, 0.55],
];
export const DUSK_SHARE = 0.4;

export function exposureAt(t: number): number {
	return t >= TRAIL_VISIBLE_FROM_S ? 1 : rateAt(EXPOSURE_CURVE, t);
}
export const GROUND_AO_TOP_H = 1;
export const WARM_GROUND_MAX_Y = 0.3;
export const SHADOW_TINT_NEUTRAL: readonly [number, number, number] = [0.93, 0.92, 0.93];

export type Knot = readonly [number, number];
export type SmokeKind = "ground" | "steam" | "trail" | "vent";

export const GROUND_RATE: ReadonlyArray<Knot> = [
	[0, 0],
	[8.3, 0],
	[8.4, 230],
	[9.4, 230],
	[9.5, 150],
	[10.5, 150],
	[11, 62],
	[14, 34],
	[17, 15],
	[32.6, 15],
];
export const GROUND_LIFE = 24.0;
export const STEAM_RATE: ReadonlyArray<Knot> = [
	[0, 0],
	[1.6, 0],
	[1.7, 70],
	[3, 85],
	[8.3, 90],
	[9, 0],
	[32.6, 0],
];
export const STEAM_LIFE = 10.0;
export const STEAM_GAP_DEPTH = 0.85;
export const STEAM_GAP_HALF_H = 0.2;
export const STEAM_BASE_Y = 0.06;
export const STEAM_FRONT_Z = 0.3;
export const STEAM_DOME = 0.6;
export const STEAM_BUMP: readonly [number, number] = [0.6, 0.8];
export const TRAIL_RATE: ReadonlyArray<Knot> = [
	[0, 0],
	[10.4, 0],
	[10.5, 1],
	[12, 2],
	[20, 1.5],
	[26, 0.5],
	[27, 0],
	[32.6, 0],
];
export const TRAIL_LIFE = 16.0;
export const VENT_RATE: ReadonlyArray<Knot> = [
	[0, 11],
	[3, 12],
	[8, 12],
	[9.5, 0],
	[32.6, 0],
];
export const VENT_LIFE = 4.5;
export const VENT_X_H = -0.1;
export const VENT_Y_H = 0.6;
export const VENT_DROP_H = 0.22;
export const VENT_ALPHA = 0.5;

const TWO_PI = 6.283185307179586;
export const SUN_DIR: readonly [number, number, number] = (() => {
	const l = Math.hypot(-9, 3, 3);
	return [-9 / l, 3 / l, 3 / l];
})();
const WARM_RGB: readonly [number, number, number] = [1, 0xa8 / 255, 0x56 / 255];
export const TAN_RGB: readonly [number, number, number] = [1, 0xb8 / 255, 0x78 / 255];
const RAND_STRIDE = 4;
const GOLDEN = 0.6180339887498949;
export const SUN_BASE = 0.95;
export const SUN_GAIN = 0.05;
export const SHADOW_RGB: readonly [number, number, number] = [0.66, 0.58, 0.5];
export const ROTATION_SPAN = 0.6;
export const SUN_CONTRAST = 2.2;
export const SUN_BIAS = 0.4;
export const SUN_CONTRAST_AERIAL = 1.5;
export const SUN_BIAS_AERIAL = 0.35;
export const WARM_RAMP_S: readonly [number, number] = [8.5, 10.2];
export const WARM_Y_SQUASH = 2.4;
export const GROUND_BILLOW_SHARE = 0.3;
export const GROUND_ALPHA = 0.96;
export const STEAM_ALPHA = 0.8;
export const TRAIL_ALPHA = 0.85;
export const TRAIL_VISIBLE_FROM_S = 16.59;
export const TRAIL_FADE_S: readonly [number, number] = [20.5, 23.5];

export function seededRandom(seed: number): () => number {
	let a = seed >>> 0;
	return () => {
		a = (a + 0x6d2b79f5) >>> 0;
		let t = Math.imul(a ^ (a >>> 15), a | 1);
		t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
		return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
	};
}

export function clampAmount(amount: number): number {
	if (!Number.isFinite(amount)) return SMOKE_AMOUNT_DEFAULT;
	return Math.min(SMOKE_AMOUNT_MAX, Math.max(SMOKE_AMOUNT_MIN, amount));
}

export function rateAt(knots: ReadonlyArray<Knot>, t: number): number {
	const first = knots[0];
	const last = knots[knots.length - 1];
	if (first === undefined || last === undefined) return 0;
	if (t <= first[0]) return first[1];
	if (t >= last[0]) return last[1];
	for (let i = 1; i < knots.length; i++) {
		const b = knots[i];
		const a = knots[i - 1];
		if (a === undefined || b === undefined) continue;
		if (t <= b[0]) {
			const span = b[0] - a[0];
			return span <= 0 ? b[1] : a[1] + ((b[1] - a[1]) * (t - a[0])) / span;
		}
	}
	return last[1];
}

export function buildSchedule(knots: ReadonlyArray<Knot>, amount: number, endS = SMOKE_END_S, startS = 0): Float64Array {
	const k = clampAmount(amount);
	const steps = Math.max(1, Math.round((endS - startS) / SMOKE_STEP_S));
	const spawn: number[] = [];
	let cum = 0;
	let next = 0.5;
	let prevRate = rateAt(knots, startS) * k;
	for (let s = 1; s <= steps; s++) {
		const t0 = startS + (s - 1) * SMOKE_STEP_S;
		const rate = rateAt(knots, startS + s * SMOKE_STEP_S) * k;
		const inc = ((prevRate + rate) / 2) * SMOKE_STEP_S;
		while (inc > 0 && cum + inc >= next) {
			spawn.push(t0 + ((next - cum) / inc) * SMOKE_STEP_S);
			next += 1;
		}
		cum += inc;
		prevRate = rate;
	}
	return Float64Array.from(spawn);
}

export function upperBound(sorted: Float64Array, x: number): number {
	let lo = 0;
	let hi = sorted.length;
	while (lo < hi) {
		const mid = (lo + hi) >>> 1;
		if ((sorted[mid] ?? 0) <= x) lo = mid + 1;
		else hi = mid;
	}
	return lo;
}

export interface AliveWindow {
	first: number;
	end: number;
}

export function aliveWindow(spawn: Float64Array, life: number, t: number, out: AliveWindow): AliveWindow {
	out.end = upperBound(spawn, t);
	out.first = upperBound(spawn, t - life);
	return out;
}

export function peakAlive(spawn: Float64Array, life: number): number {
	let peak = 0;
	let first = 0;
	for (let i = 0; i < spawn.length; i++) {
		const t = spawn[i] ?? 0;
		while (first < i && (spawn[first] ?? 0) <= t - life) first++;
		peak = Math.max(peak, i - first + 1);
	}
	return peak;
}

export interface SmokeSystemDef {
	readonly kind: SmokeKind;
	readonly life: number;
	readonly seed: number;
	readonly renderOrder: number;
	readonly knots: ReadonlyArray<Knot>;
	readonly lead?: number;
}

export const SMOKE_SYSTEMS: ReadonlyArray<SmokeSystemDef> = [
	{kind: "ground", life: GROUND_LIFE, seed: 4101, renderOrder: 2, knots: GROUND_RATE},
	{kind: "steam", life: STEAM_LIFE, seed: 4202, renderOrder: 1, knots: STEAM_RATE},
	{kind: "trail", life: TRAIL_LIFE, seed: 4303, renderOrder: 3, knots: TRAIL_RATE},
	{kind: "vent", life: VENT_LIFE, seed: 4404, renderOrder: 1.5, knots: VENT_RATE, lead: VENT_LIFE},
];

export interface SmokeSystem {
	readonly def: SmokeSystemDef;
	readonly spawn: Float64Array;
	readonly rnd: Float32Array;
	readonly nozzleY: Float32Array;
	readonly peak: number;
}

export function buildSmokeSystem(def: SmokeSystemDef, amount: number, nozzleYAt: (t: number) => number): SmokeSystem {
	const spawn = buildSchedule(def.knots, amount, SMOKE_END_S, -(def.lead ?? 0));
	const random = seededRandom(def.seed);
	const rnd = new Float32Array(spawn.length * RAND_STRIDE);
	for (let i = 0; i < rnd.length; i++) rnd[i] = random();
	const nozzleY = new Float32Array(spawn.length);
	if (def.kind === "trail") {
		for (let i = 0; i < spawn.length; i++) nozzleY[i] = nozzleYAt(spawn[i] ?? 0);
	}
	return {def, spawn, rnd, nozzleY, peak: peakAlive(spawn, def.life)};
}

export function buildSmokeSystems(amount: number, nozzleYAt: (t: number) => number): SmokeSystem[] {
	return SMOKE_SYSTEMS.map((def) => buildSmokeSystem(def, amount, nozzleYAt));
}

export interface SmokeBudget {
	readonly total: number;
	readonly peak: number;
	readonly concurrentPeak: number;
	readonly perSystem: ReadonlyArray<{readonly kind: SmokeKind; readonly total: number; readonly peak: number}>;
}

function concurrentPeak(systems: ReadonlyArray<SmokeSystem>): number {
	const w: AliveWindow = {first: 0, end: 0};
	let peak = 0;
	for (let t = 0; t <= SMOKE_END_S; t += 0.1) {
		let alive = 0;
		for (const s of systems) {
			aliveWindow(s.spawn, s.def.life, t, w);
			alive += w.end - w.first;
		}
		peak = Math.max(peak, alive);
	}
	return peak;
}

export function smokeBudget(systems: ReadonlyArray<SmokeSystem>): SmokeBudget {
	const perSystem = systems.map((s) => ({kind: s.def.kind, total: s.spawn.length, peak: s.peak}));
	return {
		total: perSystem.reduce((a, s) => a + s.total, 0),
		peak: perSystem.reduce((a, s) => a + s.peak, 0),
		concurrentPeak: concurrentPeak(systems),
		perSystem,
	};
}

const smooth = (a: number, b: number, x: number): number => {
	const u = Math.min(1, Math.max(0, (x - a) / (b - a)));
	return u * u * (3 - 2 * u);
};

type Stop = readonly [number, number, number, number];

function hex(c: number): [number, number, number] {
	return [((c >> 16) & 255) / 255, ((c >> 8) & 255) / 255, (c & 255) / 255];
}

function stop(age: number, c: number): Stop {
	const [r, g, b] = hex(c);
	return [age, r, g, b];
}

const GROUND_COLOR: ReadonlyArray<Stop> = [
	stop(0, 0xfffbe6),
	stop(1.5, 0xfff6dc),
	stop(3.6, 0xfdf0d2),
	stop(6.6, 0xf9ebcb),
	stop(9, 0xf6e6c4),
	stop(24, 0xf0e0c0),
];
const STEAM_COLOR: ReadonlyArray<Stop> = [stop(0, 0xf3f0e6), stop(3, 0xe9e5d9), stop(6, 0xe0dccf), stop(STEAM_LIFE, 0xd8d3c6)];
const VENT_COLOR: ReadonlyArray<Stop> = [stop(0, 0xf4f4f1), stop(2.5, 0xe8e8e4), stop(VENT_LIFE, 0xdcdcd8)];
const TRAIL_COLOR: ReadonlyArray<Stop> = [stop(0, 0xfaf3e6), stop(3, 0xf5ecdc), stop(6, 0xf0e5d2), stop(TRAIL_LIFE, 0xe2d6c6)];

export function rampColor(stops: ReadonlyArray<Stop>, age: number, out: Float64Array): void {
	const first = stops[0];
	const last = stops[stops.length - 1];
	if (first === undefined || last === undefined) return;
	if (age <= first[0]) {
		out[0] = first[1];
		out[1] = first[2];
		out[2] = first[3];
		return;
	}
	for (let i = 1; i < stops.length; i++) {
		const b = stops[i];
		const a = stops[i - 1];
		if (a === undefined || b === undefined) continue;
		if (age <= b[0]) {
			const u = (age - a[0]) / (b[0] - a[0]);
			out[0] = a[1] + (b[1] - a[1]) * u;
			out[1] = a[2] + (b[2] - a[2]) * u;
			out[2] = a[3] + (b[3] - a[3]) * u;
			return;
		}
	}
	out[0] = last[1];
	out[1] = last[2];
	out[2] = last[3];
}

export interface ParticleState {
	x: number;
	y: number;
	z: number;
	diameter: number;
	alpha: number;
	rotation: number;
	r: number;
	g: number;
	b: number;
	nx: number;
	ny: number;
	nz: number;
	core: number;
}

export function newParticleState(): ParticleState {
	return {x: 0, y: 0, z: 0, diameter: 0, alpha: 0, rotation: 0, r: 0, g: 0, b: 0, nx: 0, ny: 0, nz: 1, core: 0};
}

const rampScratch = new Float64Array(3);

interface GroundGroup {
	readonly to: number;
	readonly xFrom: number;
	readonly xSpan: number;
	readonly tauX: number;
	readonly tauY: number;
	readonly yBase: number;
	readonly ySpan: number;
	readonly profile: number;
	readonly drift: number;
	readonly billow: number;
	readonly chimney: number;
	readonly fadeFrom: number;
	readonly fadeTo: number;
	readonly aerial: number;
	readonly late: boolean;
}

const GROUND_GROUPS: ReadonlyArray<GroundGroup> = [
	{to: 0.41, xFrom: -0.4, xSpan: -0.95, tauX: 1.7, tauY: 1.8, yBase: 0.1, ySpan: 0.32, profile: 0.75, drift: 0.008, billow: GROUND_BILLOW_SHARE, chimney: 1, fadeFrom: 20.4, fadeTo: 24, aerial: 0.3, late: false},
	{to: 0.45, xFrom: -0.3, xSpan: 0.5, tauX: 0.7, tauY: 0.8, yBase: 0.02, ySpan: 0.06, profile: 0, drift: 0.004, billow: GROUND_BILLOW_SHARE, chimney: 0, fadeFrom: 8.5, fadeTo: 12, aerial: 0.5, late: false},
	{to: 0.79, xFrom: 0.15, xSpan: 0.85, tauX: 0.8, tauY: 0.9, yBase: 0.02, ySpan: 0.9, profile: 1, drift: 0.008, billow: GROUND_BILLOW_SHARE, chimney: 0, fadeFrom: 8.5, fadeTo: 14, aerial: 0.7, late: true},
	{to: 1.0, xFrom: 0.85, xSpan: 0.5, tauX: 0.8, tauY: 0.6, yBase: 0.1, ySpan: 1.1, profile: 1, drift: -0.06, billow: 1, chimney: 1.2, fadeFrom: 20.4, fadeTo: 24, aerial: 1, late: false},
];
export const GAP_CENTER_H = -0.2;
export const GAP_HALF_H = 0.55;
export const GAP_DEPTH = 0.7;
export const GAP_DEPTH_HIGH = 0.97;
export const GAP_HIGH_Y_H: readonly [number, number] = [0.15, 0.6];
export const GAP_RAMP_S: readonly [number, number] = [9.3, 10.9];
export const COLUMN_CORE = 0.55;
export const COLUMN_CORE_AGE_S: readonly [number, number] = [8, 20];
export const COLUMN_TOP_H = 3.7;
export const COLUMN_X0_H = -0.6;
export const COLUMN_LEAN = 0.25;
export const COLUMN_HALF_WIDTH_H = 0.38;
export const COLUMN_DEPTH_H = 0.9;
export const COLUMN_Z_H = -0.8;
export const COLUMN_DILATE_END_S = 24;
export const COLUMN_BASE_SHARE = 0.5;
export const COLUMN_WIDTH0 = 0.4;
export const COLUMN_SIZE0 = 0.75;
export const COLUMN_MIN_D = 0.3;
export const PAD_SIZE_AERIAL = 0.6;
export const PAD_Z_AERIAL = 0.3;
export const AERIAL_WHITEN = 0.7;
const WHITE_RGB: readonly [number, number, number] = [0.98, 0.97, 0.95];
export const COLUMN_ROOT0 = 0.5;
export const PAD_REACH_AERIAL = 1.1;
export const PAD_SQUASH_AERIAL = 0.2;
const CHIMNEY_FROM_AGE_S = 8;
const GROUND_LOBE_D = [0.3, 0.52] as const;
const GROUND_BILLOW_D = [0.7, 1.15] as const;

const fract = (x: number): number => x - Math.floor(x);

export function spriteRotation(base: number, age: number, spin: number): number {
	const limit = 0.5 * ROTATION_SPAN;
	return Math.min(limit, Math.max(-limit, (base - 0.5) * ROTATION_SPAN + 0.02 * age * (spin - 0.5)));
}

function groundGroupIndex(u: number): number {
	let gi = 0;
	while (gi < GROUND_GROUPS.length - 1 && u >= (GROUND_GROUPS[gi]?.to ?? 1)) gi++;
	return gi;
}

function groundLane(u: number, gi: number, g: GroundGroup): number {
	const lo = gi === 0 ? 0 : (GROUND_GROUPS[gi - 1]?.to ?? 0);
	return (u - lo) / (g.to - lo);
}

function groundSize(g: GroundGroup, q: number): number {
	const full = g.billow >= 1;
	if (full || q < g.billow) {
		const tier = full ? q : q / g.billow;
		return (GROUND_BILLOW_D[0] + (GROUND_BILLOW_D[1] - GROUND_BILLOW_D[0]) * tier) * (full ? 1.05 : 1);
	}
	return GROUND_LOBE_D[0] + (GROUND_LOBE_D[1] - GROUND_LOBE_D[0]) * (q - g.billow) / (1 - g.billow);
}

function groundKy(g: GroundGroup, a: number): number {
	return g.late ? 1 - Math.exp(-((a / g.tauY) ** 2)) : 1 - Math.exp(-a / g.tauY);
}

function groundLift(g: GroundGroup, lane: number): number {
	return 1 - 0.9 * g.profile * (1 - smooth(0.2, 0.9, lane));
}

function groundRise(g: GroundGroup, w: number, a: number): number {
	return g.chimney * Math.pow(Math.max(0, a - CHIMNEY_FROM_AGE_S), 1.2) * (0.4 + 0.6 * w);
}

function groundBase(g: GroundGroup, u: number, v: number, w: number, a: number, lane: number, size: number, out: ParticleState): void {
	const kx = 1 - Math.exp(-a / g.tauX);
	const ky = groundKy(g, a);
	const grow = 1 - Math.exp(-a / 2.5);
	const rise = groundRise(g, w, a);
	const sgn = Math.sign(g.xSpan);
	out.x = 0.1 * sgn + (g.xFrom - 0.1 * sgn + g.xSpan * lane) * kx + 0.02 * a * sgn - 1.1 * rise;
	out.y = 0.1 + (g.yBase + g.ySpan * w) * groundLift(g, lane) * ky + g.drift * a * (0.3 + 0.7 * w) + rise;
	out.z = (fract(u * 13.37 + v * 7.1) - 0.5) * 1.2 * kx - 0.5 * rise;
	out.diameter = size * (0.55 + 0.45 * grow) * (1 + 0.06 * Math.sin(1.7 * a + TWO_PI * v)) * (1 + 0.12 * Math.min(rise, 4));
	out.rotation = spriteRotation(v, a, w);
	const lx = (g.xSpan < 0 ? -1 : 0.55) * (2 * lane - 1);
	out.nx = 0.9 * lx + 0.5 * (fract(v * 31.7 + w * 5.3) - 0.5);
	out.ny = 0.9 * (2 * w - 1) * (0.4 + 0.6 * ky);
	out.nz = 0.5;
	out.core = 0;
}

function groundColumn(gi: number, u: number, v: number, w: number, a: number, t: number, size: number, out: ParticleState): void {
	const dilate = smooth(TRAIL_VISIBLE_FROM_S, COLUMN_DILATE_END_S, t);
	const h = gi === 0 ? COLUMN_BASE_SHARE * w : 0.65 * w + 0.35 * smooth(3, 9.5, a);
	const y = 0.15 + COLUMN_TOP_H * h;
	out.y = y;
	out.x = COLUMN_X0_H * (COLUMN_ROOT0 + (1 - COLUMN_ROOT0) * smooth(1, 7, a)) - COLUMN_LEAN * y + COLUMN_HALF_WIDTH_H * (0.3 + 0.7 * h) * (COLUMN_WIDTH0 + (1 - COLUMN_WIDTH0) * dilate) * (2 * v - 1);
	out.z = COLUMN_Z_H + COLUMN_DEPTH_H * (fract(u * 13.37 + v * 7.1) - 0.5);
	out.diameter = Math.max(COLUMN_MIN_D, size * (0.65 + 0.6 * h) * (COLUMN_SIZE0 + (1 - COLUMN_SIZE0) * dilate));
	out.nx = 0.9 * (2 * v - 1);
	out.ny = 0.8 * (h - 0.3);
	out.core = COLUMN_CORE * (1 - smooth(0.2, 0.85, h)) * (1 - smooth(COLUMN_CORE_AGE_S[0], COLUMN_CORE_AGE_S[1], a));
}

function groundPad(out: ParticleState): void {
	out.x *= PAD_REACH_AERIAL;
	out.y = 0.1 + (out.y - 0.1) * PAD_SQUASH_AERIAL;
	out.z *= PAD_Z_AERIAL;
	out.diameter *= PAD_SIZE_AERIAL;
}

function groundAerial(g: GroundGroup, gi: number, u: number, v: number, w: number, a: number, t: number, size: number, out: ParticleState): void {
	if (g.chimney > 0) groundColumn(gi, u, v, w, a, t, size, out);
	else groundPad(out);
}

function groundGapDepth(y: number): number {
	return GAP_DEPTH + (GAP_DEPTH_HIGH - GAP_DEPTH) * smooth(GAP_HIGH_Y_H[0], GAP_HIGH_Y_H[1], y);
}

function groundGap(aerial: boolean, t: number, x: number): number {
	if (aerial) return 0;
	const gapU = (x - GAP_CENTER_H) / GAP_HALF_H;
	return smooth(GAP_RAMP_S[0], GAP_RAMP_S[1], t) * Math.exp(-gapU * gapU);
}

function groundAlpha(g: GroundGroup, a: number, t: number, aerial: boolean, amount: number, out: ParticleState): number {
	const gap = groundGap(aerial, t, out.x);
	const aerialMix = aerial ? 1 : 0;
	return GROUND_ALPHA * amount * (1 - groundGapDepth(out.y) * gap) * smooth(0, 0.35, a) * (1 - smooth(g.fadeFrom, g.fadeTo, a)) * (1 - aerialMix * (1 - g.aerial));
}

function groundState(u: number, v: number, w: number, q: number, a: number, t: number, amount: number, out: ParticleState): void {
	const gi = groundGroupIndex(u);
	const g = GROUND_GROUPS[gi] as GroundGroup;
	const size = groundSize(g, q);
	groundBase(g, u, v, w, a, groundLane(u, gi, g), size, out);
	const aerial = t >= TRAIL_VISIBLE_FROM_S;
	if (aerial) groundAerial(g, gi, u, v, w, a, t, size, out);
	out.alpha = groundAlpha(g, a, t, aerial, amount, out);
	rampColor(GROUND_COLOR, a, rampScratch);
	if (aerial) whiten(rampScratch, AERIAL_WHITEN);
}

function whiten(c: Float64Array, share: number): void {
	for (let k = 0; k < 3; k++) c[k] = (c[k] ?? 0) + ((WHITE_RGB[k] ?? 1) - (c[k] ?? 0)) * share;
}

function steamGap(x: number): number {
	return 1 - STEAM_GAP_DEPTH * Math.exp(-((x / STEAM_GAP_HALF_H) ** 2));
}

function steamBump(u: number, v: number): number {
	return STEAM_BUMP[0] + STEAM_BUMP[1] * fract(u * 17.3 + v * 5.7);
}

function steamState(u: number, v: number, w: number, q: number, a: number, amount: number, out: ParticleState): void {
	const half = Math.min(0.95, 0.05 + 0.1 * a);
	const roof = Math.min(0.5, 0.14 + 0.12 * Math.sqrt(a));
	const size = Math.min(0.8 * roof, (0.16 + 0.2 * q + 0.14 * (1 - Math.exp(-a / 3))) * (0.5 + 0.5 * (1 - Math.exp(-a / 1.5))));
	const xn = (2 * u - 1 + 0.12) * 0.85;
	out.x = xn * half;
	out.y = STEAM_BASE_Y + size * 0.4 + w * steamBump(u, v) * Math.max(0, roof - 1.3 * size) * (1 - STEAM_DOME * (2 * Math.abs(xn) - 1) ** 2);
	out.z = STEAM_FRONT_Z + 0.3 * v;
	out.diameter = size;
	out.rotation = spriteRotation(u, a, w);
	out.nx = 0.9 * (2 * u - 1);
	out.ny = 0.6 * (2 * w - 1);
	out.nz = 0.5;
	out.alpha = STEAM_ALPHA * amount * smooth(0, 0.25, a) * (1 - smooth(0.45 * STEAM_LIFE, 0.8 * STEAM_LIFE, a)) * steamGap(out.x);
	rampColor(STEAM_COLOR, a, rampScratch);
}

function ventState(u: number, v: number, w: number, q: number, a: number, amount: number, out: ParticleState): void {
	const fall = 1 - Math.exp(-a / 2.2);
	out.x = VENT_X_H - 0.04 * fall * (0.4 + u) + 0.012 * Math.sin(2.1 * a + TWO_PI * v);
	out.y = VENT_Y_H + 0.04 * q - VENT_DROP_H * fall * (0.7 + 0.5 * w);
	out.z = 0.12 + 0.05 * (v - 0.5);
	out.diameter = (0.015 + 0.02 * q) * (0.8 + 0.6 * (1 - Math.exp(-a / 1.5)));
	out.rotation = spriteRotation(v, a, u);
	out.nx = 0.9 * (2 * u - 1);
	out.ny = 0.3;
	out.nz = 0.5;
	out.alpha = VENT_ALPHA * amount * smooth(0, 0.5, a) * (1 - smooth(0.5 * VENT_LIFE, VENT_LIFE, a));
	rampColor(VENT_COLOR, a, rampScratch);
}

function trailState(
	u: number,
	v: number,
	w: number,
	q: number,
	a: number,
	t: number,
	amount: number,
	nozzleY: number,
	out: ParticleState,
): void {
	out.x = 0.05 * (u - 0.5) - (0.1 + 0.15 * w) * a + 0.15 * Math.sin(1.1 * a + TWO_PI * v) * (1 - Math.exp(-a / 2.5)) + 0.1 * a * (u - 0.5);
	out.z = 0.04 * (q - 0.5) + 0.12 * a * (q - 0.5) - 0.3;
	out.y = nozzleY + 0.12 * a * w;
	out.diameter = (0.2 + 0.5 * (1 - Math.exp(-a / 4))) * (0.75 + 0.5 * w) * (1 + 0.08 * Math.sin(2.1 * a + TWO_PI * v));
	out.rotation = spriteRotation(v, a, u);
	out.nx = 0.9 * (2 * u - 1);
	out.ny = 0.4 * (2 * w - 1);
	out.nz = 0.5;
	out.alpha = TRAIL_ALPHA * amount * smooth(0, 0.3, a) * (1 - smooth(0.5 * TRAIL_LIFE, TRAIL_LIFE, a)) * (1 - smooth(TRAIL_FADE_S[0], TRAIL_FADE_S[1], t));
	rampColor(TRAIL_COLOR, a, rampScratch);
}

interface Draw {
	u: number;
	v: number;
	w: number;
	q: number;
	a: number;
	t: number;
	amount: number;
	nozzleY: number;
}

type StateFn = (d: Draw, out: ParticleState) => void;

const draw: Draw = {u: 0, v: 0, w: 0, q: 0, a: 0, t: 0, amount: 0, nozzleY: 0};

const STATE_BY_KIND: Readonly<Record<SmokeKind, StateFn>> = {
	ground: (d, out) => groundState(d.u, d.v, d.w, d.q, d.a, d.t, d.amount, out),
	steam: (d, out) => steamState(d.u, d.v, d.w, d.q, d.a, d.amount, out),
	vent: (d, out) => ventState(d.u, d.v, d.w, d.q, d.a, d.amount, out),
	trail: (d, out) => trailState(d.u, d.v, d.w, d.q, d.a, d.t, d.amount, d.nozzleY, out),
};

function loadDraw(sys: SmokeSystem, i: number, t: number, amount: number, d: Draw): void {
	const o = i * RAND_STRIDE;
	d.a = t - (sys.spawn[i] ?? 0);
	d.u = sys.rnd[o] ?? 0;
	d.v = sys.rnd[o + 1] ?? 0;
	d.w = sys.rnd[o + 2] ?? 0;
	d.q = sys.rnd[o + 3] ?? 0;
	d.t = t;
	d.amount = amount;
	d.nozzleY = sys.nozzleY[i] ?? 0;
}

export function particleState(sys: SmokeSystem, i: number, t: number, amount: number, out: ParticleState): ParticleState {
	loadDraw(sys, i, t, amount, draw);
	out.core = 0;
	STATE_BY_KIND[sys.def.kind](draw, out);
	out.r = rampScratch[0] ?? 0;
	out.g = rampScratch[1] ?? 0;
	out.b = rampScratch[2] ?? 0;
	return out;
}

export function thinKeeps(i: number, thin: number): boolean {
	if (thin >= 1) return true;
	return (i * GOLDEN) % 1 < thin;
}

export interface SmokeLighting {
	thrust: number;
	fade: number;
	nozzleY: number;
	thin: number;
}

export interface SmokeBuffers {
	readonly posSize: Float32Array;
	readonly color: Float32Array;
	readonly rotVar: Float32Array;
	readonly under: Float32Array;
	readonly relief: Float32Array;
}

export function newSmokeBuffers(capacity: number): SmokeBuffers {
	return {
		posSize: new Float32Array(capacity * 4),
		color: new Float32Array(capacity * 4),
		rotVar: new Float32Array(capacity * 2),
		under: new Float32Array(capacity),
		relief: new Float32Array(capacity),
	};
}

const win: AliveWindow = {first: 0, end: 0};
const scratch = newParticleState();

interface LightFrame {
	warmBase: number;
	contrast: number;
	bias: number;
	wash: number;
	dusk: number;
	heatY: number;
	ground: boolean;
	t: number;
	underRamp: number;
}

const lightFrame: LightFrame = {warmBase: 0, contrast: 0, bias: 0, wash: 0, dusk: 0, heatY: 0, ground: false, t: 0, underRamp: 0};

function setLightFrame(sys: SmokeSystem, t: number, light: SmokeLighting, f: LightFrame): void {
	const aerial = t >= TRAIL_VISIBLE_FROM_S;
	const washRamp = smooth(WARM_WASH_S[0], WARM_WASH_S[1], t);
	f.warmBase = light.thrust * WARM_STRENGTH * smooth(WARM_RAMP_S[0], WARM_RAMP_S[1], t);
	f.contrast = aerial ? SUN_CONTRAST_AERIAL : SUN_CONTRAST;
	f.bias = aerial ? SUN_BIAS_AERIAL : SUN_BIAS;
	f.wash = aerial ? 0 : WARM_WASH * washRamp;
	f.dusk = 1 - DUSK_SHARE * (1 - exposureAt(t));
	f.heatY = sys.def.kind === "trail" ? light.nozzleY : Math.min(light.nozzleY, WARM_GROUND_MAX_Y);
	f.ground = sys.def.kind === "ground" && !aerial;
	f.t = t;
	f.underRamp = smooth(UNDER_RAMP_S[0], UNDER_RAMP_S[1], t);
}

export function fireSpan(t: number): readonly [number, number] {
	return [rateAt(FIRE_LEFT_X, t), rateAt(FIRE_RIGHT_X, t)];
}

function fireGap(x: number, t: number): number {
	const [left, right] = fireSpan(t);
	return Math.max(left - x, x - right, 0);
}

function fireAmount(p: ParticleState, age: number, f: LightFrame): number {
	if (!f.ground) return 0;
	return FIRE_SHARE * Math.exp(-((fireGap(p.x, f.t) / FIRE_X_H) ** 2)) * (1 - smooth(0, FIRE_Y_H, p.y)) * (1 - smooth(FIRE_AGE_S[0], FIRE_AGE_S[1], age));
}

function underAmount(p: ParticleState, f: LightFrame): number {
	if (!f.ground) return 0;
	const reach = Math.hypot(fireGap(p.x, f.t), (p.y - FIRE_BASE_Y_H) * UNDER_Y_SQUASH);
	return f.warmBase * f.underRamp * UNDER_GAIN * Math.exp(-reach / UNDER_RANGE_H);
}

function warmAmount(p: ParticleState, age: number, f: LightFrame): number {
	const dy = (p.y - f.heatY) * WARM_Y_SQUASH;
	const near = Math.exp(-Math.hypot(p.x, dy, p.z) / WARM_RANGE_H);
	return Math.max(near, fireAmount(p, age, f)) * f.warmBase;
}

function tanAmount(p: ParticleState, f: LightFrame): number {
	return Math.max(f.wash * smooth(WASH_X_H[0], WASH_X_H[1], p.x) * (1 - smooth(WASH_Y_H[0], WASH_Y_H[1], p.y)), p.core) * f.warmBase;
}

function litAmount(p: ParticleState, f: LightFrame): number {
	const nl = Math.hypot(p.nx, p.ny, p.nz) || 1;
	const facing = (p.nx * SUN_DIR[0] + p.ny * SUN_DIR[1] + p.nz * SUN_DIR[2]) / nl;
	return Math.min(1, Math.max(0, 0.5 + 0.5 * f.contrast * facing + f.bias));
}

function sunAmount(p: ParticleState, lit: number, f: LightFrame): number {
	const occlusion = f.ground ? 1 - GROUND_AO * (1 - smooth(0, GROUND_AO_TOP_H, p.y)) : 1;
	return (SUN_BASE + SUN_GAIN * lit) * occlusion * f.dusk;
}

function tintChannel(c: number, warmC: number, tanC: number, shadow: number, lit: number, warm: number, tanAmt: number, sunW: number): number {
	const shade = shadow + (1 - shadow) * lit;
	return Math.min(1, (c + (warmC - c) * warm + (tanC - c) * tanAmt * (1 - warm)) * sunW * (shade + (1 - shade) * warm));
}

interface ParticleLook {
	alpha: number;
	variant: number;
	warm: number;
	tan: number;
	lit: number;
	sunW: number;
	under: number;
	relief: number;
}

const look: ParticleLook = {alpha: 0, variant: 0, warm: 0, tan: 0, lit: 0, sunW: 0, under: 0, relief: 1};

export function variantOf(u: number, w: number): number {
	return Math.min(ATLAS_VARIANTS - 1, Math.floor(fract(u * 61.7 + w * 19.3) * ATLAS_VARIANTS));
}

function writeParticle(buf: SmokeBuffers, n: number, p: ParticleState, k: ParticleLook): void {
	const o4 = n * 4;
	const o2 = n * 2;
	buf.posSize[o4] = p.x * H_UNITS;
	buf.posSize[o4 + 1] = p.y * H_UNITS;
	buf.posSize[o4 + 2] = p.z * H_UNITS;
	buf.posSize[o4 + 3] = p.diameter * H_UNITS;
	buf.color[o4] = tintChannel(p.r, WARM_RGB[0], TAN_RGB[0], SHADOW_RGB[0], k.lit, k.warm, k.tan, k.sunW);
	buf.color[o4 + 1] = tintChannel(p.g, WARM_RGB[1], TAN_RGB[1], SHADOW_RGB[1], k.lit, k.warm, k.tan, k.sunW);
	buf.color[o4 + 2] = tintChannel(p.b, WARM_RGB[2], TAN_RGB[2], SHADOW_RGB[2], k.lit, k.warm, k.tan, k.sunW);
	buf.color[o4 + 3] = k.alpha;
	buf.rotVar[o2] = p.rotation;
	buf.rotVar[o2 + 1] = k.variant;
	buf.under[n] = k.under;
	buf.relief[n] = k.relief;
}

function emitParticle(sys: SmokeSystem, i: number, t: number, p: ParticleState, alpha: number, f: LightFrame, buf: SmokeBuffers, n: number): void {
	const age = t - (sys.spawn[i] ?? 0);
	look.alpha = alpha;
	look.warm = warmAmount(p, age, f);
	look.tan = tanAmount(p, f);
	look.lit = litAmount(p, f);
	const sun = sunAmount(p, look.lit, f);
	look.sunW = sun + (1 - sun) * look.warm;
	look.variant = variantOf(sys.rnd[i * RAND_STRIDE] ?? 0, sys.rnd[i * RAND_STRIDE + 2] ?? 0);
	look.under = underAmount(p, f);
	look.relief = RELIEF_BY_KIND[sys.def.kind];
	writeParticle(buf, n, p, look);
}

export function fillSmokeBuffers(
	sys: SmokeSystem,
	t: number,
	amount: number,
	light: SmokeLighting,
	buf: SmokeBuffers,
): number {
	if (sys.def.kind === "trail" && t < TRAIL_VISIBLE_FROM_S) return 0;
	aliveWindow(sys.spawn, sys.def.life, t, win);
	const cap = buf.rotVar.length / 2;
	setLightFrame(sys, t, light, lightFrame);
	let n = 0;
	for (let i = win.first; i < win.end && n < cap; i++) {
		if (!thinKeeps(i, light.thin)) continue;
		const p = particleState(sys, i, t, amount, scratch);
		const alpha = Math.min(1, Math.max(0, p.alpha * light.fade));
		if (alpha <= 0.002) continue;
		emitParticle(sys, i, t, p, alpha, lightFrame, buf, n);
		n++;
	}
	return n;
}

export type CanvasFactory = () => HTMLCanvasElement;

export const ATLAS_VARIANTS = 4;
const ATLAS_VARIANT = 256;

interface LobeTier {
	readonly count: number;
	readonly radius: readonly [number, number];
	readonly reach: readonly [number, number];
	readonly peak: number;
}

const LOBE_TIERS: ReadonlyArray<LobeTier> = [
	{count: 3, radius: [0.24, 0.32], reach: [0.2, 0.6], peak: 0.3},
	{count: 9, radius: [0.1, 0.15], reach: [0.4, 0.8], peak: 0.2},
	{count: 22, radius: [0.04, 0.065], reach: [0.5, 0.85], peak: 0.1},
];
const LOBE_SOLID = 0.85;
const FEATHER_FROM = 0.9;
const DOME_STOPS = 8;
const HEIGHT_BLUR_PX = 3.5;
const BASE_DOME_RADIUS = 0.5;
const BASE_DOME_PEAK = 0.12;

interface Lobe {
	readonly cx: number;
	readonly cy: number;
	readonly r: number;
	readonly peak: number;
}

function makeLobe(size: number, tier: LobeTier, centre: boolean, random: () => number): Lobe {
	const r = size * (tier.radius[0] + random() * (tier.radius[1] - tier.radius[0]));
	const angle = random() * TWO_PI;
	const reach = tier.reach[0] + random() * (tier.reach[1] - tier.reach[0]);
	const dist = centre ? 0 : (0.5 * size - r) * reach;
	return {cx: size * 0.5 + Math.cos(angle) * dist, cy: size * 0.5 + Math.sin(angle) * dist * 0.9, r, peak: tier.peak};
}

function makeLobes(size: number, random: () => number): Lobe[] {
	const lobes: Lobe[] = [];
	for (const tier of LOBE_TIERS) {
		for (let k = 0; k < tier.count; k++) lobes.push(makeLobe(size, tier, lobes.length === 0, random));
	}
	return lobes;
}

function softStops(g: CanvasGradient, rgb: string, solid: number): void {
	for (let k = 0; k <= 8; k++) {
		const x = k / 8;
		g.addColorStop(x, `rgba(${rgb},${(1 - smooth(solid, 1, x)).toFixed(3)})`);
	}
}

function paintAlpha(ctx: CanvasRenderingContext2D, ox: number, size: number, lobes: ReadonlyArray<Lobe>): void {
	ctx.save();
	ctx.beginPath();
	ctx.rect(ox, 0, size, size);
	ctx.clip();
	for (const lobe of lobes) {
		ctx.save();
		ctx.translate(ox + lobe.cx, lobe.cy);
		const g = ctx.createRadialGradient(0, 0, 0, 0, 0, lobe.r);
		softStops(g, "255,255,255", LOBE_SOLID);
		ctx.fillStyle = g;
		ctx.fillRect(-lobe.r, -lobe.r, 2 * lobe.r, 2 * lobe.r);
		ctx.restore();
	}
	ctx.globalCompositeOperation = "destination-in";
	const feather = ctx.createRadialGradient(ox + size / 2, size / 2, 0, ox + size / 2, size / 2, size / 2);
	feather.addColorStop(0, "rgba(255,255,255,1)");
	feather.addColorStop(FEATHER_FROM, "rgba(255,255,255,1)");
	feather.addColorStop(1, "rgba(255,255,255,0)");
	ctx.fillStyle = feather;
	ctx.fillRect(ox, 0, size, size);
	ctx.restore();
}

function paintDome(ctx: CanvasRenderingContext2D, r: number, peak: number): void {
	const g = ctx.createRadialGradient(0, 0, 0, 0, 0, r);
	for (let k = 0; k <= DOME_STOPS; k++) {
		const x = k / DOME_STOPS;
		const v = Math.round(255 * peak * (1 - x * x));
		g.addColorStop(x, `rgb(${v},${v},${v})`);
	}
	ctx.fillStyle = g;
	ctx.beginPath();
	ctx.arc(0, 0, r, 0, TWO_PI);
	ctx.fill();
}

function paintHeight(ctx: CanvasRenderingContext2D, ox: number, size: number, lobes: ReadonlyArray<Lobe>): void {
	ctx.save();
	ctx.beginPath();
	ctx.rect(ox, size, size, size);
	ctx.clip();
	ctx.fillStyle = "rgb(0,0,0)";
	ctx.fillRect(ox, size, size, size);
	ctx.globalCompositeOperation = "lighter";
	ctx.filter = `blur(${HEIGHT_BLUR_PX}px)`;
	ctx.save();
	ctx.translate(ox + size / 2, size + size / 2);
	paintDome(ctx, size * BASE_DOME_RADIUS, BASE_DOME_PEAK);
	ctx.restore();
	for (const lobe of lobes) {
		ctx.save();
		ctx.translate(ox + lobe.cx, size + lobe.cy);
		paintDome(ctx, lobe.r, lobe.peak);
		ctx.restore();
	}
	ctx.filter = "none";
	ctx.restore();
}

function paintVariant(ctx: CanvasRenderingContext2D, ox: number, size: number, random: () => number): void {
	const lobes = makeLobes(size, random);
	paintAlpha(ctx, ox, size, lobes);
	paintHeight(ctx, ox, size, lobes);
}

export function makeSmokeAtlas(makeCanvas: CanvasFactory): CanvasTexture {
	const canvas = makeCanvas();
	canvas.width = ATLAS_VARIANTS * ATLAS_VARIANT;
	canvas.height = 2 * ATLAS_VARIANT;
	const ctx = canvas.getContext("2d");
	if (ctx === null) throw new Error("2D canvas is not available");
	const random = seededRandom(SMOKE_SPRITE_SEED);
	for (let v = 0; v < ATLAS_VARIANTS; v++) paintVariant(ctx, v * ATLAS_VARIANT, ATLAS_VARIANT, random);
	const texture = new CanvasTexture(canvas);
	texture.generateMipmaps = true;
	texture.minFilter = LinearMipmapLinearFilter;
	texture.magFilter = LinearFilter;
	return texture;
}

const VERTEX = `
attribute vec4 aPosSize;
attribute vec4 aColor;
attribute vec2 aRotVar;
attribute float aUnder;
attribute float aRelief;
varying vec2 vUv;
varying vec4 vColor;
varying float vVar;
varying float vUnder;
varying float vRelief;
void main() {
	vec4 mv = modelViewMatrix * vec4(aPosSize.xyz, 1.0);
	float frameH = 2.0 * max(-mv.z, 0.001) / projectionMatrix[1][1];
	float size = min(aPosSize.w, 0.9 * frameH);
	float c = cos(aRotVar.x);
	float s = sin(aRotVar.x);
	vec2 q = position.xy * size;
	mv.xy += vec2(c * q.x - s * q.y, s * q.x + c * q.y);
	gl_Position = projectionMatrix * mv;
	vUv = position.xy + 0.5;
	vColor = aColor;
	vVar = aRotVar.y;
	vUnder = aUnder;
	vRelief = aRelief;
}
`;

const FRAGMENT = `
#define LIGHT normalize(vec3(-0.62, 0.52, 0.6))
#define SHADOW vec3(0.56, 0.5, 0.43)
#define UNDER_RGB vec3(1.0, 0.7, 0.46)
#define BUMP_K 0.08
#define LIT_BASE 0.62
#define LIT_GAIN 0.9
#define CAVITY 0.95
#define EDGE_MIN 0.012
uniform float uExposure;
#define HIGHLIGHT 0.55
uniform sampler2D uMap;
varying vec2 vUv;
varying vec4 vColor;
varying float vVar;
varying float vUnder;
varying float vRelief;
float heightAt(vec2 uv) {
	vec2 c = clamp(uv, 0.0, 1.0);
	return texture2D(uMap, vec2(c.x * 0.25 + 0.25 * vVar, 0.5 * c.y)).r;
}
void main() {
	float ux = vUv.x * 0.25 + 0.25 * vVar;
	float a = texture2D(uMap, vec2(ux, 0.5 + 0.5 * vUv.y)).a;
	float e = max(EDGE_MIN, 1.5 * fwidth(vUv.x));
	float h = heightAt(vUv);
	vec2 g = vec2(heightAt(vUv + vec2(e, 0.0)) - heightAt(vUv - vec2(e, 0.0)), heightAt(vUv + vec2(0.0, e)) - heightAt(vUv - vec2(0.0, e))) / (2.0 * e);
	vec3 n = normalize(vec3(-g * BUMP_K, 1.0));
	float relief = smoothstep(0.0, 0.14, h) * vRelief;
	float lit = clamp(LIT_BASE + relief * LIT_GAIN * (dot(n, LIGHT) - LIGHT.z), 0.0, 1.0);
	float cavity = mix(1.0, mix(CAVITY, 1.0, smoothstep(0.02, 0.3, h)), vRelief);
	vec3 shade = mix(SHADOW * mix(1.0, uExposure, 0.6), vec3(1.0), lit) * cavity;
	float under = vUnder * (0.1 + 0.9 * smoothstep(0.7, 0.05, vUv.y));
	vec3 base = mix(vColor.rgb, UNDER_RGB, under);
	vec3 rgb = base * shade * 1.15 * mix(1.0, uExposure, 0.4);
	rgb = mix(rgb, min(vec3(1.0), vColor.rgb * 1.3 + vec3(0.04, 0.05, 0.08)), HIGHLIGHT * smoothstep(0.6, 1.0, lit) * (1.0 - under));
	gl_FragColor = vec4(min(vec3(1.0), rgb), a * vColor.a);
}
`;

interface SystemMesh {
	readonly system: SmokeSystem;
	readonly mesh: Mesh;
	readonly geometry: InstancedBufferGeometry;
	readonly buffers: SmokeBuffers;
	readonly attrs: ReadonlyArray<InstancedBufferAttribute>;
	alive: number;
}

function quadGeometry(): InstancedBufferGeometry {
	const g = new InstancedBufferGeometry();
	g.setAttribute("position", new BufferAttribute(new Float32Array([-0.5, -0.5, 0, 0.5, -0.5, 0, 0.5, 0.5, 0, -0.5, 0.5, 0]), 3));
	g.setIndex([0, 1, 2, 0, 2, 3]);
	g.instanceCount = 0;
	return g;
}

function instanced(array: Float32Array, size: number): InstancedBufferAttribute {
	const attr = new InstancedBufferAttribute(array, size);
	attr.setUsage(DynamicDrawUsage);
	return attr;
}

export interface SmokeFrame {
	readonly t: number;
	readonly thrust: number;
	readonly fade: number;
	readonly nozzleY: number;
}

export interface SmokeFieldOptions {
	readonly amount?: number;
	readonly nozzleYAt: (t: number) => number;
	readonly makeCanvas?: CanvasFactory;
}

export class SmokeField {
	readonly group = new Group();
	readonly amount: number;
	readonly budget: SmokeBudget;
	private readonly texture: CanvasTexture;
	private readonly material: ShaderMaterial;
	private readonly parts: SystemMesh[];
	private thin = 1;
	private disposed = false;

	constructor(opts: SmokeFieldOptions) {
		this.amount = clampAmount(opts.amount ?? SMOKE_AMOUNT_DEFAULT);
		const systems = buildSmokeSystems(this.amount, opts.nozzleYAt);
		this.budget = smokeBudget(systems);
		this.texture = makeSmokeAtlas(opts.makeCanvas ?? (() => document.createElement("canvas")));
		this.material = new ShaderMaterial({
			uniforms: {uMap: {value: this.texture}, uExposure: {value: 1}},
			vertexShader: VERTEX,
			fragmentShader: FRAGMENT,
			transparent: true,
			depthWrite: false,
			depthTest: true,
			blending: NormalBlending,
		});
		this.parts = systems.map((system) => this.buildPart(system));
	}

	private buildPart(system: SmokeSystem): SystemMesh {
		const cap = Math.max(1, system.peak);
		const buffers = newSmokeBuffers(cap);
		const geometry = quadGeometry();
		const attrs = [instanced(buffers.posSize, 4), instanced(buffers.color, 4), instanced(buffers.rotVar, 2), instanced(buffers.under, 1), instanced(buffers.relief, 1)];
		geometry.setAttribute("aPosSize", attrs[0] as InstancedBufferAttribute);
		geometry.setAttribute("aColor", attrs[1] as InstancedBufferAttribute);
		geometry.setAttribute("aRotVar", attrs[2] as InstancedBufferAttribute);
		geometry.setAttribute("aUnder", attrs[3] as InstancedBufferAttribute);
		geometry.setAttribute("aRelief", attrs[4] as InstancedBufferAttribute);
		const mesh = new Mesh(geometry, this.material);
		mesh.frustumCulled = false;
		mesh.renderOrder = system.def.renderOrder;
		this.group.add(mesh);
		return {system, mesh, geometry, buffers, attrs, alive: 0};
	}

	get aliveCount(): number {
		return this.parts.reduce((a, p) => a + p.alive, 0);
	}

	get capacity(): number {
		return this.parts.reduce((a, p) => a + p.buffers.rotVar.length / 2, 0);
	}

	setThin(thin: number): void {
		this.thin = Math.min(1, Math.max(0.1, thin));
	}

	update(frame: SmokeFrame): void {
		if (this.disposed) return;
		this.material.uniforms["uExposure"]!.value = exposureAt(frame.t);
		const light: SmokeLighting = {thrust: frame.thrust, fade: frame.fade, nozzleY: frame.nozzleY, thin: this.thin};
		for (const part of this.parts) {
			const n = fillSmokeBuffers(part.system, frame.t, this.amount, light, part.buffers);
			part.alive = n;
			part.geometry.instanceCount = n;
			part.mesh.visible = n > 0;
			for (const attr of part.attrs) {
				attr.clearUpdateRanges();
				attr.addUpdateRange(0, n * attr.itemSize);
				attr.needsUpdate = true;
			}
		}
	}

	dispose(): void {
		if (this.disposed) return;
		this.disposed = true;
		for (const part of this.parts) {
			part.geometry.dispose();
			this.group.remove(part.mesh);
		}
		this.material.dispose();
		this.texture.dispose();
	}
}
