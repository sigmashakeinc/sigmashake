export interface CaretRect {
  left: number;
  top: number;
  bottom: number;
  height: number;
}

export interface PopupSize {
  width: number;
  height: number;
}

export interface ViewportSize {
  width: number;
  height: number;
}

export interface AnchorOpts {
  gap?: number;
  marginX?: number;
  marginY?: number;
  fallback?: { left: number; top: number };
}

function usableCaret(caretRect: CaretRect | null): CaretRect | null {
  if (caretRect === null || caretRect.height <= 0) return null;
  if (caretRect.left === 0 && caretRect.top === 0 && caretRect.bottom === 0) return null;
  return caretRect;
}

export function anchorBelowCaret(
  caretRect: CaretRect | null,
  popupSize: PopupSize,
  viewport: ViewportSize,
  opts: AnchorOpts = {},
): { left: number; top: number } {
  const gap      = opts.gap      ?? 6;
  const marginX  = opts.marginX  ?? 8;
  const marginY  = opts.marginY  ?? 8;
  const fallback = opts.fallback ?? { left: marginX, top: marginY };

  const caret = usableCaret(caretRect);
  if (caret === null) return fallback;

  const belowTop = caret.bottom + gap;
  const aboveTop = caret.top - gap - popupSize.height;

  const roomBelow = viewport.height - belowTop - marginY >= popupSize.height;
  const roomAbove = aboveTop >= marginY;
  let top = !roomBelow && roomAbove ? aboveTop : belowTop;

  top = Math.max(marginY, Math.min(top, viewport.height - popupSize.height - marginY));

  let left = caret.left;
  left = Math.max(marginX, Math.min(left, viewport.width - popupSize.width - marginX));

  return { left, top };
}
