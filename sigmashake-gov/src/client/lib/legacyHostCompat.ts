export type DesktopHostKind = "linux" | "mac" | "windows";

interface WailsGlobal {
  main?: {
    App?: {
      SetWindowOpacity?: (n: number) => unknown;
      DesktopHostInfo?: () => Promise<unknown>;
    };
  };
}

export interface SigmashakeDesktopGlobal {
  platform?: "linux" | "mac" | "windows";
  glass?: boolean;
  opacity?: number;
  reduceTransparency?: boolean;
}

function isSigmashakeDesktopGlobal(v: unknown): v is SigmashakeDesktopGlobal {
  return typeof v === "object" && v !== null;
}

export interface DesktopHostWindow {
  go?: WailsGlobal;
  __sigmashakeDesktop?: SigmashakeDesktopGlobal;
  matchMedia?: (query: string) => MediaQueryList;
  webkit?: { messageHandlers?: { ssgrpc?: { postMessage: (msg: unknown) => void } } };
  chrome?: { webview?: { postMessage: (msg: unknown) => void } };
  parent?: DesktopHostWindow;
  top?: DesktopHostWindow;
}

function framedCandidates(win: DesktopHostWindow): DesktopHostWindow[] {
  const seen = new Set<DesktopHostWindow>();
  const out: DesktopHostWindow[] = [];
  for (const w of [win, win.parent, win.top]) {
    if (w === undefined || w === null || seen.has(w)) continue;
    seen.add(w);
    out.push(w);
  }
  return out;
}

function hasWailsOpacityBind(candidate: DesktopHostWindow): boolean {
  try {
    return typeof candidate.go?.main?.App?.SetWindowOpacity === "function";
  } catch {
    return false;
  }
}

function declaredPlatform(candidate: DesktopHostWindow): DesktopHostKind | null {
  try {
    const platform = candidate.__sigmashakeDesktop?.platform;
    if (platform === "mac" || platform === "windows" || platform === "linux") return platform;
    return null;
  } catch {
    return null;
  }
}

function resolveHostWindow(
  win: DesktopHostWindow,
): { win: DesktopHostWindow; host: DesktopHostKind } | null {
  for (const candidate of framedCandidates(win)) {
    if (hasWailsOpacityBind(candidate)) return { win: candidate, host: "linux" };
    const platform = declaredPlatform(candidate);
    if (platform !== null) return { win: candidate, host: platform };
  }
  return null;
}

export function legacyDetectDesktopHost(win: DesktopHostWindow): DesktopHostKind | null {
  return resolveHostWindow(win)?.host ?? null;
}

export function legacyReduceTransparencyFlag(win: DesktopHostWindow): boolean {
  for (const candidate of framedCandidates(win)) {
    try {
      if (candidate.__sigmashakeDesktop?.reduceTransparency === true) return true;
    } catch {
    }
  }
  return false;
}

let opacityMessageId = 0;

function postBridgeOpacity(hostWin: DesktopHostWindow, opacity: number): void {
  hostWin.webkit?.messageHandlers?.ssgrpc?.postMessage({
    id: ++opacityMessageId,
    method: "setWindowOpacity",
    params: { opacity },
  });
}

function notifyLinuxOpacity(hostWin: DesktopHostWindow, opacity: number): void {
  try {
    const app = hostWin.go?.main?.App;
    if (typeof app?.SetWindowOpacity === "function") {
      app.SetWindowOpacity(opacity);
    } else {
      postBridgeOpacity(hostWin, opacity);
    }
  } catch {
  }
}

function notifyMacOpacity(hostWin: DesktopHostWindow, opacity: number): void {
  try {
    postBridgeOpacity(hostWin, opacity);
  } catch {
  }
}

function notifyWindowsOpacity(hostWin: DesktopHostWindow, opacity: number): void {
  try {
    hostWin.chrome?.webview?.postMessage({
      id: ++opacityMessageId,
      method: "setWindowOpacity",
      params: { opacity },
    });
  } catch {
  }
}

export function legacyNotifyWindowOpacity(opacity: number, win: DesktopHostWindow): void {
  const resolved = resolveHostWindow(win);
  if (resolved === null) return;
  const { win: hostWin, host } = resolved;
  if (host === "linux") notifyLinuxOpacity(hostWin, opacity);
  else if (host === "mac") notifyMacOpacity(hostWin, opacity);
  else notifyWindowsOpacity(hostWin, opacity);
}

function injectedGlass(hostWin: DesktopHostWindow): boolean | null {
  try {
    const direct = hostWin.__sigmashakeDesktop;
    return direct !== undefined ? direct.glass === true : null;
  } catch {
    return false;
  }
}

async function boundGlass(hostWin: DesktopHostWindow): Promise<boolean> {
  try {
    const info = await hostWin.go?.main?.App?.DesktopHostInfo?.();
    return isSigmashakeDesktopGlobal(info) && info.glass === true;
  } catch {
    return false;
  }
}

export async function legacyIsDesktopHostTranslucent(win: DesktopHostWindow): Promise<boolean> {
  const resolved = resolveHostWindow(win);
  if (resolved === null) return false;
  const { win: hostWin } = resolved;
  const direct = injectedGlass(hostWin);
  if (direct !== null) return direct;
  return boundGlass(hostWin);
}

interface LegacyStoreWindow {
  __SSG_MAS__?: boolean;
  __SSG_MAS_PLATFORM__?: string;
  __SSG_FLATPAK__?: boolean;
}

const store = (win: object): LegacyStoreWindow => win as LegacyStoreWindow;

export const legacyIsMAS = (win: object): boolean => store(win).__SSG_MAS__ === true;

export const legacyIsFlatpak = (win: object): boolean => store(win).__SSG_FLATPAK__ === true;

export const legacyMasPlatform = (win: object): "windows" | "mac" | null => {
  const p = store(win).__SSG_MAS_PLATFORM__;
  return p === "windows" || p === "mac" ? p : null;
};

export function hasLegacyHostMarkers(win: DesktopHostWindow): boolean {
  const w = store(win);
  const markers =
    w.__SSG_MAS__ !== undefined ||
    w.__SSG_MAS_PLATFORM__ !== undefined ||
    w.__SSG_FLATPAK__ !== undefined;
  if (markers) return true;
  return legacyDetectDesktopHost(win) !== null;
}
