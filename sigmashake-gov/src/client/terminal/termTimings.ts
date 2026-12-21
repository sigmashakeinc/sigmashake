import { bootGate, postFirstPaneUsableToParent } from "../lib/bootGate";

export type TermRenderer = "webgl" | "dom";

export interface TermTimings {
  firstPaneUsableMs: number | null;
  allAttachedMs: number | null;
  panes: number;
  reattachMs?: number;
  reattachMode?: string;
  renderers: Record<string, TermRenderer>;
  keyToPaintMs?: number;
}

declare global {
  interface Window {
    __ssgTermTimings?: TermTimings;
  }
}

export interface TermTimingsDeps {
  now: () => number;
  mark: (name: string) => void;
  log: (line: string) => void;
  publish: (timings: TermTimings) => void;
  measure?: (name: string, startMark: string, endMark: string) => void;
  onBoot?: () => void;
  onFirstPaneUsable?: () => void;
}

export interface TermTimingsRecorder {
  boot(): void;
  paneRegistered(id: string): void;
  paneUsable(id: string, focused: boolean): void;
  paneGone(id: string): void;
  reattachStart(id: string): void;
  reattachDone(id: string, mode?: string): void;
  rendererChanged(id: string, renderer: TermRenderer): void;
  rendererGone(id: string): void;
  keyTyped(): void;
  outputParsed(): void;
  painted(): void;
}

const KEY_TO_PAINT_MAX_MS = 5000;

interface KeyClock {
  typed(): void;
  parsed(): void;
  painted(): boolean;
  lastMs(): number | undefined;
}

function createKeyClock(now: () => number): KeyClock {
  let keyAt: number | null = null;
  let outputSeen = false;
  let last: number | undefined;
  return {
    typed() {
      if (keyAt !== null) return;
      keyAt = now();
      outputSeen = false;
    },
    parsed() {
      if (keyAt !== null) outputSeen = true;
    },
    painted() {
      if (keyAt === null || !outputSeen) return false;
      const ms = Math.round(now() - keyAt);
      keyAt = null;
      outputSeen = false;
      if (ms > KEY_TO_PAINT_MAX_MS) return false;
      last = ms;
      return true;
    },
    lastMs: () => last,
  };
}

function setRenderer(
  map: Map<string, TermRenderer>,
  id: string,
  renderer: TermRenderer,
): boolean {
  if (map.get(id) === renderer) return false;
  map.set(id, renderer);
  return true;
}

function allUsable(registered: Set<string>, usable: Set<string>): boolean {
  for (const id of registered) if (!usable.has(id)) return false;
  return true;
}

function attachedLine(first: number | null, all: number, panes: number): string {
  const firstText = first === null ? "n/a" : `${first}ms`;
  return `[ssg-term] first-pane-usable=${firstText} all-attached=${all}ms panes=${panes}`;
}

function buildSnapshot(s: {
  firstPaneUsableMs: number | null;
  allAttachedMs: number | null;
  panes: number;
  reattachMs: number | undefined;
  reattachMode: string;
  renderers: Map<string, TermRenderer>;
  keyToPaintMs: number | undefined;
}): TermTimings {
  const { reattachMs, reattachMode, keyToPaintMs } = s;
  return {
    firstPaneUsableMs: s.firstPaneUsableMs,
    allAttachedMs: s.allAttachedMs,
    panes: s.panes,
    ...(reattachMs !== undefined ? { reattachMs, reattachMode } : {}),
    renderers: Object.fromEntries(s.renderers),
    ...(keyToPaintMs !== undefined ? { keyToPaintMs } : {}),
  };
}

interface RecorderState {
  deps: TermTimingsDeps;
  keyClock: ReturnType<typeof createKeyClock>;
  bootAt: number | null;
  firstPaneUsableMs: number | null;
  allAttachedMs: number | null;
  registered: Set<string>;
  usable: Set<string>;
  reattachAt: Map<string, number>;
  reattachMs: number | undefined;
  reattachMode: string;
  renderers: Map<string, TermRenderer>;
}

function sinceBoot(st: RecorderState): number {
  return Math.round(st.deps.now() - (st.bootAt ?? 0));
}

