export interface QuickSwitchKeyEvent {
  key: string;
  ctrlKey: boolean;
  metaKey: boolean;
  shiftKey: boolean;
  altKey: boolean;
}

export const TERMINAL_PANE_SELECTOR = ".xterm";

export function isQuickSwitchChord(e: QuickSwitchKeyEvent): boolean {
  if (e.shiftKey || e.altKey) return false;
  if (e.ctrlKey === e.metaKey) return false;
  return e.key.toLowerCase() === "k";
}

export function targetInsideTerminalPane(target: EventTarget | null): boolean {
  if (typeof Element === "undefined" || !(target instanceof Element)) return false;
  return target.closest(TERMINAL_PANE_SELECTOR) !== null;
}

export const NETWORK_BOARD_SELECTOR = ".nb-board";

export const KEY_STAND_DOWN_SELECTOR = `.term-gs, .ss-detail, ${NETWORK_BOARD_SELECTOR}`;

function targetMatches(target: EventTarget | null, selector: string): boolean {
  if (typeof Element === "undefined" || !(target instanceof Element)) return false;
  return target.closest(selector) !== null;
}

export function targetInsideNetworkBoard(target: EventTarget | null): boolean {
  return targetMatches(target, NETWORK_BOARD_SELECTOR);
}

export function keysStandDownFor(target: EventTarget | null): boolean {
  return targetMatches(target, KEY_STAND_DOWN_SELECTOR);
}

export function shouldOpenQuickSwitcher(
  e: QuickSwitchKeyEvent,
  target: EventTarget | null,
): boolean {
  return isQuickSwitchChord(e) && !targetInsideTerminalPane(target) && !targetInsideNetworkBoard(target);
}
