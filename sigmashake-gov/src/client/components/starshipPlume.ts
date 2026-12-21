import {
	AdditiveBlending,
	CanvasTexture,
	CylinderGeometry,
	DoubleSide,
	Group,
	Mesh,
	NormalBlending,
	PointLight,
	ShaderMaterial,
	Sprite,
	SpriteMaterial,
	SRGBColorSpace,
} from "three";
import {H_UNITS} from "./starshipSmoke";

export const PLUME_PAD_LENGTH_H = 0.7;
export const PLUME_GROUND_LENGTH_H = 0.36;
export const PLUME_GROUND_ALT_H: readonly [number, number] = [0.3, 1.4];
export const PLUME_ALT_GAIN_H = 0.04;
export const PLUME_MAX_LENGTH_H = 1.3;
export const PLUME_RADIUS_TOP_H = 0.045;
export const PLUME_RADIUS_BOTTOM_H = 0.105;
export const PLUME_LIGHT_COLOR = 0xffc89a;
export const PLUME_LIGHT_INTENSITY = 1.1;
export const PLUME_LIGHT_DISTANCE_H = 0.5;
export const PLUME_LIGHT_DROP_H = 0.1;
export const IGNITE_S = 8.3;
export const FLASH_S = 0.8;
export const FLASH_RISE_S = 0.6;
export const FLASH_OPACITY = 0.22;
export const FLASH_SIZE_H = 0.7;
export const FLASH_COLOR = 0xffa860;
export const BLOOM_COLOR = 0xffb070;
export const BLOOM_AERIAL_COLOR = 0xe6c4d4;
export const BLOOM_AERIAL_SIZE_H = 0.16;
export const BLOOM_AERIAL_GAIN_H = 0.06;
export const FLASH_PEAK_S = IGNITE_S + 0.1 + FLASH_RISE_S;
export const GROUP_TIMES: readonly [number, number, number] = [8.3, 8.8, 9.3];
export const GROUP_LEVELS: readonly [number, number, number] = [0.12, 0.45, 1.0];
export const GROUP_BLEND_S = 0.25;
export const BLOOM_GROUND_SIZE_H = 0.05;
export const BLOOM_GROUND_GAIN_H = 0.08;
export const BLOOM_GROUND_OPACITY = 0.45;
export const PRELIGHT_FROM_S = 7.0;
export const PRELIGHT_MAX = 0.14;
export const PRELIGHT_SIZE_H = 0.1;
export const GLOW_STOPS = 16;
export const GLOW_SIZE_H = 2;
export const GLOW_MAX_OPACITY = 0.06;
export const GLOW_AERIAL_COLOR = 0xd8b4cc;
export const GLOW_FADE_ALT_H: readonly [number, number] = [0.4, 3];

const clamp01 = (x: number): number => Math.min(1, Math.max(0, x));
const smooth = (a: number, b: number, x: number): number => {
	const u = clamp01((x - a) / (b - a));
	return u * u * (3 - 2 * u);
};

export function plumeLength(thrust: number, altH: number): number {
	const t = clamp01(thrust);
	const alt = Math.max(0, altH);
	const base = PLUME_GROUND_LENGTH_H + (PLUME_PAD_LENGTH_H - PLUME_GROUND_LENGTH_H) * smooth(PLUME_GROUND_ALT_H[0], PLUME_GROUND_ALT_H[1], alt);
	const len = (base + PLUME_ALT_GAIN_H * alt) * Math.pow(t, 1.2);
	return Math.min(PLUME_MAX_LENGTH_H, len);
}

export const PLUME_TIME_SCALE: ReadonlyArray<readonly [number, number]> = [
	[0, 1],
	[17, 1],
	[20, 0.8],
	[24, 0.9],
	[27, 0.85],
	[29.5, 1.05],
	[32.6, 1.9],
];
export const PLUME_WIDTH_TIME: ReadonlyArray<readonly [number, number]> = [
	[0, 1.35],
	[16.6, 1.35],
	[19, 0.72],
	[26, 0.56],
	[30, 0.72],
	[32.6, 1.3],
];

