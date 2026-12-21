import { parseTerminalHome, type TerminalHome } from "./model";

export const HOME_CACHE_KEY = "ssg.terminalHome.v1";
export const HOME_CACHE_VERSION = 1;
export const HOME_CACHE_MAX_AGE_MS = 7 * 86_400_000;

function storage(): Storage | null {
	try {
		return typeof localStorage === "undefined" ? null : localStorage;
	} catch {
		return null;
	}
}

function isRecord(v: unknown): v is Record<string, unknown> {
	return typeof v === "object" && v !== null && !Array.isArray(v);
}

function isSettled(home: TerminalHome): boolean {
	const s = home.sources;
	return (
		s.sessions === "ok" &&
		s.tokens === "ok" &&
		s.lands === "ok" &&
		(s.tokensAllTime === null || s.tokensAllTime === "ok") &&
		home.days.length > 0
	);
}

function freshEnvelopeHome(envelope: unknown, nowMs: number): unknown {
	if (!isRecord(envelope) || envelope["v"] !== HOME_CACHE_VERSION) return null;
	const savedAt = envelope["savedAt"];
	if (typeof savedAt !== "number" || !Number.isFinite(savedAt)) return null;
	if (nowMs - savedAt > HOME_CACHE_MAX_AGE_MS || savedAt - nowMs > HOME_CACHE_MAX_AGE_MS) return null;
	return envelope["home"];
}

export function readHomeCache(nowMs: number): TerminalHome | null {
	const store = storage();
	if (store === null) return null;
	try {
		const raw = store.getItem(HOME_CACHE_KEY);
		if (raw === null) return null;
		const home = parseTerminalHome(freshEnvelopeHome(JSON.parse(raw), nowMs));
		return home !== null && isSettled(home) ? home : null;
	} catch {
		return null;
	}
}

export function writeHomeCache(home: TerminalHome, nowMs: number): void {
	const store = storage();
	if (store === null || home.stale || !isSettled(home)) return;
	try {
		store.setItem(
			HOME_CACHE_KEY,
			JSON.stringify({ v: HOME_CACHE_VERSION, savedAt: nowMs, home }),
		);
	} catch {
		return;
	}
}

export function clearHomeCache(): void {
	const store = storage();
	if (store === null) return;
	try {
		store.removeItem(HOME_CACHE_KEY);
	} catch {
		return;
	}
}
