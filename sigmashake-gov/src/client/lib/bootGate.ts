import { useSyncExternalStore } from "react";
import { after } from "./timers";

export const FIRST_PANE_GATE_TIMEOUT_MS = 4000;

export interface BootGate {
  open(): void;
  arm(): void;
  isOpen(): boolean;
  after(cb: () => void): () => void;
  whenOpen(): Promise<void>;
  subscribe(fn: () => void): () => void;
}

export interface BootGateDeps {
  setTimer?: (fn: () => void, ms: number) => () => void;
  timeoutMs?: number;
}

interface GateState {
  opened: boolean;
  cancelTimer: (() => void) | null;
  waiting: Set<() => void>;
  listeners: Set<() => void>;
}

function runAll(fns: Iterable<() => void>): void {
  for (const fn of [...fns]) {
    try {
      fn();
    } catch (error) {
      console.error("[boot-gate] callback failed", error);
    }
  }
}

function openGate(st: GateState): void {
  if (st.opened) return;
  st.opened = true;
  st.cancelTimer?.();
  st.cancelTimer = null;
  const waiting = [...st.waiting];
  st.waiting.clear();
  runAll(waiting);
  runAll(st.listeners);
}

function newGateState(): GateState {
  return {
    opened: false,
    cancelTimer: null,
    waiting: new Set(),
    listeners: new Set(),
  };
}

function resetGateState(st: GateState): void {
  st.cancelTimer?.();
  st.cancelTimer = null;
  st.opened = false;
  st.waiting.clear();
  st.listeners.clear();
}

function buildBootGate(deps: BootGateDeps, st: GateState): BootGate {
  const setTimer = deps.setTimer ?? ((fn: () => void, ms: number) => after(ms, fn));
  const timeoutMs = deps.timeoutMs ?? FIRST_PANE_GATE_TIMEOUT_MS;
  const arm = (): void => {
    if (st.opened || st.cancelTimer !== null) return;
    st.cancelTimer = setTimer(() => {
      st.cancelTimer = null;
      openGate(st);
    }, timeoutMs);
  };
  const gate: BootGate = {
    open: () => openGate(st),
    arm,
    isOpen: () => st.opened,
    after(cb) {
      if (st.opened) {
        cb();
        return () => {};
      }
      const entry = (): void => cb();
      st.waiting.add(entry);
      arm();
      return () => {
        st.waiting.delete(entry);
      };
    },
    whenOpen: () => new Promise<void>((resolve) => gate.after(resolve)),
    subscribe(fn) {
      st.listeners.add(fn);
      arm();
      return () => {
        st.listeners.delete(fn);
      };
    },
  };
  return gate;
}

export function createBootGate(deps: BootGateDeps = {}): BootGate {
  return buildBootGate(deps, newGateState());
}

const bootGateState = newGateState();

export const bootGate: BootGate = buildBootGate({}, bootGateState);

export function __testResetBootGate(): void {
  resetGateState(bootGateState);
}

export function afterFirstPaneUsable(cb: () => void): () => void {
  return bootGate.after(cb);
}

export function whenFirstPaneUsable(): Promise<void> {
  return bootGate.whenOpen();
}

export function openFirstPaneGate(): void {
  bootGate.open();
}

export function useFirstPaneUsable(): boolean {
  return useSyncExternalStore(bootGate.subscribe, bootGate.isOpen, () => true);
}

export const FIRST_PANE_USABLE_MESSAGE = Object.freeze({
  source: "ssg-terminal",
  type: "first-pane-usable",
});

export function postFirstPaneUsableToParent(win: Window = window): void {
  try {
    if (win.parent === win) return;
    win.parent.postMessage({ ...FIRST_PANE_USABLE_MESSAGE }, "*");
  } catch {
    return;
  }
}
