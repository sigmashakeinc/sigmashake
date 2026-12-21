import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { EvalBurst } from "../../../core/eval-burst";
import { UNSPECIFIED_PROJECT_ID } from "../../../hooks/useActiveProject";
import { after } from "../../../lib/timers";
import type { LivingTreeSpec } from "./LivingGraphCanvas";
import {
	classifyPeerHttpStatus,
	LIVING_PEER_FETCH_TIMEOUT_MS,
	LIVING_PEERS_MAX,
	type LivingBackfillEnvelope,
	type LivingPeer,
	type LivingSourceState,
	type LivingSourceStatus,
	loadPeers,
	mergeBursts,
	type PeerValidationError,
	savePeers,
	tagBurstsWithSource,
	validatePeer,
} from "./living-peers";

export const LIVING_FEED_POLL_MS = 2_500;
export const LIVING_FEED_MIN_GAP_MS = 800;
export const LIVING_FEED_DOORBELL_MS = 50;
export const LIVING_FEED_DOORBELL_MAX_MS = 10_000;
export const LIVING_FEED_SLOW_FETCH_MS = 500;

export function livingDoorbellDelayMs(lastDurationMs: number): number {
	if (Number.isNaN(lastDurationMs)) return LIVING_FEED_DOORBELL_MS;
	return Math.min(
		LIVING_FEED_DOORBELL_MAX_MS,
		Math.max(LIVING_FEED_DOORBELL_MS, lastDurationMs),
	);
}

export function livingPollShouldSkip(
	lastDoorbellDoneAt: number | null,
	now: number,
	pollMs: number,
): boolean {
	return lastDoorbellDoneAt !== null && now - lastDoorbellDoneAt < pollMs;
}

export function doorbellInitialDelayMs(
	trailing: boolean,
	lastDurationMs: number,
): number {
	return trailing || lastDurationMs > LIVING_FEED_SLOW_FETCH_MS
		? livingDoorbellDelayMs(lastDurationMs)
		: LIVING_FEED_DOORBELL_MS;
}

export function doorbellRestMs(
	lastEndedAt: number | null,
	lastDurationMs: number,
	now: number,
): number {
	if (lastEndedAt === null || !(lastDurationMs > LIVING_FEED_SLOW_FETCH_MS)) {
		return 0;
	}
	return Math.max(
		0,
		lastEndedAt + livingDoorbellDelayMs(lastDurationMs) - now,
	);
}

export interface FetchPacing {
	lastDurationMs: number;
	lastEndedAt: number | null;
	lastDoorbellDoneAt: number | null;
}

export const INITIAL_FETCH_PACING: FetchPacing = {
	lastDurationMs: 0,
	lastEndedAt: null,
	lastDoorbellDoneAt: null,
};

export interface FetchEnd {
	kind: "poll" | "doorbell";
	startedAt: number;
	endedAt: number;
	ok: boolean;
	aborted: boolean;
}

export function recordFetchEnd(prev: FetchPacing, end: FetchEnd): FetchPacing {
	if (end.aborted) return prev;
	return {
		lastDurationMs: end.endedAt - end.startedAt,
		lastEndedAt: end.endedAt,
		lastDoorbellDoneAt:
			end.kind === "doorbell" && end.ok
				? end.endedAt
				: prev.lastDoorbellDoneAt,
	};
}

function noteFetchEnd(
	ref: { current: FetchPacing },
	kind: FetchEnd["kind"],
	startedAt: number,
	ok: boolean,
	signal: AbortSignal,
): void {
	ref.current = recordFetchEnd(ref.current, {
		kind,
		startedAt,
		endedAt: monoNow(),
		ok,
		aborted: signal.aborted,
	});
}

function armDoorbell(
	timerRef: { current: (() => void) | null },
	pacingRef: { current: FetchPacing },
	fetchRef: { current: (kind?: FetchKind) => Promise<void> },
	trailing: boolean,
): void {
	const ms = doorbellInitialDelayMs(trailing, pacingRef.current.lastDurationMs);
	armDoorbellAfter(timerRef, pacingRef, fetchRef, ms);
}

function armDoorbellAfter(
	timerRef: { current: (() => void) | null },
	pacingRef: { current: FetchPacing },
	fetchRef: { current: (kind?: FetchKind) => Promise<void> },
	ms: number,
): void {
	timerRef.current = after(ms, () => {
		timerRef.current = null;
		const { lastEndedAt, lastDurationMs } = pacingRef.current;
		const rest = doorbellRestMs(lastEndedAt, lastDurationMs, monoNow());
		if (rest > 0) {
			armDoorbellAfter(timerRef, pacingRef, fetchRef, rest);
			return;
		}
		void fetchRef.current("doorbell");
	});
}

export function runPollTick(
	pacing: FetchPacing,
	now: number,
	pollMs: number,
	run: () => unknown,
): void {
	if (!livingPollShouldSkip(pacing.lastDoorbellDoneAt, now, pollMs)) void run();
}
export const LIVING_FEED_STATE_REFRESH_MS = 15_000;
export const LIVING_FEED_STAGE_RECENT_MS = 5_000;
export const LIVING_FEED_STAGE_TOTAL_MS = 600;
export const LIVING_FEED_STAGE_MAX_GAP_MS = 120;
export const LIVING_FEED_STAGE_MIN_GAP_MS = 30;
export const LIVING_FEED_STAGE_STEP_MS = 100;
export const LIVING_FEED_PUBLISH_WINDOW_MS = 150;
export const LIVING_FEED_LIVE_PUBLISH_WINDOW_MS = 1_000;
export const LIVING_FEED_LIMIT = 400;
export const LIVING_FEED_OVERLAP_MS = 2_000;
export const LIVING_FEED_INITIAL_LOOKBACK_MS = 15 * 60_000;
export const LIVING_FEED_MAX_ROWS = 1_500;
export const LIVING_FEED_ERROR_THRESHOLD = 2;

export const LIVING_TREES_MAX_PROJECTS = 4;
export const LIVING_TREES_REFRESH_MS = 5 * 60_000;

export type { LivingTreeSpec };

export type LivingFeedStatus =
	| "idle"
	| "loading"
	| "ok"
	| "locked"
	| "error"
	| "reconnecting";

export interface LivingFeedState {
	bursts: readonly EvalBurst[];
	status: LivingFeedStatus;
	message: string | null;
	lastOkMs: number | null;
	host: string | null;
	os: string | null;
	arch: string | null;
	sources: readonly LivingSourceState[];
	trees: readonly LivingTreeSpec[];
	addPeer(input: {
		label?: string;
		baseUrl: string;
		token?: string;
	}): PeerValidationError[];
	removePeer(id: string): void;
}

export function livingBurstKey(b: EvalBurst): string {
	if (b.audit_id) return b.audit_id;
	return `${b.ts_ms}:${b.tool}:${b.client}:${b.agent_id ?? "solo"}`;
}

