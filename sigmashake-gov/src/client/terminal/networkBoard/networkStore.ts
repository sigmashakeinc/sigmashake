import {csrfHeaders} from "../../lib/csrf";
import {after} from "../../lib/timers";
import {batchResultProblem, buildBatchBody, type BatchResultLike} from "../../lib/allowlist-manager-state";
import type {DomainPattern} from "../../lib/domain-pattern";
import type {VisibilitySource} from "../useFactoryMetrics";
import {
  type ActivityItem,
  type DomainRow,
  type HostSource,
  type RecentHost,
  NETWORK_ASK_RULE_IDS,
  decodeActivity,
  decodeAllowlist,
  findExisting,
  isAllowed,
  isRecord,
  recentHosts,
  ruleIdConflict,
  sortRows,
} from "./networkModel";

export const ALLOWLIST_URL = "/api/json/allowlist";
export const BATCH_URL = "/api/allowlist/batch";
export const REVOKE_URL = "/api/allowlist/revoke";
export const activityUrl = (ruleId: string): string =>
  `/api/json/allowlist/recent-asks?rule_id=${encodeURIComponent(ruleId)}`;
export const NETWORK_POLL_MS = 30_000;
export const NETWORK_TIMEOUT_MS = 4_000;
export const NETWORK_TTL_MS = 15_000;
export const NOTICE_MS = 6_000;

export type ProblemKind =
  | "auth"
  | "forbidden"
  | "csrf"
  | "rejected"
  | "not-found"
  | "busy"
  | "server"
  | "timeout"
  | "network"
  | "bad-response";

export interface Problem {
  readonly kind: ProblemKind;
  readonly message: string;
}

const MAX_TEXT = 200;

export const BAD_RESPONSE: Problem = {kind: "bad-response", message: "Unexpected answer from ssg."};

function parseJson(text: string): unknown {
  try {
    return JSON.parse(text);
  } catch {
    return null;
  }
}

function cut(text: string): string {
  return text.length > MAX_TEXT ? text.slice(0, MAX_TEXT) : text;
}

function serverText(bodyText: string): string {
  const body = parseJson(bodyText);
  const field = isRecord(body) ? body["error"] : undefined;
  return cut((typeof field === "string" ? field : bodyText).trim());
}

function rejected(bodyText: string): Problem {
  const text = serverText(bodyText);
  return {kind: "rejected", message: text === "" ? "Rejected by ssg." : `Rejected: ${text}`};
}

export function problemFromResponse(status: number, bodyText: string): Problem {
  switch (status) {
    case 401:
      return {kind: "auth", message: "Sign in to the dashboard. On this machine run `ssg dashboard open`."};
    case 403:
      return bodyText.includes("CSRF")
        ? {kind: "csrf", message: "Your session expired. Reload the page and try again."}
        : {kind: "forbidden", message: "Access denied."};
    case 400:
    case 422:
      return rejected(bodyText);
    case 404:
      return {kind: "not-found", message: "Not available in this ssg version."};
    case 503:
      return {kind: "busy", message: "The allowlist file is busy. Try again."};
    default:
      return status >= 500
        ? {kind: "server", message: `Server error (HTTP ${status}). Try again.`}
        : {kind: "server", message: `HTTP ${status}`};
  }
}

export function problemFromThrow(aborted: boolean): Problem {
  return aborted
    ? {kind: "timeout", message: "ssg did not answer within 4 s."}
    : {kind: "network", message: "Cannot reach ssg."};
}

export interface Notice {
  readonly tone: "ok" | "warn" | "error";
  readonly text: string;
}

export interface NetworkSnapshot {
  readonly rows: readonly DomainRow[] | null;
  readonly recent: readonly RecentHost[];
  readonly problem: Problem | null;
  readonly recentProblem: Problem | null;
  readonly loading: boolean;
  readonly pending: ReadonlySet<string>;
  readonly notice: Notice | null;
}

export interface MutationResult {
  readonly ok: boolean;
  readonly notice: Notice;
}

export interface RefreshOptions {
  readonly activity?: boolean;
  readonly force?: boolean;
}

