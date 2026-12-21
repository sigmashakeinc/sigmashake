export const ORIGIN_MAIN_PUSHED_EVENT = "origin-main-pushed";

export const MAX_EVENT_AGE_MS = 120_000;

export const SEEN_SHAS_KEY = "ssg.ae86.seenShas";

export const SEEN_SHAS_CAP = 32;

export const MUTE_KEY = "ssg.ae86.muted";

export const MASTER_VOLUME = 0.6;

export const ENABLED_KEY = "ssg.ae86.enabled.v1";
export const VOLUME_KEY = "ssg.ae86.volume.v1";
export const AUDIO_PREF_EVENT = "ssg-ae86-audio-pref";
export const DEFAULT_ENABLED = true;
export const DEFAULT_VOLUME_PCT = 30;
export const VOLUME_MIN_PCT = 0;
export const VOLUME_MAX_PCT = 100;
export const VOLUME_STEP_PCT = 5;

export interface Ae86Prefs {
	readonly enabled: boolean;
	readonly volume: number;
}

export const DEFAULT_PREFS: Ae86Prefs = {
	enabled: DEFAULT_ENABLED,
	volume: DEFAULT_VOLUME_PCT,
};

export function notifyAudioPrefChange(target: EventTarget): void {
	target.dispatchEvent(new Event(AUDIO_PREF_EVENT));
}

export function clampVolume(value: number): number {
	if (!Number.isFinite(value)) return DEFAULT_VOLUME_PCT;
	return Math.min(VOLUME_MAX_PCT, Math.max(VOLUME_MIN_PCT, Math.round(value)));
}

export function parseVolume(raw: string | null): number {
	if (raw === null || raw.trim() === "") return DEFAULT_VOLUME_PCT;
	return clampVolume(Number(raw));
}

export function parseEnabled(raw: string | null): boolean {
	if (raw === "1") return true;
	if (raw === "0") return false;
	return DEFAULT_ENABLED;
}

export function serializeVolume(volume: number): string {
	return String(clampVolume(volume));
}

export function serializeEnabled(enabled: boolean): string {
	return enabled ? "1" : "0";
}

export function gainForVolume(volume: number): number {
	return (MASTER_VOLUME * clampVolume(volume)) / 100;
}

export const MAX_SMOKE_PARTICLES = 1600;
export const SMOKE_DRAG = 2.6;
export const SMOKE_PUFF_FRAME = 7;

export type PushSource = "local-ref" | "ls-remote";

export interface PushRunEvent {
	readonly sha: string;
	readonly prevSha: string;
	readonly source: PushSource;
	readonly detectedAt: string;
}

const SHA_RE = /^[0-9a-f]{40}$/i;

function asRecord(data: unknown): Record<string, unknown> | null {
	let value: unknown = data;
	if (typeof data === "string") {
		try {
			value = JSON.parse(data);
		} catch {
			return null;
		}
	}
	if (typeof value !== "object" || value === null) return null;
	return value as Record<string, unknown>;
}

function isSha(v: unknown): v is string {
	return typeof v === "string" && SHA_RE.test(v);
}

function isPrevSha(v: unknown): v is string {
	return v === "" || isSha(v);
}

function isSource(v: unknown): v is PushSource {
	return v === "local-ref" || v === "ls-remote";
}

function isTimestamp(v: unknown): v is string {
	return typeof v === "string" && !Number.isNaN(Date.parse(v));
}

export function parsePushRunEvent(data: unknown): PushRunEvent | null {
	const o = asRecord(data);
	if (o === null) return null;
	const sha = o["sha"];
	const prevSha = o["prevSha"];
	const source = o["source"];
	const detectedAt = o["detectedAt"];
	if (
		!isSha(sha) ||
		!isPrevSha(prevSha) ||
		!isSource(source) ||
		!isTimestamp(detectedAt)
	) {
		return null;
	}
	return {sha: sha.toLowerCase(), prevSha, source, detectedAt};
}

export function parseSeen(raw: string | null): string[] {
	if (raw === null) return [];
	try {
		const v: unknown = JSON.parse(raw);
		if (!Array.isArray(v)) return [];
		return v
			.filter((x): x is string => typeof x === "string" && SHA_RE.test(x))
			.slice(-SEEN_SHAS_CAP);
	} catch {
		return [];
	}
}

