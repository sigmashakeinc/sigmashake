export const STARSHIP_AUDIO_MS = 32600;
export const STARSHIP_AUDIO_NOMINAL_S = 32.6;

export interface StarshipAudioOptions {
	ctx?: AudioContext;
	destination?: AudioNode;
	volume?: number;
	signal?: AbortSignal;
	seed?: number;
	durationMs?: number;
}

export interface StarshipAudioHandle {
	stop(): void;
	setVolume(volume: number): void;
	readonly durationMs: number;
	readonly done: Promise<void>;
}

export type NoiseKind = "white" | "pink" | "brown";

export type PlanGainName =
	| "bedGain"
	| "rumbleGain"
	| "subGain"
	| "roarGain"
	| "hissGain"
	| "crackAGain"
	| "crackBGain"
	| "lfoDepth";

export type PlanFreqName =
	| "rumbleLP"
	| "roarLP"
	| "crackBP"
	| "distLP"
	| "sub1"
	| "sub2";

export interface StarshipAudioPlan {
	durationSec: number;
	scale: number;
	cols: number[];
	gains: Record<PlanGainName, number[]>;
	freqs: Record<PlanFreqName, number[]>;
	fade: {holdS: number; endS: number; floor: number};
	busGain: number;
	masterPeakGain: number;
	startDelayS: number;
	tailS: number;
}

export type BandName = "sub" | "low" | "lowmid" | "mid" | "high" | "air";

export interface StarshipBandTargets {
	timesS: number[];
	bandsDb: Record<BandName, number[]>;
	rmsDbfs: number[];
	toleranceDb: number;
	peakDbfsWindow: [number, number];
}

export const STARSHIP_BAND_TARGETS: StarshipBandTargets = {
	timesS: [3, 6, 8, 9.5, 11, 14, 18, 22, 26, 29, 32],
	bandsDb: {
		sub: [-37, -36, -10, 2, -2, 0, 2, 4, 6, 5, 1],
		low: [-32, -35, -13, 4, -3, 0, -3, -2, -4, -3, -7],
		lowmid: [-26, -29, -16, -2, -7, -5, -8, -7, -6, -4, -6],
		mid: [-25, -30, -18, -3, -11, -6, -13, -13, -10, -6, -6],
		high: [-28, -32, -29, -4, -17, -10, -20, -21, -20, -13, -17],
		air: [-37, -41, -37, -16, -31, -23, -32, -32, -28, -23, -24],
	},
	rmsDbfs: [-42, -45, -25, -12.4, -17.2, -15.9, -14.5, -14.2, -13.3, -14.1, -16.3],
	toleranceDb: 3,
	peakDbfsWindow: [-3.5, -2.5],
};

const NOMINAL_COLS = [0, 6.9, 7.1, 7.6, 8.35, 8.55, 9.25, 10.0, 10.5, 10.8, 11.3, 12.5, 14.5, 16.9, 17.3, 17.8, 20.0, 23.0, 26.0, 28.5, 30.0, 31.5, 32.6];
const FADE_HOLD_NOMINAL_S = 31.9;
const FADE_FLOOR = 0.001;
const START_DELAY_S = 0.05;
const TAIL_S = 0.05;
const BUS_GAIN = 0.5;
const MASTER_PEAK_GAIN = 0.84;
const STOP_FADE_TAU_S = 0.03;
const STOP_AFTER_S = 0.16;
const DEFAULT_SEED = 0xa11ce;
const SAMPLE_RATE = 22050;
const NOISE_RMS = 0.25;
const SEAM_SAMPLES = 256;
const WARMUP_SAMPLES = 2048;
const LFO_HZ = 6.5;

