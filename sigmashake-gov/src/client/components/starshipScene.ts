import {
	BackSide,
	Box3,
	BoxGeometry,
	BufferGeometry,
	CanvasTexture,
	CylinderGeometry,
	DirectionalLight,
	Fog,
	Group,
	HemisphereLight,
	Mesh,
	MeshBasicMaterial,
	MeshLambertMaterial,
	Object3D,
	PerspectiveCamera,
	PlaneGeometry,
	Scene,
	SphereGeometry,
	SRGBColorSpace,
	Texture,
	Vector3,
	WebGLRenderer,
} from "three";
import {MeshoptDecoder} from "three/addons/libs/meshopt_decoder.module.js";
import {GLTFLoader} from "three/addons/loaders/GLTFLoader.js";
import {mergeGeometries} from "three/addons/utils/BufferGeometryUtils.js";
import {STARSHIP_LAUNCH_MS} from "./starshipLaunchModel";
import {StarshipPlume, plumeLength, plumeTimeScale} from "./starshipPlume";
import {H_UNITS, SMOKE_AMOUNT_DEFAULT, SUN_DIR, SmokeField, clampAmount} from "./starshipSmoke";

export {STARSHIP_LAUNCH_MS};

const SEGMENT_S = STARSHIP_LAUNCH_MS / 1000;
const HOLD_END = 8300;
const IGNITE_END = 10500;
const LIFTOFF_END = 20800;
const ASCENT_END = 32000;
const T_IGNITE = 8.3;
const T_LIFTOFF = 10.5;
export const BURIED_UNTIL_S = 13;
export const T_CUT_S = 16.59;
const FADE_START_S = 32.0;
const REDUCED_T_S = 32.0;
const REDUCED_HOLD_MS = 2500;

export const CAM_DIST_H = 9.0;
export const FOV_DEG = 8.9;
export const MOUNT_H = 0.16;
export const ALT_MAX_H = 9.6;
export const SHAKE_MAX_DEG = 0.12;
export const DPR_CAP = 1.5;
export const FRAME_GUARD_WINDOW = 30;
export const FRAME_GUARD_LIMIT_MS = 20;
export const THIN_ON_SLOW = 0.7;
const TOWER_X_H = 0.02;
const TOWER_Z_H = -0.9;
const SKY_TOP = 0x2f6fc9;
const SKY_MID = 0x6fa6e0;
const SKY_HORIZON = 0xcfe2f0;
const FOG_COLOR = 0xd9dfd8;
const DEG = Math.PI / 180;

export type StarshipKey = readonly [number, number, number, number, number, number, number, number, number];

export const STARSHIP_KEYS: ReadonlyArray<StarshipKey> = [
	[0.0, 0.010, 9.0, 8.9, 0.586, 0.0000, 0, 0.00, 0],
	[8.3, 0.010, 9.0, 8.9, 0.586, 0.0000, 0, 0.00, 0],
	[8.6, 0.010, 9.0, 8.9, 0.586, 0.0000, 0, 0.35, 0],
	[9.0, 0.010, 9.0, 8.9, 0.586, 0.0000, 0, 0.80, 0],
	[9.5, 0.010, 9.0, 8.9, 0.586, 0.0000, 0, 1.00, 0],
	[10.5, 0.010, 9.0, 8.9, 0.586, 0.0000, 0, 1.00, 0],
	[11.0, 0.010, 9.0, 8.9, 0.586, 0.0030, 0, 1.00, 0],
	[12.0, 0.010, 9.0, 8.9, 0.586, 0.0310, 0, 1.00, 0],
	[13.0, 0.010, 9.0, 8.9, 0.586, 0.0850, 0, 1.00, 0],
	[14.0, 0.010, 9.0, 8.9, 0.586, 0.1740, 0, 1.00, 0],
	[15.0, 0.010, 9.0, 8.9, 0.586, 0.3310, 0, 1.00, 0],
	[16.0, 0.010, 9.0, 8.9, 0.586, 0.5370, 0, 1.00, 0],
	[16.57, 0.010, 9.0, 8.9, 0.586, 0.6500, 0, 1.00, 0],
	[16.6, 5.100, 3.4, 28.0, 1.31, 0.6560, 0, 1.00, 0],
	[17.0, 5.100, 3.4, 28.0, 1.42, 0.7620, 0, 1.00, 0],
	[18.0, 5.100, 3.3, 28.0, 1.68, 1.0240, 0, 1.00, 0],
	[19.0, 5.100, 3.25, 28.0, 2.06, 1.3270, 0, 1.00, 0],
	[20.0, 5.100, 3.2, 28.0, 2.47, 1.6710, 0, 1.00, 0],
	[21.0, 5.100, 3.2, 28.0, 2.82, 2.0560, 0, 1.00, 0],
	[22.0, 5.100, 3.25, 28.0, 3.20, 2.4830, 0, 1.00, 0],
	[23.0, 5.100, 3.3, 28.0, 3.59, 2.9510, 0, 1.00, 0],
	[24.0, 5.100, 3.35, 28.0, 4.05, 3.4620, 0, 1.00, 0],
	[25.0, 5.100, 3.3, 28.0, 4.59, 4.0190, 0, 1.00, 0],
	[26.0, 5.100, 3.2, 28.0, 5.13, 4.6220, 0, 1.00, 0],
	[27.0, 5.100, 3.05, 28.0, 5.70, 5.2690, 0, 1.00, 0],
	[28.0, 5.100, 2.95, 28.0, 6.32, 5.9590, 0, 1.00, 0],
	[29.0, 5.100, 2.95, 28.0, 7.03, 6.6940, 1.7, 1.00, 0],
	[30.0, 5.100, 3.1, 28.0, 7.94, 7.4760, 2.7, 1.00, 0],
	[31.0, 5.100, 3.2, 28.0, 9.07, 8.2790, 4.2, 1.00, 0],
	[32.0, 5.100, 3.25, 28.0, 10.45, 9.0830, 5.0, 1.00, 0],
	[32.6, 5.100, 3.2, 28.0, 11.37, 9.5650, 5.2, 1.00, 0],
];

