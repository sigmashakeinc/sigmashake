import { after } from "../lib/timers";
import { hostClient, hostMode, hostSnapshot, setHostOpacity } from "../lib/hostBridge";
import {
  legacyDetectDesktopHost,
  legacyIsDesktopHostTranslucent,
  legacyNotifyWindowOpacity,
  legacyReduceTransparencyFlag,
  type DesktopHostKind,
  type DesktopHostWindow,
  type SigmashakeDesktopGlobal,
} from "../lib/legacyHostCompat";

export type { DesktopHostKind, DesktopHostWindow, SigmashakeDesktopGlobal };

function defaultWindow(): DesktopHostWindow {
  return typeof window !== "undefined" ? (window as unknown as DesktopHostWindow) : {};
}

function bridgeHostKind(win: DesktopHostWindow): DesktopHostKind | null {
  const os = hostSnapshot(win).os;
  if (os === "mac" || os === "linux") return os;
  return os === "win" ? "windows" : null;
}

function mediaQueryReduced(win: DesktopHostWindow): boolean {
  try {
    if (typeof win.matchMedia === "function") {
      return win.matchMedia("(prefers-reduced-transparency: reduce)").matches === true;
    }
  } catch {
  }
  return false;
}

export function detectDesktopHost(
  win: DesktopHostWindow = defaultWindow(),
): DesktopHostKind | null {
  switch (hostMode(win)) {
    case "bridge":
      return bridgeHostKind(win);
    case "strict":
      return null;
    default:
      return legacyDetectDesktopHost(win);
  }
}

export function prefersReducedTransparency(
  win: DesktopHostWindow = defaultWindow(),
): boolean {
  switch (hostMode(win)) {
    case "bridge":
      if (hostSnapshot(win).reduceTransparency === true) return true;
      break;
    case "legacy":
      if (legacyReduceTransparencyFlag(win)) return true;
      break;
    default:
      break;
  }
  return mediaQueryReduced(win);
}

export function notifyDesktopWindowOpacity(
  opacity: number,
  win: DesktopHostWindow = defaultWindow(),
): void {
  switch (hostMode(win)) {
    case "bridge":
      setHostOpacity(opacity, win);
      return;
    case "strict":
      return;
    default:
      legacyNotifyWindowOpacity(opacity, win);
  }
}

async function liveBridgeGlass(win: DesktopHostWindow): Promise<boolean> {
  try {
    const client = hostClient(win);
    if (client === undefined) return false;
    const info: unknown = await client.desktopHostInfo({});
    return typeof info === "object" && info !== null && (info as { glass?: unknown }).glass === true;
  } catch {
    return false;
  }
}

export async function isDesktopHostTranslucent(
  win: DesktopHostWindow = defaultWindow(),
): Promise<boolean> {
  switch (hostMode(win)) {
    case "bridge":
      return liveBridgeGlass(win);
    case "strict":
      return false;
    default:
      return legacyIsDesktopHostTranslucent(win);
  }
}

export function isGlassActive(opts: {
  host: DesktopHostKind | null;
  translucent: boolean;
  reduced: boolean;
  glassPref: boolean;
}): boolean {
  if (opts.host === null) return false;
  if (opts.translucent !== true) return false;
  if (opts.reduced) return false;
  return opts.glassPref;
}

export const ENGINE_ATTR = "data-ssg-engine";
export const ENGINE_WEBKITGTK = "webkitgtk";

export interface EngineMarkerRoot {
  setAttribute(name: string, value: string): void;
  removeAttribute(name: string): void;
}

const ENGINE_WATCH_TRIES = 20;
const ENGINE_WATCH_GAP_MS = 500;

function defaultRoot(): EngineMarkerRoot | undefined {
  return typeof document !== "undefined" ? document.documentElement : undefined;
}

function defaultUserAgent(): string {
  return typeof navigator !== "undefined" && typeof navigator.userAgent === "string"
    ? navigator.userAgent
    : "";
}

export function isWebKitGtkEngine(ua: string): boolean {
  if (!ua.includes("AppleWebKit") || !ua.includes("Linux")) return false;
  return !/Chrome|Chromium|CriOS|Android|Edg/.test(ua);
}

export function syncEngineMarker(
  host: DesktopHostKind | null,
  root: EngineMarkerRoot | undefined = defaultRoot(),
  ua: string = defaultUserAgent(),
): void {
  if (root === undefined) return;
  if (host === "linux" || isWebKitGtkEngine(ua)) root.setAttribute(ENGINE_ATTR, ENGINE_WEBKITGTK);
  else root.removeAttribute(ENGINE_ATTR);
}

export const DESKTOP_HOST_ATTR = "data-desktop-host";
export const DESKTOP_HOST_LINUX = "linux";

export function syncDesktopHostMarker(
  host: DesktopHostKind | null,
  root: EngineMarkerRoot | undefined = defaultRoot(),
): void {
  if (root === undefined) return;
  if (host === "linux") root.setAttribute(DESKTOP_HOST_ATTR, DESKTOP_HOST_LINUX);
  else root.removeAttribute(DESKTOP_HOST_ATTR);
}

export const GLASS_ATTR = "data-glass";
export const GLASS_ON = "on";

export function syncGlassMarker(
  active: boolean,
  root: EngineMarkerRoot | undefined = defaultRoot(),
): void {
  if (root === undefined) return;
  if (active) root.setAttribute(GLASS_ATTR, GLASS_ON);
  else root.removeAttribute(GLASS_ATTR);
}

export function watchEngineMarker(
  win: DesktopHostWindow = defaultWindow(),
  root: EngineMarkerRoot | undefined = defaultRoot(),
  schedule: (fn: () => void, ms: number) => unknown = (fn, ms) => after(ms, fn),
  ua: string = defaultUserAgent(),
): void {
  let tries = 0;
  const read = (): void => {
    const host = detectDesktopHost(win);
    syncEngineMarker(host, root, ua);
    if (host !== null || isWebKitGtkEngine(ua) || ++tries >= ENGINE_WATCH_TRIES) return;
    schedule(read, ENGINE_WATCH_GAP_MS);
  };
  read();
}