function keyed(keys: ReadonlyArray<readonly [number, number]>, t: number): number {
	const first = keys[0];
	const last = keys[keys.length - 1];
	if (first === undefined || last === undefined) return 1;
	if (t <= first[0]) return first[1];
	if (t >= last[0]) return last[1];
	for (let i = 1; i < keys.length; i++) {
		const a = keys[i - 1];
		const b = keys[i];
		if (a === undefined || b === undefined) continue;
		if (t <= b[0]) return a[1] + ((b[1] - a[1]) * (t - a[0])) / (b[0] - a[0]);
	}
	return last[1];
}

export function plumeTimeScale(tSec: number): number {
	return keyed(PLUME_TIME_SCALE, tSec);
}

export function plumeWidthTime(tSec: number): number {
	return keyed(PLUME_WIDTH_TIME, tSec);
}

export function plumeWidthScale(len: number): number {
	return 0.9 + 0.35 * (len - PLUME_PAD_LENGTH_H);
}

export const PAD_FIRE_RISE_S: readonly [number, number] = [8.4, 9.2];
export const PAD_FIRE_FADE_S: readonly [number, number] = [16.55, 19];
export const PAD_FIRE_AERIAL = 0.1;
export const PAD_FIRE_OPACITY = 0.8;

export interface PadFireSpot {
	readonly x: number;
	readonly y: number;
	readonly size: number;
	readonly aspect: number;
	readonly color: number;
	readonly from: number;
	readonly gain?: number;
	readonly behind?: boolean;
}

const FIRE_ORANGE = 0xff8a24;
const FIRE_YELLOW = 0xffc468;
const FIRE_CORE = 0xffe49a;
const FIRE_DEEP = 0xff7a1e;

export const PAD_FIRE_SPOTS: ReadonlyArray<PadFireSpot> = [
	{x: 0.16, y: 0.1, size: 0.46, aspect: 0.6, color: 0xff9a2a, from: PAD_FIRE_RISE_S[0], gain: 0.6},
	{x: 0.15, y: 0.1, size: 0.2, aspect: 0.6, color: 0xffe9a0, from: PAD_FIRE_RISE_S[0], gain: 0.55},
	{x: 0.22, y: 0.1, size: 0.36, aspect: 0.65, color: 0xffb540, from: 9, gain: 0.7, behind: true},
	{x: 0.2, y: 0.1, size: 0.9, aspect: 0.5, color: FIRE_ORANGE, from: 11.2, gain: 0.8},
	{x: 0.15, y: 0.11, size: 0.34, aspect: 0.55, color: FIRE_YELLOW, from: 11.4, gain: 0.55},
	{x: -0.78, y: 0.11, size: 1.1, aspect: 0.6, color: FIRE_ORANGE, from: 13.2, gain: 0.8},
	{x: -0.74, y: 0.12, size: 0.5, aspect: 0.6, color: FIRE_YELLOW, from: 13.4, gain: 0.5},
	{x: -0.7, y: 0.14, size: 0.24, aspect: 0.6, color: FIRE_CORE, from: 13.8, gain: 0.5},
	{x: 0.05, y: 0.12, size: 0.6, aspect: 0.55, color: FIRE_ORANGE, from: 12.2, gain: 0.7},
	{x: 0.03, y: 0.14, size: 0.28, aspect: 0.6, color: FIRE_YELLOW, from: 12.6, gain: 0.45},
	{x: 0.3, y: 0.12, size: 1.2, aspect: 0.6, color: 0xff9a2a, from: 13.6, gain: 0.8},
	{x: 0.18, y: 0.12, size: 0.5, aspect: 0.6, color: FIRE_YELLOW, from: 13.8, gain: 0.4},
	{x: 0.14, y: 0.13, size: 0.24, aspect: 0.6, color: FIRE_CORE, from: 14, gain: 0.35},
	{x: -0.9, y: 0.15, size: 1.6, aspect: 0.55, color: FIRE_DEEP, from: 13.4, gain: 0.5, behind: true},
	{x: 0.5, y: 0.15, size: 1.8, aspect: 0.55, color: FIRE_DEEP, from: 13.2, gain: 0.5, behind: true},
];