export function serializeSeen(list: readonly string[]): string {
	return JSON.stringify(list.slice(-SEEN_SHAS_CAP));
}

export function rememberSeen(list: readonly string[], sha: string): string[] {
	if (list.includes(sha)) return list.slice();
	return [...list, sha].slice(-SEEN_SHAS_CAP);
}

export interface PlayRequest {
	readonly sha: string;
	readonly origin: "auto" | "manual";
}

export interface Env {
	readonly nowMs: number;
	readonly hidden: boolean;
	readonly reducedMotion: boolean;
	readonly viewportFits: boolean;
}

export interface SchedulerState {
	readonly seen: readonly string[];
	readonly active: boolean;
	readonly queued: PlayRequest | null;
	readonly pending: PlayRequest | null;
}

export type DropReason =
	| "invalid"
	| "stale"
	| "duplicate"
	| "queue-full"
	| "viewport-small";

export type Decision =
	| {readonly kind: "play"; readonly request: PlayRequest}
	| {readonly kind: "announce"; readonly text: string}
	| {readonly kind: "wait"; readonly reason: "queued" | "hidden"}
	| {readonly kind: "drop"; readonly reason: DropReason}
	| {readonly kind: "none"};

export interface Step {
	readonly state: SchedulerState;
	readonly decision: Decision;
}

export function initialState(seen: readonly string[] = []): SchedulerState {
	return {seen, active: false, queued: null, pending: null};
}

export function announceText(request: PlayRequest): string {
	if (request.origin === "auto" && request.sha !== "") {
		return `Pushed ${request.sha.slice(0, 7)} to origin/main`;
	}
	return "Reduced motion is on. The AE86 push run does not play.";
}

function admit(state: SchedulerState, request: PlayRequest, env: Env): Step {
	if (env.reducedMotion) {
		return {state, decision: {kind: "announce", text: announceText(request)}};
	}
	if (!env.viewportFits) {
		return {state, decision: {kind: "drop", reason: "viewport-small"}};
	}
	if (env.hidden) {
		return {
			state: {...state, pending: request},
			decision: {kind: "wait", reason: "hidden"},
		};
	}
	if (state.active) {
		if (state.queued !== null) {
			return {state, decision: {kind: "drop", reason: "queue-full"}};
		}
		return {
			state: {...state, queued: request},
			decision: {kind: "wait", reason: "queued"},
		};
	}
	return {
		state: {...state, active: true},
		decision: {kind: "play", request},
	};
}

export function onPushEvent(
	state: SchedulerState,
	event: PushRunEvent | null,
	env: Env,
): Step {
	if (event === null) return {state, decision: {kind: "drop", reason: "invalid"}};
	const age = env.nowMs - Date.parse(event.detectedAt);
	if (!(age <= MAX_EVENT_AGE_MS)) {
		return {state, decision: {kind: "drop", reason: "stale"}};
	}
	if (state.seen.includes(event.sha)) {
		return {state, decision: {kind: "drop", reason: "duplicate"}};
	}
	const marked: SchedulerState = {
		...state,
		seen: rememberSeen(state.seen, event.sha),
	};
	return admit(marked, {sha: event.sha, origin: "auto"}, env);
}

export function onManualTrigger(state: SchedulerState, env: Env): Step {
	return admit(state, {sha: "", origin: "manual"}, env);
}

export function onRunEnd(state: SchedulerState, env: Env): Step {
	const idle: SchedulerState = {...state, active: false, queued: null};
	if (state.queued === null) return {state: idle, decision: {kind: "none"}};
	return admit(idle, state.queued, env);
}

export function onVisibilityChange(state: SchedulerState, env: Env): Step {
	if (env.hidden || state.pending === null) {
		return {state, decision: {kind: "none"}};
	}
	const cleared: SchedulerState = {...state, pending: null};
	return admit(cleared, state.pending, env);
}

export function withoutAutoRuns(state: SchedulerState): SchedulerState {
	const keep = (r: PlayRequest | null): PlayRequest | null =>
		r !== null && r.origin === "manual" ? r : null;
	return {...state, queued: keep(state.queued), pending: keep(state.pending)};
}

