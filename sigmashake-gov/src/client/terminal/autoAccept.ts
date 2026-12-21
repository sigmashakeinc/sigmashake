import { csrfHeaders } from "../lib/csrf";
import { fetchApiResult, type ApiResult } from "./apiResult";

export type AcceptMode = "inherit" | "on" | "off";

export interface AcceptVerdict {
  safe: number;
  fit: number;
  risk?: string;
  reason?: string;
  bar?: number;
  cached?: boolean;
}

export type AcceptResult = "accepted" | "skipped" | "answered" | "refused" | "sent" | "dropped";

export interface AcceptEvent {
  at: string;
  session_id: string;
  title?: string;
  kind: string;
  keys?: string;
  label?: string;
  excerpt?: string;
  result: AcceptResult;
  reason?: string;
  detail?: string;
  judge?: AcceptVerdict;
}

export interface AcceptStatus {
  enabled: boolean;
  supported: boolean;
  judge: boolean;
  running: boolean;
  accepted: number;
  skipped: number;
  last: AcceptEvent | null;
  recent: AcceptEvent[];
  sessions: Record<string, string>;
  audit_errors?: number;
  log_errors?: number;
  judgeErrorStreak?: number;
  judgeLastError?: string | null;
  judgeDownSince?: string | null;
  judgeGatewayBreakerUntil?: string | null;
}

export interface AcceptSessionReply extends AcceptStatus {
  id: string;
  mode: AcceptMode;
  effective: boolean;
}

interface AcceptStatusWire extends Omit<AcceptStatus, "recent" | "sessions" | "last"> {
  last?: AcceptEvent | null;
  recent?: AcceptEvent[] | null;
  sessions?: Record<string, string> | null;
  judgeErrorStreak?: number;
  judgeLastError?: string | null;
  judgeDownSince?: string | null;
  judgeGatewayBreakerUntil?: string | null;
}

export const ACCEPT_URL = "/api/terminal/accept";
export const ACCEPT_POLL_MS = 5000;
const ACCEPT_TIMEOUT_MS = 10_000;

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

function isAcceptWire(value: unknown): value is AcceptStatusWire {
  if (!isRecord(value)) return false;
  return (
    typeof value["enabled"] === "boolean" &&
    typeof value["supported"] === "boolean" &&
    typeof value["judge"] === "boolean" &&
    typeof value["running"] === "boolean" &&
    typeof value["accepted"] === "number" &&
    typeof value["skipped"] === "number"
  );
}

function finiteOr(value: unknown, fallback: number): number {
  return typeof value === "number" && Number.isFinite(value) ? value : fallback;
}

function stringOr(value: unknown): string | null {
  return typeof value === "string" ? value : null;
}

export function normalizeStatus(wire: AcceptStatusWire): AcceptStatus {
  const status: AcceptStatus = {
    enabled: wire.enabled,
    supported: wire.supported,
    judge: wire.judge,
    running: wire.running,
    accepted: wire.accepted,
    skipped: wire.skipped,
    last: wire.last ?? null,
    recent: wire.recent ?? [],
    sessions: wire.sessions ?? {},
    judgeErrorStreak: finiteOr(wire.judgeErrorStreak, 0),
    judgeLastError: stringOr(wire.judgeLastError),
    judgeDownSince: stringOr(wire.judgeDownSince),
    judgeGatewayBreakerUntil: stringOr(wire.judgeGatewayBreakerUntil),
  };
  if (wire.audit_errors !== undefined) status.audit_errors = wire.audit_errors;
  if (wire.log_errors !== undefined) status.log_errors = wire.log_errors;
  return status;
}

function mapResult<T, U>(result: ApiResult<T>, map: (data: T) => U): ApiResult<U> {
  if (result.kind !== "success") return result;
  return { kind: "success", data: map(result.data), status: result.status };
}

