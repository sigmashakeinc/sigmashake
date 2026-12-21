import { after } from "../lib/timers";
export const FIRST_FRAME_HOLD_MS = 300;

export interface HoldSize {
  readonly cols: number;
  readonly rows: number;
}

export interface FirstFrameHoldOptions {
  setHeld: (held: boolean) => void;
  setTimer?: (fn: () => void, ms: number) => unknown;
  clearTimer?: (handle: unknown) => void;
  holdMs?: number;
}

export interface FirstFrameHold {
  arm(): void;
  resizeSent(cols: number, rows: number, pty: HoldSize | null): void;
  outputArrived(): void;
  release(): void;
  reset(): void;
  readonly held: boolean;
}

export function sizeChangesPty(pty: HoldSize | null, cols: number, rows: number): boolean {
  return pty !== null && (pty.cols !== cols || pty.rows !== rows);
}

interface HoldState {
  armed: boolean;
  held: boolean;
  heldSize: HoldSize | null;
  timer: unknown;
  readonly holdMs: number;
  readonly setHeld: (held: boolean) => void;
  readonly setTimer: (fn: () => void, ms: number) => unknown;
  readonly clearTimer: (handle: unknown) => void;
}

function clearHoldTimer(s: HoldState): void {
  if (s.timer === null) return;
  s.clearTimer(s.timer);
  s.timer = null;
}

function releaseHold(s: HoldState): void {
  clearHoldTimer(s);
  s.heldSize = null;
  if (!s.held) return;
  s.held = false;
  s.setHeld(false);
}

function startHold(s: HoldState, cols: number, rows: number): void {
  s.held = true;
  s.heldSize = {cols, rows};
  s.setHeld(true);
  s.timer = s.setTimer(() => {
    s.timer = null;
    releaseHold(s);
  }, s.holdMs);
}

function resizeWhileHeld(s: HoldState, cols: number, rows: number): void {
  if (sizeChangesPty(s.heldSize, cols, rows)) releaseHold(s);
}

function resizeWhileArmed(s: HoldState, cols: number, rows: number, pty: HoldSize | null): void {
  s.armed = false;
  if (sizeChangesPty(pty, cols, rows)) startHold(s, cols, rows);
}

export function createFirstFrameHold(options: FirstFrameHoldOptions): FirstFrameHold {
  const setTimer = options.setTimer ?? ((fn: () => void, ms: number): unknown => after(ms, fn));
  const clearTimer = options.clearTimer ?? ((handle: unknown): void => (handle as () => void)());
  const s: HoldState = {
    armed: false,
    held: false,
    heldSize: null,
    timer: null,
    holdMs: options.holdMs ?? FIRST_FRAME_HOLD_MS,
    setHeld: (held: boolean): void => options.setHeld(held),
    setTimer: (fn: () => void, ms: number): unknown => setTimer(fn, ms),
    clearTimer: (handle: unknown): void => clearTimer(handle),
  };

  return {
    arm(): void {
      s.armed = true;
    },
    resizeSent(cols: number, rows: number, pty: HoldSize | null): void {
      if (s.held) {
        resizeWhileHeld(s, cols, rows);
      } else if (s.armed) {
        resizeWhileArmed(s, cols, rows, pty);
      }
    },
    outputArrived(): void {
      if (s.held) releaseHold(s);
    },
    release(): void {
      releaseHold(s);
    },
    reset(): void {
      s.armed = false;
      releaseHold(s);
    },
    get held(): boolean {
      return s.held;
    },
  };
}

export interface HoldElement {
  style: {opacity: string};
  setAttribute(name: string, value: string): void;
  removeAttribute(name: string): void;
}

export function applyFirstFrameHold(el: HoldElement | null, held: boolean): void {
  if (!el) return;
  if (held) {
    el.style.opacity = "0";
    el.setAttribute("data-first-frame-hold", "true");
  } else {
    el.style.opacity = "";
    el.removeAttribute("data-first-frame-hold");
  }
}