export function clamp01(x: number): number {
	if (!(x > 0)) return 0;
	return x < 1 ? x : 1;
}

export function smoothstep(edge0: number, edge1: number, x: number): number {
	const u = clamp01((x - edge0) / (edge1 - edge0));
	return u * u * (3 - 2 * u);
}

export function mulberry32(seed: number): () => number {
	let a = seed >>> 0;
	return () => {
		a = (a + 0x6d2b79f5) >>> 0;
		let t = a;
		t = Math.imul(t ^ (t >>> 15), t | 1);
		t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
		return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
	};
}

export interface Ae86Wheel {
	readonly x: number;
	readonly y: number;
	readonly z: number;
	readonly radius: number;
}

export interface Ae86SmokeAtlas {
	readonly cols: number;
	readonly rows: number;
}

export interface Ae86Meta {
	readonly lengthM: number;
	readonly widthM: number;
	readonly wheels: readonly Ae86Wheel[];
	readonly wheelNodes: readonly string[];
	readonly smoke: Ae86SmokeAtlas;
}

export type RampPhase = "bottom" | "climb" | "ceiling" | "fall" | "boost" | "exit";

export const RAMP_PHASES: readonly RampPhase[] = [
	"bottom",
	"climb",
	"ceiling",
	"fall",
	"boost",
	"exit",
];

export interface RampTiming {
	readonly durationS: number;
	readonly phases: Readonly<Record<RampPhase, {readonly startS: number; readonly endS: number}>>;
}

export interface Vec3 {
	readonly x: number;
	readonly y: number;
	readonly z: number;
}

export interface RampPose {
	readonly x: number;
	readonly y: number;
	readonly forward: Vec3;
	readonly up: Vec3;
	readonly phase: RampPhase;
	readonly onSurface: boolean;
	readonly speedPx: number;
	readonly boost: number;
	readonly squash: number;
	readonly visible: boolean;
}

export interface RampCar {
	readonly lengthPx: number;
	readonly heightPx: number;
}

export interface RampEmitters {
	readonly tire: number;
	readonly booster: number;
	readonly dust: number;
}

const RAMP_MIN_WIDTH_PX = 480;
const RAMP_MIN_HEIGHT_PX = 360;
const RAMP_DRIFT_LENGTHS = 0.5;
const RAMP_IGNITION_S = 0.2;
const RAMP_FLAME_FADE_S = 0.25;
const RAMP_SQUASH_S = 0.4;
const CEILING_END_SPEED_SHARE = 0.3;
const TWIST_RAD = 3 * Math.PI;
const TIMING_TOL_S = 1e-6;

const TIRE_CORNER_PER_S = 90;
const TIRE_ACCEL_PER_S = 70;
const BOOSTER_PER_S = 160;
const DUST_PER_S = 120;
const DUST_RISE_S = 0.6;
const DUST_FALL_S = 0.6;

function isNum(v: unknown): v is number {
	return typeof v === "number" && Number.isFinite(v);
}

export function parseRampTiming(json: unknown): RampTiming | null {
	if (typeof json !== "object" || json === null) return null;
	const o = json as Record<string, unknown>;
	const durationS = o["durationS"];
	const raw = o["phases"];
	if (!isNum(durationS) || durationS <= 0) return null;
	if (typeof raw !== "object" || raw === null) return null;
	const src = raw as Record<string, unknown>;
	const phases = {} as Record<RampPhase, {startS: number; endS: number}>;
	let cursor = 0;
	for (const name of RAMP_PHASES) {
		const phase = readPhase(src[name], cursor);
		if (phase === null) return null;
		phases[name] = phase;
		cursor = phase.endS;
	}
	if (Math.abs(cursor - durationS) > TIMING_TOL_S) return null;
	return {durationS, phases};
}

function readPhase(raw: unknown, cursor: number): {startS: number; endS: number} | null {
	if (typeof raw !== "object" || raw === null) return null;
	const startS = (raw as Record<string, unknown>)["startS"];
	const endS = (raw as Record<string, unknown>)["endS"];
	if (!isNum(startS) || !isNum(endS)) return null;
	if (Math.abs(startS - cursor) > TIMING_TOL_S || !(endS > startS)) return null;
	return {startS, endS};
}

