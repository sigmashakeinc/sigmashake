import {
  type BridgeTransport,
  BridgeError,
  type Lane,
  type Os,
  SsfwClient,
  pickTransport,
  transportKind,
} from "../../../../sigmashake-framework/generated/ts/ssfw.generated";
import { hasLegacyHostMarkers, type DesktopHostWindow } from "./legacyHostCompat";
import { after } from "./timers";

export const HOST_BUDGET_MS = 1500;
export const LANE_RETRY_GAP_MS = 250;
export const LANE_ATTEMPTS = 3;

export type HostLane = Lane | "none" | "unknown";
export type HostSource = "uninit" | "bridge" | "legacy" | "none" | "strict";
export type HostMode = "bridge" | "legacy" | "strict";

export interface HostSnapshot {
  readonly source: HostSource;
  readonly lane: HostLane;
  readonly os: Os | null;
  readonly glass: boolean;
  readonly reduceTransparency: boolean;
  readonly opacity: number;
}

export type Schedule = (fn: () => void, ms: number) => () => void;

export interface InitOptions {
  transport?: BridgeTransport;
  budgetMs?: number;
  schedule?: Schedule;
  retryGapMs?: number;
}

const BASE: Omit<HostSnapshot, "source" | "lane" | "os"> = {
  glass: false,
  reduceTransparency: false,
  opacity: 1,
};

const snap = (source: HostSource, lane: HostLane, os: Os | null = null): HostSnapshot => ({
  ...BASE,
  source,
  lane,
  os,
});

const UNINIT = snap("uninit", "none");
const NONE = snap("none", "none");
const LEGACY = snap("legacy", "none");
const STRICT = snap("strict", "unknown");

interface HostState {
  snapshot: HostSnapshot;
  client: SsfwClient | undefined;
  listeners: Set<() => void>;
  inflight: Promise<HostSnapshot> | undefined;
}

const STATES = new WeakMap<object, HostState>();
const NO_WINDOW: object = {};

const defaultSchedule: Schedule = (fn, ms) => after(ms, fn);

const resolveWin = (win?: object): object =>
  win ?? (typeof window !== "undefined" ? (window as object) : NO_WINDOW);

function stateOf(win: object): HostState {
  let state = STATES.get(win);
  if (state === undefined) {
    state = { snapshot: UNINIT, client: undefined, listeners: new Set(), inflight: undefined };
    STATES.set(win, state);
  }
  return state;
}

function safeTransportKind(win: object): string | undefined {
  try {
    return transportKind(win);
  } catch {
    return undefined;
  }
}

const isOs = (v: unknown): v is Os => v === "mac" || v === "win" || v === "linux";
const isLane = (v: unknown): v is Lane =>
  v === "dev" || v === "direct" || v === "mas" || v === "msix" || v === "flatpak";

function notify(state: HostState): void {
  for (const listener of [...state.listeners]) {
    try {
      listener();
    } catch {
    }
  }
}

function commit(state: HostState, next: HostSnapshot): HostSnapshot {
  state.snapshot = next;
  notify(state);
  return next;
}

function patch(state: HostState, part: Partial<HostSnapshot>): void {
  const current = state.snapshot;
  if (current.source !== "bridge") return;
  const next: HostSnapshot = { ...current, ...part };
  const same = (Object.keys(next) as Array<keyof HostSnapshot>).every((k) => next[k] === current[k]);
  if (same) return;
  commit(state, next);
}

function retire(state: HostState): void {
  const client = state.client;
  state.client = undefined;
  try {
    client?.dispose();
  } catch {
  }
}

type LaneRead =
  | { kind: "ok"; os: Os; lane: Lane }
  | { kind: "legacy" }
  | { kind: "strict" };

const sleep = (schedule: Schedule, ms: number): Promise<void> =>
  new Promise<void>((resolve) => {
    schedule(resolve, ms);
  });

async function readLane(client: SsfwClient, schedule: Schedule, gapMs: number): Promise<LaneRead> {
  for (let attempt = 1; ; attempt += 1) {
    try {
      const answer = await client.getHostLane({});
      if (isOs(answer.os) && isLane(answer.lane)) return { kind: "ok", os: answer.os, lane: answer.lane };
      return { kind: "strict" };
    } catch (error) {
      const code = error instanceof BridgeError ? error.code : undefined;
      if (code === "unknown_method") return { kind: "legacy" };
      if (code === "denied" && attempt < LANE_ATTEMPTS) {
        await sleep(schedule, gapMs);
        continue;
      }
      return { kind: "strict" };
    }
  }
}

