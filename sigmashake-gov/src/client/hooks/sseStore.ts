import type { EvalBurst, EvalBurstComplete } from "../core/eval-burst";
import type { SessionLifecyclePayload } from "../core/session-lifecycle";
import {
	ORIGIN_MAIN_PUSHED_EVENT,
	parsePushRunEvent,
	type PushRunEvent,
} from "../components/ae86PushRunModel";
import {
	parseReleaseEvent,
	RELEASE_PUBLISHED_EVENT,
	type ReleaseEvent,
} from "../components/starshipLaunchModel";
import {
	FAST_WINDOW_MS,
	QUIET_RECONNECT_MS,
	reconnectDelayMs,
} from "../lib/reconnectPolicy";
import { createFlushThrottle } from "../lib/liveThrottle";
import { after } from "../lib/timers";
import { PERF_CAPTURE_EVENT } from "../lib/perfMonitor";
import { purgeSessionData } from "../lib/session-data";
import { clearSharedGets } from "../lib/shared-get";

export interface DesktopUpdateReadyState {
	readonly hash: string;
	readonly version: string;
	readonly tsMs: number;
}

export interface SpaUpdatedState {
	readonly version: string;
	readonly digest: string;
	readonly tsMs: number;
}

export interface SseStoreSnapshot {
	readonly counters: Readonly<Record<string, number>>;
	readonly latestBurst: EvalBurst | null;
	readonly burstRing: ReadonlyArray<EvalBurst>;
	readonly burstSeq: number;
	readonly lifecycleRing: ReadonlyArray<SessionLifecyclePayload>;
	readonly connectionSeq: number;
	readonly connected: boolean;
	readonly reconnectAttempts: number;
	readonly lastErrorAt: number | null;
	readonly reconnectDelayMs: number;
	readonly outageStartAt: number | null;
	readonly reexecLineage: boolean;
	readonly desktopUpdate: DesktopUpdateReadyState | null;
	readonly spaUpdated: SpaUpdatedState | null;
}

const BURST_RING_SIZE = 2000;
const LIFECYCLE_RING_SIZE = 200;
export const FALLBACK_POLL_MS = 3_000;

export const SSE_HEARTBEAT_EVENT = "heartbeat";
export const SSE_HEARTBEAT_MS = 1_500;
export const SSE_SILENCE_MS = 2 * SSE_HEARTBEAT_MS;

export const POLL_LAG_MS = 500;

export const MAX_LAG_SUPPRESSED_POLLS = 3;

export const RING_ONLY_EVENTS: ReadonlySet<string> = new Set(["eval-burst"]);
const RECONNECT_BASE_MS = 1_000;

let state: SseStoreSnapshot = Object.freeze({
	counters: Object.freeze({}),
	latestBurst: null,
	burstRing: Object.freeze([]),
	burstSeq: 0,
	lifecycleRing: Object.freeze([]),
	connectionSeq: 0,
	connected: false,
	reconnectAttempts: 0,
	lastErrorAt: null,
	reconnectDelayMs: RECONNECT_BASE_MS,
	outageStartAt: null,
	reexecLineage: false,
	desktopUpdate: null,
	spaUpdated: null,
});

const listeners = new Set<() => void>();

let pendingCounterBumps: Record<string, number> = {};
let pendingBursts: EvalBurst[] = [];
let pendingBootRows = 0;
let pendingCompletions: EvalBurstComplete[] = [];
let pendingLifecycleEvents: SessionLifecyclePayload[] = [];
let pendingConnectionChange = false;
let pendingConnected = false;
let pendingReconnectAttempts: number | null = null;
let pendingLastErrorAt: number | null = null;
let pendingReconnectDelayMs: number | null = null;
let pendingOutageStartAt: number | null | undefined = undefined;
let pendingDesktopUpdate: DesktopUpdateReadyState | null = null;
let pendingSpaUpdated: SpaUpdatedState | null = null;

export function readDebugFlag(): boolean {
	try {
		return (
			typeof localStorage !== "undefined" &&
			localStorage.getItem("DEBUG_SSE") === "1"
		);
	} catch {
		return false;
	}
}

const DEBUG = readDebugFlag();

function dbg(msg: string, extra?: Record<string, unknown>): void {
	if (!DEBUG) return;
	if (extra) console.debug(`[ssg-sse] ${msg}`, extra);
	else console.debug(`[ssg-sse] ${msg}`);
}

const flushThrottle = createFlushThrottle({ run: () => flush() });