function hasPreview(b: EvalBurst): boolean {
	return typeof b.input_preview === "string" && b.input_preview.length > 0;
}

function hasLines(b: EvalBurst): boolean {
	return typeof b.lines_added === "number" || typeof b.lines_removed === "number";
}

export interface MergeLivingBurstsOpts {
	untilMs?: number;
	maxRows?: number;
}

export function mergeLivingBursts(
	base: readonly EvalBurst[],
	incoming: readonly EvalBurst[],
	opts: MergeLivingBurstsOpts = {},
): EvalBurst[] {
	const byKey = new Map<string, EvalBurst>();
	for (const b of base) byKey.set(livingBurstKey(b), b);
	const baseHadDuplicates = byKey.size !== base.length;
	const added = foldIncoming(byKey, incoming);
	const changed = baseHadDuplicates || added;

	const until = opts.untilMs;
	const max = opts.maxRows;
	if (!changed && isReusable(base, until, max)) return base as EvalBurst[];

	const out: EvalBurst[] = [];
	for (const b of byKey.values()) {
		if (until !== undefined && b.ts_ms > until) continue;
		out.push(b);
	}
	out.sort((a, b) => a.ts_ms - b.ts_ms);
	return keepNewest(out, max);
}

function keepNewest(out: EvalBurst[], max: number | undefined): EvalBurst[] {
	if (max !== undefined && max > 0 && out.length > max) {
		return out.slice(out.length - max);
	}
	return out;
}

function keepsPrevious(prev: EvalBurst, b: EvalBurst): boolean {
	if (hasPreview(prev) && !hasPreview(b)) return true;
	if (hasLines(prev) && !hasLines(b)) return true;
	return burstRowEqual(prev, b);
}

function foldIncoming(
	byKey: Map<string, EvalBurst>,
	incoming: readonly EvalBurst[],
): boolean {
	let changed = false;
	for (const b of incoming) {
		const key = livingBurstKey(b);
		const prev = byKey.get(key);
		if (prev && keepsPrevious(prev, b)) continue;
		byKey.set(key, b);
		changed = true;
	}
	return changed;
}

function burstRowEqual(a: EvalBurst, b: EvalBurst): boolean {
	const ra = a as unknown as Record<string, unknown>;
	const rb = b as unknown as Record<string, unknown>;
	const ka = Object.keys(ra);
	if (ka.length !== Object.keys(rb).length) return false;
	for (const k of ka) {
		const va = ra[k];
		const vb = rb[k];
		if (va === vb) continue;
		if (
			typeof va !== "object" ||
			va === null ||
			typeof vb !== "object" ||
			vb === null ||
			JSON.stringify(va) !== JSON.stringify(vb)
		) {
			return false;
		}
	}
	return true;
}

function isReusable(
	base: readonly EvalBurst[],
	until: number | undefined,
	max: number | undefined,
): boolean {
	if (max !== undefined && max > 0 && base.length > max) return false;
	let prevTs = -Infinity;
	for (const b of base) {
		if (b.ts_ms < prevTs) return false;
		if (until !== undefined && b.ts_ms > until) return false;
		prevTs = b.ts_ms;
	}
	return true;
}

export function planStagedDelays(tsMs: readonly number[]): number[] {
	const n = tsMs.length;
	if (n === 0) return [];
	const out: number[] = [0];
	if (n === 1) return out;
	const first = tsMs[0] ?? 0;
	const span = (tsMs[n - 1] ?? first) - first;
	const scale = span > LIVING_FEED_STAGE_TOTAL_MS ? LIVING_FEED_STAGE_TOTAL_MS / span : 1;
	let at = 0;
	for (let i = 1; i < n; i++) {
		const gap = ((tsMs[i] ?? 0) - (tsMs[i - 1] ?? 0)) * scale;
		at += Math.min(
			LIVING_FEED_STAGE_MAX_GAP_MS,
			Math.max(LIVING_FEED_STAGE_MIN_GAP_MS, gap),
		);
		out.push(at);
	}
	if (at > LIVING_FEED_STAGE_TOTAL_MS) scaleDelays(out, LIVING_FEED_STAGE_TOTAL_MS / at);
	return out;
}

function scaleDelays(out: number[], k: number): void {
	for (let i = 0; i < out.length; i++) out[i] = (out[i] ?? 0) * k;
}

export interface HeldRow {
	at: number;
	row: EvalBurst;
}

export function planFeedRelease(args: {
	rows: readonly EvalBurst[];
	held: readonly HeldRow[];
	known: ReadonlySet<string>;
	now: number;
	t: number;
	isFirst: boolean;
}): { immediate: EvalBurst[]; held: HeldRow[] } {
	const { rows, held, known, now, t, isFirst } = args;
	const next: HeldRow[] = held.slice();
	const heldSlot = new Map<string, number>();
	next.forEach((h, i) => heldSlot.set(livingBurstKey(h.row), i));
	upgradeHeldRows(next, heldSlot, rows);
	const fresh =
		heldSlot.size > 0
			? rows.filter((r) => !heldSlot.has(livingBurstKey(r)))
			: rows.slice();
	const waiting = new Set<EvalBurst>();

	if (!isFirst) stageLiveRows(fresh, known, now, t, next, waiting);
	if (next.length > 0) holdNewerRows(fresh, known, t, next, waiting);

	return {
		immediate: waiting.size > 0 ? fresh.filter((r) => !waiting.has(r)) : fresh,
		held: next,
	};
}

function upgradeHeldRows(
	next: HeldRow[],
	heldSlot: ReadonlyMap<string, number>,
	rows: readonly EvalBurst[],
): void {
	if (heldSlot.size === 0) return;
	for (const r of rows) {
		const i = heldSlot.get(livingBurstKey(r));
		if (i === undefined) continue;
		const cur = next[i] as HeldRow;
		const up = mergeLivingBursts([cur.row], [r])[0];
		if (up && up !== cur.row) next[i] = { at: cur.at, row: up };
	}
}

function stageLiveRows(
	fresh: readonly EvalBurst[],
	known: ReadonlySet<string>,
	now: number,
	t: number,
	next: HeldRow[],
	waiting: Set<EvalBurst>,
): void {
	const live = fresh
		.filter(
			(r) =>
				!known.has(livingBurstKey(r)) &&
				r.ts_ms >= now - LIVING_FEED_STAGE_RECENT_MS,
		)
		.sort((a, b) => a.ts_ms - b.ts_ms);
	if (live.length < 2) return;
	const delays = planStagedDelays(live.map((r) => r.ts_ms));
	const step = LIVING_FEED_STAGE_STEP_MS;
	live.forEach((row, i) => {
		const delay = Math.round((delays[i] ?? 0) / step) * step;
		if (i === 0 || delay <= 0) return;
		waiting.add(row);
		next.push({ at: t + delay, row });
	});
}

