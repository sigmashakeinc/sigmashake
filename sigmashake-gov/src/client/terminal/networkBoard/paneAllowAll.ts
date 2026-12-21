import {afterFirstPaneUsable} from "../../lib/bootGate";
import {csrfHeaders} from "../../lib/csrf";
import {after} from "../../lib/timers";
import {type Problem, problemFromResponse, problemFromThrow} from "./networkStore";
import {isRecord} from "./networkModel";

export const PANE_ALLOW_TIMEOUT_MS = 4_000;

export const paneAllowAllUrl = (paneId: string): string =>
  `/api/terminal/sessions/${encodeURIComponent(paneId)}/network-allow-all`;

export const ALLOW_ALL_WARNING = "All domains are allowed in this pane. SSG does not ask about new domains. DENY rules still apply.";

export interface PaneAllowAllSnapshot {
  readonly enabled: ReadonlyMap<string, boolean>;
  readonly pending: ReadonlySet<string>;
  readonly errors: ReadonlyMap<string, string>;
}

export interface PaneAllowAllStore {
  subscribe(listener: () => void): () => void;
  getSnapshot(): PaneAllowAllSnapshot;
  load(paneId: string): Promise<void>;
  forget(paneId: string): void;
  set(paneId: string, enabled: boolean): Promise<boolean>;
}

export interface PaneAllowAllOptions {
  fetchImpl?: typeof fetch;
  timeoutMs?: number;
  gate?: (release: () => void) => () => void;
}

const INITIAL: PaneAllowAllSnapshot = {enabled: new Map(), pending: new Set(), errors: new Map()};

function parseJson(text: string): unknown {
  try {
    return JSON.parse(text);
  } catch {
    return null;
  }
}

export function paneAllowAllProblem(status: number, bodyText: string): string {
  switch (status) {
    case 403:
      return problemFromResponse(status, bodyText).message;
    case 404:
      return "This pane is closed.";
    case 409:
      return "Too many panes have the switch on. Turn it off in another pane and try again.";
    case 500:
      return "ssg could not save the switch. The switch keeps its old value. Try again.";
    default:
      return problemFromResponse(status, bodyText).message;
  }
}

type Answer =
  | {readonly ok: true; readonly enabled: boolean}
  | {readonly ok: false; readonly message: string};

function decode(text: string): boolean | null {
  const body = parseJson(text);
  return isRecord(body) && typeof body["enabled"] === "boolean" ? body["enabled"] : null;
}

interface Core {
  snapshot: PaneAllowAllSnapshot;
  readonly listeners: Set<() => void>;
  readonly generations: Map<string, number>;
  readonly timeoutMs: number;
  readonly fetchImpl: typeof fetch | undefined;
  readonly gate: ((release: () => void) => () => void) | undefined;
}

const generationOf = (core: Core, id: string): number => core.generations.get(id) ?? 0;

function bump(core: Core, id: string): number {
  const next = generationOf(core, id) + 1;
  core.generations.set(id, next);
  return next;
}

function publish(core: Core, patch: Partial<PaneAllowAllSnapshot>): void {
  core.snapshot = {...core.snapshot, ...patch};
  for (const listener of [...core.listeners]) listener();
}

const withValue = (core: Core, id: string, enabled: boolean): ReadonlyMap<string, boolean> =>
  new Map(core.snapshot.enabled).set(id, enabled);

function withError(core: Core, id: string, message: string | null): ReadonlyMap<string, string> {
  const next = new Map(core.snapshot.errors);
  if (message === null) next.delete(id);
  else next.set(id, message);
  return next;
}

function withPending(core: Core, id: string, on: boolean): ReadonlySet<string> {
  const next = new Set(core.snapshot.pending);
  if (on) next.add(id);
  else next.delete(id);
  return next;
}

function requestInit(method: "GET" | "PUT", body: string | undefined, signal: AbortSignal): RequestInit {
  const hasBody = body !== undefined;
  return {
    method,
    headers: {
      Accept: "application/json",
      ...(hasBody ? {"Content-Type": "application/json"} : {}),
      ...csrfHeaders(),
    },
    ...(hasBody ? {body} : {}),
    signal,
  };
}