export interface NetworkStore {
  subscribe(listener: () => void): () => void;
  getSnapshot(): NetworkSnapshot;
  refresh(options?: RefreshOptions): Promise<void>;
  watch(): () => void;
  allow(pattern: DomainPattern, source?: HostSource): Promise<MutationResult>;
  remove(row: DomainRow): Promise<MutationResult>;
  clearNotice(): void;
}

export interface NetworkStoreOptions {
  fetchImpl?: typeof fetch;
  visibility?: VisibilitySource;
  pollMs?: number;
  timeoutMs?: number;
  ttlMs?: number;
  noticeMs?: number;
  now?: () => number;
}

const INITIAL: NetworkSnapshot = {
  rows: null,
  recent: [],
  problem: null,
  recentProblem: null,
  loading: false,
  pending: new Set<string>(),
  notice: null,
};

interface Plan {
  readonly rows: boolean;
  readonly activity: boolean;
}

interface Queued {
  activity: boolean;
  force: boolean;
  readonly promise: Promise<void>;
  readonly resolve: () => void;
}

interface StoreState {
  readonly options: NetworkStoreOptions;
  readonly pollMs: number;
  readonly timeoutMs: number;
  readonly ttlMs: number;
  readonly noticeMs: number;
  readonly now: () => number;
  readonly listeners: Set<() => void>;
  readonly readControllers: Set<AbortController>;
  readonly onVisibility: () => void;
  snapshot: NetworkSnapshot;
  items: readonly ActivityItem[];
  rowsAt: number | null;
  rowsGen: number;
  activityAt: number | null;
  generation: number;
  inFlight: Promise<void> | null;
  inFlightActivity: boolean;
  queued: Queued | null;
  watchers: number;
  source: VisibilitySource | null;
  timer: (() => void) | null;
  noticeTimer: (() => void) | null;
}

function publish(state: StoreState, patch: Partial<NetworkSnapshot>): void {
  state.snapshot = {...state.snapshot, ...patch};
  for (const listener of [...state.listeners]) listener();
}

type Raw =
  | {readonly kind: "response"; readonly status: number; readonly text: string}
  | {readonly kind: "problem"; readonly problem: Problem};

interface CallInit {
  readonly method: "GET" | "POST";
  readonly body?: string;
  readonly tracked: boolean;
}

async function call(state: StoreState, url: string, init: CallInit): Promise<Raw> {
  const own = new AbortController();
  if (init.tracked) state.readControllers.add(own);
  const cancelTimeout = after(state.timeoutMs, () => own.abort());
  try {
    const response = await (state.options.fetchImpl ?? fetch)(url, {
      method: init.method,
      headers: {
        Accept: "application/json",
        ...(init.body === undefined ? {} : {"Content-Type": "application/json"}),
        ...csrfHeaders(),
      },
      ...(init.body === undefined ? {} : {body: init.body}),
      signal: own.signal,
    });
    return {kind: "response", status: response.status, text: await response.text()};
  } catch {
    return {kind: "problem", problem: problemFromThrow(own.signal.aborted)};
  } finally {
    cancelTimeout();
    state.readControllers.delete(own);
  }
}

const isSuccess = (status: number): boolean => status >= 200 && status < 300;

type Fetched<T> = {readonly ok: true; readonly value: T} | {readonly ok: false; readonly problem: Problem};

async function read<T>(state: StoreState, url: string, decode: (body: unknown) => T | null): Promise<Fetched<T>> {
  const raw = await call(state, url, {method: "GET", tracked: true});
  if (raw.kind === "problem") return {ok: false, problem: raw.problem};
  if (!isSuccess(raw.status)) return {ok: false, problem: problemFromResponse(raw.status, raw.text)};
  const value = decode(parseJson(raw.text));
  return value === null ? {ok: false, problem: BAD_RESPONSE} : {ok: true, value};
}

function isFresh(state: StoreState, at: number | null): boolean {
  return at !== null && state.now() - at < state.ttlMs;
}

