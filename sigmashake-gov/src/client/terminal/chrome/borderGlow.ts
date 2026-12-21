import { isGlowPausedByLiving, isGlowPausedByZoom, subscribeGlowPause } from "./glowPause";

function clamp(x: number, lo: number, hi: number): number {
  return Math.min(hi, Math.max(lo, x));
}

function easeOutCubic(x: number): number {
  const t = clamp(x, 0, 1);
  return 1 - Math.pow(1 - t, 3);
}

function easeInCubic(x: number): number {
  const t = clamp(x, 0, 1);
  return t * t * t;
}

export function edgeProximity(w: number, h: number, x: number, y: number): number {
  const cx = w / 2;
  const cy = h / 2;
  const dx = x - cx;
  const dy = y - cy;
  let kx = Infinity;
  let ky = Infinity;
  if (dx !== 0 && cx !== 0) kx = cx / Math.abs(dx);
  if (dy !== 0 && cy !== 0) ky = cy / Math.abs(dy);
  const k = Math.min(kx, ky);
  if (!Number.isFinite(k)) return 0;
  return clamp(100 / k, 0, 100);
}

export function cursorAngle(w: number, h: number, x: number, y: number): number {
  const dx = x - w / 2;
  const dy = y - h / 2;
  if (dx === 0 && dy === 0) return 0;
  let deg = Math.atan2(dy, dx) * (180 / Math.PI) + 90;
  if (deg < 0) deg += 360;
  return deg;
}

export interface GlowFrame {
  angleDeg: number;
  proximity: number;
}

export const INTRO_PROXIMITY_IN_MS = 500;
export const INTRO_ANGLE_PHASE1_MS = 1500;
export const INTRO_ANGLE_PHASE2_MS = 2250;
export const INTRO_ANGLE_TOTAL_MS = INTRO_ANGLE_PHASE1_MS + INTRO_ANGLE_PHASE2_MS;
export const INTRO_PROXIMITY_OUT_START_MS = 2500;
export const INTRO_PROXIMITY_OUT_MS = 1500;
export const INTRO_TOTAL_MS = INTRO_PROXIMITY_OUT_START_MS + INTRO_PROXIMITY_OUT_MS;
export const INTRO_ANGLE_START_DEG = 110;
export const INTRO_ANGLE_END_DEG = 465;

export function sweepFrame(tMs: number): GlowFrame {
  const t = Math.max(0, tMs);
  const angleMid = INTRO_ANGLE_START_DEG + (INTRO_ANGLE_END_DEG - INTRO_ANGLE_START_DEG) / 2;
  let angleDeg: number;
  if (t <= INTRO_ANGLE_PHASE1_MS) {
    const p = easeInCubic(t / INTRO_ANGLE_PHASE1_MS);
    angleDeg = INTRO_ANGLE_START_DEG + p * (angleMid - INTRO_ANGLE_START_DEG);
  } else {
    const p = easeOutCubic((t - INTRO_ANGLE_PHASE1_MS) / INTRO_ANGLE_PHASE2_MS);
    angleDeg = angleMid + p * (INTRO_ANGLE_END_DEG - angleMid);
  }

  let proximity: number;
  if (t <= INTRO_PROXIMITY_IN_MS) {
    proximity = 100 * easeOutCubic(t / INTRO_PROXIMITY_IN_MS);
  } else if (t < INTRO_PROXIMITY_OUT_START_MS) {
    proximity = 100;
  } else {
    const p = easeInCubic((t - INTRO_PROXIMITY_OUT_START_MS) / INTRO_PROXIMITY_OUT_MS);
    proximity = 100 * (1 - p);
  }

  return { angleDeg, proximity: clamp(proximity, 0, 100) };
}

function prefersReducedMotion(): boolean {
  return (
    typeof window !== "undefined" &&
    typeof window.matchMedia === "function" &&
    window.matchMedia("(prefers-reduced-motion: reduce)").matches
  );
}

export type ChromeMotionHost = "linux" | "mac" | "windows" | null;

let currentChromeMotionHost: ChromeMotionHost = null;

const chromeMotionHostListeners = new Set<(host: ChromeMotionHost) => void>();

export function setChromeMotionHost(host: ChromeMotionHost): void {
  if (host === currentChromeMotionHost) return;
  currentChromeMotionHost = host;
  for (const listener of chromeMotionHostListeners) listener(host);
}

export function getChromeMotionHost(): ChromeMotionHost {
  return currentChromeMotionHost;
}

export function subscribeChromeMotionHost(
  listener: (host: ChromeMotionHost) => void,
): () => void {
  listener(currentChromeMotionHost);
  chromeMotionHostListeners.add(listener);
  return () => {
    chromeMotionHostListeners.delete(listener);
  };
}

export function chromeMotionAllowed(hostOverride?: ChromeMotionHost): boolean {
  const host = hostOverride !== undefined ? hostOverride : currentChromeMotionHost;
  if (host === "linux") return false;
  return !prefersReducedMotion();
}

function setGlowVars(el: HTMLElement, frame: GlowFrame): void {
  el.style.setProperty("--glow-proximity", frame.proximity.toFixed(3));
  el.style.setProperty("--glow-angle", `${frame.angleDeg.toFixed(3)}deg`);
}

const SWEEP_ACTIVE_CLASS = "ghostmux-glow-sweep-active";

const sweepActiveRefs = new WeakMap<HTMLElement, number>();