function holdNewerRows(
	fresh: readonly EvalBurst[],
	known: ReadonlySet<string>,
	t: number,
	next: HeldRow[],
	waiting: Set<EvalBurst>,
): void {
	let oldest = Infinity;
	for (const h of next) if (h.row.ts_ms < oldest) oldest = h.row.ts_ms;
	for (const r of fresh) {
		if (waiting.has(r) || known.has(livingBurstKey(r))) continue;
		if (r.ts_ms > oldest) {
			waiting.add(r);
			next.push({ at: t, row: r });
		}
	}
	next.sort((a, b) => a.row.ts_ms - b.row.ts_ms || a.at - b.at);
	let floor = 0;
	for (let i = 0; i < next.length; i++) {
		const h = next[i] as HeldRow;
		if (h.at < floor) next[i] = { at: floor, row: h.row };
		else floor = h.at;
	}
}

export function publishWaitMs(
	lastFlushMs: number,
	nowMs: number,
	windowMs: number = LIVING_FEED_PUBLISH_WINDOW_MS,
): number {
	return Math.min(windowMs, Math.max(0, lastFlushMs + windowMs - nowMs));
}

function monoNow(): number {
	return typeof performance !== "undefined" ? performance.now() : Date.now();
}

function pageHidden(): boolean {
	return typeof document !== "undefined" && document.hidden;
}

async function readTreeCandidates(
	res: Response,
	onLock: (locked: Response) => Promise<void>,
): Promise<LivingProjectRef[] | null> {
	if (classifyFeedStatus(res.status) === "locked") {
		await onLock(res);
		return null;
	}
	if (!res.ok) return null;
	const body = (await res.json()) as { projects?: LivingProjectRef[] };
	return Array.isArray(body.projects) ? body.projects : [];
}

interface LockSink {
	locked: { current: boolean };
	mounted: { current: boolean };
	local: { current: LocalFeedState };
	publish: (next: LocalFeedState) => void;
}

const LOCKED_FEED_MESSAGE =
	"The live graph feed is not available. Check that you are signed in.";

async function publishLockedFeed(_res: Response, sink: LockSink): Promise<void> {
	sink.locked.current = true;
	if (!sink.mounted.current) return;
	sink.publish({
		...sink.local.current,
		status: "locked",
		message: LOCKED_FEED_MESSAGE,
	});
}

interface OkPoll {
	merged: LocalFeedState["bursts"];
	host: string | null;
	os: string | null;
	arch: string | null;
	t: number;
}

function isHealthyFeed(cur: LocalFeedState): boolean {
	return cur.status === "ok" && cur.message === null;
}

function isSameSource(cur: LocalFeedState, next: OkPoll): boolean {
	return next.host === cur.host && next.os === cur.os && next.arch === cur.arch;
}

function planOkCommit(
	cur: LocalFeedState,
	next: OkPoll,
): { soft: boolean } | null {
	const healthy = isHealthyFeed(cur);
	const sameSource = isSameSource(cur, next);
	const quiet =
		healthy &&
		sameSource &&
		next.merged === cur.bursts &&
		cur.lastOkMs !== null &&
		next.t - cur.lastOkMs < LIVING_FEED_STATE_REFRESH_MS;
	return quiet ? null : { soft: healthy && sameSource };
}

export interface LivingFeedLive {
	rows(): readonly EvalBurst[];
	subscribe(fn: () => void): () => void;
}

export interface LivingFeedLiveSource extends LivingFeedLive {
	notify(): void;
	size(): number;
	register(rows: readonly EvalBurst[]): void;
}

const liveByRows = new WeakMap<readonly EvalBurst[], LivingFeedLive>();

export function livingFeedLiveOf(
	bursts: readonly EvalBurst[],
): LivingFeedLive | undefined {
	return liveByRows.get(bursts);
}

export function createLivingFeedLive(
	getRows: () => readonly EvalBurst[],
): LivingFeedLiveSource {
	const subs = new Set<() => void>();
	const self: LivingFeedLiveSource = {
		rows: getRows,
		subscribe(fn) {
			subs.add(fn);
			return () => {
				subs.delete(fn);
			};
		},
		notify() {
			for (const fn of Array.from(subs)) {
				try {
					fn();
				} catch (err) {
					console.error("living feed subscriber failed", err);
				}
			}
		},
		size: () => subs.size,
		register(rows) {
			if (rows.length > 0) liveByRows.set(rows, self);
		},
	};
	return self;
}

export function nextSinceMs(
	bursts: readonly EvalBurst[],
	fallbackMs: number,
	overlapMs: number = LIVING_FEED_OVERLAP_MS,
): number {
	let newest = -1;
	for (const b of bursts) {
		if (b.ts_ms > newest) newest = b.ts_ms;
	}
	if (newest < 0) return fallbackMs;
	return Math.max(0, newest - Math.max(0, overlapMs));
}

export function buildBackfillUrl(
	sinceMs: number,
	untilMs: number,
	limit: number = LIVING_FEED_LIMIT,
): string {
	const since = Math.max(0, Math.floor(sinceMs));
	const until = Math.max(since, Math.floor(untilMs));
	return `/api/json/graph/backfill?since_ms=${since}&until_ms=${until}&limit=${Math.max(1, Math.floor(limit))}`;
}

export function classifyFeedStatus(
	httpStatus: number,
): "ok" | "locked" | "error" {
	if (httpStatus === 401 || httpStatus === 403) {
		return "locked";
	}
	if (httpStatus >= 200 && httpStatus < 300) return "ok";
	return "error";
}

export function tailFrom(
	bursts: readonly EvalBurst[],
	tsMs: number,
): EvalBurst[] {
	if (bursts.length === 0) return [];
	let start = bursts.length;
	while (start > 0) {
		const row = bursts[start - 1];
		if (!row || row.ts_ms < tsMs) break;
		start--;
	}
	return start === 0 ? bursts.slice() : bursts.slice(start);
}

export function findBurstByKey(
	bursts: readonly EvalBurst[],
	key: string | undefined,
): EvalBurst | null {
	if (!key) return null;
	for (let i = bursts.length - 1; i >= 0; i--) {
		const b = bursts[i];
		if (!b) continue;
		if (b.audit_id === key) return b;
		if (`${b.ts_ms}:${b.tool}` === key) return b;
	}
	return null;
}

export interface LivingProjectRef {
	id: string;
	label: string;
}

export function pickRecentProjectIds(
	projects: readonly LivingProjectRef[],
	max: number = LIVING_TREES_MAX_PROJECTS,
): readonly LivingProjectRef[] {
	if (max <= 0) return [];
	const out: LivingProjectRef[] = [];
	for (const p of projects) {
		if (p.id === UNSPECIFIED_PROJECT_ID) continue;
		out.push(p);
		if (out.length >= max) break;
	}
	return out;
}

export function buildGraphTreeUrl(projectId: string): string {
	return `/api/json/graph/tree?project=${encodeURIComponent(projectId)}`;
}