function scheduleFlush(): void {
	flushThrottle.request(hasUrgentPending());
}

function hasUrgentPending(): boolean {
	return (
		pendingConnectionChange ||
		hasPendingStatus() ||
		pendingDesktopUpdate !== null ||
		pendingSpaUpdated !== null ||
		(pendingCounterBumps["auth-changed"] ?? 0) > 0 ||
		(pendingCounterBumps["auth-error"] ?? 0) > 0
	);
}

function hasPendingQueues(): boolean {
	return (
		Object.keys(pendingCounterBumps).length > 0 ||
		pendingBursts.length > 0 ||
		pendingCompletions.length > 0 ||
		pendingLifecycleEvents.length > 0
	);
}

function hasDataChange(): boolean {
	return (
		Object.keys(pendingCounterBumps).length > 0 ||
		pendingBursts.length > pendingBootRows ||
		pendingCompletions.length > 0 ||
		pendingLifecycleEvents.length > 0
	);
}

function hasPendingStatus(): boolean {
	return (
		pendingReconnectAttempts !== null ||
		pendingLastErrorAt !== null ||
		pendingReconnectDelayMs !== null ||
		pendingOutageStartAt !== undefined
	);
}

function hasPendingFlush(): boolean {
	return (
		hasPendingQueues() ||
		pendingConnectionChange ||
		hasPendingStatus() ||
		pendingDesktopUpdate !== null ||
		pendingSpaUpdated !== null
	);
}

function takeCounters(): Readonly<Record<string, number>> {
	const counterKeys = Object.keys(pendingCounterBumps);
	if (counterKeys.length === 0) return state.counters;
	const merged: Record<string, number> = { ...state.counters };
	for (const key of counterKeys) {
		merged[key] = (merged[key] ?? 0) + (pendingCounterBumps[key] ?? 0);
	}
	pendingCounterBumps = {};
	return Object.freeze(merged);
}

function appendCapped<T>(
	ring: ReadonlyArray<T>,
	added: ReadonlyArray<T>,
	max: number,
): ReadonlyArray<T> {
	const combined = [...ring, ...added];
	return Object.freeze(
		ring.length + added.length > max ? combined.slice(-max) : combined,
	);
}

interface BurstView {
	ring: ReadonlyArray<EvalBurst>;
	latest: EvalBurst | null;
	seq: number;
}

function mergeCompletion(
	burst: EvalBurst,
	completion: EvalBurstComplete,
): EvalBurst {
	const prevOut = burst.output_tokens ?? 0;
	const prevComplete = burst.complete_ts_ms ?? 0;
	const out = Math.max(prevOut, completion.output_tokens);
	const ct = Math.max(prevComplete, completion.ts_ms);
	const durMs = Math.max(
		burst.complete_duration_ms ?? 0,
		completion.duration_ms ?? 0,
	);
	return {
		...burst,
		output_tokens: out,
		complete_ts_ms: ct,
		...(durMs > 0 ? { complete_duration_ms: durMs } : {}),
	};
}

function takeCompletions(view: BurstView): BurstView {
	if (pendingCompletions.length === 0) return view;
	const byToolUseId = new Map<string, EvalBurstComplete>();
	for (const c of pendingCompletions) byToolUseId.set(c.tool_use_id, c);
	let mutated = false;
	const updated = view.ring.map((burst) => {
		const completion = burst.tool_use_id
			? byToolUseId.get(burst.tool_use_id)
			: undefined;
		if (!completion) return burst;
		mutated = true;
		return mergeCompletion(burst, completion);
	});
	pendingCompletions = [];
	if (!mutated) return view;
	return {
		ring: Object.freeze(updated),
		latest: view.latest,
		seq: state.burstSeq + 1,
	};
}

function takeBursts(): BurstView {
	let view: BurstView = {
		ring: state.burstRing,
		latest: state.latestBurst,
		seq: state.burstSeq,
	};
	if (pendingBursts.length > 0) {
		const bursts = pendingBursts;
		view = {
			ring: appendCapped(state.burstRing, bursts, BURST_RING_SIZE),
			latest: bursts[bursts.length - 1] ?? view.latest,
			seq: state.burstSeq + bursts.length,
		};
		pendingBursts = [];
		pendingBootRows = 0;
	}
	return takeCompletions(view);
}

function takeLifecycleRing(): ReadonlyArray<SessionLifecyclePayload> {
	if (pendingLifecycleEvents.length === 0) return state.lifecycleRing;
	const ring = appendCapped(
		state.lifecycleRing,
		pendingLifecycleEvents,
		LIFECYCLE_RING_SIZE,
	);
	pendingLifecycleEvents = [];
	return ring;
}