const K_T = 0;
const K_CAM = 1;
const K_CAMZ = 2;
const K_FOV = 3;
const K_LOOK = 4;
const K_ALT = 5;
const K_PITCH = 6;
const K_THRUST = 7;
const K_SHAKE = 8;

export type StarshipPhase = "hold" | "ignite" | "liftoff" | "ascent" | "done";

export interface StarshipPose {
	readonly phase: StarshipPhase;
	readonly lift: number;
	readonly shake: number;
	readonly flame: number;
	readonly smoke: number;
}

export interface StarshipSceneOptions {
	readonly container: HTMLElement;
	readonly glbUrl: string;
	readonly signal?: AbortSignal;
	readonly durationMs?: number;
	readonly opaqueSky?: boolean;
	readonly reducedMotion?: boolean;
	readonly smokeAmount?: number;
	readonly onStart?: () => void;
}

export interface StarshipFrame {
	t: number;
	camY: number;
	camZ: number;
	fov: number;
	lookY: number;
	alt: number;
	pitchDeg: number;
	thrust: number;
	shakeDeg: number;
	plumeLen: number;
	fade: number;
	jitterH: number;
}

const clamp01 = (x: number): number => Math.min(1, Math.max(0, x));
const smooth = (a: number, b: number, x: number): number => {
	const u = clamp01((x - a) / (b - a));
	return u * u * (3 - 2 * u);
};

export function clampSeconds(tSec: number): number {
	if (Number.isNaN(tSec)) return 0;
	return Math.min(Math.max(tSec, 0), SEGMENT_S);
}

function pchipSlopes(x: readonly number[], y: readonly number[]): {h: number[]; d: number[]} {
	const h: number[] = [];
	const d: number[] = [];
	for (let i = 0; i < x.length - 1; i++) {
		h.push((x[i + 1] ?? 0) - (x[i] ?? 0));
		d.push(((y[i + 1] ?? 0) - (y[i] ?? 0)) / (h[i] ?? 1));
	}
	return {h, d};
}

function pchipInterior(d0: number, d1: number, hPrev: number, hNext: number): number {
	if (d0 * d1 <= 0) return 0;
	const w1 = 2 * hNext + hPrev;
	const w2 = hNext + 2 * hPrev;
	return (w1 + w2) / (w1 / d0 + w2 / d1);
}

function pchipTangents(x: readonly number[], y: readonly number[]): number[] {
	const n = x.length;
	const {h, d} = pchipSlopes(x, y);
	const m = new Array<number>(n).fill(0);
	m[0] = d[0] ?? 0;
	m[n - 1] = d[n - 2] ?? 0;
	for (let i = 1; i < n - 1; i++) {
		m[i] = pchipInterior(d[i - 1] ?? 0, d[i] ?? 0, h[i - 1] ?? 1, h[i] ?? 1);
	}
	return m;
}

interface Shot {
	readonly rows: ReadonlyArray<StarshipKey>;
	readonly times: number[];
	readonly tracks: Record<number, {readonly v: number[]; readonly m: number[]}>;
}

function buildShot(rows: ReadonlyArray<StarshipKey>): Shot {
	const times = rows.map((k) => k[K_T]);
	const tracks: Record<number, {readonly v: number[]; readonly m: number[]}> = {};
	for (const idx of [K_CAM, K_CAMZ, K_FOV, K_LOOK, K_ALT]) {
		const v = rows.map((k) => k[idx] ?? 0);
		tracks[idx] = {v, m: pchipTangents(times, v)};
	}
	return {rows, times, tracks};
}

