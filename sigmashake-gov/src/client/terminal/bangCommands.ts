import { csrfHeaders } from "../lib/csrf";
import { afterFirstPaneUsable } from "../lib/bootGate";
import { browserDeps, createPollingStore, type PollingStore, structurallyEqual } from "./emergency";
import { isRecord } from "./hostStatus/parseUtil";
import { allLeaves, type MuxState } from "./paneTree";
import type { TerminalHandle } from "./Terminal";

export interface BangItem {
  index: number;
  command: string;
  multiline: boolean;
  ruleId: string;
  ran: boolean;
}

export interface BangPrompt {
  ready: boolean;
  bashMode: boolean;
  hasDraft: boolean;
  faintGuardMs?: number;
}

export interface BangResponse {
  sessionId: string;
  agent: string;
  supported: boolean;
  turnId: string;
  items: BangItem[];
  rejected: number;
  omitted: number;
  turnEnded: boolean;
  bashReply: boolean;
  prompt: BangPrompt;
}

export const NO_BANG: BangResponse = Object.freeze({
  sessionId: "",
  agent: "",
  supported: false,
  turnId: "",
  items: [],
  rejected: 0,
  omitted: 0,
  turnEnded: false,
  bashReply: false,
  prompt: Object.freeze({ ready: false, bashMode: false, hasDraft: false }),
});

export const BANG_MAX_COMMAND_BYTES = 4096;

export const BANG_POLL_MS = 4_000;
export const BANG_BACKOFF_MS = 60_000;
const BANG_GRACE_MS = 12_000;

export function bangUrl(sessionId: string): string {
  return `/api/terminal/sessions/${encodeURIComponent(sessionId)}/bang-commands`;
}

type Rec = Record<string, unknown>;

function parseItem(v: unknown): BangItem | null {
  if (!isRecord(v)) return null;
  const { index, command, multiline, ruleId, ran } = v;
  if (typeof index !== "number" || !Number.isInteger(index)) return null;
  if (typeof command !== "string" || typeof ruleId !== "string") return null;
  if (typeof multiline !== "boolean" || typeof ran !== "boolean") return null;
  return { index, command, multiline, ruleId, ran };
}

function parsePrompt(v: unknown): BangPrompt | null {
  if (!isRecord(v)) return null;
  const { ready, bashMode, hasDraft } = v;
  if (typeof ready !== "boolean" || typeof bashMode !== "boolean" || typeof hasDraft !== "boolean") return null;
  const guard = v["faintGuardMs"];
  if (typeof guard === "number" && Number.isInteger(guard) && guard > 0) return { ready, bashMode, hasDraft, faintGuardMs: guard };
  return { ready, bashMode, hasDraft };
}

function parseList<T>(v: unknown, one: (x: unknown) => T | null): T[] | null {
  if (!Array.isArray(v)) return null;
  const out: T[] = [];
  for (const x of v) {
    const parsed = one(x);
    if (parsed === null) return null;
    out.push(parsed);
  }
  return out;
}

type Head = Pick<BangResponse, "sessionId" | "agent" | "supported" | "turnId" | "rejected" | "omitted">;

function parseHead(raw: Rec): Head | null {
  const { sessionId, agent, supported, turnId, rejected, omitted } = raw;
  if (typeof sessionId !== "string" || typeof agent !== "string" || typeof supported !== "boolean") return null;
  if (typeof turnId !== "string") return null;
  if (typeof rejected !== "number" || !Number.isInteger(rejected)) return null;
  if (typeof omitted !== "number" || !Number.isInteger(omitted)) return null;
  return { sessionId, agent, supported, turnId, rejected, omitted };
}

type TurnFlags = Pick<BangResponse, "turnEnded" | "bashReply">;

function parseTurnFlags(raw: Rec): TurnFlags | null {
  const { turnEnded, bashReply } = raw;
  if (typeof turnEnded !== "boolean" || typeof bashReply !== "boolean") return null;
  return { turnEnded, bashReply };
}