export function scaleTiming(t: RampTiming, actualDurationS: number): RampTiming {
	if (!isNum(actualDurationS) || actualDurationS <= 0) return t;
	const k = actualDurationS / t.durationS;
	const phases = {} as Record<RampPhase, {startS: number; endS: number}>;
	for (const name of RAMP_PHASES) {
		const p = t.phases[name];
		phases[name] = {startS: p.startS * k, endS: p.endS * k};
	}
	return {durationS: actualDurationS, phases};
}

export function viewportFits(w: number, h: number): boolean {
	return w >= RAMP_MIN_WIDTH_PX && h >= RAMP_MIN_HEIGHT_PX;
}

function hermite(p0: number, p1: number, m0: number, m1: number, u: number): number {
	const u2 = u * u;
	const u3 = u2 * u;
	return (
		(2 * u3 - 3 * u2 + 1) * p0 +
		(u3 - 2 * u2 + u) * m0 +
		(-2 * u3 + 3 * u2) * p1 +
		(u3 - u2) * m1
	);
}

function hermiteSlope(p0: number, p1: number, m0: number, m1: number, u: number): number {
	const u2 = u * u;
	return (
		(6 * u2 - 6 * u) * p0 +
		(3 * u2 - 4 * u + 1) * m0 +
		(-6 * u2 + 6 * u) * p1 +
		(3 * u2 - 2 * u) * m1
	);
}

function knotSlope(hPrev: number, hNext: number, mPrev: number, mNext: number): number {
	if (!(mPrev * mNext > 0)) return 0;
	const w1 = 2 * hNext + hPrev;
	const w2 = hNext + 2 * hPrev;
	return (w1 + w2) / (w1 / mPrev + w2 / mNext);
}

interface Knot {
	readonly t: number;
	readonly s: number;
	readonly v: number;
}

function knotMotion(a: Knot, b: Knot, t: number): {s: number; v: number} {
	const h = b.t - a.t;
	const u = (t - a.t) / h;
	return {
		s: hermite(a.s, b.s, a.v * h, b.v * h, u),
		v: hermiteSlope(a.s, b.s, a.v * h, b.v * h, u) / h,
	};
}

interface Surface {
	readonly x: number;
	readonly y: number;
	readonly forward: Vec3;
	readonly up: Vec3;
}

const v3 = (x: number, y: number, z = 0): Vec3 => ({x, y, z});

interface RampPath {
	readonly w: number;
	readonly h: number;
	readonly half: number;
	readonly rho: number;
	readonly cx: number;
	readonly startX: number;
	readonly b1: number;
	readonly b2: number;
	readonly b3: number;
	readonly b4: number;
	readonly b5: number;
}

function rampPath(box: {w: number; h: number}, car: RampCar): RampPath {
	const half = car.heightPx / 2;
	const rho = Math.max(1, Math.min(car.lengthPx / 2, box.w / 6 - half, (box.h - car.heightPx) / 4));
	const cx = half + rho;
	const startX = box.w + car.lengthPx;
	const arc = (rho * Math.PI) / 2;
	const b1 = startX - cx;
	const b2 = b1 + arc;
	const b3 = b2 + Math.max(0, box.h - car.heightPx - 2 * rho);
	const b4 = b3 + arc;
	const b5 = b4 + Math.max(0, box.w / 6 - cx);
	return {w: box.w, h: box.h, half, rho, cx, startX, b1, b2, b3, b4, b5};
}

function surfaceAt(p: RampPath, s: number): Surface {
	const d = Math.max(0, s);
	const ccy = p.half + p.rho;
	if (d <= p.b1) return {x: p.startX - d, y: p.half, forward: v3(-1, 0), up: v3(0, 1)};
	if (d <= p.b2) {
		const a = (d - p.b1) / p.rho;
		const up = v3(Math.sin(a), Math.cos(a));
		return {x: p.cx - p.rho * up.x, y: ccy - p.rho * up.y, forward: v3(-Math.cos(a), Math.sin(a)), up};
	}
	if (d <= p.b3) return {x: p.half, y: ccy + (d - p.b2), forward: v3(0, 1), up: v3(1, 0)};
	const topCy = p.h - p.half - p.rho;
	if (d <= p.b4) {
		const a = (d - p.b3) / p.rho;
		const up = v3(Math.cos(a), -Math.sin(a));
		return {x: p.cx - p.rho * up.x, y: topCy - p.rho * up.y, forward: v3(Math.sin(a), Math.cos(a)), up};
	}
	return {x: p.cx + (d - p.b4), y: p.h - p.half, forward: v3(1, 0), up: v3(0, -1)};
}