const SHOT_GROUND = buildShot(STARSHIP_KEYS.filter((k) => k[K_T] < T_CUT_S));
const SHOT_AERIAL = buildShot(STARSHIP_KEYS.filter((k) => k[K_T] >= T_CUT_S));

function shotAt(t: number): Shot {
	return t < T_CUT_S ? SHOT_GROUND : SHOT_AERIAL;
}

function segmentAt(shot: Shot, t: number): number {
	const last = shot.times.length - 2;
	for (let i = 0; i < last; i++) {
		if (t < (shot.times[i + 1] ?? 0)) return i;
	}
	return Math.max(0, last);
}

function hermite(shot: Shot, idx: number, seg: number, t: number): number {
	const track = shot.tracks[idx];
	if (track === undefined) return 0;
	const t0 = shot.times[seg] ?? 0;
	const h = (shot.times[seg + 1] ?? t0 + 1) - t0;
	const s = clamp01((t - t0) / h);
	const s2 = s * s;
	const s3 = s2 * s;
	const y0 = track.v[seg] ?? 0;
	const y1 = track.v[seg + 1] ?? y0;
	return (
		(2 * s3 - 3 * s2 + 1) * y0 +
		(s3 - 2 * s2 + s) * h * (track.m[seg] ?? 0) +
		(-2 * s3 + 3 * s2) * y1 +
		(s3 - s2) * h * (track.m[seg + 1] ?? 0)
	);
}

function linear(shot: Shot, idx: number, seg: number, t: number): number {
	const a = shot.rows[seg];
	const b = shot.rows[seg + 1];
	if (a === undefined || b === undefined) return a?.[idx] ?? 0;
	const s = clamp01((t - a[K_T]) / (b[K_T] - a[K_T]));
	return (a[idx] ?? 0) + ((b[idx] ?? 0) - (a[idx] ?? 0)) * s;
}

export function newStarshipFrame(): StarshipFrame {
	return {t: 0, camY: 0, camZ: 0, fov: FOV_DEG, lookY: 0, alt: 0, pitchDeg: 0, thrust: 0, shakeDeg: 0, plumeLen: 0, fade: 1, jitterH: 0};
}

export function starshipFrame(tSec: number, out: StarshipFrame = newStarshipFrame()): StarshipFrame {
	const t = clampSeconds(tSec);
	const shot = shotAt(t);
	const seg = segmentAt(shot, t);
	out.t = t;
	out.camY = hermite(shot, K_CAM, seg, t);
	out.camZ = hermite(shot, K_CAMZ, seg, t);
	out.fov = hermite(shot, K_FOV, seg, t);
	out.lookY = hermite(shot, K_LOOK, seg, t);
	out.alt = Math.max(0, hermite(shot, K_ALT, seg, t));
	out.pitchDeg = linear(shot, K_PITCH, seg, t);
	out.thrust = clamp01(linear(shot, K_THRUST, seg, t));
	out.shakeDeg = linear(shot, K_SHAKE, seg, t);
	out.plumeLen = plumeLength(out.thrust, out.alt) * plumeTimeScale(out.t);
	out.fade = 1 - smooth(FADE_START_S, SEGMENT_S, t);
	out.jitterH = out.thrust > 0.3 && t < T_LIFTOFF ? 0.002 * Math.sin(2 * Math.PI * 14 * t) : 0;
	return out;
}

export function nozzleHeightH(tSec: number): number {
	return MOUNT_H + starshipFrame(tSec).alt;
}

export interface StarshipCamera {
	x: number;
	y: number;
	z: number;
	fov: number;
	lookY: number;
	shakeX: number;
	shakeY: number;
}

export function starshipCamera(frame: StarshipFrame, out: StarshipCamera): StarshipCamera {
	const t = frame.t;
	const amp = frame.shakeDeg * DEG;
	out.x = 0;
	out.y = frame.camY * H_UNITS;
	out.z = frame.camZ * H_UNITS;
	out.fov = frame.fov;
	out.lookY = frame.lookY * H_UNITS;
	out.shakeX = amp * (0.5 * Math.sin(2 * Math.PI * 11 * t) + 0.3 * Math.sin(2 * Math.PI * 17 * t + 1.3) + 0.2 * Math.sin(2 * Math.PI * 29 * t + 2.1));
	out.shakeY = amp * (0.5 * Math.sin(2 * Math.PI * 13 * t + 0.7) + 0.3 * Math.sin(2 * Math.PI * 19 * t + 2.4) + 0.2 * Math.sin(2 * Math.PI * 31 * t + 0.2));
	return out;
}

const poseFrame = newStarshipFrame();