export function parseBang(raw: unknown): BangResponse | null {
  if (!isRecord(raw)) return null;
  const head = parseHead(raw);
  const flags = parseTurnFlags(raw);
  const items = parseList(raw["items"], parseItem);
  const prompt = parsePrompt(raw["prompt"]);
  if (head === null || flags === null || items === null || prompt === null) return null;
  return { ...head, ...flags, items, prompt };
}

const WS_RUN = /\p{White_Space}+/u;
const WS_EDGE = /^\p{White_Space}+|\p{White_Space}+$/gu;

export function normalizeBang(command: string): string {
  const lines = command
    .replace(/\r\n/g, "\n")
    .split("\n")
    .map((line) => line.split(WS_RUN).filter((word) => word !== "").join(" "));
  return lines.join("\n").replace(WS_EDGE, "");
}

const HOSTILE_SINGLE = /(?!\t)[\p{Cc}\p{Cf}\p{Zl}\p{Zp}\p{Cs}\p{Default_Ignorable_Code_Point}]/u;
const HOSTILE_MULTI = /(?![\t\n])[\p{Cc}\p{Cf}\p{Zl}\p{Zp}\p{Cs}\p{Default_Ignorable_Code_Point}]/u;

export function sanitizeBang(command: string, multiline: boolean): boolean {
  if (command.trim() === "") return false;
  if (command.includes("[200~") || command.includes("[201~")) return false;
  if (new TextEncoder().encode(command).length > BANG_MAX_COMMAND_BYTES) return false;
  return !(multiline ? HOSTILE_MULTI : HOSTILE_SINGLE).test(command);
}

export function bangRunBlocker(item: BangItem): string | null {
  if (item.ran) return "Already run.";
  if (!sanitizeBang(item.command, item.multiline)) return "Blocked: the text has control or hidden characters.";
  return null;
}

export interface BangDeps {
  fetchBang: (sessionId: string, timeoutMs?: number) => Promise<BangResponse | null>;
  trySend: (data: string) => boolean;
  sleep: (ms: number) => Promise<void>;
  now: () => number;
  isStopped: () => boolean;
}

export type BangOutcome = { kind: "done" } | { kind: "failed"; message: string; ran?: true };

export const BANG_STEP_MS = 100;
export const BANG_STEP_MAX_MS = 2_000;
export const BANG_DONE_STEP_MS = 500;
export const BANG_DONE_MAX_MS = 10 * 60_000;
export const BANG_REPLY_MAX_MS = 10 * 60_000;
const DONE_FETCH_FAILURES = 5;

const PASTE_START = "\x1b[200~";
const PASTE_END = "\x1b[201~";
const NOT_CONNECTED = "The pane is not connected.";
const LEFT_IN_PANE = " The pane can hold the typed text. Clear it with Ctrl+U.";
const STOPPED = "Stopped.";
const STOP_NOTE_RUNNING = " The command can still run in the pane.";
const STOP_NOTE_REPLY = " Claude can still answer in the pane.";
const OTHER_TURN = "Another agent turn started.";
const REPLY_TIMEOUT = "The reply to the command did not end in time. The next commands were not run.";

type Poll = { ok: true; res: BangResponse } | { ok: false; message: string };

interface PollSpec {
  sessionId: string;
  turnId: string;
  until: (res: BangResponse) => boolean;
  stepMs: number;
  maxMs: number;
  tolerate: number;
  timeoutMessage: string;
  guard?: (res: BangResponse) => string | null;
}

function pollFail(message: string): Poll {
  return { ok: false, message };
}

function pollVerdict(res: BangResponse | null, spec: PollSpec, failures: number): Poll | null {
  if (res === null) return failures > spec.tolerate ? pollFail("Could not read the pane state.") : null;
  if (!res.supported) return pollFail("The agent state is not available.");
  if (res.turnId !== spec.turnId) return pollFail("The agent turn changed.");
  if (spec.until(res)) return { ok: true, res };
  const stop = spec.guard?.(res) ?? null;
  return stop === null ? null : pollFail(stop);
}

