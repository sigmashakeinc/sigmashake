import { shouldReduceMotion } from "./index";

export interface Timer {
	play(): void;
	pause(): void;
	cancel(): void;
	seek(ms: number): void;
	readonly currentTime: number;
	readonly deltaTime: number;
	readonly iterationCount: number;
	readonly progress: number;
	readonly completed: boolean;
	readonly playing: boolean;
}

export interface TimerOptions {
	duration?: number;
	loop?: boolean | number;
	autoplay?: boolean;
	onUpdate?: (self: Timer) => void;
	onComplete?: (self: Timer) => void;
	onLoop?: (self: Timer) => void;
}

interface InternalState {
	duration: number;
	loop: boolean | number;
	onUpdate: ((self: Timer) => void) | undefined;
	onComplete: ((self: Timer) => void) | undefined;
	onLoop: ((self: Timer) => void) | undefined;
	currentTime: number;
	deltaTime: number;
	iterationCount: number;
	completed: boolean;
	playing: boolean;
	lastFrame: number;
	playStartAt: number;
}

const active = new Set<{ state: InternalState; self: Timer }>();
let rafId = 0;

function ensureRaf(): void {
	if (rafId !== 0) return;
	if (typeof requestAnimationFrame === "undefined") return;
	rafId = requestAnimationFrame(tick);
}

function maxIterations(loop: boolean | number): number {
	if (loop === true) return Infinity;
	return typeof loop === "number" ? Math.max(1, loop) : 1;
}

function runIterations(entry: { state: InternalState; self: Timer }): void {
	const s = entry.state;
	while (s.currentTime >= s.duration) {
		if (s.iterationCount + 1 >= maxIterations(s.loop)) {
			s.currentTime = s.duration;
			s.completed = true;
			s.playing = false;
			s.onUpdate?.(entry.self);
			s.onComplete?.(entry.self);
			break;
		}
		s.currentTime -= s.duration;
		s.playStartAt += s.duration;
		s.iterationCount += 1;
		s.onLoop?.(entry.self);
	}
}

function advanceTimer(
	entry: { state: InternalState; self: Timer },
	now: number,
): void {
	const s = entry.state;
	if (!s.playing || s.completed) return;
	if (s.lastFrame < 0) {
		s.deltaTime = 0;
	} else {
		s.deltaTime = Math.max(0, now - s.lastFrame);
	}
	s.lastFrame = now;
	s.currentTime = Math.max(0, now - s.playStartAt);

	if (s.duration > 0) runIterations(entry);

	if (!s.completed) s.onUpdate?.(entry.self);
}

function tick(now: number): void {
	for (const entry of active) advanceTimer(entry, now);

	for (const entry of [...active]) {
		if (entry.state.completed) active.delete(entry);
	}

	if (active.size === 0) {
		rafId = 0;
		return;
	}
	rafId = requestAnimationFrame(tick);
}

function clockNow(): number {
	return typeof performance !== "undefined" ? performance.now() : Date.now();
}

function playReduced(state: InternalState, self: Timer): void {
	state.playing = true;
	state.lastFrame = -1;
	state.onUpdate?.(self);
	if (state.duration > 0 && state.loop === false) {
		state.currentTime = state.duration;
		state.completed = true;
		state.playing = false;
		state.onUpdate?.(self);
		state.onComplete?.(self);
	} else {
		state.playing = false;
	}
}

function playTimer(state: InternalState, self: Timer): void {
	if (state.completed || state.playing) return;
	if (shouldReduceMotion()) {
		playReduced(state, self);
		return;
	}
	state.playing = true;
	state.playStartAt = clockNow() - state.currentTime;
	state.lastFrame = -1;
	active.add({ state, self });
	ensureRaf();
}

function cancelTimer(state: InternalState): void {
	state.playing = false;
	state.completed = true;
	state.lastFrame = -1;
	for (const entry of active) {
		if (entry.state === state) {
			active.delete(entry);
			break;
		}
	}
}

function seekTimer(state: InternalState, ms: number): void {
	if (state.completed) return;
	const clamped =
		state.duration > 0
			? Math.max(0, Math.min(state.duration, ms))
			: Math.max(0, ms);
	state.currentTime = clamped;
	state.playStartAt = clockNow() - clamped;
	state.lastFrame = -1;
}

export function createTimer(options: TimerOptions = {}): Timer {
	const state: InternalState = {
		duration: options.duration ?? 0,
		loop: options.loop ?? false,
		onUpdate: options.onUpdate,
		onComplete: options.onComplete,
		onLoop: options.onLoop,
		currentTime: 0,
		deltaTime: 0,
		iterationCount: 0,
		completed: false,
		playing: false,
		lastFrame: -1,
		playStartAt: -1,
	};

	const self: Timer = {
		play() {
			playTimer(state, self);
		},
		pause() {
			if (!state.playing) return;
			state.playing = false;
			state.lastFrame = -1;
		},
		cancel() {
			cancelTimer(state);
		},
		seek(ms: number) {
			seekTimer(state, ms);
		},
		get currentTime() {
			return state.currentTime;
		},
		get deltaTime() {
			return state.deltaTime;
		},
		get iterationCount() {
			return state.iterationCount;
		},
		get progress() {
			if (!(state.duration > 0)) return Number.NaN;
			return Math.max(0, Math.min(1, state.currentTime / state.duration));
		},
		get completed() {
			return state.completed;
		},
		get playing() {
			return state.playing;
		},
	};

	if (options.autoplay !== false) self.play();
	return self;
}

export function _activeTimerCount(): number {
	return active.size;
}

export function _resetTimerClockForTest(): void {
	active.clear();
	rafId = 0;
}
