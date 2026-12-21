import {
  BACKGROUND_CATALOG,
  type ReactBitsBackgroundId,
} from "./backgrounds/catalog";

export type BaseBackgroundKind =
  | "none"
  | "solid"
  | "image"
  | "matrix"
  | "astro"
  | "iframe"
  | "desktop";

export type TerminalBackgroundKind = BaseBackgroundKind | ReactBitsBackgroundId;

export interface TerminalBackground {
  kind: TerminalBackgroundKind;
  color?: string;
  url?: string;
  blur?: number;
  muted?: boolean;
}

export const YOUTUBE_PLAYLIST_OPACITY = 0.65;

const YOUTUBE_HOSTS = new Set([
  "youtube.com",
  "www.youtube.com",
  "m.youtube.com",
  "youtu.be",
  "youtube-nocookie.com",
  "www.youtube-nocookie.com",
]);

const PLAYLIST_ID_RE = /^[A-Za-z0-9_-]{10,64}$/;

const DANGEROUS_URL_SCHEMES = ["javascript:", "data:", "blob:", "file:"];

export function isYouTubeHost(hostname: string): boolean {
  return YOUTUBE_HOSTS.has(hostname.toLowerCase());
}

function hasDangerousScheme(raw: string): boolean {
  const lower = raw.trim().toLowerCase();
  return DANGEROUS_URL_SCHEMES.some((s) => lower.startsWith(s));
}

export function parseYouTubePlaylistId(raw: string): string | null {
  if (typeof raw !== "string") return null;
  const trimmed = raw.trim();
  if (trimmed === "" || hasDangerousScheme(trimmed)) return null;

  let url: URL;
  try {
    url = new URL(trimmed);
  } catch {
    return null;
  }
  if (url.protocol !== "https:") return null;
  if (!isYouTubeHost(url.hostname)) return null;

  const list = url.searchParams.get("list");
  if (list === null || !PLAYLIST_ID_RE.test(list)) return null;
  return list;
}

export function canonicalizeYouTubePlaylistUrl(
  raw: string,
  opts?: { muted?: boolean },
): string | null {
  const id = parseYouTubePlaylistId(raw);
  if (id === null) return null;
  const mute = opts?.muted === false ? "0" : "1";
  return (
    "https://www.youtube-nocookie.com/embed?listType=playlist&list=" +
    id +
    "&autoplay=1&mute=" +
    mute +
    "&loop=1&playsinline=1&rel=0&disablekb=1"
  );
}

export const SOLID_BACKGROUND: TerminalBackground = { kind: "solid", blur: 0 };

export const DEFAULT_BACKGROUND: TerminalBackground = { kind: "ghost-fibers", blur: 0 };

export const BACKGROUND_KINDS: TerminalBackgroundKind[] = [
  "none",
  "solid",
  "image",
  "matrix",
  "astro",
  "iframe",
  "desktop",
  ...BACKGROUND_CATALOG.map((entry) => entry.id),
];

const BACKGROUND_KINDS_SET = new Set<string>(BACKGROUND_KINDS);

const STATIC_KINDS = new Set<string>([
  "none",
  "solid",
  "image",
  "iframe",
  "desktop",
]);

function validateBackgroundKind(bg: Record<string, unknown>, errors: string[]): void {
  if (typeof bg["kind"] !== "string" || !BACKGROUND_KINDS_SET.has(bg["kind"])) {
    errors.push(`background.kind must be one of: ${BACKGROUND_KINDS.join(", ")}`);
    return;
  }
  const kind = bg["kind"] as TerminalBackgroundKind;
  if (kind !== "image" && kind !== "iframe") return;
  if (typeof bg["url"] !== "string" || (bg["url"] as string).trim() === "") {
    errors.push(`background.url must be a non-empty string when kind is "${kind}"`);
  }
}

function optionalFieldInvalid(
  bg: Record<string, unknown>,
  key: string,
  isValid: (value: unknown) => boolean,
): boolean {
  return key in bg && bg[key] !== undefined && !isValid(bg[key]);
}

function validateBackgroundOptionals(bg: Record<string, unknown>, errors: string[]): void {
  if (optionalFieldInvalid(bg, "color", (v) => typeof v === "string")) {
    errors.push("background.color must be a string if present");
  }

  if (optionalFieldInvalid(bg, "url", (v) => typeof v === "string")) {
    errors.push("background.url must be a string if present");
  }

  if (
    optionalFieldInvalid(bg, "blur", (v) => typeof v === "number" && isFinite(v) && v >= 0)
  ) {
    errors.push("background.blur must be a finite number >= 0 if present");
  }

  if (optionalFieldInvalid(bg, "muted", (v) => typeof v === "boolean")) {
    errors.push("background.muted must be a boolean if present");
  }
}