function planRead(state: StoreState, activity: boolean, force: boolean): Plan | null {
  const rows = force || !isFresh(state, state.rowsAt);
  const wantActivity = activity && (force || !isFresh(state, state.activityAt));
  return rows || wantActivity ? {rows, activity: wantActivity} : null;
}

function firstProblem(results: readonly Fetched<unknown>[]): Problem | null {
  for (const result of results) if (!result.ok) return result.problem;
  return null;
}

function applyRows(state: StoreState, result: Fetched<DomainRow[]>, gen: number): Partial<NetworkSnapshot> {
  if (!result.ok) return {problem: result.problem};
  state.rowsAt = state.now();
  state.rowsGen = gen;
  return {rows: sortRows(result.value), problem: null};
}

function applyActivity(state: StoreState, results: readonly Fetched<ActivityItem[]>[]): Partial<NetworkSnapshot> {
  const problem = firstProblem(results);
  if (problem !== null) {
    state.items = [];
    state.activityAt = null;
    return {recentProblem: problem};
  }
  state.items = results.flatMap((result) => (result.ok ? result.value : []));
  state.activityAt = state.now();
  return {recentProblem: null};
}

async function readOnce(state: StoreState, plan: Plan): Promise<void> {
  const mine = ++state.generation;
  publish(state, {loading: true});
  const rowsRead = plan.rows ? read(state, ALLOWLIST_URL, decodeAllowlist) : Promise.resolve(null);
  const activityReads = plan.activity ? [...NETWORK_ASK_RULE_IDS].map((id) => read(state, activityUrl(id), decodeActivity)) : [];
  const [rows, activity] = await Promise.all([rowsRead, Promise.all(activityReads)]);
  if (mine !== state.generation) {
    if (state.inFlight === null) publish(state, {loading: false});
    return;
  }
  const patch: Partial<NetworkSnapshot> = {
    ...(rows === null ? {} : applyRows(state, rows, mine)),
    ...(plan.activity ? applyActivity(state, activity) : {}),
  };
  const merged = {...state.snapshot, ...patch};
  publish(state, {
    ...patch,
    loading: false,
    recent: merged.recentProblem === null ? recentHosts(state.items, merged.rows ?? []) : [],
  });
}

function beginRead(state: StoreState, activity: boolean, force: boolean): Promise<void> {
  const plan = planRead(state, activity, force);
  if (plan === null) return Promise.resolve();
  state.inFlightActivity = plan.activity;
  const run: Promise<void> = readOnce(state, plan).finally(() => endRead(state, run));
  state.inFlight = run;
  return run;
}

function endRead(state: StoreState, run: Promise<void>): void {
  if (state.inFlight !== run) return;
  state.inFlight = null;
  const queued = state.queued;
  state.queued = null;
  if (queued !== null) void beginRead(state, queued.activity, queued.force).then(queued.resolve);
}

function enqueue(state: StoreState, activity: boolean, force: boolean): Promise<void> {
  if (state.queued === null) {
    let resolve!: () => void;
    const promise = new Promise<void>((done) => {
      resolve = done;
    });
    state.queued = {activity, force, promise, resolve};
    return promise;
  }
  state.queued.activity ||= activity;
  state.queued.force ||= force;
  return state.queued.promise;
}

function refresh(state: StoreState, options: RefreshOptions = {}): Promise<void> {
  const activity = options.activity === true;
  const force = options.force === true;
  if (state.inFlight === null) return beginRead(state, activity, force);
  if (!force && (!activity || state.inFlightActivity)) return state.inFlight;
  return enqueue(state, activity, force);
}

function clearTimer(state: StoreState): void {
  if (state.timer !== null) state.timer();
  state.timer = null;
}

function isActive(state: StoreState): boolean {
  return state.watchers > 0 && state.source !== null && !state.source.hidden;
}

function pollNow(state: StoreState): void {
  void refresh(state, {activity: true, force: true}).then(() => schedule(state));
}

function schedule(state: StoreState): void {
  clearTimer(state);
  if (!isActive(state)) return;
  state.timer = after(state.pollMs, () => {
    state.timer = null;
    pollNow(state);
  });
}

