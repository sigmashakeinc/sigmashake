import {
	type Dispatch,
	type MutableRefObject,
	type SetStateAction,
	useEffect,
	useRef,
	useState,
} from "react";
import type { Decision } from "../core/types";
import {
	type EvalBurst,
	type EvalBurstCounters,
	GRAPH_INPUT_PREVIEW_MAX,
} from "../core/eval-burst";
import type { LivingTreeSpec } from "../components/graph/living/LivingGraphCanvas";
import { takeKick } from "../lib/route-prefetch";
import { sharedGetResponse } from "../lib/shared-get";
import { after } from "../lib/timers";
import { createSseResume } from "./sseResume";

const STRIKE_BASE = "http://127.0.0.1:7932";
const EVENTS_URL = `${STRIKE_BASE}/api/events`;
const PROBE_URL = `${STRIKE_BASE}/api/verdict`;

export const VERDICT_FRESH_MS = 5_000;
export const VERDICT_JOIN_MS = 200;

export interface VerdictAnswer {
	ok: boolean;
	status: number;
	json(): Promise<unknown>;
}

interface Settled {
	ok: boolean;
	status: number;
	body: unknown;
	bodyError: unknown;
}

interface Inflight {
	at: number;
	fetchFn: typeof fetch;
	controller: AbortController;
	waiters: number;
	settled: boolean;
	promise: Promise<Settled>;
}

interface KeptVerdict {
	at: number;
	fetchFn: typeof fetch;
	body: unknown;
}

let inflight: Inflight | null = null;
let keptVerdict: KeptVerdict | null = null;
let dropAt = 0;
let frameMark: { at: number; band: StrikeRiskBand } | null = null;

function dropVerdict(at: number): void {
	keptVerdict = null;
	if (at > dropAt) dropAt = at;
}

function keepVerdict(at: number, fetchFn: typeof fetch, body: unknown): void {
	if (at <= dropAt || (keptVerdict !== null && at < keptVerdict.at)) return;
	const band = body !== null && typeof body === "object" ? (body as { band?: unknown }).band : undefined;
	if (frameMark !== null && at <= frameMark.at && band !== frameMark.band) return;
	keptVerdict = { at, fetchFn, body };
}

function abortError(): Error {
	const err = new Error("The operation was aborted.");
	err.name = "AbortError";
	return err;
}

export function fetchKicked(url: string, signal?: AbortSignal): Promise<Response> {
	if (takeKick(url)) return sharedGetResponse(url, "mount", undefined, signal);
	return signal ? fetch(url, { signal }) : fetch(url);
}

function getVerdict(fetchFn: typeof fetch, signal: AbortSignal): Promise<Response> {
	if (takeKick(PROBE_URL)) return sharedGetResponse(PROBE_URL, "mount", undefined, signal);
	return fetchFn(PROBE_URL, { signal });
}

function startVerdictRequest(at: number, fetchFn: typeof fetch): Inflight {
	const controller = new AbortController();
	const promise: Promise<Settled> = getVerdict(fetchFn, controller.signal)
		.then(async (res) => {
			let body: unknown = null;
			let bodyError: unknown = null;
			if (res.ok) {
				try {
					body = await res.json();
				} catch (err) {
					bodyError = err;
				}
			}
			if (controller.signal.aborted) throw abortError();
			if (res.ok && bodyError === null) keepVerdict(at, fetchFn, body);
			else dropVerdict(at);
			return { ok: res.ok, status: res.status, body, bodyError };
		})
		.catch((err: unknown) => {
			if (!controller.signal.aborted) dropVerdict(at);
			throw err;
		})
		.finally(() => {
			entry.settled = true;
			if (inflight === entry) inflight = null;
		});
	const entry: Inflight = { at, fetchFn, controller, waiters: 0, settled: false, promise };
	inflight = entry;
	return entry;
}

