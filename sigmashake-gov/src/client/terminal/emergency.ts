import { after } from "../lib/timers";
import { useSyncExternalStore } from "react";
import { csrfHeaders } from "../lib/csrf";
import {
  EMERGENCY_GRACE_MS,
  NO_EMERGENCY,
  parseEmergency,
  parseHeld,
  plainYesDigit,
  type EmergencyState,
  type HeldDialog,
} from "./emergencyModel";

export * from "./emergencyModel";

export const EMERGENCY_URL = "/api/terminal/emergency";
export const EMERGENCY_END_URL = "/api/terminal/emergency/end";
export const EMERGENCY_RESUME_URL = "/api/terminal/emergency/resume";
export const HELD_URL = "/api/terminal/accept/held";

export const EMERGENCY_POLL_MS = 5_000;
export const HELD_POLL_MS = 2_000;
export const HELD_GRACE_MS = 6_000;

export const DECLINE_REASON = "Declined by the operator from the session panel.";

export type AnswerOutcome =
  | { kind: "ok" }
  | { kind: "pane"; reason: "auto-accept-off" | "no-dialog" | "dialog-changed" | "not-answerable" }
  | { kind: "error"; message: string };

type PaneReason = Extract<AnswerOutcome, { kind: "pane" }>["reason"];

const PANE_STATUS: Readonly<Record<number, PaneReason | undefined>> = {
  423: "auto-accept-off",
  404: "no-dialog",
  409: "dialog-changed",
  422: "not-answerable",
};

export type ActionOutcome = { ok: true } | { ok: false; message: string };

function jsonHeaders(): Record<string, string> {
  return { "Content-Type": "application/json", ...csrfHeaders() };
}

async function errorCode(res: Response): Promise<string> {
  try {
    const body: unknown = await res.json();
    if (typeof body !== "object" || body === null) return "";
    const code = (body as Record<string, unknown>)["error"];
    return typeof code === "string" ? code : "";
  } catch {
    return "";
  }
}

async function refusalText(what: string, res: Response): Promise<string> {
  const code = await errorCode(res);
  return code === "" ? `${what} (${res.status})` : `${what}: ${code} (${res.status})`;
}

function answerBodyFor(
  held: HeldDialog,
  action: "approve" | "decline",
  digit: string | null,
): Record<string, string> {
  const base = { stateKey: held.stateKey, action, dialogId: held.dialogId };
  return action === "approve" ? { ...base, option: digit ?? "" } : { ...base, reason: DECLINE_REASON };
}

export async function answerHeld(
  held: HeldDialog,
  action: "approve" | "decline",
  fetchImpl: typeof fetch = fetch,
): Promise<AnswerOutcome> {
  const digit = plainYesDigit(held);
  if (action === "approve") {
    if (held.declineOnly) return { kind: "error", message: "Decline only: a person must answer in the pane." };
    if (digit === null) return { kind: "error", message: "No plain Yes option: answer in the pane." };
  }
  const url = `/api/terminal/sessions/${encodeURIComponent(held.sessionId)}/accept/answer`;
  try {
    const res = await fetchImpl(url, {
      method: "POST",
      headers: jsonHeaders(),
      body: JSON.stringify(answerBodyFor(held, action, digit)),
    });
    if (res.ok) return { kind: "ok" };
    const paneReason = PANE_STATUS[res.status];
    if (paneReason !== undefined) return { kind: "pane", reason: paneReason };
    return { kind: "error", message: await refusalText("Refused", res) };
  } catch {
    return { kind: "error", message: "Could not reach the daemon." };
  }
}

async function postAction(
  url: string,
  body: Record<string, unknown>,
  what: string,
  fetchImpl: typeof fetch,
): Promise<ActionOutcome> {
  try {
    const res = await fetchImpl(url, { method: "POST", headers: jsonHeaders(), body: JSON.stringify(body) });
    if (res.ok) return { ok: true };
    return { ok: false, message: await refusalText(what, res) };
  } catch {
    return { ok: false, message: `${what}: could not reach the daemon.` };
  }
}

export function endEmergency(id: string, fetchImpl: typeof fetch = fetch): Promise<ActionOutcome> {
  return postAction(EMERGENCY_END_URL, { id }, "Could not end the emergency", fetchImpl);
}

export function resumePause(fetchImpl: typeof fetch = fetch): Promise<ActionOutcome> {
  return postAction(EMERGENCY_RESUME_URL, {}, "Could not resume", fetchImpl);
}

export interface PollingStore<T> {
  subscribe: (fn: () => void) => () => void;
  getSnapshot: () => T;
  refresh: () => void;
}

export interface PollingDeps<T> {
  fetchRaw: () => Promise<unknown>;
  parse: (raw: unknown) => T | null;
  unavailable: T;
  intervalMs: number;
  graceMs: number;
  equals?: (a: T, b: T) => boolean;
  now: () => number;
  setTimer: (fn: () => void, ms: number) => unknown;
  clearTimer: (handle: unknown) => void;
  isVisible: () => boolean;
  onVisibility: (fn: () => void) => () => void;
  gate?: (release: () => void) => () => void;
}

interface PollState<T> {
  readonly deps: PollingDeps<T>;
  readonly subs: Set<() => void>;
  snapshot: T;
  lastGoodAt: number | null;
  timer: unknown;
  inflight: boolean;
  again: boolean;
  run: number;
  unlisten: (() => void) | null;
  cancelGate: (() => void) | null;
}

function publish<T>(st: PollState<T>, next: T): void {
  const same = st.deps.equals ?? Object.is;
  if (same(next, st.snapshot)) return;
  st.snapshot = next;
  for (const fn of [...st.subs]) fn();
}