export function starshipPose(tMs: number, durationMs = STARSHIP_LAUNCH_MS): StarshipPose {
	const d = Math.max(1, durationMs);
	const t = Number.isNaN(tMs) ? 0 : Math.min(Math.max(tMs, 0), d);
	const s = (t / d) * STARSHIP_LAUNCH_MS;
	const f = starshipFrame(s / 1000, poseFrame);
	const lift = clamp01(f.alt / ALT_MAX_H);
	const shake = clamp01(f.shakeDeg / SHAKE_MAX_DEG);
	const flame = clamp01(f.thrust * f.fade);
	const smoke = clamp01((0.25 + 0.75 * smooth(T_IGNITE, T_LIFTOFF, f.t)) * f.fade);
	let phase: StarshipPhase = "done";
	if (s < HOLD_END) phase = "hold";
	else if (s < IGNITE_END) phase = "ignite";
	else if (s < LIFTOFF_END) phase = "liftoff";
	else if (s < ASCENT_END) phase = "ascent";
	return {phase, lift, shake, flame, smoke};
}

export class FrameGuard {
	private readonly samples: number[] = [];
	private sum = 0;
	private fired = false;

	constructor(
		private readonly size = FRAME_GUARD_WINDOW,
		private readonly limitMs = FRAME_GUARD_LIMIT_MS,
	) {}

	get tripped(): boolean {
		return this.fired;
	}

	push(dtMs: number): boolean {
		if (this.fired || !Number.isFinite(dtMs) || dtMs <= 0) return false;
		this.samples.push(dtMs);
		this.sum += dtMs;
		if (this.samples.length > this.size) this.sum -= this.samples.shift() ?? 0;
		if (this.samples.length < this.size || this.sum / this.size <= this.limitMs) return false;
		this.fired = true;
		return true;
	}
}

function disposeTree(root: Object3D): void {
	root.traverse((node) => {
		if (!(node instanceof Mesh)) return;
		node.geometry.dispose();
		for (const material of Array.isArray(node.material) ? node.material : [node.material]) {
			for (const value of Object.values(material)) {
				if (value instanceof Texture) value.dispose();
			}
			material.dispose();
		}
	});
}

function loadOrAbort(url: string, signal: AbortSignal | undefined): Promise<Object3D | null> {
	const loader = new GLTFLoader();
	loader.setMeshoptDecoder(MeshoptDecoder);
	const load = loader.loadAsync(url);
	return new Promise((resolve, reject) => {
		const onAbort = (): void => {
			resolve(null);
			load.then((gltf) => disposeTree(gltf.scene), () => undefined);
		};
		signal?.addEventListener("abort", onAbort, {once: true});
		load.then(
			(gltf) => {
				signal?.removeEventListener("abort", onAbort);
				resolve(gltf.scene);
			},
			(error: unknown) => {
				signal?.removeEventListener("abort", onAbort);
				reject(error);
			},
		);
	});
}

function canvas2d(width: number, height: number): {canvas: HTMLCanvasElement; ctx: CanvasRenderingContext2D} {
	const canvas = document.createElement("canvas");
	canvas.width = width;
	canvas.height = height;
	const ctx = canvas.getContext("2d");
	if (ctx === null) throw new Error("2D canvas is not available");
	return {canvas, ctx};
}

const css = (c: number): string => `#${c.toString(16).padStart(6, "0")}`;

function skyTexture(): CanvasTexture {
	const {canvas, ctx} = canvas2d(2, 256);
	const g = ctx.createLinearGradient(0, 0, 0, 256);
	g.addColorStop(0, css(SKY_TOP));
	g.addColorStop(0.3, css(SKY_MID));
	g.addColorStop(0.5, css(SKY_HORIZON));
	g.addColorStop(1, css(SKY_HORIZON));
	ctx.fillStyle = g;
	ctx.fillRect(0, 0, 2, 256);
	const texture = new CanvasTexture(canvas);
	texture.colorSpace = SRGBColorSpace;
	return texture;
}

function scorchTexture(): CanvasTexture {
	const {canvas, ctx} = canvas2d(128, 128);
	const g = ctx.createRadialGradient(64, 64, 0, 64, 64, 64);
	g.addColorStop(0, "rgba(255,255,255,1)");
	g.addColorStop(0.55, "rgba(255,255,255,0.8)");
	g.addColorStop(1, "rgba(255,255,255,0)");
	ctx.fillStyle = g;
	ctx.fillRect(0, 0, 128, 128);
	const texture = new CanvasTexture(canvas);
	texture.colorSpace = SRGBColorSpace;
	return texture;
}

function boxAt(w: number, h: number, d: number, x: number, y: number, z: number): BufferGeometry {
	return new BoxGeometry(w, h, d).translate(x, y, z);
}

function mergeAll(parts: BufferGeometry[]): BufferGeometry {
	const merged = mergeGeometries(parts, false);
	for (const part of parts) part.dispose();
	if (merged === null) throw new Error("geometry merge failed");
	return merged;
}