function pauseReads(state: StoreState): void {
  clearTimer(state);
  state.generation += 1;
  for (const controller of [...state.readControllers]) controller.abort();
  state.inFlight = null;
  const queued = state.queued;
  state.queued = null;
  queued?.resolve();
}

function onVisibilityChange(state: StoreState): void {
  if (state.source === null) return;
  if (state.source.hidden) {
    pauseReads(state);
    return;
  }
  clearTimer(state);
  pollNow(state);
}

function startWatching(state: StoreState): void {
  const source = state.options.visibility ?? document;
  state.source = source;
  source.addEventListener("visibilitychange", state.onVisibility);
  schedule(state);
}

function stopWatching(state: StoreState): void {
  state.source?.removeEventListener("visibilitychange", state.onVisibility);
  state.source = null;
  pauseReads(state);
}

function watch(state: StoreState): () => void {
  state.watchers += 1;
  if (state.watchers === 1) startWatching(state);
  let stopped = false;
  return () => {
    if (stopped) return;
    stopped = true;
    state.watchers -= 1;
    if (state.watchers === 0) stopWatching(state);
  };
}

function clearNotice(state: StoreState): void {
  if (state.noticeTimer !== null) state.noticeTimer();
  state.noticeTimer = null;
  if (state.snapshot.notice !== null) publish(state, {notice: null});
}

function showNotice(state: StoreState, notice: Notice, patch: Partial<NetworkSnapshot> = {}): void {
  if (state.noticeTimer !== null) state.noticeTimer();
  state.noticeTimer = after(state.noticeMs, () => {
    state.noticeTimer = null;
    if (state.snapshot.notice === notice) publish(state, {notice: null});
  });
  publish(state, {...patch, notice});
}

function withPending(state: StoreState, key: string, on: boolean): ReadonlySet<string> {
  const next = new Set(state.snapshot.pending);
  if (on) next.add(key);
  else next.delete(key);
  return next;
}

const outcome = (ok: boolean, tone: Notice["tone"], text: string): MutationResult => ({ok, notice: {tone, text}});

function rereadAfterChange(state: StoreState): Promise<void> {
  return refresh(state, {activity: isActive(state), force: true});
}

async function finishChange(state: StoreState, key: string, result: MutationResult, reread = true): Promise<MutationResult> {
  showNotice(state, result.notice, {pending: withPending(state, key, false)});
  if (reread) await rereadAfterChange(state);
  return result;
}

function batchResultOf(text: string): BatchResultLike | undefined | null {
  const body = parseJson(text);
  if (!isRecord(body)) return null;
  const first: unknown = Array.isArray(body["results"]) ? (body["results"] as unknown[])[0] : undefined;
  if (!isRecord(first) || typeof first["status"] !== "string") return undefined;
  return {
    status: first["status"],
    ...(typeof first["error"] === "string" ? {error: first["error"]} : {}),
    ...(typeof first["synced"] === "boolean" ? {synced: first["synced"]} : {}),
    ...(typeof first["warning"] === "string" ? {warning: first["warning"]} : {}),
  };
}

function allowedNotice(pattern: DomainPattern, source: HostSource | undefined): string {
  const host = pattern.display;
  return source === "curl"
    ? `Allowed ${host}. WebFetch and plain curl to ${host} no longer ask. curl with headers, data, output flags, quotes or pipes still asks by design.`
    : `Allowed ${host}.`;
}

function judgeBatch(pattern: DomainPattern, source: HostSource | undefined, text: string): MutationResult {
  const result = batchResultOf(text);
  if (result === null) return outcome(false, "error", BAD_RESPONSE.message);
  const problem = batchResultProblem(result);
  if (problem === null) return outcome(true, "ok", allowedNotice(pattern, source));
  if (result === undefined || result.status === "error") {
    return outcome(false, "error", `Not allowed: ${problem.replace(/\.+$/, "")}.`);
  }
  return outcome(true, "warn", `Saved ${pattern.display}, but not active yet: ${problem}`);
}

