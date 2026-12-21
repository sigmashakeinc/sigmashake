import { csrfHeaders } from "./csrf";
import { after } from "./timers";
import { BACKGROUND_HEADER } from "./whoami";

export const PERF_CAPTURE_EVENT = "perf-capture";
export const LAG_PROBE_MS = 50;
export const LAG_MIN_MS = 50;
export const MAX_ENTRIES = 5000;
export const MAX_LAG_SAMPLES = 2000;
export const MAX_BODY_BYTES = 1024 * 1024;
export const MAX_TEXT_CHARS = 200;
export const MAX_SCRIPTS_PER_ENTRY = 20;
export const MAX_WINDOW_MS = 60_000;
const MAX_DUR_MS = 3.6e6;
const MAX_TIME_MS = 1e14;
const MAX_BYTES = 2 ** 40;
const EVENT_DURATION_THRESHOLD_MS = 16;
const CAPTURE_ID = /^p-\d{8}T\d{6}-[0-9a-f]{6}$/;

export type EntryType =
  | "longtask"
  | "long-animation-frame"
  | "event"
  | "measure"
  | "resource";

const OBSERVED_TYPES: readonly EntryType[] = [
  "longtask",
  "long-animation-frame",
  "event",
  "measure",
  "resource",
];

export interface ScriptAttribution {
  readonly src: string;
  readonly fn: string;
  readonly dur: number;
}

export interface ClientEntry {
  readonly type: EntryType;
  readonly name: string;
  readonly t: number;
  readonly dur: number;
  readonly bytes?: number;
  readonly scripts?: readonly ScriptAttribution[];
}

export interface LagSample {
  readonly t: number;
  readonly ms: number;
}

export interface ClientCaps {
  longtask: boolean;
  "long-animation-frame": boolean;
  event: boolean;
  measure: boolean;
  resource: boolean;
  lag: boolean;
}

export interface ClientTracks {
  readonly v: 1;
  readonly client_id: string;
  readonly ua: string;
  readonly start_ms: number;
  readonly end_ms: number;
  readonly caps: ClientCaps;
  readonly lag: readonly LagSample[];
  readonly entries: readonly ClientEntry[];
}

export interface PerfCaptureNotice {
  readonly id: string;
  readonly until_ms: number;
}

export type PerfCaptureSubscribe = (onData: (data: unknown) => void) => () => void;

interface LoafScriptLike {
  readonly sourceURL?: string;
  readonly sourceFunctionName?: string;
  readonly invokerType?: string;
  readonly duration?: number;
}

interface LoafEntryLike extends PerformanceEntry {
  readonly scripts?: readonly LoafScriptLike[];
}

interface Capture {
  readonly id: string;
  readonly untilMs: number;
  readonly startMs: number;
  readonly caps: ClientCaps;
  readonly entries: ClientEntry[];
  readonly lag: LagSample[];
  readonly slots: { readonly type: EntryType; readonly observer: PerformanceObserver }[];
  lastTickMs: number;
  wasHidden: boolean;
  interval: ReturnType<typeof setInterval> | null;
  timer: (() => void) | null;
}

export function parsePerfCapture(data: unknown): PerfCaptureNotice | null {
  let value: unknown = data;
  if (typeof data === "string") {
    try {
      value = JSON.parse(data);
    } catch {
      return null;
    }
  }
  if (typeof value !== "object" || value === null) return null;
  const { id, until_ms } = value as { id?: unknown; until_ms?: unknown };
  if (typeof id !== "string" || !CAPTURE_ID.test(id)) return null;
  if (typeof until_ms !== "number" || !Number.isFinite(until_ms)) return null;
  return { id, until_ms };
}

export function startPerfMonitor(subscribe: PerfCaptureSubscribe): () => void {
  const monitor = createPerfMonitor();
  const unsubscribe = subscribe((data) => monitor.onData(data));
  return () => {
    unsubscribe();
    monitor.stop();
  };
}

interface PerfMonitor {
  onData(data: unknown): void;
  stop(): void;
}

interface MonitorState {
  active: Capture | null;
  clientId: string;
  lastId: string;
}

function createPerfMonitor(): PerfMonitor {
  const state: MonitorState = { active: null, clientId: "", lastId: "" };
  return {
    onData: (data) => onPerfData(state, data),
    stop: () => stopPerf(state),
  };
}

