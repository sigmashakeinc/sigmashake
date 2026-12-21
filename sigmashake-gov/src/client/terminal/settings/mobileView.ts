export type MobileView = "list" | "page";

export const MOBILE_MAX_WIDTH = 767;

export function initialMobileView(hasInitialTab: boolean): MobileView {
  return hasInitialTab ? "page" : "list";
}

export function escapeTarget(view: MobileView, narrow: boolean): "back" | "close" {
  return narrow && view === "page" ? "back" : "close";
}

export function isNarrowViewport(): boolean {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") return false;
  return window.matchMedia(`(max-width: ${MOBILE_MAX_WIDTH}px)`).matches;
}