export const TOWER_BAYS = 10;
export const TOWER_HEIGHT_H = 1.24;
export const TOWER_HALF_H = 0.067;
export const TOWER_POST_H = 0.016;
export const TOWER_BAR_H = 0.009;
export const TOWER_COLOR = 0x2b2d31;
export const TOWER_ARM_Y_H: readonly [number, number] = [1.09, 1.24];
export const TOWER_ARM_SPAN_H = 0.35;
export const TOWER_LATTICE_DX_H = 0;
export const TOWER_ARM_THICK_H = 0.034;
export const TOWER_ARM_ANGLE = 0.42;
export const TOWER_ARM_INNER_H = 0.02;
export const TOWER_ARMS_NAME = "towerArms";
export const TOWER_ARMS_FADE_S: readonly [number, number] = [19.5, 21.5];

interface TowerDims {
	readonly h: number;
	readonly half: number;
	readonly post: number;
	readonly bar: number;
	readonly bay: number;
	readonly diagLen: number;
	readonly diagAngle: number;
	readonly dx: number;
}

function towerDims(): TowerDims {
	const h = TOWER_HEIGHT_H * H_UNITS;
	const half = TOWER_HALF_H * H_UNITS;
	const bay = h / TOWER_BAYS;
	return {
		h,
		half,
		post: TOWER_POST_H * H_UNITS,
		bar: TOWER_BAR_H * H_UNITS,
		bay,
		diagLen: Math.hypot(2 * half, bay),
		diagAngle: Math.atan2(bay, 2 * half),
		dx: TOWER_LATTICE_DX_H * H_UNITS,
	};
}

function towerPosts(k: TowerDims): BufferGeometry[] {
	const parts: BufferGeometry[] = [];
	for (const sx of [-1, 1]) {
		for (const sz of [-1, 1]) parts.push(boxAt(k.post, k.h, k.post, k.dx + sx * k.half, k.h / 2, sz * k.half));
	}
	return parts;
}

function towerBay(k: TowerDims, i: number): BufferGeometry[] {
	const y = (i + 0.5) * k.bay;
	const angle = i % 2 === 0 ? k.diagAngle : -k.diagAngle;
	const diag = new BoxGeometry(k.diagLen, k.bar, k.bar).rotateZ(angle).translate(k.dx, y, k.half);
	return [boxAt(2 * k.half, k.bar, k.bar, k.dx, y, k.half), diag];
}

function towerLattice(k: TowerDims): BufferGeometry[] {
	const parts = towerPosts(k);
	for (let i = 0; i < TOWER_BAYS; i++) parts.push(...towerBay(k, i));
	return parts;
}

function towerArms(): BufferGeometry[] {
	const parts: BufferGeometry[] = [];
	for (const y of TOWER_ARM_Y_H) {
		for (const sx of [-1, 1]) parts.push(towerArm(sx, y));
	}
	return parts;
}

function towerArm(sx: number, y: number): BufferGeometry {
	const thick = TOWER_ARM_THICK_H * H_UNITS;
	const inner = TOWER_ARM_INNER_H * H_UNITS;
	const len = (TOWER_ARM_SPAN_H * H_UNITS * 0.5 - inner - 0.5 * thick * Math.sin(TOWER_ARM_ANGLE)) / Math.cos(TOWER_ARM_ANGLE);
	return new BoxGeometry(len, thick, 0.03 * H_UNITS)
		.translate(sx * len * 0.5, 0, 0)
		.rotateZ(sx * TOWER_ARM_ANGLE)
		.translate(sx * inner, y * H_UNITS - 0.017 * H_UNITS, 0);
}

export function towerArmsOpacity(tSec: number): number {
	return TOWER_OPACITY * (1 - smooth(TOWER_ARMS_FADE_S[0], TOWER_ARMS_FADE_S[1], tSec));
}

function towerParts(withLattice: boolean, withArms: boolean): BufferGeometry[] {
	const k = towerDims();
	return [...(withLattice ? towerLattice(k) : []), ...(withArms ? towerArms() : [])];
}

export function towerGeometry(): BufferGeometry {
	return mergeAll(towerParts(true, true));
}

export function towerLatticeGeometry(): BufferGeometry {
	return mergeAll(towerParts(true, false));
}

export function towerArmsGeometry(): BufferGeometry {
	return mergeAll(towerParts(false, true));
}

export const HAZE_COLOR = 0xe3ecf0;
export const HAZE_BAND_OPACITY = 0.6;
export const HAZE_BAND_FRAC = 0.06;
export const HAZE_DISTANCE_H = 30;
export const GROUND_FOG_NEAR_Z_H = 6;
export const GROUND_FOG_FAR_Z_H = -10;
export const TOWER_OPACITY = 0.75;
export const TOWER_LATTICE_OPACITY = 0.06;
export const TOWER_RENDER_ORDER = 0;
export const GROUND_FOG_OPACITY = 0.92;
const GROUND_EXTENT_H = 80;

