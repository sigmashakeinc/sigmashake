export interface OverlayKey {
  key: string;
  shiftKey: boolean;
  defaultPrevented: boolean;
}

export type OverlayKeyAction =
  | { kind: "close" }
  | { kind: "focus"; index: number }
  | { kind: "none" };

export function overlayKeyAction(
  event: OverlayKey,
  focusCount: number,
  activeIndex: number,
): OverlayKeyAction {
  if (event.key === "Escape") {
    return event.defaultPrevented ? { kind: "none" } : { kind: "close" };
  }
  if (event.key !== "Tab" || focusCount === 0) return { kind: "none" };
  if (event.shiftKey) {
    return activeIndex <= 0
      ? { kind: "focus", index: focusCount - 1 }
      : { kind: "none" };
  }
  return activeIndex === -1 || activeIndex === focusCount - 1
    ? { kind: "focus", index: 0 }
    : { kind: "none" };
}

export function navFocusIndex(
  key: string,
  index: number,
  count: number,
): number | null {
  if (count === 0) return null;
  switch (key) {
    case "ArrowDown":
    case "ArrowRight":
      return (index + 1) % count;
    case "ArrowUp":
    case "ArrowLeft":
      return (index - 1 + count) % count;
    case "Home":
      return 0;
    case "End":
      return count - 1;
    default:
      return null;
  }
}

export interface OverlayKeyEvent extends OverlayKey {
  preventDefault(): void;
  stopPropagation(): void;
}

export function handleOverlayKey<T extends { focus(): void }>(
  event: OverlayKeyEvent,
  nodes: readonly T[],
  active: unknown,
  options: { escapeBlocked: boolean; onClose: () => void },
): void {
  if (options.escapeBlocked && event.key === "Escape") return;
  const activeIndex = nodes.findIndex((node) => node === active);
  const action = overlayKeyAction(event, nodes.length, activeIndex);
  if (action.kind === "close") {
    event.preventDefault();
    event.stopPropagation();
    options.onClose();
  } else if (action.kind === "focus") {
    event.preventDefault();
    nodes[action.index]?.focus();
  }
}

export function handleNavKey<T extends { focus(): void }>(
  event: { key: string; preventDefault(): void },
  items: readonly T[],
  active: unknown,
): void {
  const index = items.findIndex((item) => item === active);
  if (index === -1) return;
  const next = navFocusIndex(event.key, index, items.length);
  if (next === null) return;
  event.preventDefault();
  items[next]?.focus();
}

export interface Focusable {
  isConnected: boolean;
  focus(): void;
}

export function returnFocus(
  opener: Focusable | null,
  fallback: Focusable | null,
): boolean {
  if (opener !== null && opener.isConnected) {
    opener.focus();
    return true;
  }
  if (fallback !== null && fallback.isConnected) {
    fallback.focus();
    return true;
  }
  return false;
}

export const FOCUSABLE_SELECTOR =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), summary, [tabindex]:not([tabindex="-1"])';

export function focusableIn(container: HTMLElement): HTMLElement[] {
  return Array.from(
    container.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR),
  ).filter((node) => node.closest("[inert]") === null);
}