async function pollUntil(deps: BangDeps, spec: PollSpec): Promise<Poll> {
  const startedAt = deps.now();
  let failures = 0;
  for (let first = true; ; first = false) {
    if (deps.isStopped()) return pollFail(STOPPED);
    const left = spec.maxMs - (deps.now() - startedAt);
    if (!first && left <= 0) return pollFail(spec.timeoutMessage);
    const res = await deps.fetchBang(spec.sessionId, Math.max(1, left));
    failures = res === null ? failures + 1 : 0;
    const verdict = pollVerdict(res, spec, failures);
    if (verdict !== null) return verdict;
    const rest = spec.maxMs - (deps.now() - startedAt);
    if (rest > 0) await deps.sleep(Math.min(spec.stepMs, rest));
  }
}

function itemByCommand(res: BangResponse, norm: string, exact: string): BangItem | undefined {
  const same = res.items.find((it) => it.command === exact);
  if (same !== undefined) return same;
  return res.items.find((it) => normalizeBang(it.command) === norm);
}

export function bangPayload(item: BangItem): string {
  const asPaste = item.multiline || /[\n\t]/.test(item.command);
  return asPaste ? `${PASTE_START}${item.command}${PASTE_END}` : item.command;
}

export const BANG_READY_STEP_MS = 150;
export const BANG_READY_WAIT_MS = 1_500;
export const BANG_GUARD_WAIT_MAX_MS = 11_000;

export function guardWaitMessage(waitMs: number): string {
  const secs = Math.max(1, Math.ceil(Math.min(waitMs, BANG_GUARD_WAIT_MAX_MS) / 1000));
  return `A key was typed in the pane a moment ago. Waiting up to ${secs} s for it to settle. Stop ends the wait.`;
}
const BANG_LAST_READ_MS = 500;
const NOT_READY = "The pane is not at an empty Claude prompt.";
const RECENT_KEY = "The pane had a key typed a moment ago. Wait a few seconds and run again.";

function mayBeRepainting(res: BangResponse): boolean {
  return !res.prompt.ready && !res.prompt.bashMode && !res.prompt.hasDraft;
}

function guardLeft(res: BangResponse): number {
  return res.prompt.faintGuardMs ?? 0;
}

async function firstRead(
  deps: BangDeps,
  sessionId: string,
  turnId: string,
  opts: BangRunOptions,
): Promise<BangResponse | null> {
  const first = await deps.fetchBang(sessionId);
  if (first === null || !first.supported || first.turnId !== turnId || !mayBeRepainting(first)) return first;
  const guardMs = guardLeft(first);
  if (guardMs > 0) opts.onGuardWait?.(guardMs);
  const settled = await pollUntil(deps, {
    sessionId,
    turnId,
    until: (r) => !mayBeRepainting(r),
    stepMs: BANG_READY_STEP_MS,
    maxMs: guardMs > 0 ? Math.min(guardMs + BANG_READY_STEP_MS, BANG_GUARD_WAIT_MAX_MS) : BANG_READY_WAIT_MS,
    tolerate: guardMs > 0 ? 1 : 0,
    timeoutMessage: NOT_READY,
  });
  if (settled.ok) return settled.res;
  return deps.isStopped() ? first : deps.fetchBang(sessionId, BANG_LAST_READ_MS);
}

function checkStart(
  res: BangResponse | null,
  turnId: string,
  norm: string,
  exact: string,
): { ok: true; item: BangItem } | { ok: false; message: string } {
  if (res === null) return { ok: false, message: "Could not read the pane state." };
  if (!res.supported) return { ok: false, message: "The agent state is not available." };
  if (res.turnId !== turnId) return { ok: false, message: "The agent turn changed." };
  if (!res.prompt.ready) return { ok: false, message: guardLeft(res) > 0 ? RECENT_KEY : NOT_READY };
  const item = itemByCommand(res, norm, exact);
  if (item === undefined) return { ok: false, message: "The command is no longer in the latest turn." };
  const blocker = bangRunBlocker(item);
  if (blocker !== null) return { ok: false, message: blocker };
  return { ok: true, item };
}

export interface BangRunOptions {
  awaitReply?: boolean;
  onReplyWait?: () => void;
  onGuardWait?: (waitMs: number) => void;
}