function acquireSweepActive(el: HTMLElement): void {
  const next = (sweepActiveRefs.get(el) ?? 0) + 1;
  sweepActiveRefs.set(el, next);
  if (next === 1) el.classList.add(SWEEP_ACTIVE_CLASS);
}

function releaseSweepActive(el: HTMLElement): void {
  const next = (sweepActiveRefs.get(el) ?? 1) - 1;
  if (next <= 0) {
    sweepActiveRefs.delete(el);
    el.classList.remove(SWEEP_ACTIVE_CLASS);
  } else {
    sweepActiveRefs.set(el, next);
  }
}

export function attachPointerGlow(container: HTMLElement, selector: string): () => void {
  const onMove = (e: PointerEvent) => {
    const start = e.target as Element | null;
    const target = start?.closest(selector) as HTMLElement | null;
    if (!target || !container.contains(target)) return;
    const rect = target.getBoundingClientRect();
    if (rect.width <= 0 || rect.height <= 0) return;
    const x = e.clientX - rect.left;
    const y = e.clientY - rect.top;
    setGlowVars(target, {
      proximity: edgeProximity(rect.width, rect.height, x, y),
      angleDeg: cursorAngle(rect.width, rect.height, x, y),
    });
  };
  container.addEventListener("pointermove", onMove);
  return () => container.removeEventListener("pointermove", onMove);
}

export interface SweepOptions {
  loop?: boolean;
  periodMs?: number;
  turn?: boolean;
  host?: ChromeMotionHost;
  still?: boolean;
}

const LOOP_ATTR = "data-glow-loop";
const PAUSED_ATTR = "data-glow-paused";

const EDGE_CLASS = "ghostmux-glow-edge";
const TURN_CLASS = "ghostmux-glow-turn";
const turnRefs = new WeakMap<HTMLElement, number>();

function childWithClass(parent: HTMLElement, cls: string): HTMLElement | undefined {
  return (Array.from(parent.children) as HTMLElement[]).find((c) => c.classList.contains(cls));
}

function acquireTurn(el: HTMLElement): () => void {
  const edge = childWithClass(el, EDGE_CLASS);
  if (!edge) return () => {};
  let span = childWithClass(edge, TURN_CLASS);
  if (!span) {
    span = el.ownerDocument.createElement("span");
    span.className = TURN_CLASS;
    span.setAttribute("aria-hidden", "true");
    edge.appendChild(span);
  }
  turnRefs.set(edge, (turnRefs.get(edge) ?? 0) + 1);
  const turn = span;
  let released = false;
  return () => {
    if (released) return;
    released = true;
    const left = (turnRefs.get(edge) ?? 1) - 1;
    if (left <= 0) {
      turnRefs.delete(edge);
      turn.remove();
    } else {
      turnRefs.set(edge, left);
    }
  };
}

function startLoop(el: HTMLElement, periodMs: number, turn: boolean): () => void {
  el.style.setProperty("--glow-period", `${periodMs}ms`);
  const releaseTurn = turn ? acquireTurn(el) : () => {};
  el.setAttribute(LOOP_ATTR, "");
  acquireSweepActive(el);
  const syncPaused = () => {
    if (document.hidden || isGlowPausedByLiving() || isGlowPausedByZoom()) {
      el.setAttribute(PAUSED_ATTR, "");
    } else {
      el.removeAttribute(PAUSED_ATTR);
    }
  };
  syncPaused();
  document.addEventListener("visibilitychange", syncPaused);
  const unsubscribePause = subscribeGlowPause(syncPaused);
  let stopped = false;
  return () => {
    if (stopped) return;
    stopped = true;
    document.removeEventListener("visibilitychange", syncPaused);
    unsubscribePause();
    el.removeAttribute(LOOP_ATTR);
    el.removeAttribute(PAUSED_ATTR);
    el.style.removeProperty("--glow-period");
    releaseTurn();
    releaseSweepActive(el);
  };
}

export function startSweep(el: HTMLElement, options: SweepOptions = {}): () => void {
  const loop = options.loop ?? false;
  const periodMs = options.periodMs ?? INTRO_TOTAL_MS;

  if (!loop) return () => {};
  if (options.still === true) return startStatic(el);
  const turn = options.turn ?? false;
  if (options.host !== undefined) return startForHost(el, periodMs, turn, options.host);
  return startFollowingHost(el, periodMs, turn);
}

function startStatic(el: HTMLElement): () => void {
  acquireSweepActive(el);
  setGlowVars(el, { angleDeg: 45, proximity: 100 });
  return () => releaseSweepActive(el);
}

function startForHost(
  el: HTMLElement,
  periodMs: number,
  turn: boolean,
  host: ChromeMotionHost,
): () => void {
  return chromeMotionAllowed(host) ? startLoop(el, periodMs, turn) : startStatic(el);
}

function startFollowingHost(el: HTMLElement, periodMs: number, turn: boolean): () => void {
  let mode: "loop" | "static" | null = null;
  let stopMode: () => void = () => {};
  const apply = () => {
    const next = chromeMotionAllowed() ? "loop" : "static";
    if (next === mode) return;
    stopMode();
    mode = next;
    stopMode = next === "loop" ? startLoop(el, periodMs, turn) : startStatic(el);
  };
  const unsubscribe = subscribeChromeMotionHost(apply);
  let stopped = false;
  return () => {
    if (stopped) return;
    stopped = true;
    unsubscribe();
    stopMode();
    stopMode = () => {};
  };
}