async function postAllow(state: StoreState, pattern: DomainPattern, source: HostSource | undefined): Promise<MutationResult> {
  const entry = {kind: "domain" as const, value: pattern.display, wildcard: pattern.wildcard};
  const built = buildBatchBody([{id: "network-board", entry, checked: true, override: false}]);
  if (!built.ok) return outcome(false, "error", built.error);
  const raw = await call(state, BATCH_URL, {method: "POST", body: JSON.stringify(built.body), tracked: false});
  if (raw.kind === "problem") return outcome(false, "error", raw.problem.message);
  if (!isSuccess(raw.status)) return outcome(false, "error", problemFromResponse(raw.status, raw.text).message);
  return judgeBatch(pattern, source, raw.text);
}

async function allow(state: StoreState, pattern: DomainPattern, source: HostSource | undefined): Promise<MutationResult> {
  const rows = state.snapshot.rows ?? [];
  const existing = findExisting(rows, pattern);
  if (existing !== null && isAllowed(existing)) {
    const done = outcome(true, "ok", `${pattern.display} is already allowed.`);
    showNotice(state, done.notice);
    return done;
  }
  const conflict = ruleIdConflict(rows, pattern);
  if (conflict !== null) {
    const refused = outcome(false, "error", `Conflicts with the existing rule for ${conflict.display} (same rule id). Remove it first.`);
    showNotice(state, refused.notice);
    return refused;
  }
  clearNotice(state);
  publish(state, {pending: withPending(state, pattern.display, true)});
  return finishChange(state, pattern.display, await postAllow(state, pattern, source));
}

async function remove(state: StoreState, row: DomainRow): Promise<MutationResult> {
  clearNotice(state);
  publish(state, {pending: withPending(state, row.ruleId, true)});
  const raw = await call(state, REVOKE_URL, {
    method: "POST",
    body: JSON.stringify({ruleId: row.ruleId}),
    tracked: false,
  });
  if (raw.kind === "response" && (isSuccess(raw.status) || raw.status === 404)) {
    return finishChange(state, row.ruleId, await verifyRemoved(state, row), false);
  }
  const message = raw.kind === "problem" ? raw.problem.message : problemFromResponse(raw.status, raw.text).message;
  return finishChange(state, row.ruleId, outcome(false, "error", message));
}

async function verifyRemoved(state: StoreState, row: DomainRow): Promise<MutationResult> {
  const replyGen = state.generation;
  await rereadAfterChange(state);
  const listed = state.rowsGen > replyGen && (state.snapshot.rows ?? []).some((other) => other.ruleId === row.ruleId);
  return listed
    ? outcome(false, "error", `Not removed: ${row.display} is still in the list.`)
    : outcome(true, "ok", `Removed ${row.display}.`);
}

export function createNetworkStore(options: NetworkStoreOptions = {}): NetworkStore {
  const state: StoreState = {
    options,
    pollMs: options.pollMs ?? NETWORK_POLL_MS,
    timeoutMs: options.timeoutMs ?? NETWORK_TIMEOUT_MS,
    ttlMs: options.ttlMs ?? NETWORK_TTL_MS,
    noticeMs: options.noticeMs ?? NOTICE_MS,
    now: options.now ?? Date.now,
    listeners: new Set<() => void>(),
    readControllers: new Set<AbortController>(),
    onVisibility: () => onVisibilityChange(state),
    snapshot: INITIAL,
    items: [],
    rowsAt: null,
    rowsGen: 0,
    activityAt: null,
    generation: 0,
    inFlight: null,
    inFlightActivity: false,
    queued: null,
    watchers: 0,
    source: null,
    timer: null,
    noticeTimer: null,
  };
  return {
    subscribe: (listener) => {
      state.listeners.add(listener);
      return () => {
        state.listeners.delete(listener);
      };
    },
    getSnapshot: () => state.snapshot,
    refresh: (refreshOptions) => refresh(state, refreshOptions),
    watch: () => watch(state),
    allow: (pattern, source) => allow(state, pattern, source),
    remove: (row) => remove(state, row),
    clearNotice: () => clearNotice(state),
  };
}

let shared: NetworkStore | null = null;

export function sharedNetworkStore(): NetworkStore {
  shared ??= createNetworkStore();
  return shared;
}