function validateIframeUrl(bg: Record<string, unknown>, errors: string[]): void {
  if (
    bg["kind"] !== "iframe" ||
    typeof bg["url"] !== "string" ||
    (bg["url"] as string).trim() === ""
  ) {
    return;
  }
  const urlStr = (bg["url"] as string).trim();
  if (hasDangerousScheme(urlStr)) {
    errors.push("background.url cannot use javascript:/data:/blob:/file: schemes");
    return;
  }
  try {
    const parsed = new URL(urlStr);
    if (isYouTubeHost(parsed.hostname) && parseYouTubePlaylistId(urlStr) === null) {
      errors.push(
        "background.url must be a YouTube playlist URL (?list=PLAYLIST_ID) when the host is YouTube",
      );
    }
  } catch {
  }
}

export function validateBackground(raw: unknown): string[] {
  const errors: string[] = [];

  if (typeof raw !== "object" || raw === null || Array.isArray(raw)) {
    errors.push("background must be an object");
    return errors;
  }

  const bg = raw as Record<string, unknown>;
  validateBackgroundKind(bg, errors);
  validateBackgroundOptionals(bg, errors);
  validateIframeUrl(bg, errors);
  return errors;
}

export function isAnimatedBackground(k: TerminalBackgroundKind): boolean {
  return !STATIC_KINDS.has(k);
}

export function isLayerBackground(k: TerminalBackgroundKind): boolean {
  return k !== "none" && k !== "desktop";
}

function isSameBackground(bg: TerminalBackground, ref: TerminalBackground): boolean {
  return (
    bg.kind === ref.kind &&
    bg.blur === ref.blur &&
    bg.color === ref.color &&
    bg.url === ref.url &&
    bg.muted === ref.muted
  );
}

export function isDefaultBackground(bg: TerminalBackground): boolean {
  return isSameBackground(bg, DEFAULT_BACKGROUND);
}

export function glassSurfaceTransparent(
  kind: TerminalBackgroundKind,
  glassActive: boolean,
): boolean {
  return glassActive || !isLayerBackground(kind);
}

export function isSolidBackground(bg: TerminalBackground): boolean {
  return isSameBackground(bg, SOLID_BACKGROUND);
}

export function resolveBackgroundLayerStyle(
  bg: TerminalBackground,
): Record<string, string | number> {
  switch (bg.kind) {
    case "solid":
      return { background: bg.color ?? "#181818" };
    case "image": {
      const escaped = (bg.url ?? "").replace(/"/g, "%22");
      return {
        backgroundImage: `url("${escaped}")`,
        backgroundSize: "cover",
        backgroundPosition: "center",
      };
    }
    default:
      return {};
  }
}

export const CANVAS_FRAME_BUDGET_MS = 8;

export const CANVAS_MAX_SKIPPED_FRAMES = 8;

export function framesToSkip(
  lastDrawMs: number,
  budgetMs: number = CANVAS_FRAME_BUDGET_MS,
): number {
  if (!Number.isFinite(lastDrawMs) || lastDrawMs <= 0) return 0;
  if (!Number.isFinite(budgetMs) || budgetMs <= 0) return 0;
  if (lastDrawMs <= budgetMs) return 0;
  return Math.min(
    CANVAS_MAX_SKIPPED_FRAMES,
    Math.ceil(lastDrawMs / budgetMs) - 1,
  );
}

export const CANVAS_MAX_BACKING_PX = 1_600_000;

export function clampCanvasBacking(
  width: number,
  height: number,
  maxPx: number = CANVAS_MAX_BACKING_PX,
): { width: number; height: number } {
  const w = Number.isFinite(width) ? Math.floor(width) : 0;
  const h = Number.isFinite(height) ? Math.floor(height) : 0;
  if (w <= 0 || h <= 0) return { width: 1, height: 1 };
  const px = w * h;
  if (!Number.isFinite(maxPx) || maxPx <= 0 || px <= maxPx) {
    return { width: w, height: h };
  }
  const scale = Math.sqrt(maxPx / px);
  return {
    width: Math.max(1, Math.floor(w * scale)),
    height: Math.max(1, Math.floor(h * scale)),
  };
}
