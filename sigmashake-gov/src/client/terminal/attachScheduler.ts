import { after } from "../lib/timers";
export const PRIORITY_FOCUSED = 0;
export const PRIORITY_VISIBLE = 1;
export const PRIORITY_BACKGROUND = 2;

export const MAX_BACKGROUND_IN_FLIGHT = 3;
export const RESTART_BACKGROUND_IN_FLIGHT = 12;
export const RESTART_VISIBLE_SETTLE_MS = 20;
export const RESTART_VISIBLE_DEADLINE_MS = 150;
export const RESTART_HIDDEN_DOC_DELAY_MS = 120;
export const BACKGROUND_REPLAY_BYTES = 65536;

export function attachPriorityFor(opts: { windowActive: boolean; isFocused: boolean }): number {
  if (!opts.windowActive) return PRIORITY_BACKGROUND;
  return opts.isFocused ? PRIORITY_FOCUSED : PRIORITY_VISIBLE;
}

export function replayBytesFor(priority: number): number | undefined {
  return priority >= PRIORITY_BACKGROUND ? BACKGROUND_REPLAY_BYTES : undefined;
}

export function attachTierQuery(priority: number, visibility: string | undefined = currentVisibility()): string {
  if (priority !== PRIORITY_FOCUSED && priority !== PRIORITY_VISIBLE && priority !== PRIORITY_BACKGROUND) return "";
  const vis = visibility === undefined ? "" : visibility === "visible" ? "&vis=v" : "&vis=h";
  return `&tier=${priority}${vis}`;
}

function currentVisibility(): string | undefined {
  return typeof document === "undefined" ? undefined : document.visibilityState;
}

export interface AttachEntry {
  id: string;
  priority: number;
  seq: number;
  burst?: boolean;
}

export function pickAttachStarts(
  waiting: readonly AttachEntry[],
  inFlight: readonly AttachEntry[],
  cap: number = MAX_BACKGROUND_IN_FLIGHT,
  burstCap: number = RESTART_BACKGROUND_IN_FLIGHT,
): string[] {
  if (waiting.length === 0) return [];
  const sorted = [...waiting].sort((a, b) => a.priority - b.priority || a.seq - b.seq);
  const tier = Math.min(sorted[0]!.priority, ...inFlight.map((f) => f.priority));
  const eligible = sorted.filter((w) => w.priority === tier);
  if (tier === PRIORITY_FOCUSED) return eligible.map((w) => w.id);
  const busy = inFlight.filter((f) => f.priority <= tier);
  let busyBurst = busy.filter((f) => f.burst === true).length;
  let busyNormal = busy.length - busyBurst;
  const starts: string[] = [];
  for (const w of eligible) {
    if (w.burst === true) {
      if (busyBurst >= burstCap) continue;
      busyBurst++;
    } else {
      if (busyNormal >= cap) continue;
      busyNormal++;
    }
    starts.push(w.id);
  }
  return starts;
}

export interface AttachScheduler {
  request(
    id: string,
    priority: number,
    start: (priority: number) => void,
    burst?: boolean,
  ): void;
  release(id: string): void;
  setPriority(id: string, priority: number): void;
  inFlightCount(): number;
  pendingCount(): number;
  expectVisibleRestart(id: string, delayMs?: number): void;
  cancelVisibleRestart(id: string): void;
}

export interface AttachGateOptions {
  settleMs?: number;
  deadlineMs?: number;
  now?: () => number;
  schedule?: (fn: () => void, ms: number) => () => void;
}

interface Slot extends AttachEntry {
  start: (priority: number) => void;
  at: number;
}

interface SchedulerState {
  cap: number;
  burstCap: number;
  settleMs: number;
  deadlineMs: number;
  now: () => number;
  schedule: (fn: () => void, ms: number) => () => void;
  waiting: Map<string, Slot>;
  inFlight: Map<string, Slot>;
  expected: Map<string, number>;
  wakeCancel: (() => void) | null;
  seq: number;
  pumping: boolean;
}

function defaultSchedule(fn: () => void, ms: number): () => void {
  return after(ms, fn);
}

function nearestExpiry(st: SchedulerState, t: number): number {
  let nearest = Infinity;
  for (const [id, until] of st.expected) {
    if (until <= t) st.expected.delete(id);
    else nearest = Math.min(nearest, until);
  }
  return nearest;
}