const NOMINAL_GAINS: Record<PlanGainName, number[]> = {
	bedGain: [0.1, 0.07, 0.012, 0.012, 0.012, 0.012, 0.012, 0.012, 0.012, 0.012, 0.012, 0.012, 0.012, 0.012, 0.012, 0.012, 0.012, 0.012, 0.012, 0.012, 0.012, 0.012, 0.012],
	rumbleGain: [0.0005, 0.0005, 0.11, 0.11, 0.219, 1.07, 0.908, 1.13, 0.706, 0.344, 0.452, 0.454, 0.456, 0.445, 0.427, 0.325, 0.424, 0.453, 0.259, 0.3, 0.0193, 0.0005, 0.0005],
	subGain: [0.0005, 0.00162, 0.0408, 0.0408, 0.0296, 0.0275, 0.02, 0.104, 0.0821, 0.0233, 0.02, 0.0623, 0.0598, 0.0608, 0.0705, 0.148, 0.112, 0.134, 0.17, 0.149, 0.104, 0.0707, 0.0707],
	roarGain: [0.00139, 0.00059, 0.0327, 0.0327, 0.172, 0.524, 0.61, 0.676, 0.62, 0.15, 0.266, 0.309, 0.365, 0.273, 0.246, 0.144, 0.164, 0.183, 0.281, 0.357, 0.449, 0.472, 0.472],
	hissGain: [0.007, 0.00613, 0.0103, 0.0103, 0.0185, 0.0502, 0.113, 0.115, 0.124, 0.0128, 0.0272, 0.0412, 0.0557, 0.0328, 0.0299, 0.0168, 0.0188, 0.0207, 0.0302, 0.0581, 0.0602, 0.0504, 0.0504],
	crackAGain: [0.0005, 0.0005, 0.0005, 0.0005, 0.037, 0.1004, 0.226, 0.23, 0.248, 0.0256, 0.0544, 0.0824, 0.1114, 0.0656, 0.0598, 0.0336, 0.0376, 0.0414, 0.0604, 0.1162, 0.1204, 0.1008, 0.1008],
	crackBGain: [0.0005, 0.0005, 0.0005, 0.0005, 0.0005, 0.0005, 0.1695, 0.1725, 0.186, 0.0192, 0.0408, 0.0618, 0.08355, 0.0492, 0.04485, 0.0252, 0.0282, 0.03105, 0.0453, 0.08715, 0.0903, 0.0756, 0.0756],
	lfoDepth: [0.0002, 0.0002, 0.0088, 0.0088, 0.0175, 0.0856, 0.0726, 0.0904, 0.0565, 0.0275, 0.0362, 0.0363, 0.0365, 0.0356, 0.0342, 0.026, 0.0339, 0.0362, 0.0207, 0.024, 0.0015, 0.0002, 0.0002],
};

const NOMINAL_FREQS: Record<PlanFreqName, number[]> = {
	rumbleLP: [90, 90, 150, 150, 200, 200, 200, 170, 200, 200, 200, 200, 200, 200, 200, 200, 200, 230, 300, 300, 250, 200, 200],
	roarLP: [300, 300, 2600, 2600, 1800, 2600, 4000, 4000, 4000, 1800, 1800, 2600, 2600, 1800, 1800, 1800, 1800, 1200, 1200, 1800, 1200, 1200, 1200],
	crackBP: [3000, 3000, 3000, 3000, 3000, 3000, 3000, 3000, 3000, 3000, 3000, 4500, 4500, 4500, 4500, 4500, 4500, 4500, 4500, 4500, 4500, 4500, 4500],
	distLP: [16000, 16000, 16000, 16000, 16000, 16000, 16000, 16000, 16000, 16000, 16000, 16000, 16000, 16000, 16000, 16000, 16000, 16000, 16000, 16000, 16000, 16000, 16000],
	sub1: [36, 36, 36, 36, 36, 36, 38, 40, 42, 42, 42, 42, 42, 44, 46, 46, 46, 46, 46, 46, 46, 46, 46],
	sub2: [50, 50, 50, 50, 50, 50, 52, 54, 56, 56, 56, 56, 56, 57, 58, 58, 58, 58, 58, 58, 58, 58, 58],
};

export function starshipAudioPlan(durationSec: number): StarshipAudioPlan {
	const dur = Number.isFinite(durationSec) && durationSec > 0 ? durationSec : STARSHIP_AUDIO_NOMINAL_S;
	const scale = dur / STARSHIP_AUDIO_NOMINAL_S;
	const cols = NOMINAL_COLS.map((c, i) => (i === NOMINAL_COLS.length - 1 ? dur : c * scale));
	const gains = {} as Record<PlanGainName, number[]>;
	for (const key of Object.keys(NOMINAL_GAINS) as PlanGainName[]) gains[key] = NOMINAL_GAINS[key].slice();
	const freqs = {} as Record<PlanFreqName, number[]>;
	for (const key of Object.keys(NOMINAL_FREQS) as PlanFreqName[]) freqs[key] = NOMINAL_FREQS[key].slice();
	return {
		durationSec: dur,
		scale,
		cols,
		gains,
		freqs,
		fade: {holdS: FADE_HOLD_NOMINAL_S * scale, endS: dur, floor: FADE_FLOOR},
		busGain: BUS_GAIN,
		masterPeakGain: MASTER_PEAK_GAIN,
		startDelayS: START_DELAY_S,
		tailS: TAIL_S,
	};
}

