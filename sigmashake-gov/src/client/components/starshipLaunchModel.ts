import {DEFAULT_VOLUME_PCT, MUTE_KEY, parseVolume, VOLUME_KEY} from "./ae86PushRunModel";

export const RELEASE_PUBLISHED_EVENT = "release-published";

export const STARSHIP_LAUNCH_MS = 32600;

export const STARSHIP_SEEN_KEY = "ssg.starship.seen.v1";

export const STARSHIP_SEEN_MAX = 32;

export const MAX_RELEASE_EVENT_AGE_MS = 600000;

const VERSION_RE = /^[0-9A-Za-z.+-]{1,64}$/;

export interface ReleaseEvent {
	readonly product: "ssg" | "desktop";
	readonly platform: string;
	readonly version: string;
	readonly prevVersion: string;
	readonly detectedAt: string;
}

export interface LaunchEnv {
	readonly enabled: boolean;
	readonly reducedMotion: boolean;
	readonly hidden: boolean;
	readonly busy: boolean;
	readonly nowMs: number;
	readonly seen: readonly string[];
}

export type LaunchDecision =
	| {readonly kind: "play"; readonly key: string; readonly text: string}
	| {readonly kind: "announce"; readonly key: string; readonly text: string}
	| {readonly kind: "drop"; readonly reason: string};

function asRecord(data: unknown): Record<string, unknown> | null {
	let value: unknown = data;
	if (typeof data === "string") {
		try {
			value = JSON.parse(data);
		} catch {
			return null;
		}
	}
	if (typeof value !== "object" || value === null) return null;
	return value as Record<string, unknown>;
}

function isVersion(v: unknown): v is string {
	return typeof v === "string" && VERSION_RE.test(v);
}

function isTimestamp(v: unknown): v is string {
	return typeof v === "string" && !Number.isNaN(Date.parse(v));
}

function isProduct(v: unknown): v is ReleaseEvent["product"] {
	return v === "ssg" || v === "desktop";
}

function isPrevVersion(v: unknown): v is string {
	return v === "" || isVersion(v);
}

export function parseReleaseEvent(data: unknown): ReleaseEvent | null {
	const o = asRecord(data);
	if (o === null) return null;
	const {product, version, detectedAt} = o;
	const platform = o["platform"] ?? "";
	const prevVersion = o["prevVersion"] ?? "";
	if (
		!isProduct(product) ||
		typeof platform !== "string" ||
		!isVersion(version) ||
		!isPrevVersion(prevVersion) ||
		!isTimestamp(detectedAt)
	) {
		return null;
	}
	return {product, platform, version, prevVersion, detectedAt};
}

function launchLevel(pct: number): number {
	return Math.min(1, pct / DEFAULT_VOLUME_PCT);
}

export function launchAudioVolume(storage: Pick<Storage, "getItem">): number | null {
	let mute: string | null = null;
	let volume: string | null = null;
	try {
		mute = storage.getItem(MUTE_KEY);
		volume = storage.getItem(VOLUME_KEY);
	} catch {
		return 1;
	}
	if (mute === "1") return null;
	return launchLevel(parseVolume(volume));
}

export function releaseKey(event: ReleaseEvent): string {
	return `${event.product}@${event.version}`;
}

export function releaseText(event: ReleaseEvent): string {
	const name = event.product === "ssg" ? "ssg" : "SigmaShake Desktop";
	return `${name} ${event.version} is published`;
}

export function admitRelease(event: ReleaseEvent, env: LaunchEnv): LaunchDecision {
	const key = releaseKey(event);
	const text = releaseText(event);
	const at = Date.parse(event.detectedAt);
	if (env.seen.includes(key)) return {kind: "drop", reason: "seen"};
	if (Number.isNaN(at)) return {kind: "drop", reason: "bad-date"};
	if (env.nowMs - at > MAX_RELEASE_EVENT_AGE_MS) return {kind: "drop", reason: "old"};
	if (!env.enabled) return {kind: "drop", reason: "disabled"};
	if (env.hidden) return {kind: "drop", reason: "hidden"};
	if (env.busy) return {kind: "drop", reason: "busy"};
	if (env.reducedMotion) return {kind: "announce", key, text};
	return {kind: "play", key, text};
}

export function rememberRelease(seen: readonly string[], key: string): readonly string[] {
	if (seen.includes(key)) return seen.slice();
	return [...seen, key].slice(-STARSHIP_SEEN_MAX);
}

export function loadSeen(storage: Pick<Storage, "getItem">): readonly string[] {
	try {
		const raw = storage.getItem(STARSHIP_SEEN_KEY);
		if (raw === null) return [];
		const v: unknown = JSON.parse(raw);
		if (!Array.isArray(v)) return [];
		return v.filter((x): x is string => typeof x === "string").slice(-STARSHIP_SEEN_MAX);
	} catch {
		return [];
	}
}

export function saveSeen(storage: Pick<Storage, "setItem">, seen: readonly string[]): void {
	try {
		storage.setItem(STARSHIP_SEEN_KEY, JSON.stringify(seen.slice(-STARSHIP_SEEN_MAX)));
	} catch {
		return;
	}
}