function takeConnection(): { connected: boolean; seq: number } {
	if (!pendingConnectionChange) {
		return { connected: state.connected, seq: state.connectionSeq };
	}
	pendingConnectionChange = false;
	return { connected: pendingConnected, seq: state.connectionSeq + 1 };
}

interface StatusView {
	reconnectAttempts: number;
	lastErrorAt: number | null;
	reconnectDelayMs: number;
	outageStartAt: number | null;
}

function takeStatus(): StatusView {
	const status: StatusView = {
		reconnectAttempts: state.reconnectAttempts,
		lastErrorAt: state.lastErrorAt,
		reconnectDelayMs: state.reconnectDelayMs,
		outageStartAt: state.outageStartAt,
	};
	if (pendingOutageStartAt !== undefined) {
		status.outageStartAt = pendingOutageStartAt;
		pendingOutageStartAt = undefined;
	}
	if (pendingReconnectAttempts !== null) {
		status.reconnectAttempts = pendingReconnectAttempts;
		pendingReconnectAttempts = null;
	}
	if (pendingLastErrorAt !== null) {
		status.lastErrorAt = pendingLastErrorAt;
		pendingLastErrorAt = null;
	}
	if (pendingReconnectDelayMs !== null) {
		status.reconnectDelayMs = pendingReconnectDelayMs;
		pendingReconnectDelayMs = null;
	}
	return status;
}

function takeDesktopUpdate(): DesktopUpdateReadyState | null {
	const next = pendingDesktopUpdate;
	if (next === null) return state.desktopUpdate;
	pendingDesktopUpdate = null;
	return next;
}

function takeSpaUpdated(): SpaUpdatedState | null {
	const next = pendingSpaUpdated;
	if (next === null) return state.spaUpdated;
	pendingSpaUpdated = null;
	return next;
}

function dropStaleSharedGets(): void {
	if (hasDataChange() || (pendingConnectionChange && state.connectionSeq > 0)) {
		clearSharedGets();
	}
}

function purgeSessionOnAuthEvent(): void {
	if ((pendingCounterBumps["auth-changed"] ?? 0) > 0 || (pendingCounterBumps["auth-error"] ?? 0) > 0) {
		purgeSessionData("sse-auth");
	}
}

function flush(): void {
	if (!hasPendingFlush()) return;

	dropStaleSharedGets();
	purgeSessionOnAuthEvent();
	const counters = takeCounters();
	const bursts = takeBursts();
	const lifecycleRing = takeLifecycleRing();
	const connection = takeConnection();
	const status = takeStatus();
	const desktopUpdate = takeDesktopUpdate();
	const spaUpdated = takeSpaUpdated();

	state = Object.freeze({
		counters,
		latestBurst: bursts.latest,
		burstRing: bursts.ring,
		burstSeq: bursts.seq,
		lifecycleRing,
		connectionSeq: connection.seq,
		connected: connection.connected,
		reconnectAttempts: status.reconnectAttempts,
		lastErrorAt: status.lastErrorAt,
		reconnectDelayMs: status.reconnectDelayMs,
		outageStartAt: status.outageStartAt,
		reexecLineage: state.reexecLineage,
		desktopUpdate,
		spaUpdated,
	});

	for (const fn of listeners) fn();
}

let sharedEs: EventSource | null = null;
let consumerCount = 0;
const registeredEvents = new Set<string>();
const nativeListeners = new Map<string, EventListener>();
let reconnectTimer: (() => void) | null = null;
let pollTimer: (() => void) | null = null;
let streamOpen = false;
let lastBumpAt = 0;
let lastEventAt = 0;
let lastSeq = 0;
let gapPending = false;
let pollDueAt = 0;
let lastLagAt = 0;
let lagStreak = 0;

const originMainPushedListeners = new Set<(event: PushRunEvent) => void>();

export function sseStoreOnOriginMainPushed(
	fn: (event: PushRunEvent) => void,
): () => void {
	originMainPushedListeners.add(fn);
	return () => {
		originMainPushedListeners.delete(fn);
	};
}

function handleOriginMainPushed(ev: MessageEvent): void {
	const parsed = parsePushRunEvent(ev.data);
	if (parsed === null) return;
	for (const fn of [...originMainPushedListeners]) {
		try {
			fn(parsed);
		} catch {
		}
	}
}