export function padFireOpacity(tSec: number, thrust: number, from: number = PAD_FIRE_RISE_S[0]): number {
	const rise = smooth(from, from + (PAD_FIRE_RISE_S[1] - PAD_FIRE_RISE_S[0]), tSec);
	const fall = 1 - (1 - PAD_FIRE_AERIAL) * smooth(PAD_FIRE_FADE_S[0], PAD_FIRE_FADE_S[0] + 0.1, tSec);
	const tail = 1 - smooth(PAD_FIRE_FADE_S[0] + 0.1, PAD_FIRE_FADE_S[1], tSec);
	const flicker = 0.92 + 0.08 * Math.sin(tSec * 17) * Math.sin(tSec * 5.3);
	return PAD_FIRE_OPACITY * clamp01(thrust) * rise * fall * tail * flicker;
}

export function engineGroupLevel(tSec: number): number {
	let level = 0;
	for (let i = 0; i < GROUP_TIMES.length; i++) {
		const start = GROUP_TIMES[i] ?? 0;
		const to = GROUP_LEVELS[i] ?? 0;
		const from = i === 0 ? 0 : (GROUP_LEVELS[i - 1] ?? 0);
		if (tSec >= start) level = from + (to - from) * smooth(start, start + GROUP_BLEND_S, tSec);
	}
	return level;
}

export function plumeDisplayThrust(tSec: number, thrust: number): number {
	if (thrust <= 0 && tSec < IGNITE_S) return 0;
	return clamp01(0.5 * (thrust + engineGroupLevel(tSec)));
}

export function flashOpacity(tSec: number): number {
	if (tSec <= IGNITE_S) return 0;
	const rise = smooth(IGNITE_S + 0.1, FLASH_PEAK_S, tSec);
	const fall = 1 - smooth(FLASH_PEAK_S, FLASH_PEAK_S + FLASH_S, tSec);
	return FLASH_OPACITY * rise * fall;
}

export function preLightOpacity(tSec: number): number {
	const rise = smooth(PRELIGHT_FROM_S, IGNITE_S, tSec);
	const hand = 1 - smooth(IGNITE_S, IGNITE_S + 0.7, tSec);
	const flicker = 0.75 + 0.25 * Math.sin(tSec * 23) * Math.sin(tSec * 7.3);
	return PRELIGHT_MAX * rise * hand * flicker;
}

export interface PlumeBloom {
	readonly size: number;
	readonly opacity: number;
	readonly glowOpacity: number;
}

export function plumeBloom(tSec: number, thrust: number, altH = 0): PlumeBloom {
	const t = clamp01(thrust);
	const flicker = 1 + 0.03 * Math.sin(tSec * 41);
	const high = smooth(GLOW_FADE_ALT_H[0], GLOW_FADE_ALT_H[1], Math.max(0, altH));
	const aloft = smooth(PLUME_GROUND_ALT_H[0], PLUME_GROUND_ALT_H[1], Math.max(0, altH));
	const ground = BLOOM_GROUND_SIZE_H + BLOOM_GROUND_GAIN_H * t;
	const size = ground + (BLOOM_AERIAL_SIZE_H + BLOOM_AERIAL_GAIN_H * t - ground) * aloft;
	const opacity = 0.3 * t * flicker * (BLOOM_GROUND_OPACITY + (0.7 - BLOOM_GROUND_OPACITY) * aloft);
	return {size, opacity, glowOpacity: GLOW_MAX_OPACITY * t * (1 - 0.8 * high)};
}