interface Run {
  sessionId: string;
  turnId: string;
  item: BangItem;
  opts: BangRunOptions;
  replying?: true;
}

function stepSpec(run: Run, until: PollSpec["until"], timeoutMessage: string): PollSpec {
  const { sessionId, turnId } = run;
  return { sessionId, turnId, tolerate: 0, until, stepMs: BANG_STEP_MS, maxMs: BANG_STEP_MAX_MS, timeoutMessage };
}

type Step = (deps: BangDeps, run: Run) => Promise<string | null>;

const enterBashMode: Step = async (deps, run) => {
  if (!deps.trySend("!")) return NOT_CONNECTED;
  const spec = stepSpec(run, (r) => r.prompt.bashMode, "The pane did not enter bash mode.");
  const bash = await pollUntil(deps, spec);
  return bash.ok ? null : bash.message + LEFT_IN_PANE;
};

const typeText: Step = async (deps, run) => {
  if (!deps.trySend(bangPayload(run.item))) return NOT_CONNECTED + LEFT_IN_PANE;
  const spec = stepSpec(run, (r) => r.prompt.bashMode && r.prompt.hasDraft, "The pane did not show the typed command.");
  const draft = await pollUntil(deps, spec);
  if (!draft.ok) return draft.message + LEFT_IN_PANE;
  return deps.isStopped() ? STOPPED + LEFT_IN_PANE : null;
};

function foreignTurn(r: BangResponse): string | null {
  return !r.turnEnded && !r.bashReply ? OTHER_TURN : null;
}

const submitAndWait: Step = async (deps, run) => {
  if (!deps.trySend("\r")) return NOT_CONNECTED + LEFT_IN_PANE;
  const { sessionId, turnId, item, opts } = run;
  const norm = normalizeBang(item.command);
  const ran = (r: BangResponse): boolean => itemByCommand(r, norm, item.command)?.ran === true;
  const done = await pollUntil(deps, {
    sessionId,
    turnId,
    until: (r) => ran(r) && (r.prompt.ready || (!r.turnEnded && r.bashReply)),
    stepMs: BANG_DONE_STEP_MS,
    maxMs: BANG_DONE_MAX_MS,
    tolerate: DONE_FETCH_FAILURES,
    timeoutMessage: "The command did not end in time. It can still run.",
    guard: foreignTurn,
  });
  if (!done.ok) return done.message === STOPPED ? done.message + STOP_NOTE_RUNNING : done.message;
  if (opts.awaitReply !== true || done.res.prompt.ready) return null;
  run.replying = true;
  opts.onReplyWait?.();
  const reply = await pollUntil(deps, {
    sessionId,
    turnId,
    until: (r) => r.prompt.ready,
    stepMs: BANG_DONE_STEP_MS,
    maxMs: BANG_REPLY_MAX_MS,
    tolerate: DONE_FETCH_FAILURES,
    timeoutMessage: REPLY_TIMEOUT,
    guard: foreignTurn,
  });
  if (reply.ok) return null;
  return reply.message === STOPPED ? reply.message + STOP_NOTE_REPLY : reply.message;
};

const STEPS: readonly Step[] = [enterBashMode, typeText, submitAndWait];

export async function runBangItem(
  deps: BangDeps,
  sessionId: string,
  item: BangItem,
  turnId: string,
  opts: BangRunOptions = {},
): Promise<BangOutcome> {
  const read = await firstRead(deps, sessionId, turnId, opts);
  if (deps.isStopped()) return { kind: "failed", message: STOPPED };
  const start = checkStart(read, turnId, normalizeBang(item.command), item.command);
  if (!start.ok) return { kind: "failed", message: start.message };
  const run: Run = { sessionId, turnId, item: start.item, opts };
  for (const step of STEPS) {
    const failure = await step(deps, run);
    if (failure === null) continue;
    return run.replying ? { kind: "failed", message: failure, ran: true } : { kind: "failed", message: failure };
  }
  return { kind: "done" };
}