function publishTimings(st: RecorderState): void {
  st.deps.publish(
    buildSnapshot({
      firstPaneUsableMs: st.firstPaneUsableMs,
      allAttachedMs: st.allAttachedMs,
      panes: st.registered.size,
      reattachMs: st.reattachMs,
      reattachMode: st.reattachMode,
      renderers: st.renderers,
      keyToPaintMs: st.keyClock.lastMs(),
    }),
  );
}

function checkAllAttached(st: RecorderState): void {
  if (st.allAttachedMs !== null || st.registered.size === 0) return;
  if (!allUsable(st.registered, st.usable)) return;
  st.allAttachedMs = sinceBoot(st);
  st.deps.mark("ssg-term:all-attached");
  publishTimings(st);
  st.deps.log(attachedLine(st.firstPaneUsableMs, st.allAttachedMs, st.registered.size));
}

function recordPaneUsable(st: RecorderState, id: string, focused: boolean): void {
  if (st.allAttachedMs !== null) return;
  st.usable.add(id);
  if (focused && st.firstPaneUsableMs === null) {
    st.firstPaneUsableMs = sinceBoot(st);
    st.deps.mark("ssg-term:first-pane-usable");
    publishTimings(st);
    st.deps.onFirstPaneUsable?.();
  }
  checkAllAttached(st);
}

function recordReattachStart(st: RecorderState, id: string): void {
  if (st.reattachAt.has(id)) return;
  st.reattachAt.set(id, st.deps.now());
  st.deps.mark(`ssg-term:reattach-start:${id}`);
}

function recordReattachDone(st: RecorderState, id: string, mode: string | undefined): void {
  const start = st.reattachAt.get(id);
  if (start === undefined) return;
  st.reattachAt.delete(id);
  st.reattachMs = Math.round(st.deps.now() - start);
  st.reattachMode = mode ?? "unknown";
  st.deps.mark(`ssg-term:reattach-done:${id}`);
  st.deps.measure?.(
    "reattach-ms",
    `ssg-term:reattach-start:${id}`,
    `ssg-term:reattach-done:${id}`,
  );
  publishTimings(st);
}

function recordPaneGone(st: RecorderState, id: string): void {
  st.reattachAt.delete(id);
  st.registered.delete(id);
  st.usable.delete(id);
  checkAllAttached(st);
}

export function createTermTimings(deps: TermTimingsDeps): TermTimingsRecorder {
  const st: RecorderState = {
    deps,
    keyClock: createKeyClock(deps.now),
    bootAt: null,
    firstPaneUsableMs: null,
    allAttachedMs: null,
    registered: new Set<string>(),
    usable: new Set<string>(),
    reattachAt: new Map<string, number>(),
    reattachMs: undefined,
    reattachMode: "unknown",
    renderers: new Map<string, TermRenderer>(),
  };

  return {
    boot() {
      if (st.bootAt !== null) return;
      st.bootAt = deps.now();
      deps.mark("ssg-term:boot");
      deps.onBoot?.();
    },
    paneRegistered(id) {
      st.registered.add(id);
    },
    paneUsable: (id, focused) => recordPaneUsable(st, id, focused),
    reattachStart: (id) => recordReattachStart(st, id),
    reattachDone: (id, mode) => recordReattachDone(st, id, mode),
    rendererChanged(id, renderer) {
      if (setRenderer(st.renderers, id, renderer)) publishTimings(st);
    },
    rendererGone(id) {
      if (st.renderers.delete(id)) publishTimings(st);
    },
    keyTyped: st.keyClock.typed,
    outputParsed: st.keyClock.parsed,
    painted() {
      if (st.keyClock.painted()) publishTimings(st);
    },
    paneGone: (id) => recordPaneGone(st, id),
  };
}

export const termTimings: TermTimingsRecorder = createTermTimings({
  now: () => (typeof performance !== "undefined" ? performance.now() : Date.now()),
  mark: (name) => {
    if (typeof performance !== "undefined") performance.mark(name);
  },
  measure: (name, startMark, endMark) => {
    if (typeof performance !== "undefined") {
      try {
        performance.measure(name, startMark, endMark);
      } catch {
      }
    }
  },
  log: (line) => console.debug(line),
  onBoot: () => bootGate.arm(),
  onFirstPaneUsable: () => {
    bootGate.open();
    postFirstPaneUsableToParent();
  },
  publish: (timings) => {
    if (typeof window !== "undefined") window.__ssgTermTimings = timings;
  },
});
