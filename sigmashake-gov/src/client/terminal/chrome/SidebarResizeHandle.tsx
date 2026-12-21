import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type PointerEvent,
  type ReactElement,
} from "react";
import { browserStorage } from "./sessionSidebarModel";
import { postUiPrefChange } from "../uiPrefsBridgeClient";
import { setPaneDragActive } from "./paneDrag";
import {
  DETAIL_COLUMN_CSS_VAR,
  DETAIL_COLUMN_DEFAULT_PX,
  SIDEBAR_DEFAULT_WIDTH_PX,
  SIDEBAR_MIN_WIDTH_PX,
  SIDEBAR_WIDTH_CSS_VAR,
  clampSidebarWidthPx,
  clearSidebarWidthPx,
  detailReservePx,
  effectiveSidebarWidthPx,
  loadSidebarWidthPx,
  parseCssPx,
  railReservePx,
  saveSidebarWidthPx,
  boundedKeyAction,
  clampToBounds,
  sidebarKeyAction,
  sidebarMaxWidthPx,
  type HandleEdge,
  type WidthBounds,
} from "./sidebarWidth";

function viewportWidth(): number {
  return typeof window === "undefined" ? 1280 : window.innerWidth;
}

function readDetailColumnPx(): number {
  try {
    const app = document.querySelector<HTMLElement>(".term-app");
    if (app === null) return DETAIL_COLUMN_DEFAULT_PX;
    const raw = getComputedStyle(app).getPropertyValue(DETAIL_COLUMN_CSS_VAR);
    return parseCssPx(raw, DETAIL_COLUMN_DEFAULT_PX);
  } catch {
    return DETAIL_COLUMN_DEFAULT_PX;
  }
}

export interface SidebarWidthState {
  readonly widthPx: number | null;
  readonly viewportWidthPx: number;
  readonly reservedPx: number;
  readonly commit: (widthPx: number) => void;
  readonly reset: () => void;
  readonly applyFromParent: (widthPx: number | null) => void;
}

