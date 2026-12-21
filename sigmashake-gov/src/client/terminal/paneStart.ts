import {after} from "../lib/timers";

export const RENDER_START_IDLE_TIMEOUT_MS = 250;
const IDLE_FALLBACK_MS = 16;

export interface RenderStartScheduler {
  soon(cb: () => void): void;
  idle(cb: () => void, timeoutMs: number): () => void;
}

function realSoon(cb: () => void): void {
  if (typeof queueMicrotask === "function") queueMicrotask(cb);
  else void Promise.resolve().then(cb);
}

function realIdle(cb: () => void, timeoutMs: number): () => void {
  if (typeof requestIdleCallback === "function") {
    const id = requestIdleCallback(() => cb(), {timeout: timeoutMs});
    return () => {
      if (typeof cancelIdleCallback === "function") cancelIdleCallback(id);
    };
  }
  return after(IDLE_FALLBACK_MS, cb);
}

export const realRenderStartScheduler: RenderStartScheduler = {soon: realSoon, idle: realIdle};

export interface RenderStartTicket {
  promote(): void;
  cancel(): void;
}

export interface RenderStartQueue {
  enqueue(id: string, start: () => void, focused: boolean): RenderStartTicket;
  pendingCount(): number;
}

interface Entry {
  id: string;
  start: () => void;
  done: boolean;
}

const NOOP_TICKET: RenderStartTicket = {promote: () => undefined, cancel: () => undefined};

interface QueueState {
  sched: RenderStartScheduler;
  pending: Entry[];
  started: number;
  soonPending: boolean;
  idleCancel: (() => void) | null;
}

function runEntry(q: QueueState, entry: Entry, guarded: boolean): void {
  entry.done = true;
  q.started += 1;
  if (!guarded) {
    entry.start();
    return;
  }
  try {
    entry.start();
  } catch (error) {
    console.error("paneStart: renderer start failed for a pane", error);
  }
}

function removeEntry(q: QueueState, entry: Entry): boolean {
  const at = q.pending.indexOf(entry);
  if (at < 0) return false;
  q.pending.splice(at, 1);
  return true;
}

function runHead(q: QueueState): void {
  const head = q.pending.shift();
  if (head) runEntry(q, head, true);
}

function afterRun(q: QueueState): void {
  if (q.pending.length > 0) schedule(q);
  else q.started = 0;
}

function onSoon(q: QueueState): void {
  q.soonPending = false;
  if (q.pending.length === 0) return;
  if (q.started === 0) runHead(q);
  afterRun(q);
}

function onIdle(q: QueueState): void {
  q.idleCancel = null;
  runHead(q);
  afterRun(q);
}

function schedule(q: QueueState): void {
  if (q.pending.length === 0 || q.soonPending || q.idleCancel !== null) return;
  if (q.started === 0) {
    q.soonPending = true;
    q.sched.soon(() => onSoon(q));
    return;
  }
  q.idleCancel = q.sched.idle(() => onIdle(q), RENDER_START_IDLE_TIMEOUT_MS);
}

function dropIdleIfEmpty(q: QueueState): void {
  if (q.pending.length > 0) return;
  q.idleCancel?.();
  q.idleCancel = null;
  q.started = 0;
}

function promoteEntry(q: QueueState, entry: Entry): void {
  if (entry.done || !removeEntry(q, entry)) return;
  runEntry(q, entry, false);
  dropIdleIfEmpty(q);
}

function cancelEntry(q: QueueState, entry: Entry): void {
  if (entry.done) return;
  entry.done = true;
  removeEntry(q, entry);
  dropIdleIfEmpty(q);
}

function enqueueEntry(
  q: QueueState,
  id: string,
  start: () => void,
  focused: boolean,
): RenderStartTicket {
  const entry: Entry = {id, start, done: false};
  if (focused) {
    runEntry(q, entry, false);
    return NOOP_TICKET;
  }
  q.pending.push(entry);
  schedule(q);
  return {promote: () => promoteEntry(q, entry), cancel: () => cancelEntry(q, entry)};
}

export function createRenderStartQueue(
  sched: RenderStartScheduler = realRenderStartScheduler,
): RenderStartQueue {
  const q: QueueState = {sched, pending: [], started: 0, soonPending: false, idleCancel: null};
  return {
    enqueue: (id, start, focused) => enqueueEntry(q, id, start, focused),
    pendingCount: () => q.pending.length,
  };
}

let activeQueue: RenderStartQueue = createRenderStartQueue();

export const renderStartQueue: RenderStartQueue = {
  enqueue: (id, start, focused) => activeQueue.enqueue(id, start, focused),
  pendingCount: () => activeQueue.pendingCount(),
};

