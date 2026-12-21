import type { ChunkLoader } from "./route-nav";
import { isRouteSwitching } from "./route-nav";
import { RESULT_MAX_AGE_MS, sharedGet } from "./shared-get";
import { after } from "./timers";

export const PREFETCH_CONCURRENCY = 2;
export const READY_CAP_MS = 5000;
const READY_RECHECK_MS = 250;
const IDLE_FALLBACK_MS = 100;
const IDLE_TIMEOUT_MS = 2000;
const KICK_LIMIT_MS = 5000;

export interface IdlePrefetchDeps {
	ready: () => Promise<void>;
	idle: (run: () => void) => () => void;
	saveData: () => boolean;
	switching: () => boolean;
	concurrency: number;
}

export function orderChunkLoaders(
	paths: readonly string[],
	chunkFor: (pathname: string) => ChunkLoader | undefined,
): ChunkLoader[] {
	const seen = new Set<ChunkLoader>();
	const loaders: ChunkLoader[] = [];
	for (const path of paths) {
		const load = chunkFor(path);
		if (load === undefined || seen.has(load)) continue;
		seen.add(load);
		loaders.push(load);
	}
	return loaders;
}

interface NetworkInformationLike {
	saveData?: boolean;
	effectiveType?: string;
}

const SLOW_CONNECTION_TYPES: ReadonlySet<string> = new Set(["slow-2g", "2g"]);

export function saveDataRequested(): boolean {
	const connection = connectionInfo();
	if (connection === undefined) return false;
	return (
		connection.saveData === true ||
		(typeof connection.effectiveType === "string" &&
			SLOW_CONNECTION_TYPES.has(connection.effectiveType))
	);
}

function connectionInfo(): NetworkInformationLike | undefined {
	if (typeof navigator === "undefined") return undefined;
	return (navigator as { connection?: NetworkInformationLike }).connection;
}

export function dataKickAllowed(): boolean {
	if (saveDataRequested()) return false;
	const type = connectionInfo()?.effectiveType;
	return type === undefined || type === "4g";
}

const STRIKE_DAEMON = "http://127.0.0.1:7932";

export const ROUTE_FIRST_GETS: Readonly<Record<string, readonly string[]>> = {
	"/rules": [
		"/api/json/rules",
		"/api/json/rules-stats?window=7d",
		"/api/json/rules-performance",
		"/api/json/rule-triggers/recent?limit=500",
	],
	"/anomalies": ["/api/json/anomalies?window=24h"],
	"/strike": [
		`${STRIKE_DAEMON}/api/verdict`,
		`${STRIKE_DAEMON}/api/forensics`,
		`${STRIKE_DAEMON}/api/feedstatus`,
		`${STRIKE_DAEMON}/api/posture`,
		"/api/health",
		"/api/json/setup-status",
	],
};

export const FEATURES_STORAGE_KEY = "ssg:builtin-features:v1";

function strikeMonitoringPaused(): boolean {
	try {
		const raw = localStorage.getItem(FEATURES_STORAGE_KEY);
		if (!raw) return false;
		const parsed: unknown = JSON.parse(raw);
		if (typeof parsed !== "object" || parsed === null) return false;
		return (parsed as Record<string, unknown>)["strike-monitoring"] === false;
	} catch {
		return false;
	}
}

const KICK_OFF_WHEN: Readonly<Record<string, () => boolean>> = {
	"/strike": strikeMonitoringPaused,
};

const kickedAt = new Map<string, number>();

export function takeKick(url: string): boolean {
	const at = kickedAt.get(url);
	if (at === undefined) return false;
	kickedAt.delete(url);
	return Date.now() - at < RESULT_MAX_AGE_MS;
}

function isPlainClick(event: MouseEvent): boolean {
	if (event.button !== 0) return false;
	return !(event.metaKey || event.ctrlKey || event.shiftKey || event.altKey);
}

function selfLinkHref(event: MouseEvent): string {
	const target = event.target as Element | null;
	const link = typeof target?.closest === "function" ? target.closest("a[href]") : null;
	const href = link?.getAttribute("href");
	if (!link || typeof href !== "string") return "";
	const frame = link.getAttribute("target");
	if (frame !== null && frame !== "" && frame !== "_self") return "";
	return href;
}

function sameOriginPath(href: string): string {
	try {
		const url = new URL(href, window.location.href);
		return url.origin === window.location.origin ? url.pathname : "";
	} catch {
		return "";
	}
}