const rgbaCss = (c: number, a: number): string => `rgba(${(c >> 16) & 255},${(c >> 8) & 255},${c & 255},${a.toFixed(4)})`;

export function hazeBandHeightUnits(): number {
	const dist = (HAZE_DISTANCE_H + CAM_DIST_H) * H_UNITS;
	return 2 * dist * Math.tan((FOV_DEG / 2) * DEG) * HAZE_BAND_FRAC;
}

export function groundFogAlpha(zH: number): number {
	return GROUND_FOG_OPACITY * Math.pow(smooth(GROUND_FOG_NEAR_Z_H, GROUND_FOG_FAR_Z_H, zH), 0.6);
}

function hazeBandTexture(): CanvasTexture {
	const {canvas, ctx} = canvas2d(2, 64);
	const g = ctx.createLinearGradient(0, 0, 0, 64);
	for (let k = 0; k <= 8; k++) {
		const x = k / 8;
		g.addColorStop(x, rgbaCss(HAZE_COLOR, HAZE_BAND_OPACITY * smooth(0, 1, x)));
	}
	ctx.fillStyle = g;
	ctx.fillRect(0, 0, 2, 64);
	const texture = new CanvasTexture(canvas);
	texture.colorSpace = SRGBColorSpace;
	return texture;
}

function groundFogTexture(): CanvasTexture {
	const {canvas, ctx} = canvas2d(2, 256);
	const g = ctx.createLinearGradient(0, 0, 0, 256);
	for (let k = 0; k <= 64; k++) {
		const x = k / 64;
		const zH = -GROUND_EXTENT_H / 2 + GROUND_EXTENT_H * x;
		g.addColorStop(x, rgbaCss(FOG_COLOR, groundFogAlpha(zH)));
	}
	ctx.fillStyle = g;
	ctx.fillRect(0, 0, 2, 256);
	const texture = new CanvasTexture(canvas);
	texture.colorSpace = SRGBColorSpace;
	return texture;
}

export const MOUNT_TOP_R_H = 0.3;
export const MOUNT_BASE_R_H = 0.78;

function mountGeometry(): BufferGeometry {
	const top = MOUNT_H * H_UNITS;
	return new CylinderGeometry(MOUNT_TOP_R_H * H_UNITS, MOUNT_BASE_R_H * H_UNITS, top, 4, 1).rotateY(Math.PI / 4).translate(0, top / 2, 0);
}

function buildEnvironment(opaque: boolean): Group {
	const env = new Group();
	const mount = new Mesh(mountGeometry(), new MeshLambertMaterial({color: 0x5e5142, depthWrite: false}));
	const tower = new Mesh(
		towerLatticeGeometry(),
		new MeshLambertMaterial({color: TOWER_COLOR, transparent: true, opacity: TOWER_LATTICE_OPACITY, depthWrite: false}),
	);
	const arms = new Mesh(
		towerArmsGeometry(),
		new MeshLambertMaterial({color: TOWER_COLOR, transparent: true, opacity: TOWER_OPACITY, depthWrite: false}),
	);
	tower.renderOrder = TOWER_RENDER_ORDER;
	arms.renderOrder = TOWER_RENDER_ORDER;
	arms.name = TOWER_ARMS_NAME;
	tower.position.set(TOWER_X_H * H_UNITS, 0, TOWER_Z_H * H_UNITS);
	arms.position.copy(tower.position);
	env.add(mount, tower, arms);
	if (!opaque) return env;
	const sky = new Mesh(
		new SphereGeometry(900, 32, 16),
		new MeshBasicMaterial({map: skyTexture(), side: BackSide, depthWrite: false, fog: false}),
	);
	sky.renderOrder = -2;
	sky.frustumCulled = false;
	const ground = new Mesh(new PlaneGeometry(GROUND_EXTENT_H * H_UNITS, GROUND_EXTENT_H * H_UNITS), new MeshLambertMaterial({color: 0x8b8468}));
	ground.rotation.x = -Math.PI / 2;
	const scorch = new Mesh(
		new PlaneGeometry(3 * H_UNITS, 3 * H_UNITS),
		new MeshLambertMaterial({color: 0x5f5a47, map: scorchTexture(), transparent: true, depthWrite: false}),
	);
	scorch.rotation.x = -Math.PI / 2;
	scorch.position.y = 0.02;
	scorch.renderOrder = 0;
	const groundFog = new Mesh(
		new PlaneGeometry(GROUND_EXTENT_H * H_UNITS, GROUND_EXTENT_H * H_UNITS),
		new MeshBasicMaterial({map: groundFogTexture(), transparent: true, depthWrite: false, fog: false, polygonOffset: true, polygonOffsetFactor: -2, polygonOffsetUnits: -2}),
	);
	groundFog.rotation.x = -Math.PI / 2;
	groundFog.position.y = 0.04;
	groundFog.renderOrder = 0;
	const bandH = hazeBandHeightUnits();
	const band = new Mesh(
		new PlaneGeometry(2 * GROUND_EXTENT_H * H_UNITS, bandH),
		new MeshBasicMaterial({map: hazeBandTexture(), transparent: true, depthWrite: false, fog: false}),
	);
	band.position.set(0, bandH / 2, -HAZE_DISTANCE_H * H_UNITS);
	band.renderOrder = 0;
	env.add(sky, ground, scorch, groundFog, band);
	return env;
}