function holdMs(st: SchedulerState, w: Slot, t: number): number {
  if (w.burst !== true || w.priority < PRIORITY_BACKGROUND) return 0;
  const age = t - w.at;
  if (age >= st.deadlineMs) return 0;
  if (age < st.settleMs) return st.settleMs - age;
  const nearest = nearestExpiry(st, t);
  return nearest === Infinity ? 0 : Math.min(st.deadlineMs - age, nearest - t);
}

function splitReady(st: SchedulerState, t: number): { ready: Slot[]; wake: number } {
  const ready: Slot[] = [];
  let wake = Infinity;
  for (const w of st.waiting.values()) {
    const hold = holdMs(st, w, t);
    if (hold > 0) wake = Math.min(wake, hold);
    else ready.push(w);
  }
  return { ready, wake };
}

function claimSlots(st: SchedulerState, ids: string[]): Slot[] {
  const slots: Slot[] = [];
  for (const id of ids) {
    const slot = st.waiting.get(id);
    if (!slot) continue;
    st.waiting.delete(id);
    st.inFlight.set(id, slot);
    slots.push(slot);
  }
  return slots;
}

function startSlot(st: SchedulerState, slot: Slot): void {
  try {
    slot.start(slot.priority);
  } catch (err) {
    if (st.inFlight.get(slot.id) === slot) st.inFlight.delete(slot.id);
    console.error("attachScheduler: start failed for a pane; slot released", err);
  }
}

function pumpOnce(st: SchedulerState): boolean {
  const { ready, wake } = splitReady(st, st.now());
  st.wakeCancel?.();
  st.wakeCancel = null;
  if (wake !== Infinity) st.wakeCancel = st.schedule(() => pump(st), wake);
  const ids = pickAttachStarts(ready, [...st.inFlight.values()], st.cap, st.burstCap);
  if (ids.length === 0) return false;
  for (const slot of claimSlots(st, ids)) startSlot(st, slot);
  return true;
}

function pump(st: SchedulerState): void {
  if (st.pumping) return;
  st.pumping = true;
  try {
    while (pumpOnce(st)) {
    }
  } finally {
    st.pumping = false;
  }
}

function requestAttach(
  st: SchedulerState,
  id: string,
  priority: number,
  start: (priority: number) => void,
  burst: boolean,
): void {
  st.waiting.delete(id);
  st.inFlight.delete(id);
  st.expected.delete(id);
  st.waiting.set(id, { id, priority, seq: st.seq++, start, burst, at: st.now() });
  pump(st);
}

function setSlotPriority(st: SchedulerState, id: string, priority: number): void {
  const wasExpected = priority >= PRIORITY_BACKGROUND && st.expected.delete(id);
  const slot = st.waiting.get(id) ?? st.inFlight.get(id);
  if (!slot || slot.priority === priority) {
    if (wasExpected) pump(st);
    return;
  }
  slot.priority = priority;
  if (priority < PRIORITY_BACKGROUND) slot.burst = false;
  pump(st);
}

export function createAttachScheduler(
  cap: number = MAX_BACKGROUND_IN_FLIGHT,
  burstCap: number = RESTART_BACKGROUND_IN_FLIGHT,
  gate: AttachGateOptions = {},
): AttachScheduler {
  const st: SchedulerState = {
    cap,
    burstCap,
    settleMs: gate.settleMs ?? RESTART_VISIBLE_SETTLE_MS,
    deadlineMs: gate.deadlineMs ?? RESTART_VISIBLE_DEADLINE_MS,
    now: gate.now ?? (() => Date.now()),
    schedule: gate.schedule ?? defaultSchedule,
    waiting: new Map<string, Slot>(),
    inFlight: new Map<string, Slot>(),
    expected: new Map<string, number>(),
    wakeCancel: null,
    seq: 0,
    pumping: false,
  };

  return {
    request(id, priority, start, burst = false) {
      requestAttach(st, id, priority, start, burst);
    },
    release(id) {
      const had = st.waiting.delete(id) || st.inFlight.delete(id);
      if (had) pump(st);
    },
    setPriority(id, priority) {
      setSlotPriority(st, id, priority);
    },
    expectVisibleRestart(id, delayMs = 0) {
      st.expected.set(id, st.now() + Math.max(0, delayMs) + st.deadlineMs);
    },
    cancelVisibleRestart(id) {
      if (st.expected.delete(id)) pump(st);
    },
    inFlightCount() {
      return st.inFlight.size;
    },
    pendingCount() {
      return st.waiting.size + st.inFlight.size;
    },
  };
}

export const attachScheduler: AttachScheduler = createAttachScheduler();
