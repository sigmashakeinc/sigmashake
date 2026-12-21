import {ENGINE_ATTR, ENGINE_WEBKITGTK} from "./desktopHost";

export const DEFAULT_XTERM_FONT_FAMILY = "JetBrains Mono, Cascadia Code, Fira Code, monospace";

const DEFAULT_PROBE_FAMILIES = ["JetBrains Mono", "Cascadia Code", "Fira Code"] as const;
const PLAIN_MONOSPACE = "monospace";

export const XTERM_FONT_PROBE_SAMPLE = "mmmmmmmmmmlli";
const PROBE_SIZE_PX = 72;

export interface XtermFontProbeEnv {
  isWebKitGtk(): boolean;
  measure(font: string): number | null;
}

function probeFont(family: string, fallback: "monospace" | "serif"): string {
  return `${PROBE_SIZE_PX}px "${family}", ${fallback}`;
}

function isInstalled(env: XtermFontProbeEnv, family: string): boolean | null {
  const mono = env.measure(probeFont(family, "monospace"));
  if (mono === null) return null;
  const serif = env.measure(probeFont(family, "serif"));
  if (serif === null) return null;
  return mono === serif;
}

function probeDefaultFamily(env: XtermFontProbeEnv): string | null {
  for (const family of DEFAULT_PROBE_FAMILIES) {
    const found = isInstalled(env, family);
    if (found === null) return null;
    if (found) return `${family}, ${PLAIN_MONOSPACE}`;
  }
  return PLAIN_MONOSPACE;
}

export function createXtermFontResolver(env: XtermFontProbeEnv): (family: string) => string {
  let probed: string | null = null;
  return (family: string): string => {
    if (family !== DEFAULT_XTERM_FONT_FAMILY) return family;
    if (!env.isWebKitGtk()) return family;
    if (probed === null) probed = probeDefaultFamily(env);
    return probed ?? family;
  };
}

function canvasContext(canvas: HTMLCanvasElement): CanvasRenderingContext2D | null {
  try {
    return typeof canvas.getContext === "function" ? canvas.getContext("2d") : null;
  } catch {
    return null;
  }
}

function defaultEnv(): XtermFontProbeEnv {
  let ctx: CanvasRenderingContext2D | null | undefined;
  const context = (): CanvasRenderingContext2D | null => {
    if (ctx !== undefined) return ctx;
    ctx = typeof document === "undefined" ? null : canvasContext(document.createElement("canvas"));
    return ctx;
  };
  return {
    isWebKitGtk: () =>
      typeof document !== "undefined" &&
      document.documentElement?.getAttribute(ENGINE_ATTR) === ENGINE_WEBKITGTK,
    measure(font: string): number | null {
      const c = context();
      if (c === null) return null;
      c.font = font;
      return c.measureText(XTERM_FONT_PROBE_SAMPLE).width;
    },
  };
}

let pageResolver: ((family: string) => string) | null = null;

export function resolveXtermFontFamily(family: string): string {
  if (pageResolver === null) pageResolver = createXtermFontResolver(defaultEnv());
  return pageResolver(family);
}
