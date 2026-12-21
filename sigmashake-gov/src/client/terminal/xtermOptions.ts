import type { ITerminalOptions, ITheme } from "@xterm/xterm";
import { applyPaneTheme, applyThemeOpacity, minimumContrastForTheme } from "./theme";
import { DESKTOP_HOST_ATTR, DESKTOP_HOST_LINUX } from "./desktopHost";

export interface PaneLook {
  theme: ITheme | undefined;
  fontFamily: string;
  fontSize: number;
  opacity?: number;
}

export function paneTerminalOptions(look: PaneLook): ITerminalOptions {
  return {
    allowProposedApi: true,
    allowTransparency: true,
    theme: applyPaneTheme(look.theme, look.opacity ?? 0.48),
    minimumContrastRatio: minimumContrastForTheme(look.theme),
    fontFamily: look.fontFamily,
    fontSize: look.fontSize,
    cursorBlink: true,
    scrollback: 5000,
    scrollOnUserInput: false,
    convertEol: false,
  };
}

export function applyPaneLook(
  term: {options: Pick<ITerminalOptions, "theme" | "minimumContrastRatio">} | null,
  theme: ITheme | undefined,
  opacity: number,
): void {
  if (!term) return;
  term.options.theme = applyPaneTheme(theme, opacity);
  term.options.minimumContrastRatio = minimumContrastForTheme(theme);
}

export const PREVIEW_OPTION_OVERRIDES = [
  "disableStdin",
  "scrollback",
  "theme",
] as const;

export function previewTerminalOptions(look: PaneLook): ITerminalOptions {
  return {
    ...paneTerminalOptions(look),
    theme: applyThemeOpacity(look.theme ?? {}, 1),
    disableStdin: true,
    scrollback: 0,
  };
}

export interface HostMarkerRoot {
  getAttribute(name: string): string | null;
}

function defaultHostRoot(): HostMarkerRoot | null {
  return typeof document !== "undefined" ? (document.documentElement ?? null) : null;
}

export function cursorBlinkForHost(root: HostMarkerRoot | null = defaultHostRoot()): boolean {
  return root?.getAttribute(DESKTOP_HOST_ATTR) !== DESKTOP_HOST_LINUX;
}

type BlinkTarget = {options: Pick<ITerminalOptions, "cursorBlink">};

export function syncCursorBlink(
  term: BlinkTarget | null,
  root: HostMarkerRoot | null = defaultHostRoot(),
): void {
  if (!term) return;
  const blink = cursorBlinkForHost(root);
  if (term.options.cursorBlink !== blink) term.options.cursorBlink = blink;
}

interface AttrObserver {
  observe(target: unknown, init: {attributes: boolean; attributeFilter: string[]}): void;
  disconnect(): void;
}

export function watchCursorBlink(
  term: BlinkTarget | null,
  root: (HostMarkerRoot & object) | null = defaultHostRoot(),
  makeObserver: ((cb: () => void) => AttrObserver) | null = defaultObserverFactory(),
): () => void {
  syncCursorBlink(term, root);
  if (!term || !root || !makeObserver) return () => undefined;
  const observer = makeObserver(() => syncCursorBlink(term, root));
  observer.observe(root, {attributes: true, attributeFilter: [DESKTOP_HOST_ATTR]});
  return () => observer.disconnect();
}

function defaultObserverFactory(): ((cb: () => void) => AttrObserver) | null {
  if (typeof MutationObserver === "undefined") return null;
  return (cb) => {
    const observer = new MutationObserver(() => cb());
    return {
      observe: (target, init) => {
        if (target instanceof Node) observer.observe(target, init);
      },
      disconnect: () => observer.disconnect(),
    };
  };
}