export function plumeLightIntensity(thrust: number, fade: number): number {
	return PLUME_LIGHT_INTENSITY * clamp01(thrust) * clamp01(fade);
}

export interface PlumeFrame {
	readonly t: number;
	readonly thrust: number;
	readonly altH: number;
	readonly fade: number;
	readonly buried?: boolean;
}

export const PLUME_ORDER_ABOVE = 10;
export const PLUME_ORDER_BURIED = 0.5;

const VERTEX = `
varying float vT;
varying float vAng;
varying vec3 vN;
varying vec3 vV;
void main() {
	vT = 1.0 - uv.y;
	vAng = atan(position.z, position.x);
	vec4 mv = modelViewMatrix * vec4(position, 1.0);
	vN = normalize(normalMatrix * normal);
	vV = -mv.xyz;
	gl_Position = projectionMatrix * mv;
}
`;

const FRAGMENT = `
uniform float uTime;
uniform float uThrust;
uniform float uAlt;
varying float vT;
varying float vAng;
varying vec3 vN;
varying vec3 vV;
vec3 ramp(float x) {
	float toMid = smoothstep(0.12, 0.6, uAlt);
	float toHigh = smoothstep(1.3, 2.0, uAlt);
	vec3 c0 = mix(mix(vec3(0.925, 0.584, 0.306), vec3(0.851, 0.694, 0.624), toMid), vec3(0.71, 0.6, 0.65), toHigh);
	vec3 c1 = mix(mix(vec3(0.965, 0.718, 0.396), vec3(0.894, 0.796, 0.706), toMid), vec3(0.83, 0.66, 0.76), toHigh);
	vec3 c2 = mix(mix(vec3(0.992, 0.863, 0.498), vec3(0.953, 0.816, 0.761), toMid), vec3(0.93, 0.79, 0.88), toHigh);
	vec3 c3 = mix(mix(vec3(1.0, 0.953, 0.753), vec3(0.99, 0.86, 0.84), toMid), vec3(0.99, 0.89, 0.965), toHigh);
	vec3 c = c0;
	c = mix(c, c1, smoothstep(0.08, 0.25, x));
	c = mix(c, c2, smoothstep(0.25, 0.5, x));
	c = mix(c, c3, smoothstep(0.5, 0.85, x));
	return c;
}
void main() {
	float facing = abs(dot(normalize(vN), normalize(vV)));
	float core = pow(facing, 2.2);
	float fall = pow(max(1.0 - vT, 0.0), 1.4);
	float diamond = 1.0 + 0.35 * (1.0 - 0.75 * smoothstep(1.0, 3.0, uAlt)) * sin(vT * 38.0 - uTime * 3.0) * (1.0 - vT);
	float flicker = 1.0 + 0.08 * sin(uTime * 38.0 + vAng * 3.0) + 0.05 * sin(uTime * 61.0);
	float v = core * pow(fall, 1.0 - 0.3 * smoothstep(3.0, 9.0, uAlt)) * diamond * flicker;
	vec3 col = ramp(v);
	col = mix(col, vec3(1.0, 0.56, 0.2), (1.0 - smoothstep(0.0, 0.3, vT)) * 0.45 * (1.0 - smoothstep(0.3, 1.2, uAlt)));
	float a = clamp(v * (2.0 + 0.9 * smoothstep(1.3, 3.0, uAlt)), 0.0, 1.0) * smoothstep(0.0, 0.08, v);
	float rim = pow(1.0 - facing, 1.5) * fall;
	float rose = smoothstep(0.0, 1.2, uAlt);
	vec3 sheathIn = mix(vec3(1.0, 0.416, 0.102), vec3(0.784, 0.627, 0.722), rose);
	vec3 sheathOut = mix(vec3(0.416, 0.227, 0.11), vec3(0.561, 0.420, 0.502), rose);
	vec3 sheath = mix(sheathIn, sheathOut, smoothstep(0.3, 1.0, rim));
	float sheathA = 0.35 * rim * (1.0 - a) * (1.0 - 0.6 * smoothstep(1.3, 2.0, uAlt));
	vec3 outCol = (col * a + sheath * sheathA) / max(a + sheathA, 0.0001);
	gl_FragColor = vec4(outCol, min(1.0, a + sheathA) * uThrust);
}
`;