export function parseGraphTreeResponse(
	projectId: string,
	label: string,
	body: unknown,
): LivingTreeSpec | null {
	if (!body || typeof body !== "object") return null;
	const files = (body as { files?: unknown }).files;
	if (!Array.isArray(files)) return null;
	const spec: LivingTreeSpec = {
		projectId,
		label,
		files: files.filter((f): f is string => typeof f === "string"),
	};
	const root = (body as { root?: unknown }).root;
	if (typeof root === "string" && root.length > 0) spec.root = root;
	return spec;
}

export function treeSpecEqual(a: LivingTreeSpec, b: LivingTreeSpec): boolean {
	if (a.projectId !== b.projectId || a.label !== b.label || a.root !== b.root) {
		return false;
	}
	if (a.files.length !== b.files.length) return false;
	for (let i = 0; i < a.files.length; i++) {
		if (a.files[i] !== b.files[i]) return false;
	}
	return true;
}

export function mergeLivingTrees(
	prev: readonly LivingTreeSpec[],
	fresh: readonly LivingTreeSpec[],
): readonly LivingTreeSpec[] {
	const prevById = new Map(prev.map((t) => [t.projectId, t] as const));
	const out = fresh.map((t) => {
		const old = prevById.get(t.projectId);
		return old && treeSpecEqual(old, t) ? old : t;
	});
	if (out.length === prev.length && out.every((t, i) => t === prev[i])) {
		return prev;
	}
	return out;
}

export interface UseLivingFeedOpts {
	enabled: boolean;
	signal: number;
	pollMs?: number;
	initialLookbackMs?: number;
	fetchTrees?: boolean;
}

const EMPTY: readonly EvalBurst[] = Object.freeze([]);

type FetchKind = "poll" | "doorbell";

type LocalFeedState = Omit<
	LivingFeedState,
	"sources" | "addPeer" | "removePeer" | "trees"
>;

const INITIAL_LOCAL: LocalFeedState = Object.freeze({
	bursts: EMPTY,
	status: "idle",
	message: null,
	lastOkMs: null,
	host: null,
	os: null,
	arch: null,
});

const EMPTY_TREES: readonly LivingTreeSpec[] = Object.freeze([]);

interface PeerRuntimeState {
	bursts: readonly EvalBurst[];
	status: LivingSourceStatus;
	lastError: string | null;
	lastOkAt: number | null;
	host?: string;
	os?: string;
	arch?: string;
}

export function localStatusToSourceStatus(
	status: LivingFeedStatus,
): LivingSourceStatus {
	if (status === "ok") return "ok";
	if (status === "locked") return "unauthorized";
	if (status === "error") return "error";
	return "unreachable";
}

interface LocalFetchCtx {
	lockedRef: { current: boolean };
	inflightRef: { current: AbortController | null };
	doorbellPendingRef: { current: boolean };
	mountedRef: { current: boolean };
	lastAttemptRef: { current: number };
	sinceRef: { current: number | null };
	localRef: { current: LocalFeedState };
	heldRef: { current: HeldRow[] };
	heldTimerRef: { current: (() => void) | null };
	consecutiveErrorsRef: { current: number };
	pacingRef: { current: FetchPacing };
	initialLookbackMs: number;
	publish(next: LocalFeedState, soft?: boolean): void;
	releaseHeld(all?: boolean): void;
	scheduleDoorbell(trailing: boolean): void;
}

function failFeed(
	c: LocalFetchCtx,
	status: LivingFeedStatus,
	message: string,
): void {
	const cur = c.localRef.current;
	if (cur.status === status && cur.message === message) return;
	c.publish({ ...cur, status, message });
}

function noteFeedFailure(c: LocalFetchCtx, message: string): void {
	c.consecutiveErrorsRef.current += 1;
	const persistent = c.consecutiveErrorsRef.current >= LIVING_FEED_ERROR_THRESHOLD;
	failFeed(c, persistent ? "error" : "reconnecting", message);
}

function updateHeldRows(c: LocalFetchCtx, planHeld: HeldRow[]): void {
	const holdChanged =
		planHeld.length !== c.heldRef.current.length ||
		planHeld.some((h, i) => h !== c.heldRef.current[i]);
	if (!holdChanged) return;
	c.heldRef.current = planHeld;
	if (c.heldTimerRef.current !== null) c.heldTimerRef.current();
	const first = c.heldRef.current[0];
	c.heldTimerRef.current = first
		? after(Math.max(0, first.at - monoNow()), c.releaseHeld)
		: null;
}

function backfillRows(body: LivingBackfillEnvelope): EvalBurst[] {
	return Array.isArray(body.bursts)
		? tagBurstsWithSource(body.bursts, body.host ?? "local", body.os)
		: [];
}

function applyBackfill(
	c: LocalFetchCtx,
	body: LivingBackfillEnvelope,
	rows: EvalBurst[],
	when: { now: number; since: number; isFirst: boolean },
): void {
	const t = Date.now();
	const tm = monoNow();
	const cur = c.localRef.current;

	const plan = planFeedRelease({
		rows,
		held: c.heldRef.current,
		known:
			rows.length > 0 ? new Set(cur.bursts.map(livingBurstKey)) : new Set<string>(),
		now: when.now,
		t: tm,
		isFirst: when.isFirst,
	});
	const immediate = plan.immediate;
	updateHeldRows(c, plan.held);

	const merged =
		immediate.length > 0
			? mergeLivingBursts(cur.bursts, immediate, {
					maxRows: LIVING_FEED_MAX_ROWS,
				})
			: cur.bursts;
	c.sinceRef.current = nextSinceMs(merged, when.since);
	const host = body.host ?? cur.host;
	const os = body.os ?? cur.os;
	const arch = body.arch ?? cur.arch;
	const commit = planOkCommit(cur, { merged, host, os, arch, t });
	if (commit) {
		c.publish(
			{
				bursts: merged,
				status: "ok",
				message: null,
				lastOkMs: t,
				host,
				os,
				arch,
			},
			commit.soft,
		);
	}
}

async function fetchAndApply(
	c: LocalFetchCtx,
	controller: AbortController,
	when: { now: number; since: number; isFirst: boolean },
	flags: { ok: boolean },
): Promise<void> {
	const res = await fetch(buildBackfillUrl(when.since, when.now), {
		credentials: "same-origin",
		signal: controller.signal,
	});
	const cls = classifyFeedStatus(res.status);
	if (cls === "locked") {
		await publishLockedFeed(res, {
			locked: c.lockedRef,
			mounted: c.mountedRef,
			local: c.localRef,
			publish: c.publish,
		});
		return;
	}
	if (cls === "error") {
		if (!c.mountedRef.current) return;
		noteFeedFailure(c, `graph feed HTTP ${res.status}`);
		return;
	}

	const body = (await res.json()) as LivingBackfillEnvelope;
	const rows = backfillRows(body);
	if (!c.mountedRef.current) return;
	c.consecutiveErrorsRef.current = 0;
	flags.ok = true;
	applyBackfill(c, body, rows, when);
}

