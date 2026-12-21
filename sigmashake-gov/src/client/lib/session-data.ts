import { reauthOn401 } from "./boot-url";

export const SESSION_DATA_MAX_AGE_MS = 10 * 60_000;
export const SESSION_DATA_MAX_ENTRIES = 64;
export const SESSION_DATA_MAX_BYTES = 24 * 1024 * 1024;

export const SESSION_DATA_ROUTES: readonly string[] = [
	"/api/json/rules",
	"/api/json/rules-stats",
	"/api/json/rules-performance",
	"/api/json/rule-triggers/",
	"/api/json/allowlist",
	"/api/json/tokenomics/usage",
	"/api/json/tokenomics/tools",
	"/api/json/setup-status",
];

export const NEVER_CACHE: readonly string[] = [
	"/api/auth/",
	"/api/json/wizard-state",
	"/api/json/whoami",
	"/api/health",
];

const AUTH_EVENT = "auth-changed";
const CHANNEL_NAME = "ssg-session-data";
const AUTH_LOSS_STATUS: ReadonlySet<number> = new Set([401, 403]);

interface Entry {
	value: unknown;
	bytes: number;
	at: number;
	fetchGen: number;
}

export interface ReadOptions {
	now?: number;
	maxAgeMs?: number;
}

const entries = new Map<string, Entry>();
const purgeListeners = new Set<() => void>();
let totalBytes = 0;
let epoch = 0;
let seenFetch: typeof fetch = globalThis.fetch;
let fetchGen = 0;
let lastPurge = "";
let identity: string | null = null;
let listeningOn: unknown = null;
let channel: BroadcastChannel | null = null;

function pathOf(urlOrKey: string): string {
	return urlOrKey.split(/[?#]/, 1)[0] ?? urlOrKey;
}

export function isNeverCached(urlOrKey: string): boolean {
	const path = pathOf(urlOrKey);
	return NEVER_CACHE.some((prefix) => path.startsWith(prefix));
}

export function isSessionDataRoute(url: string): boolean {
	const path = pathOf(url);
	const listed = SESSION_DATA_ROUTES.some((route) =>
		route.endsWith("/") ? path.startsWith(route) : path === route,
	);
	return listed && !isNeverCached(url);
}

function removeEntry(key: string): void {
	const entry = entries.get(key);
	if (entry === undefined) return;
	totalBytes -= entry.bytes;
	entries.delete(key);
}

export function purgeSessionData(reason: string): void {
	epoch += 1;
	lastPurge = reason;
	entries.clear();
	totalBytes = 0;
	for (const fn of purgeListeners) fn();
}

export function onSessionPurge(fn: () => void): () => void {
	purgeListeners.add(fn);
	return () => {
		purgeListeners.delete(fn);
	};
}

function onWindowAuthChanged(): void {
	purgeSessionData(AUTH_EVENT);
	try {
		channel?.postMessage("purge");
	} catch {
	}
}

function openChannel(): void {
	channel?.close();
	channel = null;
	if (typeof BroadcastChannel !== "function") return;
	try {
		const next = new BroadcastChannel(CHANNEL_NAME);
		next.onmessage = () => purgeSessionData("other-tab");
		(next as { unref?: () => void }).unref?.();
		channel = next;
	} catch {
		channel = null;
	}
}

export function ensureListening(): void {
	if (typeof window === "undefined" || listeningOn === window) return;
	const replaced = listeningOn !== null;
	listeningOn = window;
	if (replaced) purgeSessionData("new-window");
	window.addEventListener(AUTH_EVENT, onWindowAuthChanged);
	openChannel();
}

export function sessionStamp(): number {
	ensureListening();
	return epoch;
}

function currentFetchGen(): number {
	if (seenFetch !== globalThis.fetch) {
		seenFetch = globalThis.fetch;
		fetchGen += 1;
	}
	return fetchGen;
}

export function readSessionData<T>(key: string, opts: ReadOptions = {}): T | undefined {
	ensureListening();
	const entry = entries.get(key);
	if (entry === undefined) return undefined;
	const now = opts.now ?? Date.now();
	const age = now - entry.at;
	if (entry.fetchGen !== currentFetchGen() || age < 0 || age > (opts.maxAgeMs ?? SESSION_DATA_MAX_AGE_MS)) {
		removeEntry(key);
		return undefined;
	}
	entries.delete(key);
	entries.set(key, entry);
	return entry.value as T;
}

function freezeDeep(value: unknown): void {
	if (typeof value !== "object" || value === null || Object.isFrozen(value)) return;
	Object.freeze(value);
	for (const item of Object.values(value)) freezeDeep(item);
}

function evict(): void {
	for (const key of entries.keys()) {
		if (entries.size <= SESSION_DATA_MAX_ENTRIES && totalBytes <= SESSION_DATA_MAX_BYTES) return;
		removeEntry(key);
	}
}

export function writeSessionData(
	key: string,
	value: unknown,
	bytes: number,
	stamp?: number,
	now: number = Date.now(),
): boolean {
	ensureListening();
	if (stamp !== undefined && stamp !== epoch) return false;
	if (isNeverCached(key) || bytes > SESSION_DATA_MAX_BYTES) return false;
	removeEntry(key);
	if (import.meta.env.MODE !== "production") freezeDeep(value);
	entries.set(key, { value, bytes, at: now, fetchGen: currentFetchGen() });
	totalBytes += bytes;
	evict();
	return true;
}

export function dropSessionData(key: string): void {
	removeEntry(key);
}

export function noteSessionIdentity(authenticated: boolean, email: string | null): void {
	const next = `${authenticated ? 1 : 0}:${email ?? ""}`;
	if (identity !== null && identity !== next) purgeSessionData("identity");
	identity = next;
}

const LOSS_WATCH = Symbol.for("sigmashake.sessionDataWatch");

type WatchedFetch = typeof fetch & { [LOSS_WATCH]?: true };

export function watchAuthLoss(base: typeof fetch): typeof fetch {
	if ((base as WatchedFetch)[LOSS_WATCH]) return base;
	const watched = (async (input: RequestInfo | URL, init?: RequestInit) => {
		const res = await base(input, init);
		if (AUTH_LOSS_STATUS.has(res.status)) purgeSessionData(`http-${res.status}`);
		if (res.status === 401) reauthOn401(input);
		return res;
	}) as WatchedFetch;
	watched[LOSS_WATCH] = true;
	return watched;
}

export function isAuthLossStatus(status: number): boolean {
	return AUTH_LOSS_STATUS.has(status);
}

export function sessionDataStatus(): { entries: number; bytes: number; purges: number; lastPurge: string } {
	return { entries: entries.size, bytes: totalBytes, purges: epoch, lastPurge };
}

export function __testResetSessionData(): void {
	entries.clear();
	totalBytes = 0;
	epoch += 1;
	lastPurge = "";
	identity = null;
}

ensureListening();
