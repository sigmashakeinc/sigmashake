export const SIDEBAR_WIDTH_STORAGE_KEY = "ssg.terminal.sidebarWidthPx.v1";
export const SIDEBAR_DEFAULT_WIDTH_PX = 240;
export const SIDEBAR_MIN_WIDTH_PX = 200;
export const SIDEBAR_MAX_WIDTH_PX = 560;
export const SIDEBAR_MAIN_MIN_WIDTH_PX = 480;
export const SIDEBAR_NUDGE_PX = 16;
export const SIDEBAR_NUDGE_BIG_PX = 64;
export const SIDEBAR_THREE_COLUMN_MIN_VIEWPORT_PX = 1280;
export const DETAIL_COLUMN_DEFAULT_PX = 340;
export const DETAIL_COLUMN_CSS_VAR = "--ss-shell-detail-w";
export const SIDEBAR_DRAWER_MAX_VIEWPORT_PX = 767;
export const WORKSPACE_RAIL_WIDTH_PX = 72;
export const SIDEBAR_WIDTH_CSS_VAR = "--term-sidebar-w";

export interface SidebarStorageReader {
  getItem(key: string): string | null;
}
export interface SidebarStorageWriter {
  setItem(key: string, value: string): void;
}
export interface SidebarStorageRemover {
  removeItem(key: string): void;
}

export function parseCssPx(raw: string | null | undefined, fallbackPx: number): number {
  const match = /^\s*(\d+(?:\.\d+)?)px\s*$/.exec(raw ?? "");
  if (match === null) return fallbackPx;
  const n = Number(match[1]);
  return Number.isFinite(n) && n > 0 ? n : fallbackPx;
}

export function detailReservePx(
  viewportWidthPx: number,
  detailOpen: boolean,
  detailColumnPx: number = DETAIL_COLUMN_DEFAULT_PX,
): number {
  if (!detailOpen) return 0;
  if (!Number.isFinite(viewportWidthPx)) return 0;
  if (viewportWidthPx < SIDEBAR_THREE_COLUMN_MIN_VIEWPORT_PX) return 0;
  return Number.isFinite(detailColumnPx) && detailColumnPx > 0 ? detailColumnPx : 0;
}

export function railReservePx(viewportWidthPx: number): number {
  return viewportWidthPx > SIDEBAR_DRAWER_MAX_VIEWPORT_PX ? WORKSPACE_RAIL_WIDTH_PX : 0;
}

export function sidebarMaxWidthPx(viewportWidthPx: number, reservedPx: number = 0): number {
  if (!Number.isFinite(viewportWidthPx)) return SIDEBAR_MIN_WIDTH_PX;
  const reserved = Number.isFinite(reservedPx) && reservedPx > 0 ? reservedPx : 0;
  const room = Math.floor(viewportWidthPx) - reserved - SIDEBAR_MAIN_MIN_WIDTH_PX;
  return Math.max(SIDEBAR_MIN_WIDTH_PX, Math.min(SIDEBAR_MAX_WIDTH_PX, room));
}

export function clampSidebarWidthPx(
  widthPx: number,
  viewportWidthPx: number,
  reservedPx: number = 0,
): number {
  if (!Number.isFinite(widthPx)) {
    return Math.min(SIDEBAR_DEFAULT_WIDTH_PX, sidebarMaxWidthPx(viewportWidthPx, reservedPx));
  }
  return Math.min(
    sidebarMaxWidthPx(viewportWidthPx, reservedPx),
    Math.max(SIDEBAR_MIN_WIDTH_PX, Math.round(widthPx)),
  );
}

export function effectiveSidebarWidthPx(
  storedPx: number | null,
  viewportWidthPx: number,
  reservedPx: number = 0,
): number | null {
  if (storedPx !== null) return clampSidebarWidthPx(storedPx, viewportWidthPx, reservedPx);
  if (viewportWidthPx <= SIDEBAR_DRAWER_MAX_VIEWPORT_PX) return null;
  const fit = clampSidebarWidthPx(SIDEBAR_DEFAULT_WIDTH_PX, viewportWidthPx, reservedPx);
  return fit < SIDEBAR_DEFAULT_WIDTH_PX ? fit : null;
}