function idOf(state: MonitorState): string {
  if (state.clientId === "") state.clientId = newClientId();
  return state.clientId;
}

function onPerfData(state: MonitorState, data: unknown): void {
  const notice = parsePerfCapture(data);
  if (notice === null) return;
  if (notice.id === state.lastId) return;
  state.lastId = notice.id;
  if (state.active !== null) return;
  startCapture(state, notice);
}

function startCapture(state: MonitorState, notice: PerfCaptureNotice): void {
  const now = Date.now();
  const windowMs = notice.until_ms - now;
  if (windowMs <= 0 || windowMs > MAX_WINDOW_MS) return;
  const cap: Capture = {
    id: notice.id,
    untilMs: notice.until_ms,
    startMs: now,
    caps: capsNow(),
    entries: [],
    lag: [],
    slots: [],
    lastTickMs: 0,
    wasHidden: false,
    interval: null,
    timer: null,
  };
  state.active = cap;
  openObservers(cap);
  if (cap.caps.lag) {
    cap.lastTickMs = performance.now();
    cap.interval = setInterval(() => onLagTick(cap), LAG_PROBE_MS);
  }
  cap.timer = after(windowMs, () => finishCapture(state, cap));
}

function finishCapture(state: MonitorState, cap: Capture): void {
  if (state.active !== cap) return;
  state.active = null;
  teardown(cap);
  try {
    void postTracks(cap.id, buildBody(cap, idOf(state)));
  } catch {
  }
}

function stopPerf(state: MonitorState): void {
  const cap = state.active;
  if (cap === null) return;
  state.active = null;
  teardown(cap);
}

function teardown(cap: Capture): void {
  if (cap.timer !== null) cap.timer();
  if (cap.interval !== null) clearInterval(cap.interval);
  cap.timer = null;
  cap.interval = null;
  for (const slot of cap.slots) {
    ingest(cap, slot.type, slot.observer.takeRecords());
    slot.observer.disconnect();
  }
  cap.slots.length = 0;
}

function supportedEntryTypes(): ReadonlySet<string> {
  if (typeof PerformanceObserver === "undefined") return new Set<string>();
  const list = (PerformanceObserver as { supportedEntryTypes?: readonly string[] })
    .supportedEntryTypes;
  return new Set<string>(Array.isArray(list) ? list : []);
}

function capsNow(): ClientCaps {
  const supported = supportedEntryTypes();
  return {
    longtask: supported.has("longtask"),
    "long-animation-frame": supported.has("long-animation-frame"),
    event: supported.has("event"),
    measure: supported.has("measure"),
    resource: supported.has("resource"),
    lag: typeof setInterval === "function",
  };
}

function openObservers(cap: Capture): void {
  for (const type of OBSERVED_TYPES) {
    if (!cap.caps[type]) continue;
    try {
      const observer = new PerformanceObserver((list) => {
        ingest(cap, type, list.getEntries());
      });
      const init: PerformanceObserverInit & { durationThreshold?: number } = { type };
      if (type === "event") init.durationThreshold = EVENT_DURATION_THRESHOLD_MS;
      observer.observe(init);
      cap.slots.push({ type, observer });
    } catch {
      cap.caps[type] = false;
    }
  }
}

function onLagTick(cap: Capture): void {
  const now = performance.now();
  const drift = now - cap.lastTickMs - LAG_PROBE_MS;
  const hidden = pageHidden();
  const spansHidden = hidden || cap.wasHidden;
  cap.wasHidden = hidden;
  cap.lastTickMs = now;
  if (spansHidden) return;
  if (cap.lag.length >= MAX_LAG_SAMPLES) return;
  if (!(drift >= LAG_MIN_MS)) return;
  const ms = finiteIn(Math.round(drift), 0, MAX_DUR_MS);
  const t = timeOf(Date.now());
  if (ms === null || t === null) return;
  cap.lag.push({ t, ms });
}

function finiteIn(value: number, min: number, max: number): number | null {
  if (!Number.isFinite(value)) return null;
  return Math.min(max, Math.max(min, value));
}

function timeOf(value: number): number | null {
  const rounded = Math.round(value);
  return finiteIn(rounded, 0, MAX_TIME_MS) === rounded ? rounded : null;
}