export type PlumeCanvasFactory = () => HTMLCanvasElement;

function glowTexture(makeCanvas: PlumeCanvasFactory, rgb: string, peak: number): CanvasTexture {
	const canvas = makeCanvas();
	canvas.width = 128;
	canvas.height = 128;
	const ctx = canvas.getContext("2d");
	if (ctx === null) throw new Error("2D canvas is not available");
	const g = ctx.createRadialGradient(64, 64, 0, 64, 64, 64);
	for (let k = 0; k <= GLOW_STOPS; k++) {
		const x = k / GLOW_STOPS;
		const edge = 1 - smooth(0.6, 1, x);
		const a = peak * Math.exp(-(x * x) / 0.12) * edge;
		g.addColorStop(x, `rgba(${rgb},${a.toFixed(4)})`);
	}
	ctx.fillStyle = g;
	ctx.fillRect(0, 0, 128, 128);
	const texture = new CanvasTexture(canvas);
	texture.colorSpace = SRGBColorSpace;
	return texture;
}

function glowSprite(map: CanvasTexture, color: number, depthTest = true, order = PLUME_ORDER_ABOVE): Sprite {
	const material = new SpriteMaterial({
		map,
		color,
		transparent: true,
		blending: AdditiveBlending,
		depthWrite: false,
		depthTest,
		opacity: 0,
	});
	const sprite = new Sprite(material);
	sprite.renderOrder = order;
	sprite.visible = false;
	return sprite;
}

export const PAD_FIRE_ORDER = 2.5;
export const PAD_FIRE_ORDER_BEHIND = 1.8;

export class StarshipPlume {
	readonly group = new Group();
	readonly padGroup = new Group();
	readonly light = new PointLight(PLUME_LIGHT_COLOR, 0, PLUME_LIGHT_DISTANCE_H * H_UNITS, 2);
	private readonly geometry: CylinderGeometry;
	private readonly material: ShaderMaterial;
	private readonly cone: Mesh;
	private readonly bloom: Sprite;
	private readonly glow: Sprite;
	private readonly flash: Sprite;
	private readonly padSprites: Sprite[];
	private readonly textures: CanvasTexture[];
	private disposed = false;

	constructor(makeCanvas: PlumeCanvasFactory = () => document.createElement("canvas")) {
		this.geometry = new CylinderGeometry(
			PLUME_RADIUS_TOP_H * H_UNITS,
			PLUME_RADIUS_BOTTOM_H * H_UNITS,
			1,
			24,
			12,
			true,
		);
		this.geometry.translate(0, -0.5, 0);
		this.material = new ShaderMaterial({
			uniforms: {uTime: {value: 0}, uThrust: {value: 0}, uAlt: {value: 0}},
			vertexShader: VERTEX,
			fragmentShader: FRAGMENT,
			transparent: true,
			blending: NormalBlending,
			depthWrite: false,
			depthTest: true,
			side: DoubleSide,
		});
		this.cone = new Mesh(this.geometry, this.material);
		this.cone.renderOrder = PLUME_ORDER_ABOVE;
		this.cone.frustumCulled = false;
		this.cone.visible = false;
		const core = glowTexture(makeCanvas, "255,246,214", 1);
		const wide = glowTexture(makeCanvas, "255,255,255", 0.8);
		this.textures = [core, wide];
		this.bloom = glowSprite(core, BLOOM_COLOR);
		this.glow = glowSprite(wide, 0xff9a50);
		this.flash = glowSprite(wide, FLASH_COLOR);
		this.padSprites = PAD_FIRE_SPOTS.map((spot) => {
			const sprite = glowSprite(core, spot.color, false, spot.behind === true ? PAD_FIRE_ORDER_BEHIND : PAD_FIRE_ORDER);
			sprite.position.set(spot.x * H_UNITS, spot.y * H_UNITS, 0);
			sprite.scale.set(spot.size * H_UNITS, spot.size * spot.aspect * H_UNITS, 1);
			this.padGroup.add(sprite);
			return sprite;
		});
		this.light.position.set(0, -PLUME_LIGHT_DROP_H * H_UNITS, 0);
		this.group.add(this.cone, this.bloom, this.glow, this.flash, this.light);
	}