function mulberry32(seed: number): () => number {
	let a = seed >>> 0;
	return () => {
		a = (a + 0x6d2b79f5) >>> 0;
		let t = Math.imul(a ^ (a >>> 15), a | 1);
		t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
		return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
	};
}

type Sampler = () => number;

function whiteSampler(random: () => number): Sampler {
	return () => random() * 2 - 1;
}

function brownSampler(random: () => number): Sampler {
	let brown = 0;
	return () => {
		const w = random() * 2 - 1;
		brown = (brown + 0.02 * w) / 1.02;
		return brown;
	};
}

function pinkSampler(random: () => number): Sampler {
	let b0 = 0;
	let b1 = 0;
	let b2 = 0;
	let b3 = 0;
	let b4 = 0;
	let b5 = 0;
	let b6 = 0;
	return () => {
		const w = random() * 2 - 1;
		b0 = 0.99886 * b0 + w * 0.0555179;
		b1 = 0.99332 * b1 + w * 0.0750759;
		b2 = 0.969 * b2 + w * 0.153852;
		b3 = 0.8665 * b3 + w * 0.3104856;
		b4 = 0.55 * b4 + w * 0.5329522;
		b5 = -0.7616 * b5 - w * 0.016898;
		const y = b0 + b1 + b2 + b3 + b4 + b5 + b6 + w * 0.5362;
		b6 = w * 0.115926;
		return y;
	};
}

function samplerFor(kind: NoiseKind, random: () => number): Sampler {
	if (kind === "white") return whiteSampler(random);
	if (kind === "brown") return brownSampler(random);
	return pinkSampler(random);
}

function drawCentered(sample: Sampler, total: number): Float64Array {
	const raw = new Float64Array(total);
	let sum = 0;
	for (let i = 0; i < total; i++) {
		const v = sample();
		raw[i] = v;
		sum += v;
	}
	const mean = sum / total;
	for (let i = 0; i < total; i++) raw[i] -= mean;
	return raw;
}

function crossfadeSeam(raw: Float64Array, out: Float32Array, n: number, fade: number): number {
	let energy = 0;
	for (let i = 0; i < n; i++) {
		let v = raw[i];
		if (i < fade) {
			const theta = ((i + 0.5) / fade) * (Math.PI / 2);
			v = raw[i] * Math.sin(theta) + raw[n + i] * Math.cos(theta);
		}
		out[i] = v;
		energy += v * v;
	}
	return energy;
}

function scaleToRms(out: Float32Array, n: number, energy: number): void {
	const rms = Math.sqrt(energy / n);
	if (!(rms > 0)) return;
	const scale = NOISE_RMS / rms;
	for (let i = 0; i < n; i++) out[i] *= scale;
}

export function generateNoise(kind: NoiseKind, length: number, seed: number): Float32Array {
	const n = Math.max(0, Math.floor(length));
	const out = new Float32Array(n);
	if (n === 0) return out;
	const fade = Math.min(SEAM_SAMPLES, n >> 1);
	const sample = samplerFor(kind, mulberry32(seed));
	if (kind !== "white") {
		for (let i = 0; i < WARMUP_SAMPLES; i++) sample();
	}
	const raw = drawCentered(sample, n + fade);
	scaleToRms(out, n, crossfadeSeam(raw, out, n, fade));
	return out;
}

interface CrackleBurst {
	at: number;
	tau: number;
	amp: number;
	pop: boolean;
}

interface CrackleEvent {
	start: number;
	bursts: CrackleBurst[];
}

const CRACKLE_GUARD_START_S = 0.004;
const CRACKLE_GUARD_END_S = 0.03;
const CRACKLE_POP_SHARE = 0.08;
const CRACKLE_CLUSTER_SHARE = 0.25;