interface RampPoseParts {
	readonly x: number;
	readonly y: number;
	readonly forward: Vec3;
	readonly up: Vec3;
	readonly speedPx: number;
	readonly boost?: number;
	readonly squash?: number;
}

function phaseAt(t: number, timing: RampTiming): RampPhase {
	let found: RampPhase = "bottom";
	for (const name of RAMP_PHASES) {
		if (t >= timing.phases[name].startS) found = name;
	}
	return found;
}

type RampPhases = RampTiming["phases"];

interface SurfaceKnots {
	readonly k0: Knot;
	readonly k1: Knot;
	readonly k2: Knot;
	readonly k3: Knot;
}

function surfaceKnots(path: RampPath, ph: RampPhases, car: RampCar): SurfaceKnots {
	const fallS = ph.fall.endS - ph.fall.startS;
	const drift = RAMP_DRIFT_LENGTHS * car.lengthPx;
	const h1 = ph.climb.startS - ph.bottom.startS;
	const h2 = ph.ceiling.startS - ph.climb.startS;
	const h3 = ph.fall.startS - ph.ceiling.startS;
	const m1 = path.b1 / h1;
	const m2 = (path.b4 - path.b1) / h2;
	const m3 = (path.b5 - path.b4) / h3;
	const kCeil = knotSlope(h2, h3, m2, m3);
	const vEnd = Math.min(CEILING_END_SPEED_SHARE * m3, 0.5 * kCeil, (2 * drift) / fallS);
	return {
		k0: {t: ph.bottom.startS, s: 0, v: m1},
		k1: {t: ph.climb.startS, s: path.b1, v: knotSlope(h1, h2, m1, m2)},
		k2: {t: ph.ceiling.startS, s: path.b4, v: kCeil},
		k3: {t: ph.fall.startS, s: path.b5, v: vEnd},
	};
}

function surfacePose(
	path: RampPath,
	knots: SurfaceKnots,
	phase: RampPhase,
	t: number,
): RampPoseParts {
	const {k0, k1, k2, k3} = knots;
	const [from, to] = phase === "bottom" ? [k0, k1] : phase === "climb" ? [k1, k2] : [k2, k3];
	const {s, v} = knotMotion(from, to, t);
	return {...surfaceAt(path, s), speedPx: v};
}

interface Flight {
	readonly ph: RampPhases;
	readonly w: number;
	readonly car: RampCar;
	readonly half: number;
	readonly fallS: number;
	readonly boostS: number;
	readonly g: number;
	readonly vF: number;
	readonly vEnd: number;
	readonly yTop: number;
	readonly yF: number;
	readonly x0: number;
	readonly xLand: number;
}

function flightOf(
	box: {w: number; h: number},
	car: RampCar,
	ph: RampPhases,
	path: RampPath,
	vEnd: number,
): Flight {
	const fallS = ph.fall.endS - ph.fall.startS;
	const boostS = ph.boost.endS - ph.boost.startS;
	const x0 = path.cx + (path.b5 - path.b4);
	const yTop = box.h - path.half;
	const g = (2 * (box.h - car.heightPx)) / (fallS * (boostS + fallS));
	return {
		ph,
		w: box.w,
		car,
		half: path.half,
		fallS,
		boostS,
		g,
		vF: g * fallS,
		vEnd,
		yTop,
		yF: yTop - 0.5 * g * fallS * fallS,
		x0,
		xLand: x0 + RAMP_DRIFT_LENGTHS * car.lengthPx,
	};
}

function fallPose(f: Flight, t: number): RampPoseParts {
	const {ph, fallS, g, x0, xLand, vEnd} = f;
	const tau = t - ph.fall.startS;
	const u = tau / fallS;
	const vx = hermiteSlope(x0, xLand, vEnd * fallS, 0, u) / fallS;
	const vy = -g * tau;
	const a = TWIST_RAD * smoothstep(0, 1, u);
	const ignite = Math.min(RAMP_IGNITION_S, fallS / 2);
	return {
		x: hermite(x0, xLand, vEnd * fallS, 0, u),
		y: f.yTop - 0.5 * g * tau * tau,
		forward: v3(1, 0),
		up: v3(0, -Math.cos(a), Math.sin(a)),
		speedPx: Math.hypot(vx, vy),
		boost: smoothstep(ph.fall.endS - ignite, ph.fall.endS, t),
	};
}

