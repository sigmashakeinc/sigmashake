import {after, delay} from "../lib/timers";
import {clampVolume, DEFAULT_VOLUME_PCT, gainForVolume} from "./ae86PushRunModel";

export interface RunAudio {
	start(): {startedAt: number; durationS: number} | null;
	now(): number;
	end(onIdle?: () => void): void;
	stop(): void;
	setMuted(muted: boolean): void;
	setVolume(volume: number): void;
}

export type MuteSubscribe = (listener: (muted: boolean) => void) => () => void;

export type VolumeSubscribe = (listener: (volume: number) => void) => () => void;

const MUTE_RAMP_S = 0.06;

let ctx: AudioContext | null = null;
const buffers = new Map<string, AudioBuffer>();
const loading = new Map<string, Promise<AudioBuffer | null>>();
const logged = new Set<string>();

export function logOnce(key: string, message: string, err?: unknown): void {
	if (logged.has(key)) return;
	logged.add(key);
	console.warn(`[ae86] ${message}`, err ?? "");
}

type AudioContextCtor = typeof AudioContext;

function contextCtor(): AudioContextCtor | null {
	if (typeof window === "undefined") return null;
	const w = window as unknown as {
		AudioContext?: AudioContextCtor;
		webkitAudioContext?: AudioContextCtor;
	};
	return w.AudioContext ?? w.webkitAudioContext ?? null;
}

export function __testResetAudioContext(): void {
	ctx = null;
	buffers.clear();
	loading.clear();
	logged.clear();
}

export function getAudioContext(): AudioContext | null {
	if (ctx !== null) return ctx;
	const Ctor = contextCtor();
	if (Ctor === null) return null;
	try {
		ctx = new Ctor();
	} catch (err) {
		logOnce("ctx", "AudioContext is not available. The run is silent.", err);
		ctx = null;
	}
	return ctx;
}

export function unlockAudio(): void {
	const c = getAudioContext();
	if (c === null || c.state === "running") return;
	try {
		void c.resume().catch(() => undefined);
	} catch {
	}
}

async function fetchBuffer(url: string): Promise<AudioBuffer | null> {
	const c = getAudioContext();
	if (c === null) return null;
	try {
		const res = await fetch(url);
		if (!res.ok) throw new Error(`HTTP ${res.status}`);
		const decoded = await c.decodeAudioData(await res.arrayBuffer());
		buffers.set(url, decoded);
		return decoded;
	} catch (err) {
		logOnce(`buf:${url}`, `Sound ${url} did not load.`, err);
		return null;
	}
}

export function loadBuffer(url: string): Promise<AudioBuffer | null> {
	const hit = buffers.get(url);
	if (hit !== undefined) return Promise.resolve(hit);
	const inflight = loading.get(url);
	if (inflight !== undefined) return inflight;
	const task = fetchBuffer(url).finally(() => {
		loading.delete(url);
	});
	loading.set(url, task);
	return task;
}

const RESUME_WAIT_MS = 150;

async function ensureRunning(c: AudioContext): Promise<boolean> {
	if (c.state === "running") return true;
	try {
		await Promise.race([
			c.resume(),
			delay(RESUME_WAIT_MS),
		]);
	} catch {
	}
	return (c.state as AudioContextState) === "running";
}

interface RunState {
	readonly ctx: AudioContext;
	readonly master: GainNode;
	readonly buffer: AudioBuffer;
	muted: boolean;
	volume: number;
	source: AudioBufferSourceNode | null;
	ended: boolean;
	closed: boolean;
	released: boolean;
	onIdle: (() => void) | null;
}

function stopQuietly(src: AudioBufferSourceNode | null, when = 0): void {
	try {
		src?.stop(when);
	} catch {
	}
}

function rampMaster(s: RunState, target: number, seconds: number): void {
	const now = s.ctx.currentTime;
	const param = s.master.gain;
	param.cancelScheduledValues(now);
	param.setValueAtTime(param.value, now);
	param.linearRampToValueAtTime(target, now + seconds);
}