export function prepareRocket(rocket: Object3D): Group {
	rocket.updateMatrixWorld(true);
	const box = new Box3().setFromObject(rocket);
	const size = box.getSize(new Vector3());
	const center = box.getCenter(new Vector3());
	const holder = new Group();
	rocket.position.set(-center.x, -box.min.y, -center.z);
	holder.add(rocket);
	const unit = H_UNITS / Math.max(size.y, 1e-6);
	holder.scale.setScalar(unit);
	return holder;
}

export interface StarshipStageStats {
	readonly smokeAlive: number;
	readonly smokeCapacity: number;
	readonly smokeTotal: number;
	readonly thin: number;
	readonly pixelRatio: number;
}

export interface StarshipStage {
	readonly canvas: HTMLCanvasElement;
	renderAt(tSec: number, frameMs?: number): void;
	stats(): StarshipStageStats;
	dispose(): void;
}

function runUndo(undo: Array<() => void>): void {
	for (const cleanup of undo.splice(0).reverse()) cleanup();
}

export function skyIsOpaque(opts: {readonly opaqueSky?: boolean}): boolean {
	return opts.opaqueSky === true;
}

export interface ProgramCompiler {
	compileAsync(scene: Scene, camera: PerspectiveCamera): Promise<unknown>;
}

export async function warmPrograms(
	renderer: ProgramCompiler,
	scene: Scene,
	camera: PerspectiveCamera,
	signal: AbortSignal | undefined,
): Promise<boolean> {
	await renderer.compileAsync(scene, camera);
	return signal?.aborted !== true;
}

async function buildStage(opts: StarshipSceneOptions, undo: Array<() => void>): Promise<StarshipStage | null> {
	const width = Math.max(1, opts.container.clientWidth);
	const height = Math.max(1, opts.container.clientHeight);
	const opaque = skyIsOpaque(opts);
	const canvas = document.createElement("canvas");
	canvas.setAttribute("aria-hidden", "true");
	Object.assign(canvas.style, {display: "block", width: `${width}px`, height: `${height}px`});
	opts.container.appendChild(canvas);
	undo.push(() => canvas.remove());

	const renderer = new WebGLRenderer({canvas, alpha: !opaque, antialias: true});
	undo.push(() => {
		renderer.dispose();
		renderer.forceContextLoss();
	});
	let pixelRatio = Math.min(window.devicePixelRatio || 1, DPR_CAP);
	renderer.setPixelRatio(pixelRatio);
	renderer.setSize(width, height, false);
	renderer.setClearColor(SKY_HORIZON, opaque ? 1 : 0);
	renderer.outputColorSpace = SRGBColorSpace;

	const rocket = await loadOrAbort(opts.glbUrl, opts.signal);
	if (rocket === null) {
		runUndo(undo);
		return null;
	}
	undo.push(() => disposeTree(rocket));

	const scene = new Scene();
	if (opaque) scene.fog = new Fog(FOG_COLOR, 10 * H_UNITS, 30 * H_UNITS);
	const sun = new DirectionalLight(0xfff1de, 3.0);
	sun.position.set(SUN_DIR[0] * H_UNITS, SUN_DIR[1] * H_UNITS, SUN_DIR[2] * H_UNITS);
	scene.add(new HemisphereLight(0xc4d2e6, 0xa9aaac, 1.5), sun);

	const env = buildEnvironment(opaque);
	undo.push(() => disposeTree(env));
	scene.add(env);
	const armsMaterial = (env.getObjectByName(TOWER_ARMS_NAME) as Mesh).material as MeshLambertMaterial;

	const rig = new Group();
	const plume = new StarshipPlume();
	undo.push(() => plume.dispose());
	rig.add(prepareRocket(rocket), plume.group);
	scene.add(rig, plume.padGroup);

	const smoke = new SmokeField({amount: clampAmount(opts.smokeAmount ?? SMOKE_AMOUNT_DEFAULT), nozzleYAt: nozzleHeightH});
	undo.push(() => smoke.dispose());
	scene.add(smoke.group);

	const camera = new PerspectiveCamera(FOV_DEG, width / height, 1, 2500);
	const frame = newStarshipFrame();
	const cam: StarshipCamera = {x: 0, y: 0, z: 0, fov: FOV_DEG, lookY: 0, shakeX: 0, shakeY: 0};
	const guard = new FrameGuard();
	let thin = 1;

	if (!(await warmPrograms(renderer, scene, camera, opts.signal))) {
		runUndo(undo);
		return null;
	}

	const renderAt = (tSec: number, frameMs?: number): void => {
		if (frameMs !== undefined && frameMs < 250 && guard.push(frameMs)) {
			thin = THIN_ON_SLOW;
			smoke.setThin(thin);
			if (pixelRatio > 1) {
				pixelRatio = 1;
				renderer.setPixelRatio(1);
				renderer.setSize(width, height, false);
			}
		}
		starshipFrame(tSec, frame);
		armsMaterial.opacity = towerArmsOpacity(frame.t);
		rig.position.set(frame.jitterH * H_UNITS, (MOUNT_H + frame.alt + frame.jitterH) * H_UNITS, 0);
		rig.rotation.z = -frame.pitchDeg * DEG;
		plume.update({t: frame.t, thrust: frame.thrust, altH: frame.alt, fade: frame.fade, buried: frame.t < BURIED_UNTIL_S});
		smoke.update({t: frame.t, thrust: frame.thrust, fade: frame.fade, nozzleY: MOUNT_H + frame.alt});
		starshipCamera(frame, cam);
		if (camera.fov !== cam.fov) {
			camera.fov = cam.fov;
			camera.updateProjectionMatrix();
		}
		camera.position.set(cam.x, cam.y, cam.z);
		camera.lookAt(0, cam.lookY, 0);
		camera.rotateX(cam.shakeX);
		camera.rotateY(cam.shakeY);
		renderer.render(scene, camera);
	};

	return {
		canvas,
		renderAt,
		stats: () => ({
			smokeAlive: smoke.aliveCount,
			smokeCapacity: smoke.capacity,
			smokeTotal: smoke.budget.total,
			thin,
			pixelRatio,
		}),
		dispose: () => runUndo(undo),
	};
}