function getInit(): RequestInit {
  return { headers: { ...csrfHeaders() }, signal: AbortSignal.timeout(ACCEPT_TIMEOUT_MS) };
}

function putInit(body: unknown): RequestInit {
  return {
    method: "PUT",
    headers: { "Content-Type": "application/json", ...csrfHeaders() },
    body: JSON.stringify(body),
    signal: AbortSignal.timeout(ACCEPT_TIMEOUT_MS),
  };
}

export async function fetchAcceptStatus(): Promise<ApiResult<AcceptStatus>> {
  return mapResult(await fetchApiResult(ACCEPT_URL, getInit(), isAcceptWire), normalizeStatus);
}

export async function putAcceptEnabled(enabled: boolean): Promise<ApiResult<AcceptStatus>> {
  return mapResult(
    await fetchApiResult(ACCEPT_URL, putInit({ enabled }), isAcceptWire),
    normalizeStatus,
  );
}

function isSessionReply(value: unknown): value is AcceptStatusWire & { id: string; mode: AcceptMode } {
  return (
    isAcceptWire(value) &&
    typeof (value as unknown as Record<string, unknown>)["id"] === "string" &&
    isMode((value as unknown as Record<string, unknown>)["mode"])
  );
}

export async function putSessionAccept(
  id: string,
  mode: AcceptMode,
): Promise<ApiResult<AcceptSessionReply>> {
  const url = `/api/terminal/sessions/${encodeURIComponent(id)}/accept`;
  const result = await fetchApiResult(url, putInit({ mode }), isSessionReply);
  return mapResult(result, (wire) => ({
    ...normalizeStatus(wire),
    id: wire.id,
    mode: wire.mode,
    effective: (wire as unknown as { effective?: unknown }).effective === true,
  }));
}

export function isMode(value: unknown): value is AcceptMode {
  return value === "inherit" || value === "on" || value === "off";
}

export function nextMode(mode: AcceptMode): AcceptMode {
  if (mode === "inherit") return "on";
  if (mode === "on") return "off";
  return "inherit";
}

export function engineAvailable(status: AcceptStatus | null): status is AcceptStatus {
  return status !== null && status.supported;
}

export function effectiveMode(
  status: AcceptStatus | null,
  sessionId: string,
): { mode: AcceptMode; effective: boolean } {
  if (status === null) return { mode: "inherit", effective: false };
  const raw = status.sessions[sessionId];
  const mode: AcceptMode = raw === "on" || raw === "off" ? raw : "inherit";
  const wanted = mode === "inherit" ? status.enabled : mode === "on";
  return { mode, effective: wanted && engineAvailable(status) };
}

export function formatLast(event: AcceptEvent | null | undefined): string {
  if (!event) return "No action yet";
  const what = event.label ? `"${event.label}"` : event.kind;
  const where = event.title ? ` in ${event.title}` : "";
  const why = event.reason ? ` (${event.reason})` : "";
  const ai = event.judge ? " [AI judge]" : "";
  return `Last: ${event.result} ${what}${where}${why}${ai}`;
}

export function judgedCount(status: AcceptStatus): number {
  return status.recent.filter((event) => event.judge !== undefined).length;
}

export function judgeCounts(status: AcceptStatus): { errors: number; denies: number } {
  let errors = 0;
  let denies = 0;
  for (const event of status.recent) {
    if (event.reason === "judge-error") errors++;
    else if (event.reason === "judge-deny") denies++;
  }
  return { errors, denies };
}

export function judgeWarning(status: AcceptStatus | null): string | null {
  if (status === null) return null;
  const { errors, denies } = judgeCounts(status);
  if (status.judge && errors === 0) return null;
  const counts = `${errors} judge errors, ${denies} judge denies`;
  if (!status.judge) {
    return `judge unavailable: ${counts} (no judge is set: check that the claude binary is installed)`;
  }
  return `judge unavailable: ${counts}`;
}