function clickedRoutePath(event: MouseEvent): string {
	if (!isPlainClick(event)) return "";
	const href = selfLinkHref(event);
	return href === "" ? "" : sameOriginPath(href);
}

export function kickRouteData(event: MouseEvent): void {
	const path = clickedRoutePath(event);
	const urls = ROUTE_FIRST_GETS[path];
	if (urls === undefined || path === window.location.pathname) return;
	if (!dataKickAllowed() || KICK_OFF_WHEN[path]?.() === true) return;
	const now = Date.now();
	for (const url of urls) {
		kickedAt.set(url, now);
		sendKick(url, now);
	}
}

export function sendKick(url: string, at: number): void {
	const controller = new AbortController();
	const cancelTimer = after(KICK_LIMIT_MS, () => controller.abort());
	sharedGet(url, "kick", undefined, controller.signal)
		.catch(() => {
			if (kickedAt.get(url) === at) kickedAt.delete(url);
		})
		.finally(() => cancelTimer());
}

export function installRouteDataKick(): () => void {
	if (typeof document === "undefined") return () => undefined;
	document.addEventListener("click", kickRouteData, { capture: true, passive: true });
	return () =>
		document.removeEventListener("click", kickRouteData, { capture: true });
}

export function runWhenIdle(run: () => void): () => void {
	if (typeof requestIdleCallback === "function") {
		const id = requestIdleCallback(run, { timeout: IDLE_TIMEOUT_MS });
		return () => cancelIdleCallback(id);
	}
	return after(IDLE_FALLBACK_MS, run);
}

export function firstRouteReady(): Promise<void> {
	return new Promise((resolve) => {
		let waited = 0;
		const check = () => {
			const root = document.getElementById("app-root");
			const busy =
				root === null ||
				root.childElementCount === 0 ||
				root.querySelector('[aria-busy="true"]') !== null;
			if (!busy || waited >= READY_CAP_MS) {
				resolve();
				return;
			}
			waited += READY_RECHECK_MS;
			after(READY_RECHECK_MS, check);
		};
		const afterPaint = () => {
			requestAnimationFrame(() => requestAnimationFrame(check));
		};
		if (document.readyState === "complete") afterPaint();
		else window.addEventListener("load", afterPaint, { once: true });
	});
}

function browserDeps(): IdlePrefetchDeps {
	return {
		ready: firstRouteReady,
		idle: runWhenIdle,
		saveData: saveDataRequested,
		switching: isRouteSwitching,
		concurrency: PREFETCH_CONCURRENCY,
	};
}

interface PrefetchState {
	stopped: boolean;
	next: number;
	cancels: Set<() => void>;
}

function waitIdle(deps: IdlePrefetchDeps, state: PrefetchState): Promise<void> {
	return new Promise((resolve) => {
		let cancel: (() => void) | undefined;
		let fired = false;
		cancel = deps.idle(() => {
			fired = true;
			if (cancel !== undefined) state.cancels.delete(cancel);
			resolve();
		});
		if (!fired) state.cancels.add(cancel);
	});
}

async function prefetchWorker(
	loaders: readonly ChunkLoader[],
	deps: IdlePrefetchDeps,
	state: PrefetchState,
): Promise<void> {
	for (;;) {
		await waitIdle(deps, state);
		if (state.stopped || deps.saveData()) return;
		if (deps.switching()) continue;
		const load = loaders[state.next];
		if (load === undefined) return;
		state.next += 1;
		try {
			await load();
		} catch {
		}
	}
}

export function startIdlePrefetch(
	loaders: readonly ChunkLoader[],
	overrides: Partial<IdlePrefetchDeps> = {},
): () => void {
	const deps = { ...browserDeps(), ...overrides };
	const stopKick = installRouteDataKick();
	const state: PrefetchState = { stopped: false, next: 0, cancels: new Set() };

	if (deps.saveData() || loaders.length === 0) return stopKick;
	void deps.ready().then(() => {
		if (state.stopped || deps.saveData()) return;
		const count = Math.min(Math.max(1, deps.concurrency), loaders.length);
		for (let i = 0; i < count; i++) void prefetchWorker(loaders, deps, state);
	});

	return () => {
		state.stopped = true;
		stopKick();
		for (const cancel of state.cancels) cancel();
		state.cancels.clear();
	};
}