export function resetRenderStartQueueForTests(sched?: RenderStartScheduler): void {
  activeQueue = createRenderStartQueue(sched);
}

export type PaneStartState = "unarmed" | "opening" | "immediate" | "waiting" | "starting" | "ready";

export interface PaneStartArm {
  queue: RenderStartQueue;
  id: string;
  begin: () => void;
  onFirstFit: (ok: boolean) => void;
}

export interface PaneOpenDefer {
  queue: RenderStartQueue;
  id: string;
  open: () => void;
}

export interface PaneStart {
  focused: boolean;
  fitOk: boolean;
  readonly state: PaneStartState;
  readonly blocked: boolean;
  readonly firstFitPending: boolean;
  deferOpen(defer: PaneOpenDefer): void;
  openFailed(): void;
  arm(arm: PaneStartArm): void;
  promote(): void;
  onFirstFit(cb: (ok: boolean) => void): () => void;
  firstFitDone(): void;
  dispose(): void;
}

interface StartCtx {
  state: PaneStartState;
  ticket: RenderStartTicket | null;
  openTicket: RenderStartTicket | null;
  openPromoted: boolean;
  listeners: Array<(ok: boolean) => void>;
  pub: PaneStart;
}

function ctxDispose(c: StartCtx): void {
  c.ticket?.cancel();
  c.ticket = null;
  c.openTicket?.cancel();
  c.openTicket = null;
  c.openPromoted = false;
  c.listeners = [];
  c.state = "unarmed";
}

function ctxFirstFitDone(c: StartCtx): void {
  if (c.state !== "starting") return;
  c.state = "ready";
  const ok = c.pub.fitOk;
  const run = c.listeners;
  c.listeners = [];
  for (const cb of run) cb(ok);
}

function ctxFailFirstFit(c: StartCtx): void {
  if (c.state !== "starting") return;
  c.pub.fitOk = false;
  ctxFirstFitDone(c);
}

function ctxDeferOpen(c: StartCtx, defer: PaneOpenDefer): void {
  ctxDispose(c);
  c.state = "opening";
  c.openTicket = defer.queue.enqueue(
    defer.id,
    () => {
      c.openTicket = null;
      defer.open();
    },
    false,
  );
}

function ctxOpenFailed(c: StartCtx): void {
  if (c.state !== "opening") return;
  c.state = "starting";
  c.pub.fitOk = false;
  ctxFirstFitDone(c);
}

function ctxBegin(c: StartCtx, arm: PaneStartArm, track: boolean): void {
  if (track && (c.state === "waiting" || c.state === "immediate")) c.state = "starting";
  try {
    arm.begin();
  } catch (error) {
    ctxFailFirstFit(c);
    throw error;
  }
}

function ctxArm(c: StartCtx, arm: PaneStartArm): void {
  const carried = c.state === "opening" ? c.listeners : [];
  const promoted = c.state === "opening" && c.openPromoted;
  ctxDispose(c);
  const focused = c.pub.focused || promoted;
  c.state = focused ? "immediate" : "waiting";
  c.listeners = [arm.onFirstFit, ...carried];
  const track = !focused || carried.length > 0;
  c.ticket = arm.queue.enqueue(arm.id, () => ctxBegin(c, arm, track), focused);
}

function ctxPromote(c: StartCtx): void {
  if (c.state === "waiting") c.ticket?.promote();
  else if (c.state === "opening") {
    c.openPromoted = true;
    c.openTicket?.promote();
  }
}

function ctxOnFirstFit(c: StartCtx, cb: (ok: boolean) => void): () => void {
  c.listeners.push(cb);
  return () => {
    c.listeners = c.listeners.filter((l) => l !== cb);
  };
}

export function createPaneStart(): PaneStart {
  const pub: PaneStart = {
    focused: true,
    fitOk: false,
    get state() {
      return c.state;
    },
    get blocked() {
      return c.state === "waiting" || c.state === "opening";
    },
    get firstFitPending() {
      return c.state === "opening" || c.state === "waiting" || c.state === "starting";
    },
    deferOpen: (defer) => ctxDeferOpen(c, defer),
    openFailed: () => ctxOpenFailed(c),
    arm: (arm) => ctxArm(c, arm),
    promote: () => ctxPromote(c),
    onFirstFit: (cb) => ctxOnFirstFit(c, cb),
    firstFitDone: () => ctxFirstFitDone(c),
    dispose: () => ctxDispose(c),
  };
  const c: StartCtx = {
    state: "unarmed",
    ticket: null,
    openTicket: null,
    openPromoted: false,
    listeners: [],
    pub,
  };
  return pub;
}
