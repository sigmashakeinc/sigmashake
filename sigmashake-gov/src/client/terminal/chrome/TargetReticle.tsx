import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { chromeMotionAllowed, subscribeChromeMotionHost } from "./borderGlow";

const LERP = 0.22;
const IDLE_HALF = 12;
const TARGET_INSET = 4;
const TARGET_SELECTOR = ".cursor-target";
const RETICLE_IDLE_MS = 1200;
const SETTLE_EPSILON = 0.25;

function motionDisabled(): boolean {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
    return true;
  }
  return (
    !chromeMotionAllowed() ||
    window.matchMedia("(pointer: coarse)").matches
  );
}

export function reticleShouldStop(
  nowMs: number,
  lastMoveMs: number,
  idleMs: number,
  dx: number,
  dy: number,
  epsilon: number,
): boolean {
  return nowMs - lastMoveMs > idleMs && Math.abs(dx) < epsilon && Math.abs(dy) < epsilon;
}

const WILL_CHANGE_BREAKERS = ["transform", "perspective", "filter"] as const;

function breaksFixedPosition(style: CSSStyleDeclaration): boolean {
  if (style.transform !== "none" || style.perspective !== "none" || style.filter !== "none") {
    return true;
  }
  if (WILL_CHANGE_BREAKERS.some((name) => style.willChange.includes(name))) return true;
  return /paint|layout|strict|content/.test(style.contain);
}

function getContainingBlock(element: HTMLElement | null): HTMLElement | null {
  let node = element?.parentElement ?? null;
  while (node && node !== document.documentElement) {
    if (breaksFixedPosition(getComputedStyle(node))) return node;
    node = node.parentElement;
  }
  return null;
}

function containingBlockOffset(block: HTMLElement | null): {
  x: number;
  y: number;
} {
  if (!block) return { x: 0, y: 0 };
  const rect = block.getBoundingClientRect();
  return { x: rect.left + block.clientLeft, y: rect.top + block.clientTop };
}

type CornerPos = { x: number; y: number };

interface ReticleRefs {
  root: { current: HTMLDivElement | null };
  corners: { current: (HTMLDivElement | null)[] };
  pointer: { current: { x: number; y: number } };
  pos: { current: { x: number; y: number } };
  targetCorners: { current: CornerPos[] | null };
  raf: { current: number };
  lastMove: { current: number };
}

interface ReticleRuntime {
  refs: ReticleRefs;
  setEnabled: (on: boolean) => void;
  running: boolean;
  tick: () => void;
}

function cornerOffset(
  i: number,
  locked: CornerPos[] | null,
  c: { x: number; y: number },
): { lx: number; ly: number } | null {
  if (locked) {
    const cornerPos = locked[i];
    if (!cornerPos) return null;
    return { lx: cornerPos.x - c.x, ly: cornerPos.y - c.y };
  }
  return {
    lx: i === 0 || i === 3 ? -IDLE_HALF : IDLE_HALF,
    ly: i === 0 || i === 1 ? -IDLE_HALF : IDLE_HALF,
  };
}

function placeCorners(refs: ReticleRefs, c: { x: number; y: number }): void {
  const locked = refs.targetCorners.current;
  const corners = refs.corners.current;
  for (let i = 0; i < 4; i++) {
    const corner = corners[i];
    if (!corner) continue;
    const off = cornerOffset(i, locked, c);
    if (!off) continue;
    corner.style.transform = `translate3d(${off.lx}px, ${off.ly}px, 0)`;
  }
}

function tickReticle(rt: ReticleRuntime): void {
  const { refs } = rt;
  const root = refs.root.current;
  if (!root) {
    refs.raf.current = requestAnimationFrame(rt.tick);
    return;
  }

  const offset = containingBlockOffset(getContainingBlock(root));
  const p = refs.pointer.current;
  const c = refs.pos.current;
  c.x += (p.x - c.x) * LERP;
  c.y += (p.y - c.y) * LERP;

  root.style.transform = `translate3d(${c.x - offset.x}px, ${c.y - offset.y}px, 0)`;
  placeCorners(refs, c);

  const stop = reticleShouldStop(
    performance.now(),
    refs.lastMove.current,
    RETICLE_IDLE_MS,
    p.x - c.x,
    p.y - c.y,
    SETTLE_EPSILON,
  );
  if (stop) {
    rt.running = false;
    return;
  }
  refs.raf.current = requestAnimationFrame(rt.tick);
}