function popEvent(start: number, msToSamples: number, random: () => number): CrackleEvent {
	const amp = 0.7 + 0.3 * random();
	return {start, bursts: [{at: start, tau: 1.5 * msToSamples, amp, pop: true}]};
}

function clusterBursts(start: number, tau: number, amp: number, msToSamples: number, random: () => number): CrackleBurst[] {
	const count = 2 + Math.floor(random() * 4);
	const bursts: CrackleBurst[] = [];
	let at = start;
	for (let j = 0; j < count; j++) {
		if (j > 0) at += Math.floor((1 + 5 * random()) * msToSamples);
		bursts.push({at, tau, amp: amp * 0.6, pop: false});
	}
	return bursts;
}

function tickEvent(start: number, kind: number, msToSamples: number, random: () => number): CrackleEvent {
	const u = random();
	const amp = 0.25 + 0.75 * u * u * u;
	const tau = (0.15 + 0.45 * random()) * msToSamples;
	if (kind < CRACKLE_POP_SHARE + CRACKLE_CLUSTER_SHARE) {
		return {start, bursts: clusterBursts(start, tau, amp, msToSamples, random)};
	}
	return {start, bursts: [{at: start, tau, amp, pop: false}]};
}

function eventAt(start: number, kind: number, msToSamples: number, random: () => number): CrackleEvent {
	if (kind < CRACKLE_POP_SHARE) return popEvent(start, msToSamples, random);
	return tickEvent(start, kind, msToSamples, random);
}

function crackleEvents(
	length: number,
	sampleRate: number,
	ratePerSec: number,
	random: () => number,
): CrackleEvent[] {
	const events: CrackleEvent[] = [];
	if (!(ratePerSec > 0) || !(sampleRate > 0)) return events;
	const msToSamples = sampleRate / 1000;
	const guardStart = Math.ceil(CRACKLE_GUARD_START_S * sampleRate);
	const lastStart = length - Math.ceil(CRACKLE_GUARD_END_S * sampleRate);
	let t = 0;
	for (;;) {
		t += -Math.log(1 - random()) / ratePerSec;
		const start = Math.floor(t * sampleRate);
		if (start >= lastStart) break;
		if (start < guardStart) continue;
		events.push(eventAt(start, random(), msToSamples, random));
	}
	return events;
}

export function crackleEventTimes(
	length: number,
	sampleRate: number,
	ratePerSec: number,
	seed: number,
): number[] {
	return crackleEvents(Math.floor(length), sampleRate, ratePerSec, mulberry32(seed)).map(
		(e) => e.start / sampleRate,
	);
}

function renderBurst(out: Float32Array, n: number, burst: CrackleBurst, random: () => number): void {
	const len = Math.ceil(6 * burst.tau);
	let lp = 0;
	for (let i = 0; i < len; i++) {
		const idx = burst.at + i;
		if (idx >= n) break;
		let v = burst.amp * (2 * random() - 1) * Math.exp(-i / burst.tau);
		if (burst.pop) {
			lp += 0.5 * (v - lp);
			v = lp;
		}
		out[idx] += v;
	}
}

function peakAbs(out: Float32Array, n: number): number {
	let peak = 0;
	for (let i = 0; i < n; i++) {
		const a = Math.abs(out[i]);
		if (a > peak) peak = a;
	}
	return peak;
}

export function generateCrackle(
	length: number,
	sampleRate: number,
	ratePerSec: number,
	seed: number,
): Float32Array {
	const n = Math.max(0, Math.floor(length));
	const out = new Float32Array(n);
	const random = mulberry32(seed);
	for (const event of crackleEvents(n, sampleRate, ratePerSec, random)) {
		for (const burst of event.bursts) renderBurst(out, n, burst, random);
	}
	const peak = peakAbs(out, n);
	if (peak > 0) {
		for (let i = 0; i < n; i++) out[i] /= peak;
	}
	return out;
}

interface NoiseBuffers {
	white: AudioBuffer;
	pink: AudioBuffer;
	brown: AudioBuffer;
	crackA: AudioBuffer;
	crackB: AudioBuffer;
}

const BUFFER_SECONDS = {white: 2.0, pink: 4.0, brown: 4.0, crackA: 5.3, crackB: 7.1};