const releasePublishedListeners = new Set<(event: ReleaseEvent) => void>();

export function sseStoreOnReleasePublished(
	fn: (event: ReleaseEvent) => void,
): () => void {
	releasePublishedListeners.add(fn);
	return () => {
		releasePublishedListeners.delete(fn);
	};
}

function handleReleasePublished(ev: MessageEvent): void {
	const parsed = parseReleaseEvent(ev.data);
	if (parsed === null) return;
	for (const fn of [...releasePublishedListeners]) {
		try {
			fn(parsed);
		} catch {
		}
	}
}

const perfCaptureListeners = new Set<(data: unknown) => void>();

export function sseStoreOnPerfCapture(fn: (data: unknown) => void): () => void {
	perfCaptureListeners.add(fn);
	return () => {
		perfCaptureListeners.delete(fn);
	};
}

function handlePerfCapture(ev: MessageEvent): void {
	let parsed: unknown;
	try {
		parsed = JSON.parse(ev.data);
	} catch {
		return;
	}
	for (const fn of [...perfCaptureListeners]) {
		try {
			fn(parsed);
		} catch {
		}
	}
}

function isNonEmptyString(value: unknown): value is string {
	return typeof value === "string" && value.length > 0;
}

function isFiniteNumber(value: unknown): value is number {
	return typeof value === "number" && Number.isFinite(value);
}

function applyPayload<T>(
	ev: MessageEvent,
	apply: (parsed: T | null) => void,
): void {
	try {
		apply(JSON.parse(ev.data) as T | null);
	} catch {
	}
}

function bumpCounter(name: string): void {
	pendingCounterBumps[name] = (pendingCounterBumps[name] ?? 0) + 1;
}

function handleRingOnlyEvent(ev: MessageEvent): void {
	applyPayload<{ bursts?: EvalBurst[] }>(ev, (parsed) => {
		if (Array.isArray(parsed?.bursts)) {
			pendingBursts.push(...parsed.bursts);
			scheduleFlush();
		}
	});
}

function readCompletion(
	parsed: Partial<EvalBurstComplete> | null,
): EvalBurstComplete | null {
	if (
		!parsed ||
		!isNonEmptyString(parsed.tool_use_id) ||
		!isFiniteNumber(parsed.output_tokens) ||
		!isFiniteNumber(parsed.ts_ms)
	) {
		return null;
	}
	return {
		ts_ms: parsed.ts_ms,
		tool_use_id: parsed.tool_use_id,
		output_tokens: Math.max(0, parsed.output_tokens),
		...(isFiniteNumber(parsed.duration_ms)
			? { duration_ms: parsed.duration_ms }
			: {}),
	};
}

function handleBurstComplete(ev: MessageEvent): void {
	applyPayload<Partial<EvalBurstComplete>>(ev, (parsed) => {
		const completion = readCompletion(parsed);
		if (completion === null) return;
		pendingCompletions.push(completion);
		scheduleFlush();
	});
}

function handleDesktopUpdateReady(ev: MessageEvent): void {
	applyPayload<{ hash?: unknown; version?: unknown; ts_ms?: unknown }>(
		ev,
		(parsed) => {
			if (
				!parsed ||
				!isNonEmptyString(parsed.hash) ||
				!isNonEmptyString(parsed.version)
			) {
				return;
			}
			const ts =
				isFiniteNumber(parsed.ts_ms) && parsed.ts_ms > 0
					? parsed.ts_ms
					: Date.now();
			pendingDesktopUpdate = {
				hash: parsed.hash,
				version: parsed.version,
				tsMs: ts,
			};
			scheduleFlush();
		},
	);
}

function handleSpaUpdated(ev: MessageEvent): void {
	applyPayload<{ version?: unknown; digest?: unknown }>(ev, (parsed) => {
		if (
			!parsed ||
			!isNonEmptyString(parsed.version) ||
			!isNonEmptyString(parsed.digest)
		) {
			return;
		}
		pendingSpaUpdated = {
			version: parsed.version,
			digest: parsed.digest,
			tsMs: Date.now(),
		};
		bumpCounter("spa-updated");
		scheduleFlush();
	});
}

function handleSessionLifecycle(ev: MessageEvent): void {
	applyPayload<{ events?: SessionLifecyclePayload[] }>(ev, (parsed) => {
		if (Array.isArray(parsed?.events) && parsed.events.length > 0) {
			pendingLifecycleEvents.push(...parsed.events);
			scheduleFlush();
		}
	});
}