export function loadSidebarWidthPx(
  storage: SidebarStorageReader | null | undefined,
  viewportWidthPx: number,
): number | null {
  if (!storage) return null;
  try {
    const raw = storage.getItem(SIDEBAR_WIDTH_STORAGE_KEY);
    if (raw === null || raw === "") return null;
    const n = Number(raw);
    if (!Number.isFinite(n) || n <= 0) return null;
    return clampSidebarWidthPx(n, viewportWidthPx);
  } catch {
    return null;
  }
}

export function saveSidebarWidthPx(
  storage: SidebarStorageWriter | null | undefined,
  widthPx: number,
): void {
  if (!storage) return;
  try {
    storage.setItem(SIDEBAR_WIDTH_STORAGE_KEY, String(Math.round(widthPx)));
  } catch {
  }
}

export function clearSidebarWidthPx(storage: SidebarStorageRemover | null | undefined): void {
  if (!storage) return;
  try {
    storage.removeItem(SIDEBAR_WIDTH_STORAGE_KEY);
  } catch {
  }
}

export function nudgeSidebarWidthPx(
  currentPx: number | null,
  viewportWidthPx: number,
  direction: -1 | 1,
  stepPx: number = SIDEBAR_NUDGE_PX,
  reservedPx: number = 0,
): number {
  const base = currentPx ?? SIDEBAR_DEFAULT_WIDTH_PX;
  return clampSidebarWidthPx(base + direction * stepPx, viewportWidthPx, reservedPx);
}

export type SidebarKeyAction =
  | {readonly kind: "set"; readonly widthPx: number}
  | {readonly kind: "reset"};

export function sidebarKeyAction(
  key: string,
  shiftKey: boolean,
  currentPx: number | null,
  viewportWidthPx: number,
  reservedPx: number = 0,
): SidebarKeyAction | null {
  const step = shiftKey ? SIDEBAR_NUDGE_BIG_PX : SIDEBAR_NUDGE_PX;
  if (key === "ArrowRight") {
    return {kind: "set", widthPx: nudgeSidebarWidthPx(currentPx, viewportWidthPx, 1, step, reservedPx)};
  }
  if (key === "ArrowLeft") {
    return {kind: "set", widthPx: nudgeSidebarWidthPx(currentPx, viewportWidthPx, -1, step, reservedPx)};
  }
  if (key === "Home") return {kind: "reset"};
  if (key === "End") return {kind: "set", widthPx: sidebarMaxWidthPx(viewportWidthPx, reservedPx)};
  return null;
}

export function sidebarWidthStyle(widthPx: number | null): Record<string, string> | undefined {
  if (widthPx === null) return undefined;
  return {[SIDEBAR_WIDTH_CSS_VAR]: `${Math.round(widthPx)}px`};
}

export interface WidthBounds {
  readonly minPx: number;
  readonly maxPx: number;
  readonly defaultPx: number;
}

export type HandleEdge = "left" | "right";

export function clampToBounds(widthPx: number, bounds: WidthBounds): number {
  if (!Number.isFinite(widthPx)) return Math.min(bounds.defaultPx, bounds.maxPx);
  return Math.min(bounds.maxPx, Math.max(bounds.minPx, Math.round(widthPx)));
}

export function boundedKeyAction(
  key: string,
  shiftKey: boolean,
  currentPx: number | null,
  bounds: WidthBounds,
  edge: HandleEdge,
): SidebarKeyAction | null {
  const step = shiftKey ? SIDEBAR_NUDGE_BIG_PX : SIDEBAR_NUDGE_PX;
  const sign = edge === "right" ? 1 : -1;
  const base = currentPx ?? bounds.defaultPx;
  if (key === "ArrowRight") return {kind: "set", widthPx: clampToBounds(base + sign * step, bounds)};
  if (key === "ArrowLeft") return {kind: "set", widthPx: clampToBounds(base - sign * step, bounds)};
  if (key === "Home") return {kind: "reset"};
  if (key === "End") return {kind: "set", widthPx: bounds.maxPx};
  return null;
}