export async function openStarshipStage(opts: StarshipSceneOptions): Promise<StarshipStage | null> {
	if (opts.signal?.aborted) return null;
	const undo: Array<() => void> = [];
	try {
		return await buildStage(opts, undo);
	} catch (error) {
		runUndo(undo);
		throw error;
	}
}

function animate(signal: AbortSignal | undefined, duration: number, draw: (t: number) => void): Promise<void> {
	return new Promise<void>((resolve, reject) => {
		let frame = 0;
		const start = performance.now();
		const end = (failed?: {readonly error: unknown}): void => {
			cancelAnimationFrame(frame);
			signal?.removeEventListener("abort", onAbort);
			if (failed) reject(failed.error);
			else resolve();
		};
		const onAbort = (): void => end();
		const tick = (): void => {
			try {
				if (signal?.aborted) return end();
				const t = Math.min(performance.now() - start, duration);
				draw(t);
				if (t >= duration) return end();
				frame = requestAnimationFrame(tick);
			} catch (error) {
				end({error});
			}
		};
		signal?.addEventListener("abort", onAbort);
		frame = requestAnimationFrame(tick);
	});
}

function holdFor(signal: AbortSignal | undefined, ms: number): Promise<void> {
	return new Promise<void>((resolve) => {
		const stop = signal ? AbortSignal.any([signal, AbortSignal.timeout(ms)]) : AbortSignal.timeout(ms);
		if (stop.aborted) return resolve();
		stop.addEventListener("abort", () => resolve(), {once: true});
	});
}

export function launchTimeSeconds(tMs: number, durationMs: number): number {
	const d = Math.max(1, durationMs);
	const t = Number.isNaN(tMs) ? 0 : Math.min(Math.max(tMs, 0), d);
	return (t / d) * SEGMENT_S;
}

export async function playStarshipLaunch(opts: StarshipSceneOptions): Promise<void> {
	const stage = await openStarshipStage(opts);
	if (stage === null) return;
	try {
		if (opts.reducedMotion) {
			stage.renderAt(REDUCED_T_S);
			await holdFor(opts.signal, REDUCED_HOLD_MS);
			return;
		}
		const duration = opts.durationMs ?? STARSHIP_LAUNCH_MS;
		let prev = -1;
		opts.onStart?.();
		await animate(opts.signal, duration, (t) => {
			stage.renderAt(launchTimeSeconds(t, duration), prev < 0 ? undefined : t - prev);
			prev = t;
		});
	} finally {
		stage.dispose();
	}
}
