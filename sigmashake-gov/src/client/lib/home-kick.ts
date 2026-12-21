import { ALL_PROJECTS, withProject } from "../hooks/useActiveProject";
import { onRouteRequest } from "./route-nav";
import { dataKickAllowed, sendKick } from "./route-prefetch";

export const HOME_PENDING_URL = "/api/json/pending";

export const ACTIVE_PROJECT_STORAGE_KEY = "ssg:active-project:v1";

export const HOME_KICK_MAX_AGE_MS = 1000;

export const HOME_WINDOW_MS = 24 * 60 * 60 * 1000;

const HOME_PATHS: ReadonlySet<string> = new Set(["/", "/insights"]);

interface HomeKickSlot {
	at: number;
	sinceMs: number;
	urls: readonly string[];
}

let slot: HomeKickSlot | undefined;

let lastPath = "";

let stopListening: (() => void) | undefined;

export function homeSinceMs(now: number = Date.now()): number {
	return now - HOME_WINDOW_MS;
}

export function homeCountersUrl(
	sinceMs: number,
	activeProject: string,
): string {
	return withProject(`/api/state/counters?since_ms=${sinceMs}`, activeProject);
}

function readActiveProject(): string {
	try {
		const raw = localStorage.getItem(ACTIVE_PROJECT_STORAGE_KEY);
		return raw && raw.length > 0 ? raw : ALL_PROJECTS;
	} catch {
		return ALL_PROJECTS;
	}
}

function freshSlot(now: number): HomeKickSlot | undefined {
	return slot !== undefined && now - slot.at < HOME_KICK_MAX_AGE_MS
		? slot
		: undefined;
}

export function kickedSinceMs(now: number = Date.now()): number | undefined {
	return freshSlot(now)?.sinceMs;
}

export function isHomeKicked(url: string, now: number = Date.now()): boolean {
	return freshSlot(now)?.urls.includes(url) === true;
}

export function kickHome(pathname: string): void {
	const from = lastPath;
	lastPath = pathname;
	if (!HOME_PATHS.has(pathname) || HOME_PATHS.has(from)) return;
	if (!dataKickAllowed()) return;
	const now = Date.now();
	const sinceMs = homeSinceMs(now);
	const urls = [
		homeCountersUrl(sinceMs, readActiveProject()),
		HOME_PENDING_URL,
	];
	slot = { at: now, sinceMs, urls };
	for (const url of urls) sendKick(url, now);
}

export function installHomeKick(): () => void {
	if (stopListening !== undefined) return stopListening;
	lastPath = typeof window === "undefined" ? "" : window.location.pathname;
	const stopRequests = onRouteRequest(kickHome);
	stopListening = () => {
		stopRequests();
		stopListening = undefined;
		slot = undefined;
	};
	return stopListening;
}

export function __testResetHomeKick(): void {
	stopListening?.();
	stopListening = undefined;
	slot = undefined;
	lastPath = "";
}
