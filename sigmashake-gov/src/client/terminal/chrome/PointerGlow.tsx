import { useEffect, useRef, useState } from "react";
import { chromeMotionAllowed, subscribeChromeMotionHost } from "./borderGlow";
import {
  GLOW_DEFAULTS,
  createGlowGl,
  createGlowTrailState,
  glowPointerLeft,
  glowRendererAction,
  glowShouldStop,
  noteGlowPointer,
  pointerToGlowSpace,
  stepGlowFrame,
  type GlowGl,
  type GlowTrailState,
} from "./glowCursorGl";
import { after } from "../../lib/timers";

const IDLE_MS = 1200;
const LERP = 0.18;
export const GLOW_HIDDEN_RELEASE_MS = 30_000;
const GL_CLASS = "ghostmux-pointer-glow--gl";
const POINTER_GLOW_ENABLED = false;

function motionDisabled(): boolean {
  if (!POINTER_GLOW_ENABLED) return true;
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
    return true;
  }
  return (
    !chromeMotionAllowed() ||
    window.matchMedia("(pointer: coarse)").matches ||
    window.matchMedia("(prefers-reduced-motion: reduce)").matches
  );
}

export function pointerGlowShouldStop(
  nowMs: number,
  lastMoveMs: number,
  idleMs: number,
  visible: boolean,
): boolean {
  return nowMs - lastMoveMs > idleMs && !visible;
}

interface PointerGlowRefs {
  overlay: { current: HTMLDivElement | null };
  target: { current: { x: number; y: number } };
  current: { current: { x: number; y: number } };
  lastMove: { current: number };
  visible: { current: boolean };
  raf: { current: number };
}

interface GlowRuntime {
  refs: PointerGlowRefs;
  setEnabled: (on: boolean) => void;
  trail: GlowTrailState;
  glr: GlowGl | null;
  glBroken: boolean;
  hiddenTimer: (() => void) | null;
  running: boolean;
  tick: () => void;
}

function releaseGl(rt: GlowRuntime): void {
  if (!rt.glr) return;
  rt.glr.dispose();
  rt.glr = null;
  const el = rt.refs.overlay.current;
  if (el) {
    el.classList.remove(GL_CLASS);
    el.style.mixBlendMode = "";
    el.style.opacity = "0";
  }
}

function refreshEnabled(rt: GlowRuntime): void {
  const on = !motionDisabled();
  rt.setEnabled(on);
  if (!on) releaseGl(rt);
}

function openGl(rt: GlowRuntime, el: HTMLDivElement): void {
  const g = createGlowGl(() => {
    rt.glBroken = true;
    releaseGl(rt);
    startLoop(rt);
  });
  if (!g) {
    rt.glBroken = true;
    return;
  }
  el.appendChild(g.canvas);
  el.classList.add(GL_CLASS);
  el.style.mixBlendMode = GLOW_DEFAULTS.blendMode;
  rt.glr = g;
}

function drawGl(rt: GlowRuntime, el: HTMLDivElement, g: GlowGl, now: number): boolean {
  const rect = el.getBoundingClientRect();
  g.setSize(rect.width, rect.height);
  stepGlowFrame(rt.trail, GLOW_DEFAULTS, now);
  el.style.opacity = "1";
  g.draw(rt.trail, GLOW_DEFAULTS, now * 0.001);
  if (!glowShouldStop(rt.trail)) return false;
  rt.trail.fade = 0;
  g.clear();
  el.style.opacity = "0";
  return true;
}

function syncRenderer(rt: GlowRuntime, el: HTMLDivElement | null): void {
  if (rt.glr && rt.glr.canvas.parentElement !== el) releaseGl(rt);
  const action = glowRendererAction({
    glBroken: rt.glBroken,
    hasGl: rt.glr !== null,
    wantsFrame: rt.refs.visible.current,
  });
  if (el && action === "create-gl") openGl(rt, el);
}

function tickCss(rt: GlowRuntime, el: HTMLDivElement | null, now: number): void {
  const { refs } = rt;
  const t = refs.target.current;
  const c = refs.current.current;
  c.x += (t.x - c.x) * LERP;
  c.y += (t.y - c.y) * LERP;

  if (el) {
    const rect = el.getBoundingClientRect();
    el.style.setProperty("--glow-x", `${c.x - rect.left}px`);
    el.style.setProperty("--glow-y", `${c.y - rect.top}px`);
    el.style.opacity = refs.visible.current ? "1" : "0";
  }

  if (pointerGlowShouldStop(now, refs.lastMove.current, IDLE_MS, refs.visible.current)) {
    rt.running = false;
    return;
  }
  refs.raf.current = requestAnimationFrame(rt.tick);
}

