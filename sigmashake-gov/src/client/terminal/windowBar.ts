import type { WindowListPosition } from "./keymap/types";

export function isStripPosition(position: WindowListPosition): boolean {
  return position === "top" || position === "bottom";
}

export function listOrientation(position: WindowListPosition): "vertical" | "horizontal" {
  return isStripPosition(position) ? "horizontal" : "vertical";
}

export function scrollChildIntoStrip(strip: HTMLElement, child: HTMLElement): void {
  const s = strip.getBoundingClientRect();
  const c = child.getBoundingClientRect();
  if (c.left < s.left) strip.scrollLeft += c.left - s.left;
  else if (c.right > s.right) strip.scrollLeft += c.right - s.right;
  if (c.top < s.top) strip.scrollTop += c.top - s.top;
  else if (c.bottom > s.bottom) strip.scrollTop += c.bottom - s.bottom;
}

export const SELECTED_ROW_SELECTOR =
  'button.ss-channel[aria-current="page"], button.ss-channel[aria-current="true"]';

export function revealSelectedRows(
  list: ParentNode,
  scrollers: ReadonlyArray<HTMLElement | null>,
): void {
  for (const row of list.querySelectorAll<HTMLElement>(SELECTED_ROW_SELECTOR)) {
    for (const scroller of scrollers) {
      if (scroller !== null) scrollChildIntoStrip(scroller, row);
    }
  }
}

export function selectionKey(
  activeWindowId: string | undefined,
  focusedLeafId: string | undefined,
  position: WindowListPosition,
  windowCount: number,
): string {
  return [activeWindowId ?? "", focusedLeafId ?? "", position, windowCount].join("|");
}