const PAYLOAD_EVENT_HANDLERS: ReadonlyMap<
	string,
	(ev: MessageEvent) => void
> = new Map([
	["eval-burst-complete", handleBurstComplete],
	["desktop-update-ready", handleDesktopUpdateReady],
	["spa-updated", handleSpaUpdated],
	["session-lifecycle", handleSessionLifecycle],
]);

function handleNamedEvent(name: string, ev: MessageEvent): void {
	const handler = RING_ONLY_EVENTS.has(name)
		? handleRingOnlyEvent
		: PAYLOAD_EVENT_HANDLERS.get(name);
	if (handler) {
		handler(ev);
		return;
	}
	bumpCounter(name);
	scheduleFlush();
}

let lastEventId = "";

function noteEventId(ev: Event, isResync = false): void {
	lastEventAt = Date.now();
	const id = (ev as MessageEvent).lastEventId;
	if (typeof id !== "string" || id === "") return;
	lastEventId = id;
	const seq = Number(id);
	if (!Number.isSafeInteger(seq)) return;
	if (!isResync && lastSeq > 0 && seq > lastSeq + 1) gapPending = true;
	if (isResync || seq > lastSeq) lastSeq = seq;
}

function noteHeartbeat(): void {
	lastEventAt = Date.now();
}

function eventsUrl(): string {
	if (lastEventId === "") return "/api/events";
	return `/api/events?last_event_id=${encodeURIComponent(lastEventId)}`;
}

function attachListener(name: string): void {
	if (!sharedEs || nativeListeners.has(name)) return;
	const handler: EventListener = (ev) => {
		noteEventId(ev);
		if (name === ORIGIN_MAIN_PUSHED_EVENT) {
			handleOriginMainPushed(ev as MessageEvent);
		} else if (name === RELEASE_PUBLISHED_EVENT) {
			handleReleasePublished(ev as MessageEvent);
		} else if (name === PERF_CAPTURE_EVENT) {
			handlePerfCapture(ev as MessageEvent);
		} else {
			handleNamedEvent(name, ev as MessageEvent);
		}
	};
	sharedEs.addEventListener(name, handler);
	nativeListeners.set(name, handler);
}

let reconnectAttempts = 0;
let slowAttempts = 0;
let dropStartAt = 0;
let lastConnectAt = 0;

const FIRST_OPEN_GRACE_MS = 2_000;

function handleResync(ev: Event): void {
	noteEventId(ev, true);
	dbg("resync → refetching all views");
	lastBumpAt = Date.now();
	bumpAllCounters();
	hydrateBurstRing("gap-fill");
}

function handleStreamOpen(): void {
	streamOpen = true;
	lastBumpAt = lastEventAt = Date.now();
	const isReconnect = state.lastErrorAt !== null;
	reconnectAttempts = 0;
	slowAttempts = 0;
	dropStartAt = 0;
	pendingOutageStartAt = null;
	pendingReconnectAttempts = 0;
	pendingReconnectDelayMs = RECONNECT_BASE_MS;
	pendingConnectionChange = true;
	pendingConnected = true;
	scheduleFlush();
	if (isReconnect) {
		bumpAllCounters();
		hydrateBurstRing("reconnect");
	}
	dbg("connected");
}

function logReconnect(firstOpenRace: boolean, reconnectDelay: number): void {
	if (firstOpenRace) {
		dbg(
			`first-open interrupted (page-load race) — reconnect in ${reconnectDelay}ms`,
		);
		return;
	}
	console.warn(
		`[ssg-sse] EventSource error — reconnect in ${reconnectDelay}ms (attempt ${reconnectAttempts + 1})`,
	);
}

function armReconnect(reconnectDelay: number): void {
	reconnectTimer = after(reconnectDelay, () => {
		reconnectTimer = null;
		if (consumerCount > 0) connect();
	});
	reconnectAttempts++;
	pendingReconnectAttempts = reconnectAttempts;
	pendingReconnectDelayMs = reconnectDelay;
	scheduleFlush();
}