function releaseRun(s: RunState): void {
	if (s.released) return;
	s.released = true;
	s.master.disconnect();
	const cb = s.onIdle;
	s.onIdle = null;
	cb?.();
}

function outputLatencyS(ctx: AudioContext): number {
	const latency = ctx.outputLatency ?? ctx.baseLatency ?? 0;
	return Number.isFinite(latency) && latency > 0 ? latency : 0;
}

function startRun(s: RunState): {startedAt: number; durationS: number} | null {
	if (s.source !== null || s.ended || s.closed) return null;
	const src = s.ctx.createBufferSource();
	src.buffer = s.buffer;
	src.loop = false;
	src.connect(s.master);
	src.onended = () => releaseRun(s);
	const startAt = s.ctx.currentTime;
	src.start(startAt);
	s.source = src;
	return {startedAt: startAt + outputLatencyS(s.ctx), durationS: s.buffer.duration};
}

function endRun(s: RunState, onIdle?: () => void): void {
	if (s.ended || s.closed) return;
	s.ended = true;
	if (s.released) {
		onIdle?.();
		return;
	}
	s.onIdle = onIdle ?? null;
	if (s.source === null) releaseRun(s);
}

const STOP_FADE_S = 0.12;
const STOP_RELEASE_MS = 200;

function stopRun(s: RunState): void {
	if (s.closed) return;
	s.closed = true;
	s.ended = true;
	rampMaster(s, 0, STOP_FADE_S);
	stopQuietly(s.source, s.ctx.currentTime + STOP_FADE_S);
	if (s.source === null) releaseRun(s);
	else after(STOP_RELEASE_MS, () => releaseRun(s));
}

function applyMaster(s: RunState): void {
	if (s.closed) return;
	rampMaster(s, s.muted ? 0 : gainForVolume(s.volume), MUTE_RAMP_S);
}

function setRunMuted(s: RunState, muted: boolean): void {
	s.muted = muted;
	applyMaster(s);
}

function setRunVolume(s: RunState, volume: number): void {
	const next = clampVolume(volume);
	if (next === s.volume) return;
	s.volume = next;
	applyMaster(s);
}

export async function createRunAudio(
	url: string,
	muted: boolean,
	volume: number = DEFAULT_VOLUME_PCT,
): Promise<RunAudio | null> {
	if (muted) return null;
	const c = getAudioContext();
	if (c === null) return null;
	if (!(await ensureRunning(c))) return null;
	const buffer = await loadBuffer(url);
	if (buffer === null) return null;

	const master = c.createGain();
	const startVolume = clampVolume(volume);
	master.gain.value = gainForVolume(startVolume);
	master.connect(c.destination);
	const s: RunState = {
		ctx: c,
		master,
		buffer,
		muted: false,
		volume: startVolume,
		source: null,
		ended: false,
		closed: false,
		released: false,
		onIdle: null,
	};
	return {
		start: () => startRun(s),
		now: () => c.currentTime,
		end: (onIdle) => endRun(s, onIdle),
		stop: () => stopRun(s),
		setMuted: (isMuted) => setRunMuted(s, isMuted),
		setVolume: (v) => setRunVolume(s, v),
	};
}

export function followMute(
	audio: RunAudio,
	mutedNow: boolean,
	subscribe: MuteSubscribe | undefined,
): () => void {
	if (mutedNow) audio.setMuted(true);
	return subscribe === undefined ? () => undefined : subscribe((m) => audio.setMuted(m));
}

export function followVolume(
	audio: RunAudio,
	volumeNow: number,
	subscribe: VolumeSubscribe | undefined,
): () => void {
	audio.setVolume(volumeNow);
	return subscribe === undefined ? () => undefined : subscribe((v) => audio.setVolume(v));
}
