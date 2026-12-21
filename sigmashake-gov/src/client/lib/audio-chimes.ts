import type { Decision } from "../core/types";

const STORAGE_KEY = "SSG_AUDIO";
const VOLUME_KEY = "SSG_AUDIO_VOLUME";
const MAX_PLAYS_PER_SECOND = 12;

let _ctx: AudioContext | null = null;
let _master: GainNode | null = null;
let _enabled = false;
let _volume = 0.18;
const _playWindow: number[] = [];
let _initialized = false;

function readStoredFlags(): { enabled: boolean; volume: number } {
	if (typeof localStorage === "undefined")
		return { enabled: false, volume: 0.18 };
	const enabled = localStorage.getItem(STORAGE_KEY) === "1";
	const volRaw = localStorage.getItem(VOLUME_KEY);
	const volume = volRaw ? Math.max(0, Math.min(1, parseFloat(volRaw))) : 0.18;
	return { enabled, volume };
}

function persistFlags(): void {
	if (typeof localStorage === "undefined") return;
	localStorage.setItem(STORAGE_KEY, _enabled ? "1" : "0");
	localStorage.setItem(VOLUME_KEY, _volume.toString());
}

function ensureCtx(): AudioContext | null {
	if (typeof window === "undefined") return null;
	if (_ctx) return _ctx;
	const Ctor =
		window.AudioContext ??
		(window as unknown as { webkitAudioContext?: typeof AudioContext })
			.webkitAudioContext;
	if (!Ctor) return null;
	try {
		_ctx = new Ctor();
		_master = _ctx.createGain();
		_master.gain.value = _volume;
		_master.connect(_ctx.destination);
		if (typeof document !== "undefined") {
			document.addEventListener("visibilitychange", () => {
				if (!_ctx) return;
				if (document.visibilityState === "hidden") {
					void _ctx.suspend();
				} else {
					void _ctx.resume();
				}
			});
		}
	} catch {
		_ctx = null;
		_master = null;
	}
	return _ctx;
}

function init(): void {
	if (_initialized) return;
	_initialized = true;
	const { enabled, volume } = readStoredFlags();
	_enabled = enabled;
	_volume = volume;
}

export function isAudioEnabled(): boolean {
	init();
	return _enabled;
}

export function setAudioEnabled(on: boolean): void {
	init();
	_enabled = on;
	persistFlags();
	if (on) {
		const ctx = ensureCtx();
		if (ctx && ctx.state === "suspended") void ctx.resume();
	}
}

export function getAudioVolume(): number {
	init();
	return _volume;
}

export function setAudioVolume(v: number): void {
	init();
	_volume = Math.max(0, Math.min(1, v));
	persistFlags();
	if (_master) _master.gain.value = _volume;
}

function withinRateLimit(now: number): boolean {
	while (_playWindow.length > 0 && now - _playWindow[0]! > 1000) {
		_playWindow.shift();
	}
	if (_playWindow.length >= MAX_PLAYS_PER_SECOND) return false;
	_playWindow.push(now);
	return true;
}

interface ChimeShape {
	type: OscillatorType;
	freq: number;
	freqSweep?: number;
	durationMs: number;
	peak: number;
}

const SHAPES: Record<Decision, ChimeShape> = {
	allow: { type: "sine", freq: 660, durationMs: 90, peak: 0.6 },
	block: { type: "square", freq: 110, durationMs: 130, peak: 1.0 },
	force: {
		type: "sawtooth",
		freq: 220,
		freqSweep: 440,
		durationMs: 170,
		peak: 0.8,
	},
	ask: { type: "triangle", freq: 880, durationMs: 110, peak: 0.55 },
	log: { type: "sine", freq: 1320, durationMs: 30, peak: 0.35 },
	shadow: { type: "sine", freq: 220, durationMs: 60, peak: 0.18 },
};

export function playDecisionChime(decision: Decision): void {
	init();
	if (!_enabled) return;
	if (
		typeof document !== "undefined" &&
		document.visibilityState === "hidden"
	) {
		return;
	}
	const ctx = ensureCtx();
	if (!ctx || !_master) return;
	if (ctx.state === "suspended") {
		void ctx.resume().catch(() => {});
	}
	const now = ctx.currentTime;
	const wallNow = performance.now();
	if (!withinRateLimit(wallNow)) return;
	const shape = SHAPES[decision];
	const osc = ctx.createOscillator();
	osc.type = shape.type;
	osc.frequency.value = shape.freq;
	if (shape.freqSweep !== undefined) {
		osc.frequency.setValueAtTime(shape.freq, now);
		osc.frequency.exponentialRampToValueAtTime(
			Math.max(1, shape.freqSweep),
			now + shape.durationMs / 1000,
		);
	}
	const env = ctx.createGain();
	env.gain.setValueAtTime(0, now);
	env.gain.linearRampToValueAtTime(shape.peak, now + 0.005);
	env.gain.exponentialRampToValueAtTime(0.0001, now + shape.durationMs / 1000);
	osc.connect(env);
	env.connect(_master);
	osc.start(now);
	osc.stop(now + shape.durationMs / 1000 + 0.05);
	osc.onended = () => {
		try {
			osc.disconnect();
			env.disconnect();
		} catch {
		}
	};
}