function fetchIsBlocked(kind: FetchKind, c: LocalFetchCtx): boolean {
	if (c.lockedRef.current) return true;
	if (c.inflightRef.current) {
		if (kind === "doorbell") c.doorbellPendingRef.current = true;
		return true;
	}
	if (pageHidden()) return true;

	const mono = monoNow();
	const gapApplies = kind === "poll" || c.consecutiveErrorsRef.current > 0;
	if (gapApplies && mono - c.lastAttemptRef.current < LIVING_FEED_MIN_GAP_MS) {
		return true;
	}
	c.lastAttemptRef.current = mono;
	return false;
}

async function runFetchDelta(kind: FetchKind, c: LocalFetchCtx): Promise<void> {
	if (fetchIsBlocked(kind, c)) return;
	const now = Date.now();

	const isFirst = c.sinceRef.current === null;
	const since = c.sinceRef.current ?? now - c.initialLookbackMs;
	const controller = new AbortController();
	c.inflightRef.current = controller;
	const startedAt = monoNow();
	if (c.localRef.current.status === "idle") {
		c.publish({ ...c.localRef.current, status: "loading" });
	}

	const flags = { ok: false };
	try {
		await fetchAndApply(c, controller, { now, since, isFirst }, flags);
	} catch (err) {
		if (controller.signal.aborted || !c.mountedRef.current) return;
		noteFeedFailure(c, err instanceof Error ? err.message : "graph feed failed");
	} finally {
		finishFetch(c, controller, kind, startedAt, flags.ok);
	}
}

function finishFetch(
	c: LocalFetchCtx,
	controller: AbortController,
	kind: FetchKind,
	startedAt: number,
	ok: boolean,
): void {
	if (c.inflightRef.current === controller) c.inflightRef.current = null;
	noteFetchEnd(c.pacingRef, kind, startedAt, ok, controller.signal);
	if (c.doorbellPendingRef.current) {
		c.doorbellPendingRef.current = false;
		if (!controller.signal.aborted && c.mountedRef.current) {
			c.scheduleDoorbell(true);
		}
	}
}

type PeerRuntimeMap = ReadonlyMap<string, PeerRuntimeState>;

interface PeerFetchCtx {
	mountedRef: { current: boolean };
	setPeerRuntime(update: (prev: PeerRuntimeMap) => PeerRuntimeMap): void;
	peerInflightRef: { current: Map<string, AbortController> };
	peerLastAttemptRef: { current: Map<string, number> };
	peerSinceRef: { current: Map<string, number> };
	initialLookbackMs: number;
}

function peerIdentityFields(
	host: string | undefined,
	os: string | undefined,
	arch: string | undefined,
): { host?: string; os?: string; arch?: string } {
	return {
		...(host !== undefined ? { host } : {}),
		...(os !== undefined ? { os } : {}),
		...(arch !== undefined ? { arch } : {}),
	};
}

function peerErrorUpdater(
	peerId: string,
	status: LivingSourceStatus,
	lastError: string,
): (prev: PeerRuntimeMap) => PeerRuntimeMap {
	return (prev) => {
		const next = new Map(prev);
		const old = next.get(peerId);
		next.set(peerId, {
			bursts: old?.bursts ?? EMPTY,
			status,
			lastError,
			lastOkAt: old?.lastOkAt ?? null,
			...peerIdentityFields(old?.host, old?.os, old?.arch),
		});
		return next;
	};
}

function peerPollIsQuiet(
	old: PeerRuntimeState | undefined,
	merged: readonly EvalBurst[],
	ident: { host?: string | undefined; os?: string | undefined; arch?: string | undefined },
): boolean {
	return (
		old !== undefined &&
		merged === old.bursts &&
		old.status === "ok" &&
		old.lastError === null &&
		old.lastOkAt !== null &&
		Date.now() - old.lastOkAt < LIVING_FEED_STATE_REFRESH_MS &&
		ident.host === old.host &&
		ident.os === old.os &&
		ident.arch === old.arch
	);
}

function peerOkUpdater(
	c: PeerFetchCtx,
	peer: LivingPeer,
	body: LivingBackfillEnvelope,
	rows: EvalBurst[],
	since: number,
): (prev: PeerRuntimeMap) => PeerRuntimeMap {
	return (prev) => {
		const next = new Map(prev);
		const old = next.get(peer.id);
		const merged = mergePeerRows(old, rows);
		c.peerSinceRef.current.set(peer.id, nextSinceMs(merged, since));
		const ident = {
			host: body.host ?? old?.host,
			os: body.os ?? old?.os,
			arch: body.arch ?? old?.arch,
		};
		if (peerPollIsQuiet(old, merged, ident)) return prev;
		next.set(peer.id, {
			bursts: merged,
			status: "ok",
			lastError: null,
			lastOkAt: Date.now(),
			...peerIdentityFields(ident.host, ident.os, ident.arch),
		});
		return next;
	};
}

function mergePeerRows(
	old: PeerRuntimeState | undefined,
	rows: EvalBurst[],
): readonly EvalBurst[] {
	const base = old?.bursts ?? EMPTY;
	if (rows.length === 0) return base;
	return mergeLivingBursts(base, rows, { maxRows: LIVING_FEED_MAX_ROWS });
}

function peerFailureText(err: unknown, aborted: boolean): string {
	if (aborted) return "peer request timed out";
	return err instanceof Error ? err.message : "peer request failed";
}

async function fetchPeerPage(
	c: PeerFetchCtx,
	peer: LivingPeer,
	controller: AbortController,
	now: number,
	since: number,
	setPeerError: (status: LivingSourceStatus, lastError: string) => void,
): Promise<void> {
	const url = peer.baseUrl + buildBackfillUrl(since, now);
	const headers: Record<string, string> = {};
	if (peer.token) headers.Authorization = `Bearer ${peer.token}`;
	const res = await fetch(url, { headers, signal: controller.signal });
	const cls = classifyPeerHttpStatus(res.status);
	if (cls !== "ok") {
		setPeerError(cls, `peer HTTP ${res.status}`);
		return;
	}

	const body = (await res.json()) as LivingBackfillEnvelope;
	const rows = Array.isArray(body.bursts)
		? tagBurstsWithSource(body.bursts, body.host ?? peer.label ?? peer.id, body.os)
		: [];
	if (!c.mountedRef.current) return;
	c.setPeerRuntime(peerOkUpdater(c, peer, body, rows, since));
}