function handleStreamError(es: EventSource): void {
	streamOpen = false;
	purgeSessionData("sse-error");
	es.close();
	sharedEs = null;
	nativeListeners.clear();
	pendingConnectionChange = true;
	pendingConnected = false;
	pendingLastErrorAt = Date.now();
	scheduleFlush();
	const firstOpenRace =
		reconnectAttempts === 0 &&
		Date.now() - lastConnectAt < FIRST_OPEN_GRACE_MS;
	const now = Date.now();
	if (dropStartAt === 0) {
		dropStartAt = now;
		pendingOutageStartAt = now;
	}
	const sinceDropMs = now - dropStartAt;
	const reconnectDelay = reconnectDelayMs({
		sinceDropMs,
		fastAttempt: reconnectAttempts,
		slowAttempt: slowAttempts,
		slowBaseMs: RECONNECT_BASE_MS,
	});
	if (sinceDropMs >= FAST_WINDOW_MS) slowAttempts++;
	logReconnect(firstOpenRace, reconnectDelay);
	if (consumerCount > 0) armReconnect(reconnectDelay);
}

function connect(): void {
	if (sharedEs) return;

	const url = eventsUrl();
	dbg("opening EventSource", { url });
	lastConnectAt = Date.now();
	const es = new EventSource(url);
	sharedEs = es;
	nativeListeners.clear();
	for (const name of registeredEvents) attachListener(name);
	es.addEventListener(SSE_HEARTBEAT_EVENT, noteHeartbeat);
	es.addEventListener("resync", handleResync);
	es.onopen = handleStreamOpen;
	es.onerror = () => handleStreamError(es);
}

function disconnect(): void {
	streamOpen = false;
	if (reconnectTimer) {
		reconnectTimer();
		reconnectTimer = null;
	}
	sharedEs?.close();
	sharedEs = null;
	nativeListeners.clear();
	reconnectAttempts = 0;
	slowAttempts = 0;
	dropStartAt = 0;
	pendingOutageStartAt = null;
	pendingReconnectAttempts = 0;
	pendingReconnectDelayMs = RECONNECT_BASE_MS;
	pendingConnectionChange = true;
	pendingConnected = false;
	scheduleFlush();
}

function onVisibilityChange(visible: boolean): void {
	if (!visible) return;
	if (consumerCount === 0) return;
	if (sharedEs) {
		const now = Date.now();
		if (streamOpen && now - Math.max(lastBumpAt, lastEventAt) >= FALLBACK_POLL_MS) {
			lastBumpAt = now;
			bumpAllCounters();
			hydrateBurstRing("gap-fill");
		}
		return;
	}
	if (reconnectTimer) {
		reconnectTimer();
		reconnectTimer = null;
	}
	dbg("visibilitychange → reconnecting");
	connect();
}
if (typeof document !== "undefined") {
	document.addEventListener("visibilitychange", () => {
		if (document.visibilityState === "visible") flushThrottle.release();
		onVisibilityChange(document.visibilityState === "visible");
	});
}

function fallbackPoll(): void {
	pollTimer = null;
	if (consumerCount === 0) return;
	const now = Date.now();
	const late = pollDueAt > 0 && now - pollDueAt > POLL_LAG_MS;
	pollDueAt = 0;
	if (streamOpen && late && lagStreak < MAX_LAG_SUPPRESSED_POLLS) {
		lagStreak += 1;
		lastLagAt = now;
		armPoll();
		return;
	}
	lagStreak = 0;
	const gap = gapPending;
	gapPending = false;
	if (!(streamOpen && !gap && now - silenceStartAt() < SSE_SILENCE_MS)) {
		lastBumpAt = now;
		bumpAllCounters();
	}
	armPoll();
}

function silenceStartAt(): number {
	return Math.max(lastEventAt, lastLagAt);
}

function armPoll(): void {
	let delay = FALLBACK_POLL_MS;
	if (streamOpen) {
		const rest = silenceStartAt() + SSE_SILENCE_MS - Date.now();
		if (rest > 0) delay = Math.min(delay, rest);
	}
	pollDueAt = Date.now() + delay;
	pollTimer = after(delay, fallbackPoll);
}

function bumpAllCounters(): void {
	for (const name of registeredEvents) {
		if (
			RING_ONLY_EVENTS.has(name) ||
			name === ORIGIN_MAIN_PUSHED_EVENT ||
			name === RELEASE_PUBLISHED_EVENT ||
			name === PERF_CAPTURE_EVENT
		) {
			continue;
		}
		pendingCounterBumps[name] = (pendingCounterBumps[name] ?? 0) + 1;
	}
	scheduleFlush();
}

export function sseStoreSubscribe(fn: () => void): () => void {
	listeners.add(fn);
	return () => {
		listeners.delete(fn);
	};
}

export function sseStoreGetSnapshot(): SseStoreSnapshot {
	return state;
}