function durOf(value: number): number {
  return round1(finiteIn(value, 0, MAX_DUR_MS) ?? 0);
}

function bytesOf(value: number): number {
  return Math.round(finiteIn(value, 0, MAX_BYTES) ?? 0);
}

function pageHidden(): boolean {
  return typeof document !== "undefined" && document.hidden === true;
}

function ingest(
  cap: Capture,
  type: EntryType,
  entries: readonly PerformanceEntry[],
): void {
  for (const entry of entries) {
    if (cap.entries.length >= MAX_ENTRIES) return;
    const clientEntry = toClientEntry(type, entry);
    if (clientEntry !== null) cap.entries.push(clientEntry);
  }
}

function toClientEntry(type: EntryType, entry: PerformanceEntry): ClientEntry | null {
  const t = timeOf(performance.timeOrigin + entry.startTime);
  if (t === null) return null;
  const base: ClientEntry = {
    type,
    name: clip(type === "resource" ? stripQuery(entry.name) : entry.name),
    t,
    dur: durOf(entry.duration),
  };
  if (type === "resource") {
    return { ...base, bytes: resourceBytes(entry as PerformanceResourceTiming) };
  }
  if (type === "long-animation-frame") {
    return { ...base, scripts: scriptsOf(entry as LoafEntryLike) };
  }
  return base;
}

function resourceBytes(entry: PerformanceResourceTiming): number {
  const wire = entry.transferSize;
  return bytesOf(typeof wire === "number" && wire > 0 ? wire : entry.encodedBodySize);
}

function scriptsOf(entry: LoafEntryLike): ScriptAttribution[] {
  const list: readonly LoafScriptLike[] = Array.isArray(entry.scripts) ? entry.scripts : [];
  return list.slice(0, MAX_SCRIPTS_PER_ENTRY).map((script) => ({
    src: clip(stripQuery(script.sourceURL ?? "")),
    fn: clip(script.sourceFunctionName || script.invokerType || ""),
    dur: durOf(script.duration ?? 0),
  }));
}

function buildBody(cap: Capture, id: string): ClientTracks {
  return fitBody({
    v: 1,
    client_id: id,
    ua: clip(typeof navigator === "undefined" ? "" : String(navigator.userAgent ?? "")),
    start_ms: cap.startMs,
    end_ms: cap.untilMs,
    caps: cap.caps,
    lag: cap.lag,
    entries: cap.entries,
  });
}

function fitBody(body: ClientTracks): ClientTracks {
  let out = body;
  while (bodyBytes(out) > MAX_BODY_BYTES) {
    if (out.entries.length > 0) {
      out = { ...out, entries: out.entries.slice(0, Math.floor(out.entries.length * 0.9)) };
    } else if (out.lag.length > 0) {
      out = { ...out, lag: out.lag.slice(0, Math.floor(out.lag.length * 0.9)) };
    } else {
      break;
    }
  }
  return out;
}

function bodyBytes(body: ClientTracks): number {
  return new TextEncoder().encode(JSON.stringify(body)).byteLength;
}

async function postTracks(id: string, body: ClientTracks): Promise<void> {
  try {
    const res = await fetch(`/api/debug/profile/${encodeURIComponent(id)}/client`, {
      method: "POST",
      headers: { "Content-Type": "application/json", [BACKGROUND_HEADER]: "1", ...csrfHeaders() },
      body: JSON.stringify(body),
    });
    if (!res.ok) console.debug(`ssg profile: client post refused, status ${res.status}`);
  } catch {
    console.debug("ssg profile: client post failed");
  }
}

function newClientId(): string {
  const bytes = new Uint8Array(8);
  if (typeof crypto !== "undefined" && typeof crypto.getRandomValues === "function") {
    crypto.getRandomValues(bytes);
  } else {
    for (let i = 0; i < bytes.length; i++) bytes[i] = Math.floor(Math.random() * 256);
  }
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

function stripQuery(url: string): string {
  const cut = url.search(/[?#]/);
  return cut < 0 ? url : url.slice(0, cut);
}

function clip(text: string): string {
  return text.slice(0, MAX_TEXT_CHARS);
}

function round1(value: number): number {
  return Math.round(value * 10) / 10;
}