async function runFetchPeerDelta(peer: LivingPeer, c: PeerFetchCtx): Promise<void> {
	if (pageHidden()) return;
	if (c.peerInflightRef.current.get(peer.id)) return;

	const now = Date.now();
	const mono = monoNow();
	const lastAttempt =
		c.peerLastAttemptRef.current.get(peer.id) ?? Number.NEGATIVE_INFINITY;
	if (mono - lastAttempt < LIVING_FEED_MIN_GAP_MS) return;
	c.peerLastAttemptRef.current.set(peer.id, mono);

	const since = c.peerSinceRef.current.get(peer.id) ?? now - c.initialLookbackMs;
	const controller = new AbortController();
	c.peerInflightRef.current.set(peer.id, controller);
	const cancelTimeout = after(LIVING_PEER_FETCH_TIMEOUT_MS, () =>
		controller.abort(),
	);

	const setPeerError = (status: LivingSourceStatus, lastError: string): void => {
		if (!c.mountedRef.current) return;
		c.setPeerRuntime(peerErrorUpdater(peer.id, status, lastError));
	};

	try {
		await fetchPeerPage(c, peer, controller, now, since, setPeerError);
	} catch (err) {
		if (!c.mountedRef.current) return;
		setPeerError("unreachable", peerFailureText(err, controller.signal.aborted));
	} finally {
		cancelTimeout();
		if (c.peerInflightRef.current.get(peer.id) === controller) {
			c.peerInflightRef.current.delete(peer.id);
		}
	}
}

interface TreesFetchCtx {
	lockedRef: { current: boolean };
	treesInflightRef: { current: AbortController | null };
	mountedRef: { current: boolean };
	localRef: { current: LocalFeedState };
	setTrees(update: readonly LivingTreeSpec[] | ((prev: readonly LivingTreeSpec[]) => readonly LivingTreeSpec[])): void;
	publish(next: LocalFeedState, soft?: boolean): void;
}

async function fetchOneTree(
	p: LivingProjectRef,
	signal: AbortSignal,
): Promise<LivingTreeSpec | null> {
	try {
		const r = await fetch(buildGraphTreeUrl(p.id), {
			credentials: "same-origin",
			signal,
		});
		if (!r.ok) return null;
		const treeBody: unknown = await r.json();
		return parseGraphTreeResponse(p.id, p.label, treeBody);
	} catch {
		return null;
	}
}

async function runFetchTrees(c: TreesFetchCtx): Promise<void> {
	if (c.lockedRef.current) return;
	if (c.treesInflightRef.current) return;
	if (pageHidden()) return;

	const controller = new AbortController();
	c.treesInflightRef.current = controller;
	try {
		const res = await fetch("/api/json/projects", {
			credentials: "same-origin",
			signal: controller.signal,
		});
		const listed = await readTreeCandidates(res, async (locked) => {
			c.setTrees(EMPTY_TREES);
			await publishLockedFeed(locked, {
				locked: c.lockedRef,
				mounted: c.mountedRef,
				local: c.localRef,
				publish: c.publish,
			});
		});
		if (listed === null) return;
		const candidates = pickRecentProjectIds(listed);

		const settled = await Promise.all(
			candidates.map((p) => fetchOneTree(p, controller.signal)),
		);

		if (!c.mountedRef.current || controller.signal.aborted || c.lockedRef.current) {
			return;
		}
		const fresh = settled.filter((t): t is LivingTreeSpec => t !== null);
		c.setTrees((prev) => mergeLivingTrees(prev, fresh));
	} catch {
	} finally {
		if (c.treesInflightRef.current === controller) c.treesInflightRef.current = null;
	}
}

