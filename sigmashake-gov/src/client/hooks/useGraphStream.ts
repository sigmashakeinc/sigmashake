import {
	type Dispatch,
	type SetStateAction,
	useCallback,
	useEffect,
	useMemo,
	useRef,
	useState,
} from "react";
import type { EvalBurst } from "../core/eval-burst";
import type { SessionLifecyclePayload } from "../core/session-lifecycle";
import { isInternalTool } from "../lib/tool-explainer";
import {
	BACKFILL_LOOKBACK_MS,
	DEFAULT_WINDOW_MS,
	type GraphStreamSnapshot,
	MAX_NODES_PER_SESSION,
	MAX_VISIBLE_SESSIONS,
	type PlaybackState,
	type PlayMode,
	STALE_SESSION_MS,
	sessionKeyOf,
} from "../components/graph/types";
import { hydrateRingNow } from "./sseStore";
import { useEvalBurstBuffer } from "./useEvalBurst";
import { useSessionLifecycle } from "./useSessionLifecycle";

interface UseGraphStreamOpts {
	windowMs?: number;
}

export interface UseGraphStream {
	snapshot: GraphStreamSnapshot;
	allBursts: readonly EvalBurst[];
	isBurstActive: (sessionKey: string, tsBurstMs: number) => boolean;
	setMode(mode: PlayMode): void;
	setPlayhead(ts_ms: number): void;
	setWindow(ms: number): void;
	jumpToLive(): void;
	requestBackfill(minSpanMs: number): void;
	jumpTo24h(): void;
}

const LOOKBACK_24H_MS = 24 * 60 * 60 * 1000;
const LOOKBACK_DEFAULT_MS = LOOKBACK_24H_MS;
const MAX_BACKFILL_ROWS = 3000;

export function selectWindow(
	bursts: readonly EvalBurst[],
	playhead_ms: number,
	window_ms: number,
): EvalBurst[] {
	const start = playhead_ms - window_ms;
	const out: EvalBurst[] = [];
	for (const b of bursts) {
		if (b.ts_ms < start) continue;
		if (b.ts_ms > playhead_ms) break;
		out.push(b);
	}
	return out;
}

export function mergeBursts(
	a: readonly EvalBurst[],
	b: readonly EvalBurst[],
): EvalBurst[] {
	if (a.length === 0) return b.slice();
	if (b.length === 0) return a.slice();
	const seen = new Set<string>();
	const out: EvalBurst[] = [];
	let i = 0;
	let j = 0;
	while (i < a.length && j < b.length) {
		const pick = a[i]!.ts_ms <= b[j]!.ts_ms ? a[i++]! : b[j++]!;
		pushUnseen(out, seen, pick);
	}
	for (; i < a.length; i++) pushUnseen(out, seen, a[i]!);
	for (; j < b.length; j++) pushUnseen(out, seen, b[j]!);
	return out;
}

function pushUnseen(out: EvalBurst[], seen: Set<string>, item: EvalBurst): void {
	const key = keyFor(item);
	if (seen.has(key)) return;
	seen.add(key);
	out.push(item);
}

function keyFor(b: EvalBurst): string {
	return b.audit_id ?? `${b.ts_ms}:${b.tool}:${b.client}`;
}

function mergeLifecyclePayloads(
	a: readonly SessionLifecyclePayload[],
	b: readonly SessionLifecyclePayload[],
): SessionLifecyclePayload[] {
	if (a.length === 0) return b.slice();
	if (b.length === 0) return a.slice();
	const seen = new Set<string>();
	const out: SessionLifecyclePayload[] = [];
	for (const ev of [...a, ...b]) {
		const key = `${ev.session_key}:${ev.ts_ms}:${ev.event}`;
		if (!seen.has(key)) {
			seen.add(key);
			out.push(ev);
		}
	}
	return out;
}

interface BackfillResponse {
	bursts: EvalBurst[];
	since: number;
	until: number;
	historical: boolean;
	lifecycle?: SessionLifecyclePayload[];
}

function groupActiveSessions(
	allBursts: readonly EvalBurst[],
	isBurstActive: (sessionKey: string, tsBurstMs: number) => boolean,
	playheadMs: number,
): { bySess: Map<string, EvalBurst[]>; latestTs: Map<string, number> } {
	const bySess = new Map<string, EvalBurst[]>();
	const latestTs = new Map<string, number>();
	for (const b of allBursts) {
		if (b.ts_ms > playheadMs) break;
		if (isInternalTool(b.tool)) continue;
		const key = sessionKeyOf(b);
		if (!isBurstActive(key, b.ts_ms)) continue;
		const list = bySess.get(key);
		if (list) list.push(b);
		else bySess.set(key, [b]);
		const prev = latestTs.get(key);
		if (prev === undefined || b.ts_ms > prev) latestTs.set(key, b.ts_ms);
	}
	return { bySess, latestTs };
}

