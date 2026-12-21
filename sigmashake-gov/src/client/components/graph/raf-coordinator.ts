import { after } from "../../lib/timers";
import { detectDesktopHost } from "../../terminal/desktopHost";

export type RafCallback = (timestampMs: number) => void;

export interface RafOptions {
	unthrottled?: () => boolean;
}

const _callbacks = new Set<RafCallback>();
const _unthrottled = new Map<RafCallback, () => boolean>();
const _unthrottledListeners = new Set<() => void>();
let _rafId = 0;
let _throttleTimer: (() => void) | null = null;
let _regCounter = 0;

const LINUX_HOST_FRAME_GAP_MS = 250;
const HOST_RECHECK_MS = 1000;
let _lastRunMs = Number.NEGATIVE_INFINITY;
let _hostIsLinux: boolean | undefined;
let _hostCheckedMs = Number.NEGATIVE_INFINITY;

function linuxHostThrottles(now: number): boolean {
	if (_hostIsLinux !== undefined) return _hostIsLinux;
	if (now - _hostCheckedMs < HOST_RECHECK_MS) return false;
	_hostCheckedMs = now;
	const host = detectDesktopHost();
	if (host !== null) {
		_hostIsLinux = host === "linux";
		syncHostAttribute();
	}
	return host === "linux";
}

function anyUnthrottled(): boolean {
	for (const predicate of _unthrottled.values()) {
		if (predicate()) return true;
	}
	return false;
}

const HOST_ATTR = "ssgHost";

function syncHostAttribute(): void {
	if (typeof document === "undefined") return;
	const dataset = document.documentElement?.dataset;
	if (!dataset) return;
	const want = _hostIsLinux === true && !anyUnthrottled();
	if (want) {
		if (dataset[HOST_ATTR] !== "linux") dataset[HOST_ATTR] = "linux";
	} else if (dataset[HOST_ATTR] !== undefined) {
		delete dataset[HOST_ATTR];
	}
}

export function subscribeUnthrottled(listener: () => void): () => void {
	_unthrottledListeners.add(listener);
	return () => {
		_unthrottledListeners.delete(listener);
	};
}

function notifyUnthrottled(): void {
	for (const listener of [..._unthrottledListeners]) {
		if (!_unthrottledListeners.has(listener)) continue;
		try {
			listener();
		} catch (err) {
			console.error(
				"[raf-coordinator] unthrottled listener threw — skipping",
				err,
			);
		}
	}
}

export function linuxHostAnimationThrottled(
	now: number = performance.now(),
): boolean {
	return linuxHostThrottles(now) && !anyUnthrottled();
}

function arm(): void {
	if (_callbacks.size === 0 || _rafId !== 0 || _throttleTimer !== null) return;
	_rafId = requestAnimationFrame(tick);
}

export function resetRafHostCacheForTests(): void {
	_hostIsLinux = undefined;
	_hostCheckedMs = Number.NEGATIVE_INFINITY;
	_lastRunMs = Number.NEGATIVE_INFINITY;
	if (_throttleTimer !== null) {
		_throttleTimer();
		_throttleTimer = null;
	}
	syncHostAttribute();
}

function tick(timestampMs?: number): void {
	_rafId = 0;
	syncHostAttribute();
	const now =
		typeof timestampMs === "number" ? timestampMs : performance.now();
	if (
		now - _lastRunMs < LINUX_HOST_FRAME_GAP_MS &&
		linuxHostAnimationThrottled(now)
	) {
		if (_callbacks.size > 0 && _rafId === 0 && _throttleTimer === null) {
			const wait = LINUX_HOST_FRAME_GAP_MS - (now - _lastRunMs);
			_throttleTimer = after(wait, () => {
				_throttleTimer = null;
				arm();
			});
		}
		return;
	}
	_lastRunMs = now;
	for (const cb of [..._callbacks]) {
		try {
			cb(now);
		} catch (err) {
			console.error("[raf-coordinator] draw callback threw — skipping", err);
		}
	}
	arm();
}

export function registerRAF(
	cb: RafCallback,
	options?: RafOptions,
): [unregister: () => void, slot: number] {
	const slot = _regCounter++;
	_callbacks.add(cb);
	if (options?.unthrottled) _unthrottled.set(cb, options.unthrottled);
	if (options?.unthrottled && _throttleTimer !== null) {
		_throttleTimer();
		_throttleTimer = null;
	}
	syncHostAttribute();
	arm();
	if (options?.unthrottled) notifyUnthrottled();
	return [
		() => {
			_callbacks.delete(cb);
			const wasUnthrottled = _unthrottled.delete(cb);
			syncHostAttribute();
			if (wasUnthrottled) notifyUnthrottled();
			if (_callbacks.size === 0) {
				if (_rafId !== 0) {
					cancelAnimationFrame(_rafId);
					_rafId = 0;
				}
				if (_throttleTimer !== null) {
					_throttleTimer();
					_throttleTimer = null;
				}
			}
		},
		slot,
	];
}