function toAnswer(status: number, text: string): Answer {
  if (status < 200 || status >= 300) return {ok: false, message: paneAllowAllProblem(status, text)};
  const enabled = decode(text);
  return enabled === null ? {ok: false, message: "Unexpected answer from ssg."} : {ok: true, enabled};
}

async function request(core: Core, id: string, method: "GET" | "PUT", body?: string): Promise<Answer> {
  const own = new AbortController();
  const cancelTimer = after(core.timeoutMs, () => own.abort());
  try {
    const response = await (core.fetchImpl ?? fetch)(paneAllowAllUrl(id), requestInit(method, body, own.signal));
    return toAnswer(response.status, await response.text());
  } catch {
    const problem: Problem = problemFromThrow(own.signal.aborted);
    return {ok: false, message: problem.message};
  } finally {
    cancelTimer();
  }
}

function apply(core: Core, id: string, answer: Answer): boolean {
  if (answer.ok) publish(core, {enabled: withValue(core, id, answer.enabled), errors: withError(core, id, null)});
  else publish(core, {errors: withError(core, id, answer.message)});
  return answer.ok;
}

function forgetPane(core: Core, id: string): void {
  bump(core, id);
  const enabled = new Map(core.snapshot.enabled);
  const errors = new Map(core.snapshot.errors);
  const pending = new Set(core.snapshot.pending);
  const hadEnabled = enabled.delete(id);
  const hadError = errors.delete(id);
  const hadPending = pending.delete(id);
  if (hadEnabled || hadError || hadPending) publish(core, {enabled, errors, pending});
}

async function loadPane(core: Core, id: string): Promise<void> {
  if (id === "") return;
  const generation = generationOf(core, id);
  const racing = core.snapshot.pending.has(id);
  const { gate } = core;
  if (gate !== undefined) {
    await new Promise<void>((release) => {
      gate(release);
    });
  }
  const answer = await request(core, id, "GET");
  if (racing || generation !== generationOf(core, id) || core.snapshot.pending.has(id)) return;
  apply(core, id, answer);
}

async function recoverAfterFailure(core: Core, id: string, generation: number, failure: Answer): Promise<void> {
  apply(core, id, failure);
  const reread = await request(core, id, "GET");
  if (generation !== generationOf(core, id)) return;
  if (reread.ok && !failure.ok) publish(core, {enabled: withValue(core, id, reread.enabled), errors: withError(core, id, failure.message)});
}

async function setPane(core: Core, id: string, enabled: boolean): Promise<boolean> {
  if (id === "" || core.snapshot.pending.has(id)) return false;
  const generation = bump(core, id);
  publish(core, {pending: withPending(core, id, true), errors: withError(core, id, null)});
  const answer = await request(core, id, "PUT", JSON.stringify({enabled}));
  if (generation !== generationOf(core, id)) return false;
  publish(core, {pending: withPending(core, id, false)});
  if (answer.ok) return apply(core, id, answer);
  await recoverAfterFailure(core, id, generation, answer);
  return false;
}

export function createPaneAllowAllStore(options: PaneAllowAllOptions = {}): PaneAllowAllStore {
  const core: Core = {
    snapshot: INITIAL,
    listeners: new Set(),
    generations: new Map(),
    timeoutMs: options.timeoutMs ?? PANE_ALLOW_TIMEOUT_MS,
    fetchImpl: options.fetchImpl,
    gate: options.gate,
  };
  return {
    subscribe: (listener) => {
      core.listeners.add(listener);
      return () => {
        core.listeners.delete(listener);
      };
    },
    getSnapshot: () => core.snapshot,
    forget: (id) => forgetPane(core, id),
    load: (id) => loadPane(core, id),
    set: (id, enabled) => setPane(core, id, enabled),
  };
}

let shared: PaneAllowAllStore | null = null;

export function sharedPaneAllowAllStore(): PaneAllowAllStore {
  shared ??= createPaneAllowAllStore({gate: afterFirstPaneUsable});
  return shared;
}
