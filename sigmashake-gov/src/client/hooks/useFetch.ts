import { type Dispatch, type SetStateAction, useCallback, useEffect, useRef, useState } from "react";
import {
	dropSessionData,
	isAuthLossStatus,
	isNeverCached,
	isSessionDataRoute,
	purgeSessionData,
	readSessionData,
	sessionStamp,
	writeSessionData,
} from "../lib/session-data";
import { JOIN_WINDOW_MS, type ShareMode, sharedGet } from "../lib/shared-get";
import { after } from "../lib/timers";

export interface FetchState<T> {
	data: T | null;
	loading: boolean;
	error: string | null;
	stale: boolean;
}

export interface FetchOptions {
	cacheKey?: string;
	cache?: boolean;
}

export class HttpError extends Error {
	readonly status: number;
	constructor(status: number) {
		super(`HTTP ${status}`);
		this.name = "HttpError";
		this.status = status;
	}
}

interface Answer<T> {
	data: T;
	bytes: number;
}

const FIRST_LOAD_RETRY_MS = Object.freeze([1_000, 2_500, 6_000]);

export { JOIN_WINDOW_MS };

export const WATCHDOG_MS = 30_000;

export function getJson<T>(
	url: string,
	signal: AbortSignal,
	share: boolean | ShareMode,
): Promise<T> {
	return getAnswer<T>(url, signal, share).then((answer) => answer.data);
}

function getAnswer<T>(
	url: string,
	signal: AbortSignal,
	share: boolean | ShareMode,
): Promise<Answer<T>> {
	if (signal.aborted) return Promise.reject(new DOMException("aborted", "AbortError"));
	if (share === false) {
		return fetch(url, { signal }).then(async (res) => {
			if (!res.ok) throw new HttpError(res.status);
			const text = await res.text();
			return { data: JSON.parse(text) as T, bytes: text.length };
		});
	}
	return sharedGet(url, share === true ? "join" : share, undefined, signal).then((snap) => {
		if (!snap.ok) throw new HttpError(snap.status);
		return { data: JSON.parse(snap.text) as T, bytes: snap.text.length };
	});
}

interface Flight {
	url: string;
	controller: AbortController;
	startedAt: number;
	watchdog: (() => void) | null;
	key: string | null;
	stamp: number;
}

interface Loop<T> {
	flight: Flight | null;
	dirty: boolean;
	hasData: boolean;
	key: string | null;
	ran: boolean;
	retryCount: number;
	retryTimer: (() => void) | null;
	setState: Dispatch<SetStateAction<FetchState<T>>>;
	retry: () => void;
}

function clearRetry<T>(loop: Loop<T>): void {
	if (loop.retryTimer === null) return;
	loop.retryTimer();
	loop.retryTimer = null;
}

function disarm(flight: Flight): void {
	if (flight.watchdog === null) return;
	flight.watchdog();
	flight.watchdog = null;
}

function cancel(flight: Flight): void {
	disarm(flight);
	flight.controller.abort();
}

function fail<T>(loop: Loop<T>, flight: Flight, err: unknown): void {
	disarm(flight);
	const msg = err instanceof Error ? err.message : String(err);
	const lost = err instanceof HttpError && isAuthLossStatus(err.status);
	if (lost) purgeSessionData(`http-${err.status}`);
	else if (!loop.hasData && flight.key !== null) dropSessionData(flight.key);
	const dropData = lost || !loop.hasData;
	loop.setState((prev) => ({
		...prev,
		data: dropData ? null : prev.data,
		loading: false,
		error: msg,
		stale: false,
	}));
	const delay = loop.hasData || loop.dirty ? undefined : FIRST_LOAD_RETRY_MS[loop.retryCount];
	if (delay !== undefined) {
		loop.retryCount++;
		loop.retryTimer = after(delay, loop.retry);
	}
	settle(loop, flight);
}