const bufferCache = new WeakMap<object, NoiseBuffers>();
let shaperCurve: Float32Array<ArrayBuffer> | null = null;

function makeBuffer(ctx: BaseAudioContext, data: Float32Array): AudioBuffer {
	const buffer = ctx.createBuffer(1, data.length, SAMPLE_RATE);
	buffer.getChannelData(0).set(data);
	return buffer;
}

function noiseBuffers(ctx: BaseAudioContext): NoiseBuffers {
	const cached = bufferCache.get(ctx);
	if (cached !== undefined) return cached;
	const len = (s: number): number => Math.round(s * SAMPLE_RATE);
	const made: NoiseBuffers = {
		white: makeBuffer(ctx, generateNoise("white", len(BUFFER_SECONDS.white), 0x5eed03)),
		pink: makeBuffer(ctx, generateNoise("pink", len(BUFFER_SECONDS.pink), 0x5eed02)),
		brown: makeBuffer(ctx, generateNoise("brown", len(BUFFER_SECONDS.brown), 0x5eed01)),
		crackA: makeBuffer(ctx, generateCrackle(len(BUFFER_SECONDS.crackA), SAMPLE_RATE, 14, 0xc0ffee01)),
		crackB: makeBuffer(ctx, generateCrackle(len(BUFFER_SECONDS.crackB), SAMPLE_RATE, 60, 0xc0ffee02)),
	};
	bufferCache.set(ctx, made);
	return made;
}

function saturationCurve(): Float32Array<ArrayBuffer> {
	if (shaperCurve !== null) return shaperCurve;
	const curve = new Float32Array(2049);
	const norm = Math.tanh(1.8);
	for (let i = 0; i < curve.length; i++) curve[i] = Math.tanh(1.8 * (i / 1024 - 1)) / norm;
	shaperCurve = curve;
	return curve;
}

function automate(param: AudioParam, t0: number, cols: number[], values: number[]): void {
	param.cancelScheduledValues(t0);
	param.setValueAtTime(values[0], t0 + cols[0]);
	for (let i = 1; i < cols.length; i++) param.exponentialRampToValueAtTime(values[i], t0 + cols[i]);
}

function clampVolume(v: number | undefined): number {
	if (v === undefined || !Number.isFinite(v)) return 1;
	return Math.min(1, Math.max(0, v));
}

function ownContext(): AudioContext | null {
	const g = globalThis as {AudioContext?: typeof AudioContext; webkitAudioContext?: typeof AudioContext};
	const Ctor = g.AudioContext ?? g.webkitAudioContext;
	if (Ctor === undefined) return null;
	try {
		return new Ctor();
	} catch {
		return null;
	}
}

function safely(fn: () => void): void {
	try {
		fn();
	} catch {
	}
}

function closeContext(ctx: AudioContext): void {
	if (ctx.state === "closed") return;
	try {
		const result = ctx.close() as Promise<void> | undefined;
		if (result !== undefined && typeof result.catch === "function") result.catch(() => undefined);
	} catch {
	}
}

function resumeContext(ctx: AudioContext): void {
	if (ctx.state === "running") return;
	try {
		const result = ctx.resume() as Promise<void> | undefined;
		if (result !== undefined && typeof result.catch === "function") result.catch(() => undefined);
	} catch {
	}
}

type LaunchSource = AudioBufferSourceNode | OscillatorNode;

interface LaunchState {
	readonly ctx: AudioContext;
	readonly owned: boolean;
	readonly signal: AbortSignal | undefined;
	readonly nodes: AudioNode[];
	readonly sources: LaunchSource[];
	readonly done: Promise<void>;
	resolveDone: () => void;
	onAbort: () => void;
	finished: boolean;
	stopping: boolean;
	fadeGain: GainNode | null;
	masterGain: GainNode | null;
}

interface SourceRig {
	brown: AudioBufferSourceNode;
	pinkRoar: AudioBufferSourceNode;
	pinkBed: AudioBufferSourceNode;
	white: AudioBufferSourceNode;
	crackA: AudioBufferSourceNode;
	crackB: AudioBufferSourceNode;
	sub1: OscillatorNode;
	sub2: OscillatorNode;
	lfo: OscillatorNode;
}