export function useSidebarWidth(detailOpen: boolean = false): SidebarWidthState {
  const [viewportWidthPx, setViewportWidthPx] = useState<number>(viewportWidth);
  const [stored, setStored] = useState<number | null>(() =>
    loadSidebarWidthPx(browserStorage(), viewportWidth()),
  );

  useEffect(() => {
    const onResize = () => setViewportWidthPx(viewportWidth());
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, []);

  const [detailColumnPx, setDetailColumnPx] = useState<number>(DETAIL_COLUMN_DEFAULT_PX);
  useEffect(() => {
    if (detailOpen) setDetailColumnPx(readDetailColumnPx());
  }, [detailOpen, viewportWidthPx]);
  const reservedPx =
    detailReservePx(viewportWidthPx, detailOpen, detailColumnPx) + railReservePx(viewportWidthPx);
  const reservedRef = useRef(reservedPx);
  reservedRef.current = reservedPx;

  const commit = useCallback((widthPx: number) => {
    const next = clampSidebarWidthPx(widthPx, viewportWidth(), reservedRef.current);
    setStored(next);
    saveSidebarWidthPx(browserStorage(), next);
    postUiPrefChange({pref: "sidebarWidthPx", value: next});
  }, []);

  const reset = useCallback(() => {
    setStored(null);
    clearSidebarWidthPx(browserStorage());
    postUiPrefChange({pref: "sidebarWidthPx", value: null});
  }, []);

  const applyFromParent = useCallback((widthPx: number | null) => {
    if (widthPx === null) return;
    setStored(clampSidebarWidthPx(widthPx, viewportWidth()));
  }, []);

  const widthPx = effectiveSidebarWidthPx(stored, viewportWidthPx, reservedPx);
  return {widthPx, viewportWidthPx, reservedPx, commit, reset, applyFromParent};
}

interface DragState {
  readonly pointerId: number;
  readonly startX: number;
  readonly startWidthPx: number;
  readonly app: HTMLElement | null;
  frame: number;
  pending: number | null;
  moved: boolean;
}

interface HandleContext {
  dragRef: { current: DragState | null };
  handleRef: { current: HTMLDivElement | null };
  widthPx: number | null;
  valueNow: number;
  reservedPx: number;
  bounds: WidthBounds | undefined;
  edge: HandleEdge;
  cssVar: string;
  onCommit: (widthPx: number) => void;
  onReset: () => void;
}

function clampForHandle(ctx: HandleContext, px: number): number {
  return ctx.bounds
    ? clampToBounds(px, ctx.bounds)
    : clampSidebarWidthPx(px, viewportWidth(), ctx.reservedPx);
}

function applyDragWidth(ctx: HandleContext, drag: DragState, px: number): void {
  drag.app?.style.setProperty(ctx.cssVar, `${px}px`);
  ctx.handleRef.current?.setAttribute("aria-valuenow", String(px));
}

function restoreFromState(ctx: HandleContext, drag: DragState): void {
  if (ctx.widthPx === null) drag.app?.style.removeProperty(ctx.cssVar);
  else drag.app?.style.setProperty(ctx.cssVar, `${ctx.widthPx}px`);
  ctx.handleRef.current?.setAttribute("aria-valuenow", String(ctx.valueNow));
}

function endDrag(ctx: HandleContext, drag: DragState): void {
  if (drag.frame !== 0) cancelAnimationFrame(drag.frame);
  drag.frame = 0;
  ctx.dragRef.current = null;
  ctx.handleRef.current?.removeAttribute("data-dragging");
  setPaneDragActive(false);
}

function handlePointerDown(ctx: HandleContext, e: PointerEvent<HTMLDivElement>): void {
  if (e.button !== 0) return;
  e.preventDefault();
  const target = e.currentTarget;
  const aside = target.parentElement;
  const measured = aside ? aside.getBoundingClientRect().width : 0;
  try {
    target.setPointerCapture(e.pointerId);
  } catch {
    return;
  }
  ctx.dragRef.current = {
    pointerId: e.pointerId,
    startX: e.clientX,
    startWidthPx: measured > 0 ? measured : ctx.valueNow,
    app: target.closest<HTMLElement>(".term-app"),
    frame: 0,
    pending: null,
    moved: false,
  };
  target.setAttribute("data-dragging", "");
  setPaneDragActive(true);
}

function dragOf(ctx: HandleContext, e: PointerEvent<HTMLDivElement>): DragState | null {
  const drag = ctx.dragRef.current;
  if (drag === null || drag.pointerId !== e.pointerId) return null;
  return drag;
}

const onPointerMove = (ctx: HandleContext, e: PointerEvent<HTMLDivElement>): void => {
  const drag = dragOf(ctx, e);
  if (drag === null) return;
  drag.moved = true;
  const dx = ctx.edge === "left" ? drag.startX - e.clientX : e.clientX - drag.startX;
  drag.pending = clampForHandle(ctx, drag.startWidthPx + dx);
  if (drag.frame === 0) {
    drag.frame = requestAnimationFrame(() => {
      drag.frame = 0;
      if (ctx.dragRef.current === drag && drag.pending !== null) {
        applyDragWidth(ctx, drag, drag.pending);
      }
    });
  }
};

const onPointerUp = (ctx: HandleContext, e: PointerEvent<HTMLDivElement>): void => {
  const drag = dragOf(ctx, e);
  if (drag === null) return;
  const final = drag.pending;
  const moved = drag.moved;
  if (moved && final !== null) applyDragWidth(ctx, drag, final);
  endDrag(ctx, drag);
  try {
    e.currentTarget.releasePointerCapture(e.pointerId);
  } catch {
  }
  if (!moved || final === null) return;
  ctx.onCommit(final);
};

const onPointerCancel = (ctx: HandleContext, e: PointerEvent<HTMLDivElement>): void => {
  const drag = dragOf(ctx, e);
  if (drag === null) return;
  endDrag(ctx, drag);
  restoreFromState(ctx, drag);
};

function sidebarArrowKey(key: string, edge: HandleEdge): string {
  if (edge === "right") return key;
  if (key === "ArrowRight") return "ArrowLeft";
  if (key === "ArrowLeft") return "ArrowRight";
  return key;
}

function handleKeyDown(ctx: HandleContext, e: KeyboardEvent<HTMLDivElement>): void {
  const action = ctx.bounds
    ? boundedKeyAction(e.key, e.shiftKey, ctx.widthPx, ctx.bounds, ctx.edge)
    : sidebarKeyAction(
        sidebarArrowKey(e.key, ctx.edge),
        e.shiftKey,
        ctx.widthPx,
        viewportWidth(),
        ctx.reservedPx,
      );
  if (action === null) return;
  e.preventDefault();
  if (action.kind === "reset") ctx.onReset();
  else ctx.onCommit(action.widthPx);
}

export function SidebarResizeHandle({
  widthPx,
  viewportWidthPx,
  reservedPx = 0,
  bounds,
  edge = "right",
  cssVar = SIDEBAR_WIDTH_CSS_VAR,
  label = "Resize session sidebar",
  onCommit,
  onReset,
}: {
  widthPx: number | null;
  viewportWidthPx: number;
  reservedPx?: number;
  bounds?: WidthBounds;
  edge?: HandleEdge;
  cssVar?: string;
  label?: string;
  onCommit: (widthPx: number) => void;
  onReset: () => void;
}): ReactElement {
  const dragRef = useRef<DragState | null>(null);
  const handleRef = useRef<HTMLDivElement | null>(null);
  const maxPx = bounds ? bounds.maxPx : sidebarMaxWidthPx(viewportWidthPx, reservedPx);
  const minPx = bounds ? bounds.minPx : SIDEBAR_MIN_WIDTH_PX;
  const valueNow =
    widthPx ??
    (bounds
      ? clampToBounds(bounds.defaultPx, bounds)
      : clampSidebarWidthPx(SIDEBAR_DEFAULT_WIDTH_PX, viewportWidthPx, reservedPx));
  const ctx: HandleContext = {
    dragRef, handleRef, widthPx, valueNow, reservedPx, bounds, edge, cssVar, onCommit, onReset,
  };

  useEffect(
    () => () => {
      const drag = dragRef.current;
      if (drag === null) return;
      if (drag.frame !== 0) cancelAnimationFrame(drag.frame);
      dragRef.current = null;
      setPaneDragActive(false);
    },
    [],
  );

  return (
    <div
      ref={handleRef}
      className="term-sidebar-resizer"
      data-edge={edge === "left" ? "left" : undefined}
      role="separator"
      aria-orientation="vertical"
      aria-label={label}
      aria-valuenow={valueNow}
      aria-valuemin={minPx}
      aria-valuemax={maxPx}
      tabIndex={0}
      onPointerDown={(e) => handlePointerDown(ctx, e)}
      onPointerMove={(e) => onPointerMove(ctx, e)}
      onPointerUp={(e) => onPointerUp(ctx, e)}
      onPointerCancel={(e) => onPointerCancel(ctx, e)}
      onLostPointerCapture={(e) => onPointerUp(ctx, e)}
      onDoubleClick={onReset}
      onKeyDown={(e) => handleKeyDown(ctx, e)}
    />
  );
}