export function handleForSession(
  muxState: MuxState,
  sessionId: string,
  getTermHandle: (leafId: string) => TerminalHandle | null,
): TerminalHandle | null {
  for (const win of muxState.windows) {
    for (const leaf of allLeaves(win.root)) {
      if (leaf.sessionId === sessionId) return getTermHandle(leaf.id);
    }
  }
  return null;
}

export type FetchLike = (input: string, init?: RequestInit) => Promise<Response>;

export interface BangFetchDeps {
  now: () => number;
  fetchImpl: FetchLike;
}

function unsupportedRaw(sessionId: string): Rec {
  return { ...NO_BANG, sessionId, items: [], prompt: { ...NO_BANG.prompt } };
}

const BACKOFF_STATUS: ReadonlySet<number> = new Set([401, 403, 404]);

export function createBangFetcher(sessionId: string, deps: BangFetchDeps): () => Promise<unknown> {
  let backoffUntil = 0;
  let last: unknown;
  return async () => {
    if (last !== undefined && deps.now() < backoffUntil) return last;
    const res = await deps.fetchImpl(bangUrl(sessionId), { headers: { ...csrfHeaders() } });
    if (BACKOFF_STATUS.has(res.status)) {
      last = unsupportedRaw(sessionId);
      backoffUntil = deps.now() + BANG_BACKOFF_MS;
      return last;
    }
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    const raw: unknown = await res.json();
    if (parseBang(raw)?.supported === false) {
      last = raw;
      backoffUntil = deps.now() + BANG_BACKOFF_MS;
    }
    return raw;
  };
}

export async function fetchBangOnce(
  sessionId: string,
  fetchImpl: FetchLike = (u, i) => fetch(u, i),
  timeoutMs?: number,
): Promise<BangResponse | null> {
  try {
    const init: RequestInit = { headers: { ...csrfHeaders() } };
    if (timeoutMs !== undefined) init.signal = AbortSignal.timeout(timeoutMs);
    const res = await fetchImpl(bangUrl(sessionId), init);
    if (!res.ok) return null;
    return parseBang(await res.json());
  } catch {
    return null;
  }
}

const stores = new Map<string, PollingStore<BangResponse>>();

export function getBangStore(sessionId: string): PollingStore<BangResponse> {
  const known = stores.get(sessionId);
  if (known !== undefined) return known;
  const made = createPollingStore<BangResponse>({
    ...browserDeps,
    gate: afterFirstPaneUsable,
    fetchRaw: createBangFetcher(sessionId, { now: browserDeps.now, fetchImpl: (url, init) => fetch(url, init) }),
    parse: parseBang,
    unavailable: NO_BANG,
    intervalMs: BANG_POLL_MS,
    graceMs: BANG_GRACE_MS,
    equals: structurallyEqual,
  });
  let subscribers = 0;
  const store: PollingStore<BangResponse> = {
    ...made,
    subscribe(fn) {
      const off = made.subscribe(fn);
      subscribers++;
      let left = false;
      return () => {
        if (left) return;
        left = true;
        off();
        subscribers--;
        queueMicrotask(() => {
          if (subscribers === 0 && stores.get(sessionId) === store) stores.delete(sessionId);
        });
      };
    },
  };
  stores.set(sessionId, store);
  return store;
}

export function pendingCount(res: BangResponse): number {
  if (!res.supported) return 0;
  return res.items.filter((it) => !it.ran).length;
}

export interface BangPanelOpen {
  sessionId: string;
  opener: HTMLElement | null;
}

let panelOpen: BangPanelOpen | null = null;
const panelListeners = new Set<() => void>();

function emitPanel(next: BangPanelOpen | null): void {
  panelOpen = next;
  for (const fn of [...panelListeners]) fn();
}

export const bangPanelStore = {
  subscribe(fn: () => void): () => void {
    panelListeners.add(fn);
    return () => {
      panelListeners.delete(fn);
    };
  },
  getSnapshot: (): BangPanelOpen | null => panelOpen,
};

export function openBangPanel(sessionId: string, opener: HTMLElement | null): void {
  emitPanel({ sessionId, opener });
}

export function closeBangPanel(): void {
  if (panelOpen !== null) emitPanel(null);
}