interface FilterRig {
	rumbleLP: BiquadFilterNode;
	roarHP: BiquadFilterNode;
	roarLP: BiquadFilterNode;
	hissHP: BiquadFilterNode;
	hissLP: BiquadFilterNode;
	crackHP: BiquadFilterNode;
	crackBP: BiquadFilterNode;
	bedBP: BiquadFilterNode;
	distLP: BiquadFilterNode;
}

interface GainRig {
	bed: GainNode;
	rumble: GainNode;
	sub: GainNode;
	roar: GainNode;
	hiss: GainNode;
	crackA: GainNode;
	crackB: GainNode;
	lfoDepth: GainNode;
	bus: GainNode;
	fade: GainNode;
	master: GainNode;
}

interface ShapeRig {
	shaper: WaveShaperNode;
	comp: DynamicsCompressorNode;
}

interface LaunchRig {
	src: SourceRig;
	flt: FilterRig;
	gn: GainRig;
	shape: ShapeRig;
}

function createLaunchState(ctx: AudioContext, owned: boolean, signal: AbortSignal | undefined): LaunchState {
	let resolveDone: () => void = () => undefined;
	const done = new Promise<void>((resolve) => {
		resolveDone = resolve;
	});
	const state: LaunchState = {
		ctx,
		owned,
		signal,
		nodes: [],
		sources: [],
		done,
		resolveDone,
		onAbort: () => undefined,
		finished: false,
		stopping: false,
		fadeGain: null,
		masterGain: null,
	};
	state.onAbort = () => stopLaunch(state);
	return state;
}

function detachAbort(state: LaunchState): void {
	if (state.signal !== undefined) state.signal.removeEventListener("abort", state.onAbort);
}

function releaseNodes(state: LaunchState): void {
	for (const node of state.nodes) safely(() => node.disconnect());
	state.nodes.length = 0;
	state.sources.length = 0;
}

function finishLaunch(state: LaunchState): void {
	if (state.finished) return;
	state.finished = true;
	detachAbort(state);
	releaseNodes(state);
	if (state.owned) closeContext(state.ctx);
	state.resolveDone();
}

function failLaunch(state: LaunchState): void {
	for (const source of state.sources) safely(() => source.stop());
	releaseNodes(state);
	state.finished = true;
	if (state.owned) closeContext(state.ctx);
}

function fadeOut(fade: GainNode | null, now: number): void {
	if (fade === null) return;
	safely(() => {
		fade.gain.cancelScheduledValues(now);
		fade.gain.setValueAtTime(fade.gain.value, now);
		fade.gain.setTargetAtTime(0, now, STOP_FADE_TAU_S);
	});
}

function stopLaunch(state: LaunchState): void {
	if (state.stopping || state.finished) return;
	state.stopping = true;
	detachAbort(state);
	if (state.ctx.state !== "running") {
		finishLaunch(state);
		return;
	}
	const now = state.ctx.currentTime;
	fadeOut(state.fadeGain, now);
	for (const source of state.sources) safely(() => source.stop(now + STOP_AFTER_S));
}

function setLaunchVolume(state: LaunchState, peakGain: number, next: number): void {
	if (state.finished || state.stopping) return;
	const master = state.masterGain;
	if (master === null) return;
	safely(() => master.gain.setTargetAtTime(peakGain * clampVolume(next), state.ctx.currentTime, 0.02));
}

function armAbort(state: LaunchState): void {
	const signal = state.signal;
	if (signal === undefined) return;
	if (signal.aborted) stopLaunch(state);
	else signal.addEventListener("abort", state.onAbort, {once: true});
}

function track<T extends AudioNode>(state: LaunchState, node: T): T {
	state.nodes.push(node);
	return node;
}

function loopSource(
	state: LaunchState,
	buffer: AudioBuffer,
	seconds: number,
	t0: number,
	random: () => number,
): AudioBufferSourceNode {
	const src = track(state, state.ctx.createBufferSource());
	src.buffer = buffer;
	src.loop = true;
	src.start(t0, random() * seconds);
	state.sources.push(src);
	return src;
}

function oscillator(state: LaunchState): OscillatorNode {
	const osc = track(state, state.ctx.createOscillator());
	osc.type = "sine";
	state.sources.push(osc);
	return osc;
}