export function disabledReason(status: AcceptStatus | null): string | null {
  if (status === null) return "auto-accept status is not available";
  if (!status.supported) return "not supported on this system";
  return null;
}

export function toggleTitle(status: AcceptStatus | null): string {
  const lines: string[] = [];
  const reason = disabledReason(status);
  if (status === null || reason !== null) {
    lines.push(`AUTO-ACCEPT disabled: ${reason}`);
  } else {
    lines.push(status.enabled ? "AUTO-ACCEPT is on. Click to turn it off." : "AUTO-ACCEPT is off. Click to turn it on.");
    lines.push(formatLast(status.last));
    lines.push(`${status.accepted} accepted, ${status.skipped} skipped`);
    const judged = judgedCount(status);
    if (judged > 0) lines.push(`${judged} of the last ${status.recent.length} rows were judged by AI`);
  }
  const warning = judgeWarning(status);
  if (warning !== null) lines.push(warning);
  return lines.join("\n");
}

export interface PaneAcceptMeta {
  mode: AcceptMode;
  effective: boolean;
  text: string;
  forced: boolean;
  title: string;
  disabled: boolean;
}

export function paneAcceptMeta(status: AcceptStatus | null, sessionId: string): PaneAcceptMeta {
  const { mode, effective } = effectiveMode(status, sessionId);
  const reason = disabledReason(status);
  const next = nextMode(mode);
  const now = `Auto-accept for this pane: ${mode} (${effective ? "acts" : "does not act"})`;
  return {
    mode,
    effective,
    text: mode === "inherit" ? "AA" : `AA ${mode}`,
    forced: mode !== "inherit",
    title: reason === null ? `${now}. Click for ${next}.` : `${now}. Disabled: ${reason}.`,
    disabled: reason !== null,
  };
}

export function describeFailure(result: ApiResult<unknown>): string {
  if (result.kind === "http") {
    return `request failed (HTTP ${result.status})`;
  }
  if (result.kind === "protocol") return "unexpected response from the daemon";
  if (result.kind === "transport") return "daemon not reachable";
  return "";
}

export interface AcceptSnapshot {
  status: AcceptStatus | null;
  error: string | null;
  busy: boolean;
}

export type AcceptOutcome = { ok: true } | { ok: false; message: string };

export interface AcceptStoreDeps {
  fetchStatus: () => Promise<ApiResult<AcceptStatus>>;
  putEnabled: (enabled: boolean) => Promise<ApiResult<AcceptStatus>>;
  putSession: (id: string, mode: AcceptMode) => Promise<ApiResult<AcceptSessionReply>>;
  isVisible: () => boolean;
  onVisible: (cb: () => void) => () => void;
  setInterval: (cb: () => void, ms: number) => unknown;
  clearInterval: (handle: unknown) => void;
  pollMs: number;
}

export interface AcceptStore {
  subscribe: (listener: () => void) => () => void;
  getSnapshot: () => AcceptSnapshot;
  refresh: () => Promise<void>;
  setEnabled: (enabled: boolean) => Promise<AcceptOutcome>;
  setSessionMode: (id: string, mode: AcceptMode) => Promise<AcceptOutcome>;
}

function sameSnapshot(a: AcceptSnapshot, b: AcceptSnapshot): boolean {
  return (
    a.error === b.error && a.busy === b.busy && JSON.stringify(a.status) === JSON.stringify(b.status)
  );
}

interface SnapshotHolder {
  listeners: Set<() => void>;
  get: () => AcceptSnapshot;
  publish: (next: AcceptSnapshot) => void;
}

function createHolder(): SnapshotHolder {
  let snapshot: AcceptSnapshot = { status: null, error: null, busy: false };
  const listeners = new Set<() => void>();
  return {
    listeners,
    get: () => snapshot,
    publish: (next) => {
      if (sameSnapshot(next, snapshot)) return;
      snapshot = next;
      listeners.forEach((listener) => listener());
    },
  };
}

