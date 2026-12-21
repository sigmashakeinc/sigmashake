export interface HostStatusIo {
  setTimer: (fn: () => void, ms: number) => unknown;
  clearTimer: (handle: unknown) => void;
  isVisible: () => boolean;
  onVisibility: (fn: () => void) => () => void;
}

export interface HostStatusStore<S> {
  subscribe: (fn: () => void) => () => void;
  getSnapshot: () => S | null | undefined;
}

interface StoreState<S> {
  readonly read: () => Promise<S | null>;
  readonly io: HostStatusIo;
  readonly intervalMs: number;
  readonly subs: Set<() => void>;
  value: S | null | undefined;
  run: number;
  inflight: boolean;
  timer: unknown;
  unlisten: () => void;
}

const NOOP = (): void => undefined;

function publish<S>(st: StoreState<S>, next: S | null): void {
  st.value = next;
  for (const fn of [...st.subs]) fn();
}

function clearTimer<S>(st: StoreState<S>): void {
  if (st.timer !== null) st.io.clearTimer(st.timer);
  st.timer = null;
}

function schedule<S>(st: StoreState<S>): void {
  if (!st.io.isVisible()) return;
  st.timer = st.io.setTimer(() => {
    st.timer = null;
    tick(st);
  }, st.intervalMs);
}

function endRun<S>(st: StoreState<S>, run: number): void {
  if (run !== st.run) return;
  st.inflight = false;
  schedule(st);
}

function tick<S>(st: StoreState<S>): void {
  if (st.inflight || st.subs.size === 0 || !st.io.isVisible()) return;
  st.inflight = true;
  const run = st.run;
  new Promise<S | null>((resolve) => resolve(st.read()))
    .then(
      (next) => {
        if (run === st.run) publish(st, next);
      },
      () => {
        if (run === st.run) publish(st, null);
      },
    )
    .finally(() => endRun(st, run));
}

function onVisible<S>(st: StoreState<S>): void {
  if (!st.io.isVisible()) {
    clearTimer(st);
    return;
  }
  if (st.timer === null) tick(st);
}

function start<S>(st: StoreState<S>): void {
  st.run++;
  st.inflight = false;
  st.unlisten = st.io.onVisibility(() => onVisible(st));
  tick(st);
}

function stop<S>(st: StoreState<S>): void {
  st.run++;
  st.inflight = false;
  clearTimer(st);
  st.unlisten();
  st.unlisten = NOOP;
  st.value = undefined;
}

export function createHostStatusStore<S>(
  read: () => Promise<S | null>,
  io: HostStatusIo,
  intervalMs: number,
): HostStatusStore<S> {
  const st: StoreState<S> = {
    read,
    io,
    intervalMs,
    subs: new Set(),
    value: undefined,
    run: 0,
    inflight: false,
    timer: null,
    unlisten: NOOP,
  };
  return {
    subscribe(fn) {
      st.subs.add(fn);
      if (st.subs.size === 1) start(st);
      return () => {
        if (!st.subs.delete(fn)) return;
        if (st.subs.size === 0) stop(st);
      };
    },
    getSnapshot: () => st.value,
  };
}