export function sseStoreCounterSlice(names: ReadonlyArray<string>): string {
	const counters = state.counters;
	let out = "";
	for (let i = 0; i < names.length; i++) {
		if (i > 0) out += ",";
		out += counters[names[i] as string] ?? 0;
	}
	return out;
}

export function sseStoreSetReexecLineage(known: boolean): void {
	if (state.reexecLineage === known) return;
	state = Object.freeze({ ...state, reexecLineage: known });
	for (const fn of listeners) fn();
}

export function isQuietReconnect(
	snap: Pick<SseStoreSnapshot, "connected" | "reexecLineage" | "outageStartAt">,
	now: number,
	quietMs: number = QUIET_RECONNECT_MS,
): boolean {
	if (snap.connected || !snap.reexecLineage || snap.outageStartAt === null) {
		return false;
	}
	return now - snap.outageStartAt < quietMs;
}

const HYDRATE_LIMIT = 2000;
const HYDRATE_MIN_INTERVAL_MS = 10_000;
const HYDRATE_WINDOW_MS = 24 * 60 * 60 * 1000;
const HYDRATE_PAGE_SIZE = 500;

let lastHydrateAt = 0;
let hydrateInflight: AbortController | null = null;
let bootHydrate: AbortController | null = null;
let bootHydrateStarted = false;

interface HydrationResponse {
	bursts?: EvalBurst[];
}

function hydrationSince(
	now: number,
	reason: "initial" | "reconnect" | "gap-fill",
): number {
	const windowStart = now - HYDRATE_WINDOW_MS;
	const lastBurst = state.burstRing[state.burstRing.length - 1];
	const tailMs =
		state.burstRing.length > 0 && lastBurst !== undefined
			? lastBurst.ts_ms + 1
			: windowStart;
	return reason === "initial" ? windowStart : Math.max(tailMs, windowStart);
}

interface HydratePage {
	count: number;
	next: number | null;
}

function nextHydrateSince(
	bursts: ReadonlyArray<EvalBurst>,
	pageLimit: number,
): number | null {
	if (bursts.length < pageLimit) return null;
	const lastRow = bursts[bursts.length - 1];
	return lastRow === undefined ? null : lastRow.ts_ms + 1;
}

async function hydrateOnePage(
	reason: string,
	controller: AbortController,
	fetchSince: number,
	until: number,
	pageLimit: number,
	fetchedBefore: number,
): Promise<HydratePage | null> {
	const res = await fetch(
		`/api/json/graph/backfill?since_ms=${fetchSince}&until_ms=${until}&limit=${pageLimit}`,
		{ signal: controller.signal, credentials: "same-origin" },
	);
	if (!res.ok) return null;
	const data = (await res.json()) as HydrationResponse;
	if (!Array.isArray(data.bursts) || data.bursts.length === 0) return null;
	pendingBursts.push(...data.bursts);
	if (controller === bootHydrate) pendingBootRows += data.bursts.length;
	scheduleFlush();
	dbg("hydrate page", {
		reason,
		page: fetchedBefore + data.bursts.length,
		count: data.bursts.length,
	});
	return {
		count: data.bursts.length,
		next: nextHydrateSince(data.bursts, pageLimit),
	};
}

async function hydratePages(
	reason: string,
	since: number,
	until: number,
	controller: AbortController,
): Promise<void> {
	let fetchSince = since;
	let fetched = 0;
	try {
		while (fetched < HYDRATE_LIMIT && fetchSince < until) {
			if (controller.signal.aborted) break;
			const pageLimit = Math.min(HYDRATE_PAGE_SIZE, HYDRATE_LIMIT - fetched);
			const page = await hydrateOnePage(
				reason,
				controller,
				fetchSince,
				until,
				pageLimit,
				fetched,
			);
			if (page === null) break;
			fetched += page.count;
			if (page.next === null) break;
			fetchSince = page.next;
		}
		dbg("hydrate done", { reason, fetched });
	} catch (err) {
		if ((err as Error).name !== "AbortError") {
			console.warn(`[ssg-sse] ring hydration failed (${reason})`, err);
		}
	} finally {
		hydrateInflight = null;
	}
}