function newPeerId(): string {
	return typeof crypto !== "undefined" && typeof crypto.randomUUID === "function"
		? crypto.randomUUID()
		: `peer-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
}

function buildSources(
	state: LocalFeedState,
	peers: readonly LivingPeer[],
	peerRuntime: PeerRuntimeMap,
): readonly LivingSourceState[] {
	return [
		localSourceOf(state),
		...peers.map((p) => peerSourceOf(p, peerRuntime.get(p.id))),
	];
}

function localSourceOf(state: LocalFeedState): LivingSourceState {
	return {
		id: "local",
		kind: "local",
		label: "local",
		...(state.host != null ? { host: state.host } : {}),
		...(state.os != null ? { os: state.os } : {}),
		...(state.arch != null ? { arch: state.arch } : {}),
		status: localStatusToSourceStatus(state.status),
		lastError: state.message,
		lastOkAt: state.lastOkMs,
	};
}

function peerSourceOf(
	p: LivingPeer,
	rt: PeerRuntimeState | undefined,
): LivingSourceState {
	if (!rt) {
		return {
			id: p.id,
			kind: "peer",
			label: p.label ?? p.id,
			baseUrl: p.baseUrl,
			status: "unreachable",
			lastError: null,
			lastOkAt: null,
		};
	}
	return {
		id: p.id,
		kind: "peer",
		label: p.label ?? p.id,
		baseUrl: p.baseUrl,
		...peerIdentityFields(rt.host, rt.os, rt.arch),
		status: rt.status,
		lastError: rt.lastError,
		lastOkAt: rt.lastOkAt,
	};
}

function teardownLocalPoll(
	c: LocalFetchCtx,
	doorbellTimerRef: { current: (() => void) | null },
	flushTimerRef: { current: (() => void) | null },
	flush: () => void,
): void {
	c.inflightRef.current?.abort();
	c.inflightRef.current = null;
	if (doorbellTimerRef.current !== null) doorbellTimerRef.current();
	doorbellTimerRef.current = null;
	c.doorbellPendingRef.current = false;
	if (c.heldTimerRef.current !== null) c.heldTimerRef.current();
	c.releaseHeld(true);
	if (flushTimerRef.current !== null) flush();
}

function splitHeldRows(
	held: readonly HeldRow[],
	now: number,
	all: boolean,
): { due: EvalBurst[]; rest: HeldRow[] } {
	const due: EvalBurst[] = [];
	const rest: HeldRow[] = [];
	for (const h of held) {
		if (rest.length === 0 && (all || h.at <= now)) due.push(h.row);
		else rest.push(h);
	}
	return { due, rest };
}

interface ReleaseCtx {
	heldRef: { current: HeldRow[] };
	heldTimerRef: { current: (() => void) | null };
	mountedRef: { current: boolean };
	localRef: { current: LocalFeedState };
	sinceRef: { current: number | null };
	publish(next: LocalFeedState, soft?: boolean): void;
	release(all?: boolean): void;
}

function runReleaseHeld(all: boolean, c: ReleaseCtx): void {
	c.heldTimerRef.current = null;
	if (!c.mountedRef.current) return;
	const { due, rest } = splitHeldRows(c.heldRef.current, monoNow(), all);
	c.heldRef.current = rest;
	if (due.length > 0) {
		const cur = c.localRef.current;
		const merged = mergeLivingBursts(cur.bursts, due, {
			maxRows: LIVING_FEED_MAX_ROWS,
		});
		if (merged !== cur.bursts) {
			c.sinceRef.current = nextSinceMs(merged, c.sinceRef.current ?? 0);
			c.publish({ ...cur, bursts: merged }, true);
		}
	}
	const next = rest[0];
	if (next) {
		c.heldTimerRef.current = after(
			Math.max(0, next.at - monoNow()),
			c.release,
		);
	}
}

function useLocalPoll(args: {
	enabled: boolean;
	pollMs: number;
	fetchDelta: (kind?: FetchKind) => Promise<void>;
	ctx: LocalFetchCtx;
	doorbellTimerRef: { current: (() => void) | null };
	flushTimerRef: { current: (() => void) | null };
	flush: () => void;
	releaseHeld: (all?: boolean) => void;
}): void {
	const { enabled, pollMs, fetchDelta, ctx, doorbellTimerRef, flushTimerRef, flush, releaseHeld } =
		args;
	useEffect(() => {
		if (!enabled) return undefined;
		void fetchDelta();
		const pollPeriodMs = Math.max(500, pollMs);
		const id = setInterval(() => {
			runPollTick(ctx.pacingRef.current, monoNow(), pollPeriodMs, fetchDelta);
		}, pollPeriodMs);
		const onVisible = (): void => {
			if (!document.hidden) void fetchDelta();
		};
		document.addEventListener("visibilitychange", onVisible);
		return () => {
			clearInterval(id);
			document.removeEventListener("visibilitychange", onVisible);
			teardownLocalPoll(ctx, doorbellTimerRef, flushTimerRef, flush);
		};
	}, [enabled, pollMs, fetchDelta, releaseHeld, flush]);
}

function usePeerPolling(args: {
	enabled: boolean;
	pollMs: number;
	signal: number;
	peers: readonly LivingPeer[];
	fetchPeerDelta: (peer: LivingPeer) => Promise<void>;
	peerInflightRef: { current: Map<string, AbortController> };
}): void {
	usePeerIntervalPoll(args);
	usePeerDoorbell(args);
}

function usePeerIntervalPoll(args: {
	enabled: boolean;
	pollMs: number;
	peers: readonly LivingPeer[];
	fetchPeerDelta: (peer: LivingPeer) => Promise<void>;
	peerInflightRef: { current: Map<string, AbortController> };
}): void {
	const { enabled, pollMs, peers, fetchPeerDelta, peerInflightRef } = args;
	useEffect(() => {
		if (!enabled || peers.length === 0) return undefined;
		const run = (): void => {
			for (const p of peers) void fetchPeerDelta(p);
		};
		run();
		const id = setInterval(run, Math.max(500, pollMs));
		const onVisible = (): void => {
			if (!document.hidden) run();
		};
		document.addEventListener("visibilitychange", onVisible);
		return () => {
			clearInterval(id);
			document.removeEventListener("visibilitychange", onVisible);
			for (const p of peers) {
				peerInflightRef.current.get(p.id)?.abort();
				peerInflightRef.current.delete(p.id);
			}
		};
	}, [enabled, pollMs, peers, fetchPeerDelta]);
}

function usePeerDoorbell(args: {
	enabled: boolean;
	signal: number;
	peers: readonly LivingPeer[];
	fetchPeerDelta: (peer: LivingPeer) => Promise<void>;
}): void {
	const { enabled, signal, peers, fetchPeerDelta } = args;
	useEffect(() => {
		if (!enabled || peers.length === 0) return;
		for (const p of peers) void fetchPeerDelta(p);
	}, [enabled, signal, peers, fetchPeerDelta]);
}

function useTreesPolling(args: {
	enabled: boolean;
	treesWanted: boolean;
	fetchTrees: () => Promise<void>;
	treesInflightRef: { current: AbortController | null };
}): void {
	const { enabled, treesWanted, fetchTrees, treesInflightRef } = args;
	useEffect(() => {
		if (!enabled || !treesWanted) return undefined;
		void fetchTrees();
		const id = setInterval(() => {
			void fetchTrees();
		}, LIVING_TREES_REFRESH_MS);
		const onVisible = (): void => {
			if (!document.hidden) void fetchTrees();
		};
		document.addEventListener("visibilitychange", onVisible);
		return () => {
			clearInterval(id);
			document.removeEventListener("visibilitychange", onVisible);
			treesInflightRef.current?.abort();
			treesInflightRef.current = null;
		};
	}, [enabled, treesWanted, fetchTrees]);
}

function addPeerTo(
	peers: readonly LivingPeer[],
	input: { label?: string; baseUrl: string; token?: string },
	setPeers: (next: readonly LivingPeer[]) => void,
): PeerValidationError[] {
	const id = newPeerId();
	const errors = validatePeer({ id, baseUrl: input.baseUrl }, peers);
	if (errors.length > 0) return errors;
	const candidate: LivingPeer = { id, baseUrl: input.baseUrl };
	if (input.label) candidate.label = input.label;
	if (input.token) candidate.token = input.token;
	const next = peers.length >= LIVING_PEERS_MAX ? peers : [...peers, candidate];
	setPeers(next);
	savePeers(next);
	return [];
}

interface PublishCtx {
	localRef: { current: LocalFeedState };
	live: LivingFeedLiveSource;
	lastFlushRef: { current: number };
	flushTimerRef: { current: (() => void) | null };
	flush: () => void;
}

function publishLocal(next: LocalFeedState, soft: boolean, c: PublishCtx): void {
	const grew = next.bursts !== c.localRef.current.bursts;
	c.localRef.current = next;
	if (grew) c.live.notify();
	const windowMs =
		c.live.size() > 0
			? LIVING_FEED_LIVE_PUBLISH_WINDOW_MS
			: LIVING_FEED_PUBLISH_WINDOW_MS;
	const wait = soft ? publishWaitMs(c.lastFlushRef.current, monoNow(), windowMs) : 0;
	if (wait <= 0) {
		c.flush();
		return;
	}
	if (c.flushTimerRef.current === null) {
		c.flushTimerRef.current = after(wait, c.flush);
	}
}

function forgetPeer(
	id: string,
	c: {
		peerInflightRef: { current: Map<string, AbortController> };
		peerSinceRef: { current: Map<string, number> };
		peerLastAttemptRef: { current: Map<string, number> };
		setPeerRuntime(update: (prev: PeerRuntimeMap) => PeerRuntimeMap): void;
	},
): void {
	c.peerInflightRef.current.get(id)?.abort();
	c.peerInflightRef.current.delete(id);
	c.peerSinceRef.current.delete(id);
	c.peerLastAttemptRef.current.delete(id);
	c.setPeerRuntime((prev) => {
		if (!prev.has(id)) return prev;
		const next = new Map(prev);
		next.delete(id);
		return next;
	});
}

function fanInBursts(
	localBursts: readonly EvalBurst[],
	peers: readonly LivingPeer[],
	peerRuntime: PeerRuntimeMap,
): readonly EvalBurst[] {
	if (peers.length === 0) return localBursts;
	const lists: (readonly EvalBurst[])[] = [localBursts];
	for (const p of peers) {
		const rt = peerRuntime.get(p.id);
		if (rt && rt.bursts.length > 0) lists.push(rt.bursts);
	}
	return mergeBursts(lists, { maxRows: LIVING_FEED_MAX_ROWS });
}

export function useLivingFeed(opts: UseLivingFeedOpts): LivingFeedState {
	const {
		enabled,
		signal,
		pollMs = LIVING_FEED_POLL_MS,
		initialLookbackMs = LIVING_FEED_INITIAL_LOOKBACK_MS,
		fetchTrees: treesWanted = true,
	} = opts;

	const [state, setState] = useState<LocalFeedState>(INITIAL_LOCAL);
	const localRef = useRef<LocalFeedState>(INITIAL_LOCAL);
	const mountedRef = useRef(true);
	const lastFlushRef = useRef(Number.NEGATIVE_INFINITY);
	const flushTimerRef = useRef<(() => void) | null>(null);
	const liveRef = useRef<LivingFeedLiveSource | null>(null);
	if (liveRef.current === null) {
		liveRef.current = createLivingFeedLive(() => localRef.current.bursts);
	}
	const live = liveRef.current;
	const flush = useCallback((): void => {
		if (flushTimerRef.current !== null) flushTimerRef.current();
		flushTimerRef.current = null;
		lastFlushRef.current = monoNow();
		if (!mountedRef.current) return;
		live.register(localRef.current.bursts);
		setState(localRef.current);
	}, [live]);
	const publish = useCallback(
		(next: LocalFeedState, soft = false): void =>
			publishLocal(next, soft, { localRef, live, lastFlushRef, flushTimerRef, flush }),
		[flush, live],
	);

	const sinceRef = useRef<number | null>(null);
	const inflightRef = useRef<AbortController | null>(null);
	const lastAttemptRef = useRef(Number.NEGATIVE_INFINITY);
	const lockedRef = useRef(false);
	const doorbellTimerRef = useRef<(() => void) | null>(null);
	const doorbellPendingRef = useRef(false);
	const pacingRef = useRef<FetchPacing>(INITIAL_FETCH_PACING);
	const signalSeenRef = useRef(signal);
	const heldRef = useRef<HeldRow[]>([]);
	const heldTimerRef = useRef<(() => void) | null>(null);
	const fetchDeltaRef = useRef<(kind?: FetchKind) => Promise<void>>(
		async () => undefined,
	);
	const consecutiveErrorsRef = useRef(0);

	const [peers, setPeers] = useState<readonly LivingPeer[]>(() => loadPeers());
	const [peerRuntime, setPeerRuntime] = useState<PeerRuntimeMap>(
		() => new Map(),
	);
	const peerSinceRef = useRef<Map<string, number>>(new Map());
	const peerInflightRef = useRef<Map<string, AbortController>>(new Map());
	const peerLastAttemptRef = useRef<Map<string, number>>(new Map());

	const [trees, setTrees] = useState<readonly LivingTreeSpec[]>(EMPTY_TREES);
	const treesInflightRef = useRef<AbortController | null>(null);

	useEffect(() => {
		mountedRef.current = true;
		return () => {
			mountedRef.current = false;
			if (flushTimerRef.current !== null) flushTimerRef.current();
			flushTimerRef.current = null;
		};
	}, []);

	const releaseHeld: (all?: boolean) => void = useCallback(
		(all = false): void =>
			runReleaseHeld(all, {
				heldRef,
				heldTimerRef,
				mountedRef,
				localRef,
				sinceRef,
				publish,
				release: releaseHeld,
			}),
		[publish],
	);

	const scheduleDoorbell = useCallback((trailing: boolean): void => {
		if (lockedRef.current || doorbellTimerRef.current !== null) return;
		armDoorbell(doorbellTimerRef, pacingRef, fetchDeltaRef, trailing);
	}, []);

	const localCtx: LocalFetchCtx = {
		lockedRef,
		inflightRef,
		doorbellPendingRef,
		mountedRef,
		lastAttemptRef,
		sinceRef,
		localRef,
		heldRef,
		heldTimerRef,
		consecutiveErrorsRef,
		pacingRef,
		initialLookbackMs,
		publish,
		releaseHeld,
		scheduleDoorbell,
	};

	const fetchDelta = useCallback(
		(kind: FetchKind = "poll"): Promise<void> => runFetchDelta(kind, localCtx),
		[initialLookbackMs, publish, releaseHeld, scheduleDoorbell],
	);
	fetchDeltaRef.current = fetchDelta;

	useLocalPoll({
		enabled,
		pollMs,
		fetchDelta,
		ctx: localCtx,
		doorbellTimerRef,
		flushTimerRef,
		flush,
		releaseHeld,
	});

	useEffect(() => {
		if (!enabled) return;
		if (signalSeenRef.current === signal) return;
		signalSeenRef.current = signal;
		scheduleDoorbell(false);
	}, [enabled, signal, scheduleDoorbell]);

	const fetchPeerDelta = useCallback(
		(peer: LivingPeer): Promise<void> =>
			runFetchPeerDelta(peer, {
				mountedRef,
				setPeerRuntime,
				peerInflightRef,
				peerLastAttemptRef,
				peerSinceRef,
				initialLookbackMs,
			}),
		[initialLookbackMs],
	);

	usePeerPolling({ enabled, pollMs, signal, peers, fetchPeerDelta, peerInflightRef });

	const fetchTrees = useCallback(
		(): Promise<void> =>
			runFetchTrees({
				lockedRef,
				treesInflightRef,
				mountedRef,
				localRef,
				setTrees,
				publish,
			}),
		[publish],
	);

	useTreesPolling({ enabled, treesWanted, fetchTrees, treesInflightRef });

	const addPeer = useCallback(
		(input: {
			label?: string;
			baseUrl: string;
			token?: string;
		}): PeerValidationError[] => addPeerTo(peers, input, setPeers),
		[peers],
	);

	const removePeer = useCallback((id: string): void => {
		setPeers((prev) => {
			const next = prev.filter((p) => p.id !== id);
			savePeers(next);
			return next;
		});
		forgetPeer(id, {
			peerInflightRef,
			peerSinceRef,
			peerLastAttemptRef,
			setPeerRuntime,
		});
	}, []);

	const sources = useMemo<readonly LivingSourceState[]>(
		() => buildSources(state, peers, peerRuntime),
		[
			state.host,
			state.os,
			state.arch,
			state.status,
			state.message,
			state.lastOkMs,
			peers,
			peerRuntime,
		],
	);

	const bursts = useMemo<readonly EvalBurst[]>(
		() => fanInBursts(state.bursts, peers, peerRuntime),
		[state.bursts, peers, peerRuntime],
	);

	return { ...state, bursts, sources, trees, addPeer, removePeer };
}