function biquad(state: LaunchState, type: BiquadFilterType, frequency: number | null, q: number): BiquadFilterNode {
	const f = track(state, state.ctx.createBiquadFilter());
	f.type = type;
	if (frequency !== null) f.frequency.value = frequency;
	f.Q.value = q;
	return f;
}

function gain(state: LaunchState): GainNode {
	return track(state, state.ctx.createGain());
}

function createSources(state: LaunchState, buffers: NoiseBuffers, t0: number, random: () => number): SourceRig {
	const loop = (buffer: AudioBuffer, seconds: number): AudioBufferSourceNode =>
		loopSource(state, buffer, seconds, t0, random);
	return {
		brown: loop(buffers.brown, BUFFER_SECONDS.brown),
		pinkRoar: loop(buffers.pink, BUFFER_SECONDS.pink),
		pinkBed: loop(buffers.pink, BUFFER_SECONDS.pink),
		white: loop(buffers.white, BUFFER_SECONDS.white),
		crackA: loop(buffers.crackA, BUFFER_SECONDS.crackA),
		crackB: loop(buffers.crackB, BUFFER_SECONDS.crackB),
		sub1: oscillator(state),
		sub2: oscillator(state),
		lfo: oscillator(state),
	};
}

function createFilters(state: LaunchState): FilterRig {
	return {
		rumbleLP: biquad(state, "lowpass", null, 0.7),
		roarHP: biquad(state, "highpass", 45, 0.7),
		roarLP: biquad(state, "lowpass", null, 0.7),
		hissHP: biquad(state, "highpass", 3000, 0.7),
		hissLP: biquad(state, "lowpass", 7000, 0.7),
		crackHP: biquad(state, "highpass", 1500, 0.7),
		crackBP: biquad(state, "bandpass", null, 0.7),
		bedBP: biquad(state, "bandpass", 600, 0.5),
		distLP: biquad(state, "lowpass", null, 0.7),
	};
}

function createGains(state: LaunchState): GainRig {
	return {
		bed: gain(state),
		rumble: gain(state),
		sub: gain(state),
		roar: gain(state),
		hiss: gain(state),
		crackA: gain(state),
		crackB: gain(state),
		lfoDepth: gain(state),
		bus: gain(state),
		fade: gain(state),
		master: gain(state),
	};
}

function createShaping(state: LaunchState): ShapeRig {
	const shaper = track(state, state.ctx.createWaveShaper());
	shaper.curve = saturationCurve();
	shaper.oversample = "2x";
	const comp = track(state, state.ctx.createDynamicsCompressor());
	comp.threshold.value = -6;
	comp.knee.value = 0;
	comp.ratio.value = 20;
	comp.attack.value = 0.003;
	comp.release.value = 0.12;
	return {shaper, comp};
}

function initLevels(rig: LaunchRig, plan: StarshipAudioPlan, volume: number): void {
	rig.src.lfo.frequency.value = LFO_HZ;
	rig.gn.bus.gain.value = plan.busGain;
	rig.gn.master.gain.value = plan.masterPeakGain * volume;
	rig.gn.fade.gain.value = 1;
}

function chain(...nodes: AudioNode[]): void {
	for (let i = 1; i < nodes.length; i++) nodes[i - 1].connect(nodes[i]);
}

function routeVoices(rig: LaunchRig): void {
	const {src, flt, gn} = rig;
	chain(src.pinkBed, flt.bedBP, gn.bed, gn.bus);
	chain(src.brown, flt.rumbleLP, gn.rumble, gn.bus);
	src.lfo.connect(gn.lfoDepth);
	gn.lfoDepth.connect(gn.rumble.gain);
	src.sub1.connect(gn.sub);
	src.sub2.connect(gn.sub);
	gn.sub.connect(gn.bus);
	chain(src.pinkRoar, flt.roarHP, flt.roarLP, gn.roar, gn.bus);
	chain(src.white, flt.hissHP, flt.hissLP, gn.hiss, gn.bus);
}

function routeCrackle(rig: LaunchRig): void {
	const {src, flt, gn} = rig;
	src.crackA.connect(gn.crackA);
	src.crackB.connect(gn.crackB);
	gn.crackA.connect(flt.crackHP);
	gn.crackB.connect(flt.crackHP);
	chain(flt.crackHP, flt.crackBP, gn.bus);
}