function onFailure<T>(st: PollState<T>): void {
  const stale = st.lastGoodAt === null || st.deps.now() - st.lastGoodAt > st.deps.graceMs;
  if (stale) publish(st, st.deps.unavailable);
}

function onAnswer<T>(st: PollState<T>, raw: unknown): void {
  const parsed = st.deps.parse(raw);
  if (parsed === null) {
    onFailure(st);
    return;
  }
  st.lastGoodAt = st.deps.now();
  publish(st, parsed);
}

function clearTimer<T>(st: PollState<T>): void {
  if (st.timer !== null) st.deps.clearTimer(st.timer);
  st.timer = null;
}

function schedule<T>(st: PollState<T>, thisRun: number): void {
  if (thisRun !== st.run || !st.deps.isVisible()) return;
  st.timer = st.deps.setTimer(() => {
    st.timer = null;
    tick(st);
  }, st.deps.intervalMs);
}

function onPollEnd<T>(st: PollState<T>, thisRun: number): void {
  if (thisRun !== st.run) return;
  st.inflight = false;
  if (!st.again) {
    schedule(st, thisRun);
    return;
  }
  st.again = false;
  tick(st);
}

function tick<T>(st: PollState<T>): void {
  if (st.inflight || st.subs.size === 0 || !st.deps.isVisible()) return;
  st.inflight = true;
  const thisRun = st.run;
  st.deps
    .fetchRaw()
    .then(
      (raw) => {
        if (thisRun === st.run) onAnswer(st, raw);
      },
      () => {
        if (thisRun === st.run) onFailure(st);
      },
    )
    .finally(() => onPollEnd(st, thisRun));
}

function onVisible<T>(st: PollState<T>): void {
  if (st.subs.size === 0) return;
  if (st.deps.isVisible()) {
    if (st.timer === null) tick(st);
  } else {
    clearTimer(st);
  }
}

function startPolling<T>(st: PollState<T>): void {
  st.run++;
  st.inflight = false;
  st.again = false;
  st.unlisten = st.deps.onVisibility(() => onVisible(st));
  const { gate } = st.deps;
  if (gate === undefined) {
    tick(st);
    return;
  }
  const run = st.run;
  st.cancelGate = gate(() => {
    st.cancelGate = null;
    if (run === st.run) tick(st);
  });
}

function stopPolling<T>(st: PollState<T>): void {
  st.cancelGate?.();
  st.cancelGate = null;
  st.run++;
  st.inflight = false;
  st.again = false;
  clearTimer(st);
  st.unlisten?.();
  st.unlisten = null;
  st.lastGoodAt = null;
  st.snapshot = st.deps.unavailable;
}

function refreshNow<T>(st: PollState<T>): void {
  if (st.subs.size === 0) return;
  if (st.inflight) {
    st.again = true;
    return;
  }
  clearTimer(st);
  tick(st);
}

export function createPollingStore<T>(deps: PollingDeps<T>): PollingStore<T> {
  const st: PollState<T> = {
    deps,
    subs: new Set(),
    snapshot: deps.unavailable,
    lastGoodAt: null,
    timer: null,
    inflight: false,
    again: false,
    run: 0,
    unlisten: null,
    cancelGate: null,
  };
  return {
    subscribe(fn) {
      st.subs.add(fn);
      if (st.subs.size === 1) startPolling(st);
      return () => {
        if (!st.subs.delete(fn)) return;
        if (st.subs.size === 0) stopPolling(st);
      };
    },
    getSnapshot: () => st.snapshot,
    refresh: () => refreshNow(st),
  };
}

async function getJson(url: string): Promise<unknown> {
  const res = await fetch(url, { headers: { ...csrfHeaders() } });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return res.json();
}

export const browserDeps = {
  now: () => Date.now(),
  setTimer: (fn: () => void, ms: number): unknown => after(ms, fn),
  clearTimer: (h: unknown): void => (h as () => void)(),
  isVisible: (): boolean => typeof document === "undefined" || document.visibilityState === "visible",
  onVisibility: (fn: () => void): (() => void) => {
    if (typeof document === "undefined") return () => {};
    document.addEventListener("visibilitychange", fn);
    return () => document.removeEventListener("visibilitychange", fn);
  },
};

export function structurallyEqual<T>(a: T, b: T): boolean {
  return a === b || JSON.stringify(a) === JSON.stringify(b);
}

const emergencyStore = createPollingStore<EmergencyState>({
  ...browserDeps,
  fetchRaw: () => getJson(EMERGENCY_URL),
  parse: parseEmergency,
  unavailable: NO_EMERGENCY,
  intervalMs: EMERGENCY_POLL_MS,
  graceMs: EMERGENCY_GRACE_MS,
  equals: structurallyEqual,
});

const NO_HELD: readonly HeldDialog[] = Object.freeze([]);

const heldStore = createPollingStore<readonly HeldDialog[]>({
  ...browserDeps,
  fetchRaw: () => getJson(HELD_URL),
  parse: parseHeld,
  unavailable: NO_HELD,
  intervalMs: HELD_POLL_MS,
  graceMs: HELD_GRACE_MS,
  equals: structurallyEqual,
});

const noopSubscribe = (): (() => void) => () => {};

export function useEmergency(): EmergencyState {
  return useSyncExternalStore(emergencyStore.subscribe, emergencyStore.getSnapshot, () => NO_EMERGENCY);
}

export function useHeldDialogs(active: boolean): readonly HeldDialog[] {
  return useSyncExternalStore(
    active ? heldStore.subscribe : noopSubscribe,
    active ? heldStore.getSnapshot : () => NO_HELD,
    () => NO_HELD,
  );
}

export function refreshEmergency(): void {
  emergencyStore.refresh();
}

export function refreshHeld(): void {
  heldStore.refresh();
}