function dropStaleSessions(
	bySess: Map<string, EvalBurst[]>,
	latestTs: Map<string, number>,
	staleThreshold: number,
): void {
	const staleDrop: string[] = [];
	for (const [key, ts] of latestTs) {
		if (ts < staleThreshold) staleDrop.push(key);
	}
	for (const key of staleDrop) {
		bySess.delete(key);
		latestTs.delete(key);
	}
}

function capSessionCount(
	bySess: Map<string, EvalBurst[]>,
	latestTs: Map<string, number>,
	maxSessions: number,
): void {
	if (bySess.size <= maxSessions) return;
	const keepKeys = new Set(
		Array.from(latestTs.entries())
			.sort((a, b) => b[1] - a[1])
			.slice(0, maxSessions)
			.map(([key]) => key),
	);
	for (const key of [...bySess.keys()]) {
		if (!keepKeys.has(key)) bySess.delete(key);
	}
}

export function selectActiveSessions(
	allBursts: readonly EvalBurst[],
	isBurstActive: (sessionKey: string, tsBurstMs: number) => boolean,
	playheadMs: number,
	maxNodesPerSession: number = MAX_NODES_PER_SESSION,
	staleMs: number = STALE_SESSION_MS,
	maxSessions: number = MAX_VISIBLE_SESSIONS,
): EvalBurst[] {
	const { bySess, latestTs } = groupActiveSessions(
		allBursts,
		isBurstActive,
		playheadMs,
	);
	dropStaleSessions(bySess, latestTs, playheadMs - staleMs);
	capSessionCount(bySess, latestTs, maxSessions);

	const out: EvalBurst[] = [];
	for (const list of bySess.values()) {
		const capped =
			list.length > maxNodesPerSession ? list.slice(-maxNodesPerSession) : list;
		out.push(...capped);
	}
	out.sort((a, b) => a.ts_ms - b.ts_ms);
	return out;
}

function mergeBackfillRows(
	prev: readonly EvalBurst[],
	bursts: readonly EvalBurst[],
): readonly EvalBurst[] {
	const merged = mergeBursts(prev, bursts);
	return merged.length > MAX_BACKFILL_ROWS
		? merged.slice(-MAX_BACKFILL_ROWS)
		: merged;
}

interface BackfillRequestCtx {
	oldestKnown: number;
	inflightRef: { current: AbortController | null };
	backfilledUntilRef: { current: number | null };
	setLoadingBackfill: (loading: boolean) => void;
	setBackfill: Dispatch<SetStateAction<readonly EvalBurst[]>>;
	setBackfillLifecycle: Dispatch<
		SetStateAction<readonly SessionLifecyclePayload[]>
	>;
}

async function loadBackfillPage(
	since: number,
	until: number,
	controller: AbortController,
	ctx: BackfillRequestCtx,
): Promise<void> {
	const res = await fetch(
		`/api/json/graph/backfill?since_ms=${since}&until_ms=${until}&limit=500`,
		{ signal: controller.signal, credentials: "same-origin" },
	);
	if (!res.ok) throw new Error(`backfill ${res.status}`);
	const data = (await res.json()) as BackfillResponse;
	if (Array.isArray(data.bursts) && data.bursts.length > 0) {
		const bursts = data.bursts;
		ctx.setBackfill((prev) => mergeBackfillRows(prev, bursts));
	}
	if (Array.isArray(data.lifecycle) && data.lifecycle.length > 0) {
		const lifecycle = data.lifecycle;
		ctx.setBackfillLifecycle((prev) =>
			mergeLifecyclePayloads(prev, lifecycle),
		);
	}
}

async function runBackfillRequest(
	minSpanMs: number,
	ctx: BackfillRequestCtx,
): Promise<void> {
	if (ctx.inflightRef.current) return;
	const until = ctx.oldestKnown;
	const since = Math.min(
		until,
		(ctx.backfilledUntilRef.current ?? Date.now()) - minSpanMs,
	);
	if (since >= until) return;

	const controller = new AbortController();
	ctx.inflightRef.current = controller;
	ctx.setLoadingBackfill(true);
	try {
		await loadBackfillPage(since, until, controller, ctx);
		ctx.backfilledUntilRef.current = since;
	} catch (err) {
		if ((err as Error).name !== "AbortError") {
			console.warn("[graph] backfill failed", err);
		}
	} finally {
		ctx.inflightRef.current = null;
		ctx.setLoadingBackfill(false);
	}
}