function waitForVerdict(entry: Inflight, signal: AbortSignal | undefined): Promise<Settled> {
	entry.waiters++;
	if (!signal) return entry.promise;
	return new Promise<Settled>((resolve, reject) => {
		const onAbort = () => {
			entry.waiters--;
			if (entry.waiters === 0 && !entry.settled) {
				entry.controller.abort();
				if (inflight === entry) inflight = null;
			}
			reject(abortError());
		};
		signal.addEventListener("abort", onAbort, { once: true });
		entry.promise.then(
			(settled) => {
				signal.removeEventListener("abort", onAbort);
				resolve(settled);
			},
			(err: unknown) => {
				signal.removeEventListener("abort", onAbort);
				reject(err);
			},
		);
	});
}

export async function fetchStrikeVerdict(signal?: AbortSignal): Promise<VerdictAnswer> {
	if (signal?.aborted) throw abortError();
	const fetchFn = globalThis.fetch;
	const now = Date.now();
	const open = inflight;
	const entry =
		open !== null && open.fetchFn === fetchFn && now - open.at < VERDICT_JOIN_MS
			? open
			: startVerdictRequest(now, fetchFn);
	const settled = await waitForVerdict(entry, signal);
	return {
		ok: settled.ok,
		status: settled.status,
		json: () =>
			settled.bodyError === null
				? Promise.resolve(settled.body)
				: Promise.reject(settled.bodyError),
	};
}

export function peekStrikeVerdict(now: number = Date.now()): unknown {
	return peekStrikeVerdictLife(now)?.body ?? null;
}

export function peekStrikeVerdictLife(
	now: number = Date.now(),
): { body: unknown; leftMs: number } | null {
	const kept = keptVerdict;
	if (kept === null || kept.fetchFn !== globalThis.fetch) return null;
	const leftMs = VERDICT_FRESH_MS - (now - kept.at);
	return leftMs > 0 ? { body: kept.body, leftMs } : null;
}

export function forgetStrikeVerdict(): void {
	dropVerdict(Date.now());
	inflight = null;
}

export function noteStrikeBand(band: StrikeRiskBand): void {
	frameMark = { at: Date.now(), band };
	const kept = keptVerdict?.body;
	const keptBand =
		kept !== null && typeof kept === "object" ? (kept as { band?: unknown }).band : undefined;
	if (keptVerdict !== null && keptBand !== band) dropVerdict(Date.now());
}

export function __testResetStrikeVerdict(): void {
	inflight?.controller.abort();
	inflight = null;
	keptVerdict = null;
	dropAt = 0;
	frameMark = null;
}

const EVENT_RING_MAX = 300;
const BURST_RING_MAX = 300;
const BACKOFF_BASE_MS = 1_000;
const BACKOFF_MAX_MS = 15_000;

export const strikeFeedTiming = { backoffBaseMs: BACKOFF_BASE_MS };
export { BACKOFF_BASE_MS };

export type StrikeObserver =
	| "process"
	| "network"
	| "file"
	| "supply-chain"
	| "ssg-tap";

export const STRIKE_OBSERVERS: readonly StrikeObserver[] = Object.freeze([
	"process",
	"network",
	"file",
	"supply-chain",
	"ssg-tap",
]);

export const STRIKE_OBSERVER_LABELS: Readonly<Record<StrikeObserver, string>> =
	Object.freeze({
		process: "Process",
		network: "Network",
		file: "File",
		"supply-chain": "Supply chain",
		"ssg-tap": "SSG tap",
	});

export type StrikeCheckStatus = "clear" | "flagged" | "unavailable";
export type StrikeRiskBand = "safe" | "suspicious" | "compromised";

export interface StrikeCheck {
	key: string;
	label: string;
	status: StrikeCheckStatus;
}

export type StrikeEventKind =
	| "hello"
	| "scan"
	| "check"
	| "verdict"
	| "feed"
	| "tap";

export interface StrikeWireEvent {
	ts_ms: number;
	seq: number;
	kind: StrikeEventKind;
	observer?: StrikeObserver;
	phase?: "start" | "end";
	count?: number;
	key?: string;
	label?: string;
	status?: StrikeCheckStatus;
	band?: StrikeRiskBand;
	checks?: StrikeCheck[];
	feed_status?: "ok" | "stale" | "offline";
	lookups?: number;
	tool?: string;
	session?: string;
}