function createPoller(deps: AcceptStoreDeps, tick: () => void): { start: () => void; stop: () => void } {
  let timer: unknown = null;
  let stopVisible: (() => void) | null = null;
  return {
    start: () => {
      tick();
      timer = deps.setInterval(tick, deps.pollMs);
      stopVisible = deps.onVisible(tick);
    },
    stop: () => {
      deps.clearInterval(timer);
      timer = null;
      stopVisible?.();
      stopVisible = null;
    },
  };
}

async function fetchInto(deps: AcceptStoreDeps, holder: SnapshotHolder): Promise<void> {
  const result = await deps.fetchStatus();
  const snapshot = holder.get();
  holder.publish(
    result.kind === "success"
      ? { ...snapshot, status: result.data, error: null }
      : { ...snapshot, error: describeFailure(result) },
  );
}

function blockReason(status: AcceptStatus | null): string | null {
  return status === null ? "auto-accept status is not available" : disabledReason(status);
}

function settledSnapshot(snapshot: AcceptSnapshot, result: ApiResult<AcceptStatus>): AcceptSnapshot {
  if (result.kind === "success") return { status: result.data, error: null, busy: false };
  return { ...snapshot, busy: false, error: describeFailure(result) };
}

function outcomeOf(result: ApiResult<AcceptStatus>): AcceptOutcome {
  return result.kind === "success" ? { ok: true } : { ok: false, message: describeFailure(result) };
}

async function putInto(
  holder: SnapshotHolder,
  refresh: () => Promise<void>,
  send: () => Promise<ApiResult<AcceptStatus>>,
): Promise<AcceptOutcome> {
  const blocked = blockReason(holder.get().status);
  if (blocked !== null) return { ok: false, message: blocked };
  holder.publish({ ...holder.get(), busy: true, error: null });
  const result = await send();
  holder.publish(settledSnapshot(holder.get(), result));
  await refresh();
  return outcomeOf(result);
}

export function createAcceptStore(deps: AcceptStoreDeps): AcceptStore {
  const holder = createHolder();
  let inflight: Promise<void> | null = null;

  const refresh = (): Promise<void> => {
    if (inflight) return inflight;
    inflight = fetchInto(deps, holder).finally(() => {
      inflight = null;
    });
    return inflight;
  };

  const poller = createPoller(deps, () => {
    if (deps.isVisible()) void refresh();
  });

  const subscribe = (listener: () => void): (() => void) => {
    holder.listeners.add(listener);
    if (holder.listeners.size === 1) poller.start();
    return () => {
      holder.listeners.delete(listener);
      if (holder.listeners.size === 0) poller.stop();
    };
  };

  return {
    subscribe,
    getSnapshot: holder.get,
    refresh,
    setEnabled: (enabled) => putInto(holder, refresh, () => deps.putEnabled(enabled)),
    setSessionMode: (id, mode) => putInto(holder, refresh, () => deps.putSession(id, mode)),
  };
}

let shared: AcceptStore | null = null;

export function resetAcceptStore(): void {
  shared = null;
}

export function getAcceptStore(): AcceptStore {
  if (shared === null) {
    shared = createAcceptStore({
      fetchStatus: fetchAcceptStatus,
      putEnabled: putAcceptEnabled,
      putSession: putSessionAccept,
      isVisible: () => typeof document === "undefined" || document.visibilityState !== "hidden",
      onVisible: (cb) => {
        if (typeof document === "undefined") return () => {};
        const handler = (): void => {
          if (document.visibilityState !== "hidden") cb();
        };
        document.addEventListener("visibilitychange", handler);
        return () => document.removeEventListener("visibilitychange", handler);
      },
      setInterval: (cb, ms) => setInterval(cb, ms),
      clearInterval: (handle) => clearInterval(handle as ReturnType<typeof setInterval>),
      pollMs: ACCEPT_POLL_MS,
    });
  }
  return shared;
}