function boostPose(f: Flight, t: number): RampPoseParts {
	const {ph, boostS, vF} = f;
	const tau = t - ph.boost.startS;
	const fade = Math.min(RAMP_FLAME_FADE_S, boostS / 2);
	return {
		x: f.xLand,
		y: f.yF - vF * tau + (0.5 * vF * tau * tau) / boostS,
		forward: v3(1, 0),
		up: v3(0, 1),
		speedPx: Math.abs(vF * (1 - tau / boostS)),
		boost: 1 - smoothstep(ph.boost.endS - fade, ph.boost.endS, t),
	};
}

function exitPose(f: Flight, t: number): RampPoseParts {
	const {ph, xLand} = f;
	const tau = t - ph.exit.startS;
	const exitS = ph.exit.endS - ph.exit.startS;
	const u = tau / exitS;
	const xEnd = f.w + 1.5 * f.car.lengthPx;
	const su = tau / RAMP_SQUASH_S;
	return {
		x: xLand + (xEnd - xLand) * u * u,
		y: f.half,
		forward: v3(1, 0),
		up: v3(0, 1),
		speedPx: (2 * (xEnd - xLand) * u) / exitS,
		squash: su < 1 ? Math.sin(Math.PI * Math.sqrt(su)) : 0,
	};
}

function isVisible(parts: RampPoseParts, box: {w: number; h: number}, car: RampCar): boolean {
	const ex = (Math.abs(parts.forward.x) * car.lengthPx + Math.abs(parts.up.x) * car.heightPx) / 2;
	const ey = (Math.abs(parts.forward.y) * car.lengthPx + Math.abs(parts.up.y) * car.heightPx) / 2;
	return parts.x + ex > 0 && parts.x - ex < box.w && parts.y + ey > 0 && parts.y - ey < box.h;
}

export function rampPose(
	tS: number,
	box: {w: number; h: number},
	timing: RampTiming,
	car: RampCar,
): RampPose {
	const t = Math.min(Math.max(isNum(tS) ? tS : 0, 0), timing.durationS);
	const phase = phaseAt(t, timing);
	const path = rampPath(box, car);
	const knots = surfaceKnots(path, timing.phases, car);
	const onKnots = phase === "bottom" || phase === "climb" || phase === "ceiling";
	const parts = onKnots
		? surfacePose(path, knots, phase, t)
		: freePose(flightOf(box, car, timing.phases, path, knots.k3.v), phase, t);
	return {
		x: parts.x,
		y: parts.y,
		forward: parts.forward,
		up: parts.up,
		phase,
		onSurface: onKnots || phase === "exit",
		speedPx: parts.speedPx,
		boost: parts.boost ?? 0,
		squash: parts.squash ?? 0,
		visible: isVisible(parts, box, car),
	};
}

function freePose(f: Flight, phase: RampPhase, t: number): RampPoseParts {
	if (phase === "fall") return fallPose(f, t);
	return phase === "boost" ? boostPose(f, t) : exitPose(f, t);
}

export function rampEmitters(tS: number, timing: RampTiming, pose: RampPose): RampEmitters {
	const exit = timing.phases.exit;
	let tire = 0;
	if (pose.onSurface) {
		if (pose.phase === "exit") {
			tire = TIRE_ACCEL_PER_S * (1 - clamp01((tS - exit.startS) / (exit.endS - exit.startS)));
		} else {
			tire = TIRE_CORNER_PER_S * 2 * Math.abs(pose.forward.x * pose.forward.y);
		}
	}
	const dust =
		tS >= exit.startS
			? DUST_PER_S * (1 - smoothstep(0, DUST_FALL_S, tS - exit.startS))
			: DUST_PER_S * smoothstep(exit.startS - DUST_RISE_S, exit.startS, tS);
	return {tire, booster: BOOSTER_PER_S * pose.boost, dust};
}
