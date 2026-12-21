import { useSyncExternalStore } from "react";
import { csrfHeaders } from "../lib/csrf";
import { browserDeps, createPollingStore, type PollingStore } from "./emergency";

export const MEMORY_URL = "/api/terminal/memory";
export const MEMORY_POLL_MS = 10_000;
export const MEMORY_GRACE_MS = 30_000;
const MEMORY_TIMEOUT_MS = 4_000;

const GIB = 1024 * 1024 * 1024;
export const AMBER_BYTES = 4 * GIB;
export const RED_BYTES = 8 * GIB;

export type MemoryLevel = "normal" | "amber" | "red";

export interface SessionMemoryRow {
  readonly id: string;
  readonly known: boolean;
  readonly rssBytes: number;
  readonly swapBytes: number;
  readonly bytes: number;
  readonly procs: number;
}

export interface SessionMemorySnapshot {
  readonly supported: boolean;
  readonly sampledAt: string;
  readonly totalBytes: number;
  readonly rows: ReadonlyMap<string, SessionMemoryRow>;
}

const UNITS = ["B", "KB", "MB", "GB", "TB"] as const;

function roundForUnit(value: number, unit: number): number {
  return unit >= 3 ? Math.round(value * 10) / 10 : Math.round(value);
}

export function formatBytes(n: number): string {
  let value = Number.isFinite(n) && n > 0 ? n : 0;
  let unit = 0;
  while (unit < UNITS.length - 1 && roundForUnit(value, unit) >= 1024) {
    value /= 1024;
    unit += 1;
  }
  const unitLabel = UNITS[unit];
  if (unit >= 3) return `${value.toFixed(1)} ${unitLabel}`;
  return `${Math.round(value)} ${unitLabel}`;
}

export function memoryLevel(bytes: number): MemoryLevel {
  if (bytes >= RED_BYTES) return "red";
  if (bytes >= AMBER_BYTES) return "amber";
  return "normal";
}

function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

function isByteCount(v: unknown): v is number {
  return typeof v === "number" && Number.isFinite(v) && v >= 0;
}

function parseRow(v: unknown): SessionMemoryRow | null {
  if (!isRecord(v)) return null;
  const { id, known, rssBytes, swapBytes, bytes, procs } = v;
  if (typeof id !== "string" || typeof known !== "boolean") return null;
  if (!isByteCount(rssBytes) || !isByteCount(swapBytes)) return null;
  if (!isByteCount(bytes) || !isByteCount(procs)) return null;
  return { id, known, rssBytes, swapBytes, bytes, procs };
}

export function parseSessionMemory(raw: unknown): SessionMemorySnapshot | null {
  if (!isRecord(raw)) return null;
  const { supported, sampledAt, totalBytes, sessions } = raw;
  if (typeof supported !== "boolean" || typeof sampledAt !== "string") return null;
  if (!isByteCount(totalBytes) || !Array.isArray(sessions)) return null;
  const rows = new Map<string, SessionMemoryRow>();
  for (const item of sessions) {
    const row = parseRow(item);
    if (row === null) return null;
    rows.set(row.id, row);
  }
  return {
    supported,
    sampledAt,
    totalBytes,
    rows: supported ? rows : new Map<string, SessionMemoryRow>(),
  };
}

const NO_MEMORY: SessionMemorySnapshot = Object.freeze({
  supported: false,
  sampledAt: "",
  totalBytes: 0,
  rows: new Map<string, SessionMemoryRow>(),
});

function sameRow(a: SessionMemoryRow, b: SessionMemoryRow): boolean {
  return (
    a.id === b.id &&
    a.known === b.known &&
    a.rssBytes === b.rssBytes &&
    a.swapBytes === b.swapBytes &&
    a.bytes === b.bytes &&
    a.procs === b.procs
  );
}

function sameSnapshot(a: SessionMemorySnapshot, b: SessionMemorySnapshot): boolean {
  if (a.supported !== b.supported || a.totalBytes !== b.totalBytes) return false;
  if (a.rows.size !== b.rows.size) return false;
  for (const [id, row] of a.rows) {
    const other = b.rows.get(id);
    if (other === undefined || !sameRow(row, other)) return false;
  }
  return true;
}

export interface MemoryIo {
  fetch: (url: string, init: RequestInit) => Promise<Response>;
  now: () => number;
  setTimer: (fn: () => void, ms: number) => unknown;
  clearTimer: (handle: unknown) => void;
  isVisible: () => boolean;
  onVisibility: (fn: () => void) => () => void;
}

async function fetchMemoryJson(io: MemoryIo): Promise<unknown> {
  const res = await io.fetch(MEMORY_URL, {
    headers: { ...csrfHeaders() },
    signal: AbortSignal.timeout(MEMORY_TIMEOUT_MS),
  });
  if (!res.ok) throw new Error(`session memory HTTP ${res.status}`);
  return res.json();
}

export function createSessionMemoryStore(io: MemoryIo): PollingStore<SessionMemorySnapshot> {
  return createPollingStore<SessionMemorySnapshot>({
    now: io.now,
    setTimer: io.setTimer,
    clearTimer: io.clearTimer,
    isVisible: io.isVisible,
    onVisibility: io.onVisibility,
    fetchRaw: () => fetchMemoryJson(io),
    parse: parseSessionMemory,
    unavailable: NO_MEMORY,
    intervalMs: MEMORY_POLL_MS,
    graceMs: MEMORY_GRACE_MS,
    equals: sameSnapshot,
  });
}

const memoryStore = createSessionMemoryStore({
  ...browserDeps,
  fetch: (url, init) => globalThis.fetch(url, init),
});

export function useSessionMemory(sessionId: string): SessionMemoryRow | undefined {
  return useSyncExternalStore(
    memoryStore.subscribe,
    () => memoryStore.getSnapshot().rows.get(sessionId),
    () => undefined,
  );
}
