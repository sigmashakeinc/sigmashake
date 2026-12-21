import { ensureListening, onSessionPurge, purgeSessionData } from "./session-data";

export const JOIN_WINDOW_MS = 200;

export const KICK_JOIN_MAX_MS = 10_000;

export const RESULT_MAX_AGE_MS = 1500;

const MAX_KEPT = 64;

export type ShareMode = "join" | "mount";

export type SharedGetMode = ShareMode | "kick";

export interface SharedSnapshot {
	ok: boolean;
	status: number;
	statusText: string;
	headers: [string, string][];
	text: string;
}

export interface SharedGetInit {
	credentials?: RequestCredentials;
	headers?: HeadersInit;
}

type FetchFn = typeof fetch;

interface Inflight {
	key: string;
	startedAt: number;
	fetchFn: FetchFn;
	controller: AbortController | null;
	waiters: number;
	settled: boolean;
	longJoin: boolean;
	promise: Promise<SharedSnapshot>;
}

interface Kept {
	startedAt: number;
	fetchFn: FetchFn;
	snap: SharedSnapshot;
}

const inflight = new Map<string, Inflight>();
const kept = new Map<string, Kept>();

let generation = 0;

function headersKey(headers: HeadersInit | undefined): string {
	if (headers === undefined) return "";
	const pairs: string[] = [];
	new Headers(headers).forEach((value, name) => {
		pairs.push(`${name}:${value}`);
	});
	return pairs.sort().join("\u0001");
}

export function sharedGetKey(url: string, init?: SharedGetInit): string {
	return `${init?.credentials ?? "same-origin"}\u0002${headersKey(init?.headers)}\u0002${url}`;
}

function pruneKept(now: number): void {
	for (const [key, entry] of kept) {
		if (now - entry.startedAt >= RESULT_MAX_AGE_MS) kept.delete(key);
	}
}

export function clearSharedGets(): void {
	generation++;
	kept.clear();
	inflight.clear();
}

const WRITE_METHODS = new Set(["POST", "PUT", "PATCH", "DELETE"]);

export function isWriteMethod(method: string | undefined): boolean {
	return method !== undefined && WRITE_METHODS.has(method.toUpperCase());
}

export function noteWrite(method: string | undefined, ok: boolean): void {
	if (!ok || !isWriteMethod(method)) return;
	purgeSessionData("write");
}

export async function fetchNoteWrite(
	input: RequestInfo | URL,
	init?: RequestInit,
): Promise<Response> {
	const res = await fetch(input, init);
	noteWrite(init?.method ?? (input instanceof Request ? input.method : undefined), res.ok);
	return res;
}

function startRequest(
	key: string,
	url: string,
	init: SharedGetInit | undefined,
	fetchFn: FetchFn,
	withController: boolean,
	longJoin: boolean,
): Inflight {
	const startedAt = Date.now();
	const startedGeneration = generation;
	const controller = withController ? new AbortController() : null;
	const request = controller
		? fetchFn(url, { ...init, signal: controller.signal })
		: init
			? fetchFn(url, init)
			: fetchFn(url);
	const promise: Promise<SharedSnapshot> = request
		.then(async (res) => {
			const headers: [string, string][] = [];
			res.headers?.forEach((value, name) => {
				headers.push([name, value]);
			});
			const snap: SharedSnapshot = {
				ok: res.ok,
				status: res.status,
				statusText: res.statusText ?? "",
				headers,
				text: await res.text(),
			};
			if (controller?.signal.aborted) throw abortError();
			if (snap.ok && startedGeneration === generation) {
				if (kept.size >= MAX_KEPT) pruneKept(Date.now());
				kept.set(key, { startedAt, fetchFn, snap });
			}
			return snap;
		})
		.finally(() => {
			entry.settled = true;
			if (inflight.get(key) === entry) inflight.delete(key);
		});
	const entry: Inflight = {
		key,
		startedAt,
		fetchFn,
		controller,
		waiters: 0,
		settled: false,
		longJoin,
		promise,
	};
	inflight.set(key, entry);
	return entry;
}

function abortError(): Error {
	const err = new Error("The operation was aborted.");
	err.name = "AbortError";
	return err;
}

function waitFor(entry: Inflight, signal: AbortSignal | undefined): Promise<SharedSnapshot> {
	entry.waiters++;
	if (!signal) return entry.promise;
	return new Promise<SharedSnapshot>((resolve, reject) => {
		const onAbort = () => {
			entry.waiters--;
			if (entry.waiters === 0 && !entry.settled && entry.controller) {
				entry.controller.abort();
				if (inflight.get(entry.key) === entry) inflight.delete(entry.key);
			}
			reject(abortError());
		};
		signal.addEventListener("abort", onAbort, { once: true });
		entry.promise.then(
			(snap) => {
				signal.removeEventListener("abort", onAbort);
				resolve(snap);
			},
			(err: unknown) => {
				signal.removeEventListener("abort", onAbort);
				reject(err);
			},
		);
	});
}

function canJoin(pending: Inflight, fetchFn: FetchFn, now: number): boolean {
	if (pending.fetchFn !== fetchFn) return false;
	const age = now - pending.startedAt;
	return age < JOIN_WINDOW_MS || (pending.longJoin && age < KICK_JOIN_MAX_MS);
}

export function sharedGet(
	url: string,
	mode: SharedGetMode,
	init?: SharedGetInit,
	signal?: AbortSignal,
): Promise<SharedSnapshot> {
	if (signal?.aborted) return Promise.reject(abortError());
	trackInput();
	ensureListening();
	const key = sharedGetKey(url, init);
	const fetchFn = globalThis.fetch;
	const now = Date.now();

	const pending = inflight.get(key);
	if (pending && canJoin(pending, fetchFn, now)) return waitFor(pending, signal);
	const hit = mode === "mount" ? kept.get(key) : undefined;
	if (hit && hit.fetchFn === fetchFn && now - hit.startedAt < RESULT_MAX_AGE_MS) {
		return Promise.resolve(hit.snap);
	}
	return waitFor(
		startRequest(key, url, init, fetchFn, signal !== undefined, mode === "kick"),
		signal,
	);
}

export function snapshotResponse(snap: SharedSnapshot): Response {
	const nullBody = snap.status === 204 || snap.status === 205 || snap.status === 304;
	return new Response(nullBody ? null : snap.text, {
		status: snap.status,
		statusText: snap.statusText,
		headers: snap.headers,
	});
}

export function sharedGetResponse(
	url: string,
	mode: ShareMode,
	init?: SharedGetInit,
	signal?: AbortSignal,
): Promise<Response> {
	return sharedGet(url, mode, init, signal).then(snapshotResponse);
}

export function __testResetSharedGets(): void {
	inflight.clear();
	kept.clear();
	generation++;
}

const INPUT_EVENTS = ["pointerdown", "keydown", "touchstart"] as const;

let trackedWindow: Window | undefined;

function trackInput(): void {
	if (typeof window === "undefined" || typeof window.addEventListener !== "function") {
		return;
	}
	if (trackedWindow === window) return;
	trackedWindow = window;
	for (const type of INPUT_EVENTS) {
		window.addEventListener(type, clearSharedGets, { capture: true, passive: true });
	}
}

trackInput();

onSessionPurge(clearSharedGets);