export type UseStrikeFeedStatus = "loading" | "ok" | "unavailable";

export interface UseStrikeFeedResult {
	status: UseStrikeFeedStatus;
	band: StrikeRiskBand | null;
	checks: readonly StrikeCheck[];
	events: readonly StrikeWireEvent[];
	bursts: readonly EvalBurst[];
	trees: readonly LivingTreeSpec[];
}

const STRIKE_TREES: readonly LivingTreeSpec[] = Object.freeze([
	Object.freeze({ projectId: "strike", label: "STRIKE", files: [] }),
]);

const EMPTY_COUNTERS: EvalBurstCounters = Object.freeze({
	allow: 0,
	block: 0,
	ask: 0,
	log: 0,
	force: 0,
	shadow: 0,
	total: 0,
});

export function checkDecision(status: StrikeCheckStatus): Decision {
	switch (status) {
		case "flagged":
			return "block";
		case "unavailable":
			return "shadow";
		case "clear":
			return "log";
	}
}

export function bandDecision(band: StrikeRiskBand): Decision {
	switch (band) {
		case "compromised":
			return "block";
		case "suspicious":
			return "ask";
		case "safe":
			return "allow";
	}
}

function observerLabel(o: StrikeObserver | undefined): string {
	if (!o) return "STRIKE";
	return STRIKE_OBSERVER_LABELS[o];
}

function makeBurst(opts: {
	ts_ms: number;
	tool: string;
	decision: Decision;
	rule_id: string | null;
	auditId: string;
	preview: string;
}): EvalBurst {
	return {
		ts_ms: opts.ts_ms,
		decision: opts.decision,
		rule_id: opts.rule_id,
		tool: opts.tool,
		duration_ns: 0,
		client: "STRIKE",
		counters: EMPTY_COUNTERS,
		input_preview: opts.preview.slice(0, GRAPH_INPUT_PREVIEW_MAX),
		audit_id: opts.auditId,
	};
}

function bandBurst(
	ev: StrikeWireEvent,
	band: StrikeRiskBand,
	auditId: string,
): EvalBurst {
	return makeBurst({
		ts_ms: ev.ts_ms,
		tool: "Checks",
		decision: bandDecision(band),
		rule_id: null,
		auditId,
		preview: `verdict: ${band}`,
	});
}

function helloBursts(ev: StrikeWireEvent): EvalBurst[] {
	const out: EvalBurst[] = [];
	for (const c of ev.checks ?? []) {
		out.push(
			makeBurst({
				ts_ms: ev.ts_ms,
				tool: "Checks",
				decision: checkDecision(c.status),
				rule_id: c.label,
				auditId: `strike:${String(ev.seq)}:check:${c.key}`,
				preview: c.label,
			}),
		);
	}
	if (ev.band) {
		out.push(bandBurst(ev, ev.band, `strike:${String(ev.seq)}:verdict`));
	}
	return out;
}

function scanBursts(ev: StrikeWireEvent): EvalBurst[] {
	const label = observerLabel(ev.observer);
	return [
		makeBurst({
			ts_ms: ev.ts_ms,
			tool: label,
			decision: "log",
			rule_id: null,
			auditId: `strike:${String(ev.seq)}`,
			preview:
				ev.phase === "end"
					? `${label} scan complete${typeof ev.count === "number" ? ` (${String(ev.count)})` : ""}`
					: `${label} scanning…`,
		}),
	];
}

function checkBursts(ev: StrikeWireEvent): EvalBurst[] {
	if (!(ev.key && ev.label && ev.status)) return [];
	return [
		makeBurst({
			ts_ms: ev.ts_ms,
			tool: "Checks",
			decision: checkDecision(ev.status),
			rule_id: ev.label,
			auditId: `strike:${String(ev.seq)}`,
			preview: ev.label,
		}),
	];
}

function verdictBursts(ev: StrikeWireEvent): EvalBurst[] {
	if (!ev.band) return [];
	return [bandBurst(ev, ev.band, `strike:${String(ev.seq)}`)];
}

