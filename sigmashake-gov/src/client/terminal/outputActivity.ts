import { after } from "../lib/timers";
export const FLOOD_WINDOW_MS = 1000;
export const STREAM_BYTES = 512 * 1024;
export const RESUME_MS = 1000;

const BUCKET_MS = 100;
const BUCKET_COUNT = FLOOD_WINDOW_MS / BUCKET_MS;

export interface OutputActivityDeps {
  now: () => number;
  setTimer: (fn: () => void, ms: number) => unknown;
}

export interface OutputActivity {
  note(bytes: number): void;
  isStreaming(): boolean;
  subscribe(listener: () => void): () => void;
}

interface FloodWindow {
  buckets: Float64Array;
  windowBytes: number;
  cursor: number;
}

function rollWindow(win: FloodWindow, now: number): void {
  const target = Math.max(win.cursor, Math.floor(now / BUCKET_MS));
  const steps = Math.min(target - win.cursor, BUCKET_COUNT);
  for (let i = 1; i <= steps; i += 1) {
    const pos = (win.cursor + i) % BUCKET_COUNT;
    win.windowBytes -= win.buckets[pos] ?? 0;
    win.buckets[pos] = 0;
  }
  if (steps === BUCKET_COUNT) win.windowBytes = 0;
  win.cursor = target;
}

function addWindowBytes(win: FloodWindow, bytes: number): void {
  const slot = win.cursor % BUCKET_COUNT;
  win.buckets[slot] = (win.buckets[slot] ?? 0) + bytes;
  win.windowBytes += bytes;
}

export function createOutputActivity(deps: OutputActivityDeps): OutputActivity {
  let streaming = false;
  const win: FloodWindow = {
    buckets: new Float64Array(BUCKET_COUNT),
    windowBytes: 0,
    cursor: Math.floor(deps.now() / BUCKET_MS),
  };
  let lastHotAt = 0;
  let timer: unknown = null;
  const listeners = new Set<() => void>();

  const set = (next: boolean): void => {
    if (streaming === next) return;
    streaming = next;
    for (const l of listeners) l();
  };

  const onTimer = (): void => {
    timer = null;
    const quietMs = deps.now() - lastHotAt;
    if (quietMs >= RESUME_MS) {
      set(false);
      return;
    }
    timer = deps.setTimer(onTimer, RESUME_MS - quietMs);
  };

  return {
    note(bytes) {
      if (!Number.isFinite(bytes) || bytes <= 0) return;
      const now = deps.now();
      rollWindow(win, now);
      addWindowBytes(win, bytes);
      if (win.windowBytes < STREAM_BYTES) return;
      lastHotAt = now;
      set(true);
      if (timer === null) timer = deps.setTimer(onTimer, RESUME_MS);
    },
    isStreaming: () => streaming,
    subscribe(listener) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
}

const pageActivity = createOutputActivity({
  now: () => (typeof performance !== "undefined" ? performance.now() : Date.now()),
  setTimer: (fn, ms) => after(ms, fn),
});

export const noteTerminalOutput = pageActivity.note;
export const isTerminalOutputStreaming = pageActivity.isStreaming;
export const subscribeTerminalOutput = pageActivity.subscribe;