function routeOutput(rig: LaunchRig, destination: AudioNode): void {
	const {flt, gn, shape} = rig;
	chain(gn.bus, shape.shaper, flt.distLP, shape.comp, gn.fade, gn.master, destination);
}

function automationTargets(rig: LaunchRig, plan: StarshipAudioPlan): Array<[AudioParam, number[]]> {
	const {gains, freqs} = plan;
	const {src, flt, gn} = rig;
	return [
		[gn.bed.gain, gains.bedGain],
		[gn.rumble.gain, gains.rumbleGain],
		[gn.sub.gain, gains.subGain],
		[gn.roar.gain, gains.roarGain],
		[gn.hiss.gain, gains.hissGain],
		[gn.crackA.gain, gains.crackAGain],
		[gn.crackB.gain, gains.crackBGain],
		[gn.lfoDepth.gain, gains.lfoDepth],
		[flt.rumbleLP.frequency, freqs.rumbleLP],
		[flt.roarLP.frequency, freqs.roarLP],
		[flt.crackBP.frequency, freqs.crackBP],
		[flt.distLP.frequency, freqs.distLP],
		[src.sub1.frequency, freqs.sub1],
		[src.sub2.frequency, freqs.sub2],
	];
}

function scheduleLevels(rig: LaunchRig, plan: StarshipAudioPlan, t0: number): void {
	for (const [param, values] of automationTargets(rig, plan)) automate(param, t0, plan.cols, values);
	const fade = rig.gn.fade.gain;
	fade.cancelScheduledValues(t0);
	fade.setValueAtTime(1, t0);
	fade.setValueAtTime(1, t0 + plan.fade.holdS);
	fade.exponentialRampToValueAtTime(plan.fade.floor, t0 + plan.fade.endS);
}

function startVoices(state: LaunchState, rig: LaunchRig, plan: StarshipAudioPlan, t0: number): void {
	rig.src.sub1.onended = () => finishLaunch(state);
	const endAt = t0 + plan.durationSec + plan.tailS;
	rig.src.sub1.start(t0);
	rig.src.sub2.start(t0);
	rig.src.lfo.start(t0);
	for (const source of state.sources) source.stop(endAt);
}

function buildLaunch(state: LaunchState, opts: StarshipAudioOptions, plan: StarshipAudioPlan, volume: number): void {
	const buffers = noiseBuffers(state.ctx);
	const random = mulberry32(opts.seed ?? DEFAULT_SEED);
	const t0 = state.ctx.currentTime + plan.startDelayS;
	const src = createSources(state, buffers, t0, random);
	const flt = createFilters(state);
	const gn = createGains(state);
	state.fadeGain = gn.fade;
	state.masterGain = gn.master;
	const rig: LaunchRig = {src, flt, gn, shape: createShaping(state)};
	initLevels(rig, plan, volume);
	routeVoices(rig);
	routeCrackle(rig);
	routeOutput(rig, opts.destination ?? state.ctx.destination);
	scheduleLevels(rig, plan, t0);
	startVoices(state, rig, plan, t0);
}

function tryBuildLaunch(
	state: LaunchState,
	opts: StarshipAudioOptions,
	plan: StarshipAudioPlan,
	volume: number,
): boolean {
	try {
		buildLaunch(state, opts, plan, volume);
		return true;
	} catch {
		failLaunch(state);
		return false;
	}
}

function resolveDurationMs(durationMs: number | undefined): number {
	if (durationMs === undefined || !Number.isFinite(durationMs) || durationMs <= 0) return STARSHIP_AUDIO_MS;
	return durationMs;
}

export function startStarshipLaunchAudio(opts: StarshipAudioOptions = {}): StarshipAudioHandle | null {
	const given = opts.ctx;
	const ctx = given ?? ownContext();
	if (ctx === null || ctx === undefined) return null;
	const durationMs = resolveDurationMs(opts.durationMs);
	const plan = starshipAudioPlan(durationMs / 1000);
	const state = createLaunchState(ctx, given === undefined, opts.signal);
	if (!tryBuildLaunch(state, opts, plan, clampVolume(opts.volume))) return null;
	resumeContext(ctx);
	armAbort(state);
	return {
		stop: () => stopLaunch(state),
		setVolume: (next: number): void => setLaunchVolume(state, plan.masterPeakGain, next),
		durationMs,
		done: state.done,
	};
}
