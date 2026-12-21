export type RenderEventKind =
  | "webgl-fallback"
  | "webgl-context-loss"
  | "webgl-evicted"
  | "fit-failed"
  | "replay-timeout";

export interface RenderEvent {
  sessionId: string;
  kind: RenderEventKind;
  at: number;
  detail?: Record<string, string | number | boolean>;
}

type Detail = Record<string, string | number | boolean>;

const MAX_QUEUED = 64;
const DEDUPE_MS = 10_000;
const MAX_DETAIL_KEYS = 8;
const MAX_DETAIL_STRING = 120;

function defaultNow(): number {
  return Date.now();
}

const state: {
  queue: RenderEvent[];
  lastAccepted: Map<string, number>;
  now: () => number;
  listeners: Set<(sessionId: string) => void>;
} = {
  queue: [],
  lastAccepted: new Map(),
  now: defaultNow,
  listeners: new Set(),
};

function cutString(value: string): string {
  const chars = Array.from(value);
  return chars.length > MAX_DETAIL_STRING ? chars.slice(0, MAX_DETAIL_STRING).join("") : value;
}

function copyDetail(detail: Detail): Detail {
  const out: Detail = {};
  let kept = 0;
  for (const key of Object.keys(detail)) {
    if (kept >= MAX_DETAIL_KEYS) break;
    if (key === "__proto__") continue;
    const value = detail[key];
    if (value === undefined) continue;
    out[key] = typeof value === "string" ? cutString(value) : value;
    kept += 1;
  }
  return out;
}

function passesDedupe(sessionId: string, kind: RenderEventKind, now: number): boolean {
  for (const [key, at] of state.lastAccepted) {
    if (now < at || now - at >= DEDUPE_MS) state.lastAccepted.delete(key);
  }
  const key = JSON.stringify([sessionId, kind]);
  const last = state.lastAccepted.get(key);
  if (last !== undefined && now >= last && now - last < DEDUPE_MS) return false;
  state.lastAccepted.set(key, now);
  return true;
}

export function recordRenderEvent(sessionId: string, kind: RenderEventKind, detail?: Detail): void {
  const now = state.now();
  if (!passesDedupe(sessionId, kind, now)) return;
  const event: RenderEvent = { sessionId, kind, at: now };
  if (detail !== undefined) event.detail = copyDetail(detail);
  state.queue.push(event);
  while (state.queue.length > MAX_QUEUED) state.queue.shift();
  for (const listener of Array.from(state.listeners)) {
    try {
      listener(sessionId);
    } catch {
    }
  }
}

export function onRenderEvent(listener: (sessionId: string) => void): () => void {
  state.listeners.add(listener);
  return () => {
    state.listeners.delete(listener);
  };
}

export function drainRenderEvents(sessionId: string): RenderEvent[] {
  const mine: RenderEvent[] = [];
  const rest: RenderEvent[] = [];
  for (const event of state.queue) {
    if (event.sessionId === sessionId) mine.push(event);
    else rest.push(event);
  }
  state.queue = rest;
  return mine;
}

export function setRenderTelemetryClockForTests(now: () => number): void {
  state.now = now;
}

export function resetRenderTelemetryForTests(): void {
  state.queue = [];
  state.listeners.clear();
  state.lastAccepted = new Map();
  state.now = defaultNow;
}