	update(frame: PlumeFrame): void {
		if (this.disposed) return;
		const len = plumeLength(frame.thrust, frame.altH) * plumeTimeScale(frame.t);
		const display = plumeDisplayThrust(frame.t, frame.thrust) * clamp01(frame.fade);
		const w = plumeWidthScale(len) * plumeWidthTime(frame.t);
		this.cone.visible = len > 0.001 && display > 0.001;
		this.cone.scale.set(w, Math.max(0.001, len * H_UNITS), w);
		this.material.uniforms["uTime"]!.value = frame.t;
		this.material.uniforms["uThrust"]!.value = display;
		this.material.uniforms["uAlt"]!.value = Math.max(0, frame.altH);
		const bloom = plumeBloom(frame.t, display, frame.altH);
		const pre = preLightOpacity(frame.t) * clamp01(frame.fade);
		const bloomOpacity = Math.max(bloom.opacity, pre);
		this.bloom.visible = bloomOpacity > 0.002;
		this.bloom.scale.setScalar((bloom.opacity >= pre ? bloom.size : PRELIGHT_SIZE_H) * H_UNITS);
		this.bloom.material.opacity = Math.min(1, bloomOpacity);
		const aerial = smooth(PLUME_GROUND_ALT_H[0], PLUME_GROUND_ALT_H[1], Math.max(0, frame.altH));
		this.bloom.material.color.setHex(aerial > 0.5 ? BLOOM_AERIAL_COLOR : BLOOM_COLOR);
		this.glow.material.color.setHex(aerial > 0.5 ? GLOW_AERIAL_COLOR : 0xff9a50);
		this.glow.visible = bloom.glowOpacity > 0.002;
		this.glow.scale.setScalar(GLOW_SIZE_H * H_UNITS);
		this.glow.material.opacity = bloom.glowOpacity;
		const flash = flashOpacity(frame.t) * clamp01(frame.fade);
		this.flash.visible = flash > 0.002;
		this.flash.scale.setScalar(FLASH_SIZE_H * H_UNITS);
		this.flash.material.opacity = flash;
		this.light.intensity = plumeLightIntensity(frame.thrust, frame.fade);
		const fade = clamp01(frame.fade);
		for (let i = 0; i < this.padSprites.length; i++) {
			const sprite = this.padSprites[i] as Sprite;
			const spot = PAD_FIRE_SPOTS[i] as PadFireSpot;
			const o = padFireOpacity(frame.t, frame.thrust, spot.from) * (spot.gain ?? 1) * fade;
			sprite.visible = o > 0.002;
			sprite.material.opacity = o;
		}
		const order = frame.buried === true ? PLUME_ORDER_BURIED : PLUME_ORDER_ABOVE;
		this.cone.renderOrder = order;
	}

	dispose(): void {
		if (this.disposed) return;
		this.disposed = true;
		this.geometry.dispose();
		this.material.dispose();
		for (const sprite of [this.bloom, this.glow, this.flash, ...this.padSprites]) sprite.material.dispose();
		for (const texture of this.textures) texture.dispose();
		this.light.dispose();
		this.group.clear();
		this.padGroup.clear();
	}
}