function onWatchdog<T>(loop: Loop<T>, flight: Flight): void {
	if (loop.flight !== flight) return;
	flight.watchdog = null;
	flight.controller.abort();
	fail(loop, flight, new Error("request timed out"));
}

function startRequest<T>(loop: Loop<T>, url: string, share: false | ShareMode): void {
	clearRetry(loop);
	const controller = new AbortController();
	const flight: Flight = {
		url,
		controller,
		startedAt: Date.now(),
		watchdog: null,
		key: loop.key,
		stamp: sessionStamp(),
	};
	flight.watchdog = after(WATCHDOG_MS, () => onWatchdog(loop, flight));
	loop.flight = flight;
	loop.setState((prev) => ({ ...prev, loading: true, error: null }));
	getAnswer<T>(url, controller.signal, share).then(
		({ data, bytes }) => {
			if (controller.signal.aborted) return;
			disarm(flight);
			loop.hasData = true;
			loop.retryCount = 0;
			if (flight.key !== null) writeSessionData(flight.key, data, bytes, flight.stamp);
			loop.setState({ data, loading: false, error: null, stale: false });
			settle(loop, flight);
		},
		(err: unknown) => {
			if (controller.signal.aborted) return;
			fail(loop, flight, err);
		},
	);
}

function settle<T>(loop: Loop<T>, flight: Flight): void {
	if (loop.flight === flight) loop.flight = null;
	if (!loop.dirty) return;
	loop.dirty = false;
	startRequest(loop, flight.url, false);
}

function trigger<T>(loop: Loop<T>, url: string, share: false | ShareMode): void {
	const flight = loop.flight;
	if (flight !== null && flight.url === url) {
		if (share !== false && Date.now() - flight.startedAt < JOIN_WINDOW_MS) return;
		loop.dirty = true;
		return;
	}
	if (flight !== null) cancel(flight);
	loop.dirty = false;
	startRequest(loop, url, share);
}

function stop<T>(loop: Loop<T>): void {
	if (loop.flight !== null) cancel(loop.flight);
	loop.flight = null;
	loop.dirty = false;
	clearRetry(loop);
}

function keptKey(url: string, opts: FetchOptions | undefined): string | null {
	if (opts?.cache === false) return null;
	if (!isSessionDataRoute(url)) return null;
	const key = opts?.cacheKey ?? url;
	return isNeverCached(key) ? null : key;
}

function firstState<T>(key: string | null): FetchState<T> {
	const kept = key === null ? undefined : readSessionData<T>(key);
	if (kept === undefined) return { data: null, loading: true, error: null, stale: false };
	return { data: kept, loading: true, error: null, stale: true };
}

export function useFetch<T>(
	url: string,
	deps: unknown[] = [],
	enabled = true,
	opts?: FetchOptions,
): FetchState<T> & { refetch: () => void } {
	const key = keptKey(url, opts);
	const [state, setState] = useState<FetchState<T>>(() => firstState<T>(key));
	const [tick, setTick] = useState(0);
	const loopRef = useRef<Loop<T> | null>(null);
	if (loopRef.current === null) {
		loopRef.current = {
			flight: null,
			dirty: false,
			hasData: false,
			key,
			ran: false,
			retryCount: 0,
			retryTimer: null,
			setState,
			retry: () => setTick((t) => t + 1),
		};
	}
	const loop = loopRef.current;

	const refetch = useCallback(() => {
		setTick((t) => t + 1);
	}, []);

	useEffect(() => () => stop(loop), [loop]);

	// biome-ignore lint/correctness/useExhaustiveDependencies: tick + deps are intentional re-fetch triggers, not effect-body reads
	useEffect(() => {
		if (!enabled) return;
		const share: false | ShareMode = tick === 0 ? (loop.ran ? "join" : "mount") : false;
		loop.ran = true;
		loop.key = key;
		trigger(loop, url, share);
	}, [loop, url, key, tick, enabled, ...deps]);

	return { ...state, refetch };
}
