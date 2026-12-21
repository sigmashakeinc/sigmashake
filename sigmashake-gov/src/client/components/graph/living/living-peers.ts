import type { EvalBurst } from "../../../core/eval-burst";

export const LIVING_PEERS_MAX = 16;

export const LIVING_PEERS_STORAGE_KEY = "ssg.living.peers.v1";

export const LIVING_PEER_FETCH_TIMEOUT_MS = 4_000;

export interface LivingPeer {
	id: string;
	label?: string;
	baseUrl: string;
	token?: string;
}

export interface PeerValidationError {
	field: "id" | "label" | "baseUrl" | "token" | "count";
	message: string;
}

export interface LivingBackfillEnvelope {
	bursts?: EvalBurst[];
	since?: number;
	until?: number;
	historical?: boolean;
	host?: string;
	os?: string;
	arch?: string;
}

export type LivingSourceStatus = "ok" | "error" | "unauthorized" | "unreachable";

export interface LivingSourceState {
	id: string;
	kind: "local" | "peer";
	label: string;
	baseUrl?: string;
	host?: string;
	os?: string;
	arch?: string;
	status: LivingSourceStatus;
	lastError: string | null;
	lastOkAt: number | null;
}

export function validateBaseUrl(raw: string): string | null {
	if (!raw || !raw.trim()) return "base URL is required";
	let url: URL;
	try {
		url = new URL(raw);
	} catch {
		return "must be a valid absolute URL";
	}
	if (url.protocol !== "http:" && url.protocol !== "https:") {
		return "must use http:// or https://";
	}
	if (raw.endsWith("/")) return "must not have a trailing slash";
	return null;
}

export function validatePeer(
	candidate: Pick<LivingPeer, "id" | "baseUrl">,
	existing: readonly LivingPeer[],
): PeerValidationError[] {
	const errors: PeerValidationError[] = [];
	if (!candidate.id || !candidate.id.trim()) {
		errors.push({ field: "id", message: "id is required" });
	} else if (existing.some((p) => p.id === candidate.id)) {
		errors.push({ field: "id", message: "id must be unique" });
	}
	const urlError = validateBaseUrl(candidate.baseUrl);
	if (urlError) errors.push({ field: "baseUrl", message: urlError });
	if (existing.length >= LIVING_PEERS_MAX) {
		errors.push({
			field: "count",
			message: `at most ${LIVING_PEERS_MAX} peers are supported`,
		});
	}
	return errors;
}

export function loadPeers(): LivingPeer[] {
	if (typeof localStorage === "undefined") return [];
	try {
		const raw = localStorage.getItem(LIVING_PEERS_STORAGE_KEY);
		if (!raw) return [];
		const parsed: unknown = JSON.parse(raw);
		if (!Array.isArray(parsed)) return [];
		const out: LivingPeer[] = [];
		for (const item of parsed) {
			const peer = parseStoredPeer(item);
			if (peer) out.push(peer);
		}
		return out.slice(0, LIVING_PEERS_MAX);
	} catch {
		return [];
	}
}

function parseStoredPeer(item: unknown): LivingPeer | null {
	if (!item || typeof item !== "object") return null;
	const p = item as Record<string, unknown>;
	if (typeof p.id !== "string" || typeof p.baseUrl !== "string") return null;
	const peer: LivingPeer = { id: p.id, baseUrl: p.baseUrl };
	if (typeof p.label === "string") peer.label = p.label;
	if (typeof p.token === "string") peer.token = p.token;
	return peer;
}

export function savePeers(peers: readonly LivingPeer[]): void {
	if (typeof localStorage === "undefined") return;
	try {
		localStorage.setItem(
			LIVING_PEERS_STORAGE_KEY,
			JSON.stringify(peers.slice(0, LIVING_PEERS_MAX)),
		);
	} catch {
	}
}

export function tagBurstsWithSource(
	bursts: readonly EvalBurst[],
	host: string,
	os?: string,
	arch?: string,
): EvalBurst[] {
	if (bursts.length === 0) return [];
	return bursts.map((b) => {
		if (b.host !== undefined) return b;
		const tagged: EvalBurst = { ...b, host };
		if (os !== undefined) tagged.os = os;
		if (arch !== undefined) tagged.arch = arch;
		return tagged;
	});
}

export interface LocalFeedIdentity {
	host: string | null;
	os?: string | undefined;
	arch?: string | undefined;
}

export interface MergeStreamIntoFeedOpts {
	untilMs?: number;
	maxRows?: number;
}

export function mergeStreamIntoFeed(
	streamRows: readonly EvalBurst[],
	feedRows: readonly EvalBurst[],
	local: LocalFeedIdentity,
	merge: (
		base: readonly EvalBurst[],
		incoming: readonly EvalBurst[],
		opts: MergeStreamIntoFeedOpts,
	) => readonly EvalBurst[],
	opts: MergeStreamIntoFeedOpts = {},
): readonly EvalBurst[] {
	if (local.host === null) return feedRows;
	const tagged = tagBurstsWithSource(streamRows, local.host, local.os, local.arch);
	return merge(tagged, feedRows, opts);
}

export function livingSourceBurstKey(b: EvalBurst): string {
	const host = b.host ?? "local";
	const id = b.audit_id ?? `${b.ts_ms}:${b.tool}:${b.client}:${b.agent_id ?? "solo"}`;
	return `${host}:${id}`;
}

export interface MergeBurstsOpts {
	maxRows?: number;
}

export function mergeBursts(
	sources: Iterable<readonly EvalBurst[]>,
	opts: MergeBurstsOpts = {},
): EvalBurst[] {
	const byKey = new Map<string, EvalBurst>();
	for (const list of sources) {
		for (const b of list) byKey.set(livingSourceBurstKey(b), b);
	}
	const out = Array.from(byKey.values());
	out.sort((a, b) => a.ts_ms - b.ts_ms);

	const max = opts.maxRows;
	if (max !== undefined && max > 0 && out.length > max) {
		return out.slice(out.length - max);
	}
	return out;
}

export function classifyPeerHttpStatus(
	status: number,
): "ok" | "unauthorized" | "error" {
	if (status === 401 || status === 403) return "unauthorized";
	if (status >= 200 && status < 300) return "ok";
	return "error";
}
