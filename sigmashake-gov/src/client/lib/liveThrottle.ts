import { after } from "./timers";

export const NORMAL_FLUSH_MS = 0;
export const STREAMING_FLUSH_MS = 3000;
export const HIDDEN_FLUSH_MS = 8000;

let streamingHint = false;

export function setStreamingHint(on: boolean): void {
	if (streamingHint === on) return;
	streamingHint = on;
	applyLiveSlowAttribute();
}

export function getStreamingHint(): boolean {
	return streamingHint;
}

export function isDocumentHidden(): boolean {
	return typeof document !== "undefined" && document.hidden === true;
}

export function prefersReducedMotion(): boolean {
	try {
		return (
			typeof window !== "undefined" &&
			typeof window.matchMedia === "function" &&
			window.matchMedia("(prefers-reduced-motion: reduce)").matches
		);
	} catch {
		return false;
	}
}

export function liveFlushIntervalMs(): number {
	if (isDocumentHidden()) return HIDDEN_FLUSH_MS;
	if (streamingHint) return STREAMING_FLUSH_MS;
	return NORMAL_FLUSH_MS;
}

export function liveSlowMode(): boolean {
	return isDocumentHidden() || streamingHint || prefersReducedMotion();
}

function applyLiveSlowAttribute(): void {
	if (typeof document === "undefined" || !document.documentElement) return;
	if (liveSlowMode())
		document.documentElement.setAttribute("data-live-slow", "1");
	else document.documentElement.removeAttribute("data-live-slow");
}

let installed = false;

export function installLiveSlowAttribute(): void {
	if (installed || typeof document === "undefined") return;
	installed = true;
	applyLiveSlowAttribute();
	document.addEventListener("visibilitychange", applyLiveSlowAttribute);
	try {
		window
			.matchMedia("(prefers-reduced-motion: reduce)")
			.addEventListener("change", applyLiveSlowAttribute);
	} catch {}
}

export interface FlushThrottleDeps {
	readonly run: () => void;
	readonly now?: () => number;
	readonly setTimer?: (fn: () => void, ms: number) => unknown;
	readonly clearTimer?: (handle: unknown) => void;
	readonly interval?: () => number;
}

export interface FlushThrottle {
	request(urgent: boolean): void;
	release(): void;
	reset(): void;
}

interface ThrottleEnv {
	readonly run: () => void;
	readonly now: () => number;
	readonly setTimer: (fn: () => void, ms: number) => unknown;
	readonly clearTimer: (handle: unknown) => void;
	readonly interval: () => number;
}

interface ThrottleState {
	lastRun: number;
	microtaskQueued: boolean;
	timer: unknown;
}

function resolveThrottleEnv(deps: FlushThrottleDeps): ThrottleEnv {
	return {
		run: deps.run,
		now: deps.now ?? (() => Date.now()),
		setTimer: deps.setTimer ?? ((fn: () => void, ms: number) => after(ms, fn)),
		clearTimer: deps.clearTimer ?? ((h: unknown) => (h as () => void)()),
		interval: deps.interval ?? liveFlushIntervalMs,
	};
}

function cancelTimer(env: ThrottleEnv, st: ThrottleState): void {
	if (st.timer === null) return;
	env.clearTimer(st.timer);
	st.timer = null;
}

function runNow(env: ThrottleEnv, st: ThrottleState): void {
	st.microtaskQueued = false;
	cancelTimer(env, st);
	st.lastRun = env.now();
	env.run();
}

function queueNow(env: ThrottleEnv, st: ThrottleState): void {
	if (st.microtaskQueued) return;
	st.microtaskQueued = true;
	queueMicrotask(() => runNow(env, st));
}

function requestFlush(
	env: ThrottleEnv,
	st: ThrottleState,
	urgent: boolean,
): void {
	if (urgent) {
		queueNow(env, st);
		return;
	}
	if (st.microtaskQueued || st.timer !== null) return;
	const wait = st.lastRun + env.interval() - env.now();
	if (wait <= 0) {
		queueNow(env, st);
		return;
	}
	st.timer = env.setTimer(() => runNow(env, st), wait);
}

export function createFlushThrottle(deps: FlushThrottleDeps): FlushThrottle {
	const env = resolveThrottleEnv(deps);
	const st: ThrottleState = {
		lastRun: Number.NEGATIVE_INFINITY,
		microtaskQueued: false,
		timer: null,
	};
	return {
		request(urgent) {
			requestFlush(env, st, urgent);
		},
		release() {
			if (st.timer !== null) queueNow(env, st);
		},
		reset() {
			cancelTimer(env, st);
			st.microtaskQueued = false;
			st.lastRun = Number.NEGATIVE_INFINITY;
		},
	};
}
