import {csrfHeaders} from "../../lib/csrf";
import {after} from "../../lib/timers";
import type {VisibilitySource} from "../useFactoryMetrics";
import {
  type BoardSnapshot,
  type Fetched,
  LOADING_SNAPSHOT,
  decodeChecks,
  decodeComponents,
  decodePipeline,
  decodeProgress,
} from "./boardModel";

export const PIPELINE_URL = "/api/json/factory/pipeline";
export const CHECKS_URL = "/api/json/factory/checks";
export const PROGRESS_URL = "/api/json/factory/progress";
export const COMPONENTS_URL = "/api/json/factory/components";
export const BOARD_POLL_MS = 10_000;
export const BOARD_TIMEOUT_MS = 4_000;

export interface BoardStore {
  subscribe(listener: () => void): () => void;
  getSnapshot(): BoardSnapshot;
}

export interface BoardStoreOptions {
  fetchImpl?: typeof fetch;
  headers?: () => Record<string, string>;
  visibility?: VisibilitySource;
  pollMs?: number;
  timeoutMs?: number;
}

export function httpReason(status: number): string {
  if (status === 403) return "access denied";
  if (status === 404) return "not found";
  return `HTTP ${status}`;
}

interface StoreState {
  readonly options: BoardStoreOptions;
  readonly pollMs: number;
  readonly timeoutMs: number;
  readonly listeners: Set<() => void>;
  readonly onVisibility: () => void;
  snapshot: BoardSnapshot;
  visibility: VisibilitySource | null;
  timer: (() => void) | null;
  controller: AbortController | null;
  inFlight: boolean;
  refreshAfterFlight: boolean;
  generation: number;
}

function send(state: StoreState, url: string, signal: AbortSignal): Promise<Response> {
  return (state.options.fetchImpl ?? fetch)(url, {
    headers: {Accept: "application/json", ...(state.options.headers ?? csrfHeaders)()},
    signal,
  });
}

async function readBody<T>(response: Response, decode: (body: unknown) => T | null): Promise<T | null> {
  try {
    return decode(await response.json());
  } catch {
    return null;
  }
}

async function load<T>(
  state: StoreState,
  url: string,
  decode: (body: unknown) => T | null,
  signal: AbortSignal,
): Promise<Fetched<T>> {
  let response: Response;
  try {
    response = await send(state, url, signal);
  } catch {
    return {kind: "error", reason: signal.aborted ? "timeout" : "network error"};
  }
  if (!response.ok) return {kind: "error", reason: httpReason(response.status), status: response.status};
  const value = await readBody(response, decode);
  return value === null ? {kind: "error", reason: "bad response"} : {kind: "ok", value};
}

function clearTimer(state: StoreState): void {
  if (state.timer !== null) state.timer();
  state.timer = null;
}

function isPaused(state: StoreState): boolean {
  return state.listeners.size === 0 || state.visibility === null || state.visibility.hidden;
}

function schedule(state: StoreState): void {
  clearTimer(state);
  if (isPaused(state)) return;
  state.timer = after(state.pollMs, () => {
    state.timer = null;
    void refresh(state);
  });
}

function publish(state: StoreState, snapshot: BoardSnapshot): void {
  state.snapshot = snapshot;
  for (const listener of [...state.listeners]) listener();
}

function afterFlight(state: StoreState): void {
  if (!state.refreshAfterFlight) {
    schedule(state);
    return;
  }
  state.refreshAfterFlight = false;
  void refresh(state);
}

async function refresh(state: StoreState): Promise<void> {
  if (isPaused(state) || state.inFlight) return;
  state.inFlight = true;
  const mine = ++state.generation;
  const own = new AbortController();
  state.controller = own;
  const cancelTimeout = after(state.timeoutMs, () => own.abort());
  try {
    const [pipeline, checks, progress, components] = await Promise.all([
      load(state, PIPELINE_URL, decodePipeline, own.signal),
      load(state, CHECKS_URL, decodeChecks, own.signal),
      load(state, PROGRESS_URL, decodeProgress, own.signal),
      load(state, COMPONENTS_URL, decodeComponents, own.signal),
    ]);
    if (mine === state.generation) publish(state, {pipeline, checks, progress, components});
  } finally {
    cancelTimeout();
    if (state.controller === own) state.controller = null;
    state.inFlight = false;
    afterFlight(state);
  }
}

function readAgain(state: StoreState): void {
  if (state.inFlight) state.refreshAfterFlight = true;
  else void refresh(state);
}

function onVisibilityChange(state: StoreState): void {
  clearTimer(state);
  if (state.visibility === null) return;
  if (!state.visibility.hidden) {
    readAgain(state);
    return;
  }
  state.generation += 1;
  state.controller?.abort();
}

function start(state: StoreState): void {
  const source = state.options.visibility ?? document;
  state.visibility = source;
  source.addEventListener("visibilitychange", state.onVisibility);
  readAgain(state);
}

function stop(state: StoreState): void {
  state.visibility?.removeEventListener("visibilitychange", state.onVisibility);
  state.visibility = null;
  state.refreshAfterFlight = false;
  state.generation += 1;
  clearTimer(state);
  state.controller?.abort();
}

function subscribe(state: StoreState, listener: () => void): () => void {
  state.listeners.add(listener);
  if (state.listeners.size === 1) start(state);
  return () => {
    state.listeners.delete(listener);
    if (state.listeners.size === 0) stop(state);
  };
}

export function createBoardStore(options: BoardStoreOptions = {}): BoardStore {
  const state: StoreState = {
    options,
    pollMs: options.pollMs ?? BOARD_POLL_MS,
    timeoutMs: options.timeoutMs ?? BOARD_TIMEOUT_MS,
    listeners: new Set<() => void>(),
    onVisibility: () => onVisibilityChange(state),
    snapshot: LOADING_SNAPSHOT,
    visibility: null,
    timer: null,
    controller: null,
    inFlight: false,
    refreshAfterFlight: false,
    generation: 0,
  };
  return {
    subscribe: (listener) => subscribe(state, listener),
    getSnapshot: () => state.snapshot,
  };
}

let shared: BoardStore | null = null;

export function sharedBoardStore(): BoardStore {
  shared ??= createBoardStore();
  return shared;
}