function hydrateBurstRing(
	reason: "initial" | "reconnect" | "gap-fill",
): void {
	const now = Date.now();
	if (now - lastHydrateAt < HYDRATE_MIN_INTERVAL_MS) {
		dbg("hydrate skipped (cooldown)", { reason });
		return;
	}
	if (hydrateInflight) return;

	const since = hydrationSince(now, reason);
	const until = now;
	if (since >= until) return;

	lastHydrateAt = now;
	const controller = new AbortController();
	hydrateInflight = controller;
	if (reason === "initial" && !bootHydrateStarted) {
		bootHydrateStarted = true;
		bootHydrate = controller;
	}
	dbg("hydrate start", {
		reason,
		since,
		until,
		ringLen: state.burstRing.length,
	});

	void hydratePages(reason, since, until, controller);
}

export function hydrateRingNow(): void {
	if (consumerCount === 0) return;
	hydrateBurstRing("gap-fill");
}

export function sseStoreRegister(names: ReadonlyArray<string>): () => void {
	for (const name of names) {
		registeredEvents.add(name);
		attachListener(name);
	}

	consumerCount++;
	if (consumerCount === 1) {
		hydrateBurstRing("initial");
		connect();
		if (pollTimer) pollTimer();
		armPoll();
	}

	return () => {
		consumerCount--;
		if (consumerCount === 0) {
			disconnect();
			if (pollTimer) {
				pollTimer();
				pollTimer = null;
			}
			lagStreak = 0;
			lastLagAt = 0;
		}
	};
}

export function __testInjectCounterEvent(name: string): void {
	pendingCounterBumps[name] = (pendingCounterBumps[name] ?? 0) + 1;
	scheduleFlush();
}

export function __testInjectOriginMainPushed(data: unknown): void {
	handleOriginMainPushed({
		data: typeof data === "string" ? data : JSON.stringify(data),
	} as MessageEvent);
}

export function __testBumpAllCounters(): void {
	bumpAllCounters();
}

export function __testOnVisibility(visible: boolean): void {
	onVisibilityChange(visible);
}

export function __testInjectBursts(bursts: EvalBurst[]): void {
	pendingBursts.push(...bursts);
	scheduleFlush();
}

export function __testInjectCompletions(events: EvalBurstComplete[]): void {
	pendingCompletions.push(...events);
	scheduleFlush();
}

export function __testResetStore(): void {
	clearSharedGets();
	lastEventId = "";
	state = Object.freeze({
		counters: Object.freeze({}),
		latestBurst: null,
		burstRing: Object.freeze([]),
		burstSeq: 0,
		lifecycleRing: Object.freeze([]),
		connectionSeq: 0,
		connected: false,
		reconnectAttempts: 0,
		lastErrorAt: null,
		reconnectDelayMs: RECONNECT_BASE_MS,
		outageStartAt: null,
		reexecLineage: false,
		desktopUpdate: null,
		spaUpdated: null,
	});
	pendingOutageStartAt = undefined;
	dropStartAt = 0;
	streamOpen = false;
	lastBumpAt = 0;
	lastEventAt = 0;
	lastSeq = 0;
	gapPending = false;
	pollDueAt = 0;
	lastLagAt = 0;
	lagStreak = 0;
	pendingCounterBumps = {};
	pendingBursts = [];
	pendingBootRows = 0;
	pendingCompletions = [];
	pendingLifecycleEvents = [];
	pendingConnectionChange = false;
	pendingConnected = false;
	pendingReconnectAttempts = null;
	pendingLastErrorAt = null;
	pendingReconnectDelayMs = null;
	pendingDesktopUpdate = null;
	pendingSpaUpdated = null;
	flushThrottle.reset();
}

export function __testResetHydrate(newPage = true): void {
	lastHydrateAt = 0;
	hydrateInflight?.abort();
	hydrateInflight = null;
	if (newPage) {
		bootHydrate = null;
		bootHydrateStarted = false;
	}
}

export function __testInjectStreamError(nowMs: number): void {
	if (dropStartAt === 0) {
		dropStartAt = nowMs;
		pendingOutageStartAt = nowMs;
	}
	pendingConnectionChange = true;
	pendingConnected = false;
	pendingLastErrorAt = nowMs;
	pendingReconnectAttempts =
		(pendingReconnectAttempts ?? state.reconnectAttempts) + 1;
	scheduleFlush();
}

export function __testInjectStreamOpen(): void {
	dropStartAt = 0;
	pendingOutageStartAt = null;
	pendingReconnectAttempts = 0;
	pendingConnectionChange = true;
	pendingConnected = true;
	scheduleFlush();
}

export function __testInjectLifecycleEvents(
	events: SessionLifecyclePayload[],
): void {
	pendingLifecycleEvents.push(...events);
	scheduleFlush();
}

export function __testFlushNow(): void {
	flush();
}