function feedBursts(ev: StrikeWireEvent): EvalBurst[] {
	return [
		makeBurst({
			ts_ms: ev.ts_ms,
			tool: "Threat feed",
			decision: "log",
			rule_id: null,
			auditId: `strike:${String(ev.seq)}`,
			preview: `feed ${ev.feed_status ?? "ok"}${typeof ev.lookups === "number" ? ` · ${String(ev.lookups)} lookups` : ""}`,
		}),
	];
}

function tapBursts(ev: StrikeWireEvent): EvalBurst[] {
	return [
		makeBurst({
			ts_ms: ev.ts_ms,
			tool: observerLabel("ssg-tap"),
			decision: "log",
			rule_id: null,
			auditId: `strike:${String(ev.seq)}`,
			preview: ev.tool ? `tool: ${ev.tool}` : "tap",
		}),
	];
}

export function eventToBursts(ev: StrikeWireEvent): EvalBurst[] {
	switch (ev.kind) {
		case "hello":
			return helloBursts(ev);
		case "scan":
			return scanBursts(ev);
		case "check":
			return checkBursts(ev);
		case "verdict":
			return verdictBursts(ev);
		case "feed":
			return feedBursts(ev);
		case "tap":
			return tapBursts(ev);
	}
	return [];
}

function pushCapped<T>(prev: readonly T[], next: T, max: number): T[] {
	const out = prev.length >= max ? prev.slice(prev.length - max + 1) : prev.slice();
	out.push(next);
	return out;
}

function concatCapped<T>(prev: readonly T[], additions: readonly T[], max: number): T[] {
	if (additions.length === 0) return prev as T[];
	const merged = prev.concat(additions);
	return merged.length > max ? merged.slice(merged.length - max) : merged;
}

interface StrikeSinks {
	checksMapRef: MutableRefObject<Map<string, StrikeCheck>>;
	setStatus: Dispatch<SetStateAction<UseStrikeFeedStatus>>;
	setBand: Dispatch<SetStateAction<StrikeRiskBand | null>>;
	setChecks: Dispatch<SetStateAction<StrikeCheck[]>>;
	setEvents: Dispatch<SetStateAction<StrikeWireEvent[]>>;
	setBursts: Dispatch<SetStateAction<EvalBurst[]>>;
}

function resetStrikeState(sinks: StrikeSinks): void {
	sinks.checksMapRef.current = new Map();
	sinks.setStatus("loading");
	sinks.setBand(null);
	sinks.setChecks([]);
	sinks.setEvents([]);
	sinks.setBursts([]);
}

function applyHello(sinks: StrikeSinks, ev: StrikeWireEvent): void {
	const map = new Map<string, StrikeCheck>();
	for (const c of ev.checks ?? []) map.set(c.key, c);
	sinks.checksMapRef.current = map;
	sinks.setChecks(Array.from(map.values()));
	if (ev.band) sinks.setBand(ev.band);
}

function applyChecksAndBand(sinks: StrikeSinks, ev: StrikeWireEvent): void {
	if (ev.kind === "hello") {
		applyHello(sinks, ev);
	} else if (ev.kind === "check" && ev.key && ev.label && ev.status) {
		const map = sinks.checksMapRef.current;
		map.set(ev.key, { key: ev.key, label: ev.label, status: ev.status });
		sinks.setChecks(Array.from(map.values()));
	} else if (ev.kind === "verdict" && ev.band) {
		sinks.setBand(ev.band);
	}
}

interface StrikeConn {
	sinks: StrikeSinks;
	cancelled: boolean;
	es: EventSource | null;
	reconnectTimer: (() => void) | null;
	probeController: AbortController | null;
	backoffMs: number;
	resume: ReturnType<typeof createSseResume>;
}

function applyStrikeEvent(conn: StrikeConn, ev: StrikeWireEvent): void {
	if (conn.cancelled) return;
	const { sinks } = conn;

	sinks.setEvents((prev) => pushCapped(prev, ev, EVENT_RING_MAX));

	if ((ev.kind === "hello" || ev.kind === "verdict") && ev.band) {
		noteStrikeBand(ev.band);
	}

	applyChecksAndBand(sinks, ev);

	const newBursts = eventToBursts(ev);
	if (newBursts.length > 0) {
		sinks.setBursts((prev) => concatCapped(prev, newBursts, BURST_RING_MAX));
	}

	conn.backoffMs = strikeFeedTiming.backoffBaseMs;
	sinks.setStatus("ok");
}

