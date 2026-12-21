export interface ContextMenuPoint {
  x: number;
  y: number;
}

export interface ContextMenuSize {
  width: number;
  height: number;
}

export interface ContextMenuViewport {
  width: number;
  height: number;
}

export function clampContextMenuPosition(
  point: ContextMenuPoint,
  size: ContextMenuSize,
  viewport: ContextMenuViewport,
  margin = 4,
): { left: number; top: number } {
  const maxLeft = Math.max(margin, viewport.width - size.width - margin);
  const maxTop = Math.max(margin, viewport.height - size.height - margin);
  const left = Math.min(Math.max(point.x, margin), maxLeft);
  const top = Math.min(Math.max(point.y, margin), maxTop);
  return { left, top };
}

export interface AnchorRect {
  top: number;
  bottom: number;
  left: number;
  right: number;
}

export function placeMenuUnderAnchor(
  anchor: AnchorRect,
  size: ContextMenuSize,
  viewport: ContextMenuViewport,
  gap = 4,
  margin = 4,
): { left: number; top: number } {
  const below = anchor.bottom + gap;
  const above = anchor.top - gap - size.height;
  const fitsBelow = below + size.height + margin <= viewport.height;
  const top = !fitsBelow && above >= margin ? above : below;
  return clampContextMenuPosition(
    { x: anchor.right - size.width, y: top },
    size,
    viewport,
    margin,
  );
}

function isFiniteNumber(value: unknown): value is number {
  return typeof value === "number" && Number.isFinite(value);
}

function finiteSides(raw: Record<string, unknown>): AnchorRect | null {
  const { top, bottom, left, right } = raw;
  if (!isFiniteNumber(top) || !isFiniteNumber(bottom)) return null;
  if (!isFiniteNumber(left) || !isFiniteNumber(right)) return null;
  return { top, bottom, left, right };
}

export function parseAnchorRect(value: unknown): AnchorRect | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  const rect = finiteSides(value as Record<string, unknown>);
  if (rect === null) return null;
  if (rect.bottom < rect.top || rect.right < rect.left) return null;
  return rect;
}