function startReticleLoop(rt: ReticleRuntime): void {
  if (rt.running || (typeof document !== "undefined" && document.hidden)) return;
  rt.running = true;
  rt.refs.raf.current = requestAnimationFrame(rt.tick);
}

function lockedCornersAt(x: number, y: number): CornerPos[] | null {
  const el = document.elementFromPoint(x, y);
  const target = el instanceof Element ? el.closest(TARGET_SELECTOR) : null;
  if (!(target instanceof HTMLElement)) return null;
  const r = target.getBoundingClientRect();
  const left = r.left + TARGET_INSET;
  const top = r.top + TARGET_INSET;
  const right = r.right - TARGET_INSET;
  const bottom = r.bottom - TARGET_INSET;
  return [
    { x: left, y: top },
    { x: right, y: top },
    { x: right, y: bottom },
    { x: left, y: bottom },
  ];
}

function handleReticleMove(rt: ReticleRuntime, e: PointerEvent): void {
  const { refs } = rt;
  refs.pointer.current.x = e.clientX;
  refs.pointer.current.y = e.clientY;
  refs.lastMove.current = performance.now();
  refs.targetCorners.current = lockedCornersAt(e.clientX, e.clientY);
  startReticleLoop(rt);
}

function handleReticleVisibility(rt: ReticleRuntime): void {
  if (!document.hidden) {
    startReticleLoop(rt);
    return;
  }
  cancelAnimationFrame(rt.refs.raf.current);
  rt.running = false;
}

function startReticle(refs: ReticleRefs, setEnabled: (on: boolean) => void): () => void {
  const rt: ReticleRuntime = { refs, setEnabled, running: false, tick: () => tickReticle(rt) };

  const reduced = window.matchMedia("(prefers-reduced-motion: reduce)");
  const coarse = window.matchMedia("(pointer: coarse)");
  const onPrefChange = () => setEnabled(!motionDisabled());
  reduced.addEventListener("change", onPrefChange);
  coarse.addEventListener("change", onPrefChange);
  const unsubscribeHost = subscribeChromeMotionHost(() => {
    setEnabled(!motionDisabled());
  });

  const onMove = (e: PointerEvent) => handleReticleMove(rt, e);
  window.addEventListener("pointermove", onMove, { passive: true });

  const onVisibilityChange = () => handleReticleVisibility(rt);
  document.addEventListener("visibilitychange", onVisibilityChange);

  startReticleLoop(rt);

  return () => {
    cancelAnimationFrame(refs.raf.current);
    rt.running = false;
    window.removeEventListener("pointermove", onMove);
    document.removeEventListener("visibilitychange", onVisibilityChange);
    reduced.removeEventListener("change", onPrefChange);
    coarse.removeEventListener("change", onPrefChange);
    unsubscribeHost();
  };
}

export function TargetReticle() {
  const [enabled, setEnabled] = useState(false);
  const rootRef = useRef<HTMLDivElement>(null);
  const cornerRefs = useRef<(HTMLDivElement | null)[]>([]);
  const pointerRef = useRef({ x: 0, y: 0 });
  const posRef = useRef({ x: 0, y: 0 });
  const targetCornersRef = useRef<CornerPos[] | null>(null);
  const rafRef = useRef(0);
  const lastMoveRef = useRef(0);

  useEffect(() => {
    if (motionDisabled()) {
      setEnabled(false);
      return;
    }
    setEnabled(true);
    return startReticle(
      {
        root: rootRef,
        corners: cornerRefs,
        pointer: pointerRef,
        pos: posRef,
        targetCorners: targetCornersRef,
        raf: rafRef,
        lastMove: lastMoveRef,
      },
      setEnabled,
    );
  }, []);

  if (!enabled || typeof document === "undefined") return null;

  return createPortal(
    <div
      ref={rootRef}
      className="ghostmux-reticle"
      aria-hidden="true"
    >
      <div className="ghostmux-reticle-dot" />
      {(["tl", "tr", "br", "bl"] as const).map((name, i) => (
        <div
          key={name}
          ref={(node) => {
            cornerRefs.current[i] = node;
          }}
          className={`ghostmux-reticle-corner ghostmux-reticle-corner--${name}`}
        />
      ))}
    </div>,
    document.body,
  );
}