function scheduleStrikeReconnect(conn: StrikeConn): void {
	if (conn.cancelled) return;
	const delay = conn.backoffMs;
	conn.backoffMs = Math.min(conn.backoffMs * 2, BACKOFF_MAX_MS);
	conn.reconnectTimer = after(delay, () => {
		conn.reconnectTimer = null;
		void connectStrike(conn);
	});
}

async function probeStrikeVerdict(
	conn: StrikeConn,
): Promise<"ok" | "unavailable"> {
	const controller = new AbortController();
	conn.probeController = controller;
	try {
		const res = await fetchStrikeVerdict(controller.signal);
		return res.ok ? "ok" : "unavailable";
	} catch {
		return "unavailable";
	}
}

function handleStrikeFrame(conn: StrikeConn, evt: Event): void {
	conn.resume.note(evt);
	const msgEvent = evt as MessageEvent<string>;
	let parsed: StrikeWireEvent;
	try {
		parsed = JSON.parse(msgEvent.data) as StrikeWireEvent;
	} catch {
		return;
	}
	applyStrikeEvent(conn, parsed);
}

async function connectStrike(conn: StrikeConn): Promise<void> {
	if (conn.cancelled) return;
	const probeResult = await probeStrikeVerdict(conn);
	if (conn.cancelled) return;
	if (probeResult !== "ok") {
		conn.sinks.setStatus(probeResult);
		scheduleStrikeReconnect(conn);
		return;
	}

	const source = new EventSource(conn.resume.url());
	conn.es = source;
	source.addEventListener("resync", () => {
		conn.resume.reset();
		source.close();
		if (conn.es === source) conn.es = null;
		void connectStrike(conn);
	});
	source.addEventListener("strike", (evt: Event) =>
		handleStrikeFrame(conn, evt),
	);
	source.onerror = () => {
		if (conn.cancelled) return;
		source.close();
		if (conn.es === source) conn.es = null;
		conn.sinks.setStatus("unavailable");
		scheduleStrikeReconnect(conn);
	};
}

function closeStrikeConn(conn: StrikeConn): void {
	conn.cancelled = true;
	if (conn.es) {
		conn.es.close();
		conn.es = null;
	}
	if (conn.reconnectTimer !== null) {
		conn.reconnectTimer();
		conn.reconnectTimer = null;
	}
	if (conn.probeController) {
		conn.probeController.abort();
		conn.probeController = null;
	}
}

function openStrikeConn(sinks: StrikeSinks): () => void {
	const conn: StrikeConn = {
		sinks,
		cancelled: false,
		es: null,
		reconnectTimer: null,
		probeController: null,
		backoffMs: strikeFeedTiming.backoffBaseMs,
		resume: createSseResume(EVENTS_URL),
	};
	void connectStrike(conn);
	return () => closeStrikeConn(conn);
}

export function useStrikeFeed(enabled: boolean): UseStrikeFeedResult {
	const [status, setStatus] = useState<UseStrikeFeedStatus>("loading");
	const [band, setBand] = useState<StrikeRiskBand | null>(null);
	const [checks, setChecks] = useState<StrikeCheck[]>([]);
	const [events, setEvents] = useState<StrikeWireEvent[]>([]);
	const [bursts, setBursts] = useState<EvalBurst[]>([]);

	const checksMapRef = useRef<Map<string, StrikeCheck>>(new Map());

	useEffect(() => {
		const sinks: StrikeSinks = {
			checksMapRef,
			setStatus,
			setBand,
			setChecks,
			setEvents,
			setBursts,
		};
		if (!enabled) {
			resetStrikeState(sinks);
			return;
		}
		return openStrikeConn(sinks);
	}, [enabled]);

	return { status, band, checks, events, bursts, trees: STRIKE_TREES };
}