async function readInfo(client: SsfwClient, state: HostState): Promise<void> {
  try {
    const info = await client.desktopHostInfo({});
    patch(state, {
      glass: info.glass === true,
      reduceTransparency: info.reduceTransparency === true,
      opacity: typeof info.opacity === "number" ? info.opacity : 1,
    });
  } catch {
  }
}

async function readHost(client: SsfwClient, state: HostState, schedule: Schedule, gapMs: number): Promise<void> {
  const lane = await readLane(client, schedule, gapMs);
  if (state.snapshot.source !== "uninit") return;
  if (lane.kind === "legacy") {
    retire(state);
    commit(state, LEGACY);
    return;
  }
  if (lane.kind === "strict") {
    retire(state);
    commit(state, STRICT);
    return;
  }
  commit(state, snap("bridge", lane.lane, lane.os));
  await readInfo(client, state);
}

async function runInit(win: object, state: HostState, opts: InitOptions): Promise<HostSnapshot> {
  const transport =
    opts.transport ?? (safeTransportKind(win) === undefined ? undefined : pickTransport(win, HOST_BUDGET_MS));
  if (transport === undefined) {
    return commit(state, hasLegacyHostMarkers(win as DesktopHostWindow) ? LEGACY : NONE);
  }
  const schedule = opts.schedule ?? defaultSchedule;
  const client = new SsfwClient({ transport });
  state.client = client;
  let cancelBudget: () => void = () => {};
  const budget = new Promise<"budget">((resolve) => {
    cancelBudget = schedule(() => resolve("budget"), opts.budgetMs ?? HOST_BUDGET_MS);
  });
  const reads = readHost(client, state, schedule, opts.retryGapMs ?? LANE_RETRY_GAP_MS).then(() => "done" as const);
  const outcome = await Promise.race([reads, budget]);
  cancelBudget();
  if (outcome === "budget" && state.snapshot.source === "uninit") {
    retire(state);
    commit(state, STRICT);
  }
  return state.snapshot;
}

export function initHostBridge(win?: object, opts: InitOptions = {}): Promise<HostSnapshot> {
  const w = resolveWin(win);
  const state = stateOf(w);
  if (state.inflight !== undefined) return state.inflight;
  if (state.snapshot.source !== "uninit") return Promise.resolve(state.snapshot);
  const run = runInit(w, state, opts)
    .catch(() => {
      retire(state);
      return state.snapshot.source === "uninit" ? commit(state, STRICT) : state.snapshot;
    })
    .finally(() => {
      state.inflight = undefined;
    });
  state.inflight = run;
  return run;
}

export function hostSnapshot(win?: object): HostSnapshot {
  return stateOf(resolveWin(win)).snapshot;
}

export function hostMode(win?: object): HostMode {
  const w = resolveWin(win);
  switch (stateOf(w).snapshot.source) {
    case "bridge":
      return "bridge";
    case "legacy":
    case "none":
      return "legacy";
    case "strict":
      return "strict";
    case "uninit":
      return safeTransportKind(w) === undefined ? "legacy" : "strict";
  }
}

export function hostClient(win?: object): SsfwClient | undefined {
  const state = stateOf(resolveWin(win));
  return state.snapshot.source === "bridge" ? state.client : undefined;
}

export function subscribeHost(cb: () => void, win?: object): () => void {
  const state = stateOf(resolveWin(win));
  state.listeners.add(cb);
  return () => {
    state.listeners.delete(cb);
  };
}

export function storeGated(s: HostSnapshot): boolean {
  return s.lane === "mas";
}

export function storePlatform(s: HostSnapshot): "windows" | "mac" | null {
  if (s.lane === "mas") return "mac";
  if (s.lane === "msix") return "windows";
  return null;
}

export function setHostOpacity(opacity: number, win?: object): void {
  if (!Number.isFinite(opacity)) return;
  const client = hostClient(win);
  if (client === undefined) return;
  client.setWindowOpacity({ opacity: Math.min(1, Math.max(0, opacity)) }).catch(() => {});
}