function startLiveAdvance(
	hasDataRef: { current: boolean },
	setPlayback: Dispatch<SetStateAction<PlaybackState>>,
): () => void {
	const advance = (): void => {
		if (!hasDataRef.current) return;
		const now = Date.now();
		setPlayback((p) => {
			if (p.mode !== "live") return p;
			return p.playhead_ms === now ? p : { ...p, playhead_ms: now };
		});
	};
	advance();
	const tid = setInterval(advance, 500);
	return () => clearInterval(tid);
}

export function useGraphStream(opts: UseGraphStreamOpts = {}): UseGraphStream {
	const windowMsDefault = opts.windowMs ?? DEFAULT_WINDOW_MS;

	const ring = useEvalBurstBuffer();

	const [playback, setPlayback] = useState<PlaybackState>(() => ({
		mode: "live",
		playhead_ms: Date.now(),
		window_ms: windowMsDefault,
	}));

	const [backfill, setBackfill] = useState<readonly EvalBurst[]>([]);
	const [backfillLifecycle, setBackfillLifecycle] = useState<
		readonly SessionLifecyclePayload[]
	>([]);
	const [loadingBackfill, setLoadingBackfill] = useState(false);
	const backfilledUntilRef = useRef<number | null>(null);
	const inflightRef = useRef<AbortController | null>(null);
	const hasDataRef = useRef(false);
	useEffect(() => {
		hasDataRef.current = ring.length > 0 || backfill.length > 0;
	}, [ring, backfill]);

	useEffect(() => {
		if (playback.mode !== "live") return;
		return startLiveAdvance(hasDataRef, setPlayback);
	}, [playback.mode]);

	const merged = useMemo(() => mergeBursts(backfill, ring), [backfill, ring]);

	const mergedAgentBursts = useMemo(
		() => merged.filter((b) => !isInternalTool(b.tool)),
		[merged],
	);

	const { isBurstActive } = useSessionLifecycle(backfillLifecycle);

	const bursts = useMemo(
		() => selectActiveSessions(merged, isBurstActive, playback.playhead_ms),
		[merged, isBurstActive, playback.playhead_ms],
	);

	const oldestKnown =
		merged.length > 0 ? merged[0]!.ts_ms : playback.playhead_ms;
	const newestKnown =
		merged.length > 0 ? merged[merged.length - 1]!.ts_ms : playback.playhead_ms;

	const requestBackfill = useCallback(
		(minSpanMs: number) =>
			runBackfillRequest(minSpanMs, {
				oldestKnown,
				inflightRef,
				backfilledUntilRef,
				setLoadingBackfill,
				setBackfill,
				setBackfillLifecycle,
			}),
		[oldestKnown],
	);

	useEffect(() => {
		const span = playback.playhead_ms - oldestKnown;
		if (span < playback.window_ms * 0.5) {
			requestBackfill(BACKFILL_LOOKBACK_MS);
		}
	}, [playback.playhead_ms, playback.window_ms, oldestKnown, requestBackfill]);

	const hydratedRef = useRef(false);
	useEffect(() => {
		if (hydratedRef.current) return;
		hydratedRef.current = true;
		requestBackfill(LOOKBACK_DEFAULT_MS);
		hydrateRingNow();
		// eslint-disable-next-line react-hooks/exhaustive-deps
	}, [requestBackfill]);

	useEffect(() => {
		return () => {
			inflightRef.current?.abort();
			inflightRef.current = null;
		};
	}, []);

	const setMode = useCallback((mode: PlayMode) => {
		setPlayback((p) => ({ ...p, mode }));
	}, []);

	const setPlayhead = useCallback((ts_ms: number) => {
		setPlayback((p) => ({
			...p,
			mode: p.mode === "live" ? "scrubbing" : p.mode,
			playhead_ms: ts_ms,
		}));
	}, []);

	const setWindow = useCallback((ms: number) => {
		setPlayback((p) => ({ ...p, window_ms: Math.max(1000, ms) }));
	}, []);

	const jumpToLive = useCallback(() => {
		setPlayback((p) => ({
			...p,
			mode: "live",
			playhead_ms: Date.now(),
		}));
	}, []);

	const jumpTo24h = useCallback(() => {
		setPlayback((p) => ({
			...p,
			mode: "live",
			playhead_ms: Date.now(),
			window_ms: LOOKBACK_24H_MS,
		}));
		requestBackfill(LOOKBACK_24H_MS);
	}, [requestBackfill]);

	const snapshot: GraphStreamSnapshot = useMemo(
		() => ({
			bursts,
			playback,
			oldest_known_ms: oldestKnown,
			newest_known_ms: newestKnown,
			loading_backfill: loadingBackfill,
		}),
		[bursts, playback, oldestKnown, newestKnown, loadingBackfill],
	);

	return {
		snapshot,
		allBursts: mergedAgentBursts,
		isBurstActive,
		setMode,
		setPlayhead,
		setWindow,
		jumpToLive,
		requestBackfill,
		jumpTo24h,
	};
}