function tickFrame(rt: GlowRuntime): void {
  const el = rt.refs.overlay.current;
  const now = performance.now();
  const idle = now - rt.refs.lastMove.current > IDLE_MS;
  if (idle) rt.refs.visible.current = false;

  syncRenderer(rt, el);
  if (rt.glr && el) {
    if (drawGl(rt, el, rt.glr, now)) {
      rt.running = false;
      return;
    }
    rt.refs.raf.current = requestAnimationFrame(rt.tick);
    return;
  }

  tickCss(rt, el, now);
}

function startLoop(rt: GlowRuntime): void {
  if (rt.running || (typeof document !== "undefined" && document.hidden)) return;
  rt.running = true;
  rt.trail.lastFrameTime = performance.now();
  rt.refs.raf.current = requestAnimationFrame(rt.tick);
}

function handlePointerMove(rt: GlowRuntime, e: PointerEvent): void {
  const { refs } = rt;
  const now = performance.now();
  refs.target.current.x = e.clientX;
  refs.target.current.y = e.clientY;
  refs.lastMove.current = now;
  refs.visible.current = true;
  if (!rt.glBroken) {
    const el = refs.overlay.current;
    const rect = el
      ? el.getBoundingClientRect()
      : { left: 0, top: 0, width: window.innerWidth, height: window.innerHeight };
    const p = pointerToGlowSpace(e.clientX, e.clientY, rect);
    noteGlowPointer(rt.trail, p.x, p.y, now);
  }
  startLoop(rt);
}

function handleVisibilityChange(rt: GlowRuntime): void {
  rt.hiddenTimer?.();
  rt.hiddenTimer = null;
  if (!document.hidden) {
    startLoop(rt);
    return;
  }
  cancelAnimationFrame(rt.refs.raf.current);
  rt.running = false;
  rt.hiddenTimer = after(GLOW_HIDDEN_RELEASE_MS, () => releaseGl(rt));
}

function startPointerGlow(refs: PointerGlowRefs, setEnabled: (on: boolean) => void): () => void {
  const rt: GlowRuntime = {
    refs,
    setEnabled,
    trail: createGlowTrailState(performance.now()),
    glr: null,
    glBroken: false,
    hiddenTimer: null,
    running: false,
    tick: () => tickFrame(rt),
  };

  const onRefresh = () => refreshEnabled(rt);
  const reduced = window.matchMedia("(prefers-reduced-motion: reduce)");
  const coarse = window.matchMedia("(pointer: coarse)");
  reduced.addEventListener("change", onRefresh);
  coarse.addEventListener("change", onRefresh);
  const unsubscribeHost = subscribeChromeMotionHost(onRefresh);

  const onMove = (e: PointerEvent) => handlePointerMove(rt, e);
  window.addEventListener("pointermove", onMove, { passive: true });

  const onLeave = () => glowPointerLeft(rt.trail, performance.now());
  document.documentElement.addEventListener("pointerleave", onLeave);

  const onVisibilityChange = () => handleVisibilityChange(rt);
  document.addEventListener("visibilitychange", onVisibilityChange);

  startLoop(rt);

  return () => {
    cancelAnimationFrame(refs.raf.current);
    rt.running = false;
    rt.hiddenTimer?.();
    rt.hiddenTimer = null;
    releaseGl(rt);
    window.removeEventListener("pointermove", onMove);
    document.documentElement.removeEventListener("pointerleave", onLeave);
    document.removeEventListener("visibilitychange", onVisibilityChange);
    reduced.removeEventListener("change", onRefresh);
    coarse.removeEventListener("change", onRefresh);
    unsubscribeHost();
  };
}

export function PointerGlow() {
  const overlayRef = useRef<HTMLDivElement>(null);
  const [enabled, setEnabled] = useState(false);
  const targetRef = useRef({ x: 0, y: 0 });
  const currentRef = useRef({ x: 0, y: 0 });
  const lastMoveRef = useRef(0);
  const visibleRef = useRef(false);
  const rafRef = useRef(0);

  useEffect(() => {
    if (motionDisabled()) {
      setEnabled(false);
      return;
    }
    setEnabled(true);
    return startPointerGlow(
      {
        overlay: overlayRef,
        target: targetRef,
        current: currentRef,
        lastMove: lastMoveRef,
        visible: visibleRef,
        raf: rafRef,
      },
      setEnabled,
    );
  }, []);

  if (!enabled) return null;

  return (
    <div
      ref={overlayRef}
      className="ghostmux-pointer-glow"
      aria-hidden="true"
    />
  );
}
