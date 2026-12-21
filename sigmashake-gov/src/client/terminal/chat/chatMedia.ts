export type MediaKind = "image" | "video" | "audio" | "html" | "file";

export interface FileRef {
  path: string;
  kind: MediaKind;
}

const KIND_BY_EXT: ReadonlyMap<string, MediaKind> = new Map<string, MediaKind>([
  ...["png", "jpg", "jpeg", "gif", "webp", "svg", "bmp", "avif", "ico"].map((e): [string, MediaKind] => [e, "image"]),
  ...["mp4", "webm", "mov", "m4v", "ogv"].map((e): [string, MediaKind] => [e, "video"]),
  ...["mp3", "wav", "ogg", "oga", "m4a", "flac", "aac", "opus"].map((e): [string, MediaKind] => [e, "audio"]),
  ...["html", "htm"].map((e): [string, MediaKind] => [e, "html"]),
  ...["pdf", "txt", "md", "markdown", "json", "csv", "log"].map((e): [string, MediaKind] => [e, "file"]),
]);

const TEXT_FILE = /\.(txt|md|markdown|json|csv|log)$/i;

const MARKDOWN_LINK = /!?\[[^\]\n]*\]\(\s*<?([^)\s>]+)>?(?:\s+"[^"\n]*")?\s*\)/g;
const BARE_TOKEN = /[^\s"'`<>()[\]{}|,;]+/g;
const TRAILING_PUNCT = /[.:!?*_~]+$/;
const LEADING_EMPHASIS = /^[*_]+/;
const SCHEME = /^[a-z][a-z0-9+.-]*:/i;
const EXPLICIT_PREFIX = /^(\/|\.\/|\.\.\/)/;

interface Hit {
  at: number;
  ref: FileRef;
}

export function mediaKindOf(path: string): MediaKind | null {
  const dot = path.lastIndexOf(".");
  if (dot < 0) return null;
  return KIND_BY_EXT.get(path.slice(dot + 1).toLowerCase()) ?? null;
}

function isNotLocal(path: string): boolean {
  return path === "" || SCHEME.test(path) || path.startsWith("//") || path.startsWith("~");
}

function hasPathShape(path: string): boolean {
  if (!path.includes("/")) return false;
  const first = path.split("/")[0] ?? "";
  return EXPLICIT_PREFIX.test(path) || !first.includes(".");
}

function refFrom(raw: string, requireSeparator: boolean): FileRef | null {
  const path = raw.replace(LEADING_EMPHASIS, "").replace(TRAILING_PUNCT, "");
  if (isNotLocal(path)) return null;
  if (requireSeparator && !hasPathShape(path)) return null;
  const kind = mediaKindOf(path);
  return kind === null ? null : { path, kind };
}

function linkTarget(match: RegExpMatchArray): string {
  return (match[1] ?? "").split(/[?#]/)[0] ?? "";
}

function maskSpan(text: string, at: number, length: number): string {
  return text.slice(0, at) + " ".repeat(length) + text.slice(at + length);
}

function collectLinks(text: string): { hits: Hit[]; masked: string } {
  const hits: Hit[] = [];
  let masked = text;
  for (const m of text.matchAll(MARKDOWN_LINK)) {
    const at = m.index ?? 0;
    const ref = refFrom(linkTarget(m), false);
    if (ref !== null) hits.push({ at, ref });
    masked = maskSpan(masked, at, m[0].length);
  }
  return { hits, masked };
}

function collectBare(masked: string): Hit[] {
  const hits: Hit[] = [];
  for (const m of masked.matchAll(BARE_TOKEN)) {
    const ref = refFrom(m[0], true);
    if (ref !== null) hits.push({ at: m.index ?? 0, ref });
  }
  return hits;
}

export function extractFileRefs(text: string): FileRef[] {
  const links = collectLinks(text);
  const hits = [...links.hits, ...collectBare(links.masked)].sort((a, b) => a.at - b.at);
  const seen = new Map<string, FileRef>();
  for (const { ref } of hits) if (!seen.has(ref.path)) seen.set(ref.path, ref);
  return [...seen.values()];
}

export function fileName(path: string): string {
  const parts = path.split("/");
  return parts[parts.length - 1] || path;
}

const LOOPBACK_PREFIXES: readonly string[] = ["http://127.0.0.1:", "http://localhost:"];
const LOOPBACK_PORT = /^\d{1,5}(?:[/?#]|$)/;
const URL_DELIMITERS = /[\s<>"'`()[\]{}]+/;
const URL_TRAILING_CHARS = ".,;:!?)]}";
const LOOPBACK_MAX_URLS = 5;

function trimTrailingPunct(token: string): string {
  let end = token.length;
  while (end > 0 && URL_TRAILING_CHARS.includes(token.charAt(end - 1))) end--;
  return token.slice(0, end);
}

function isLoopbackUrl(token: string): boolean {
  return LOOPBACK_PREFIXES.some(
    (prefix) => token.startsWith(prefix) && LOOPBACK_PORT.test(token.slice(prefix.length)),
  );
}

function fromLoopbackPrefix(token: string): string {
  const starts = LOOPBACK_PREFIXES.map((prefix) => token.indexOf(prefix)).filter((at) => at >= 0);
  return starts.length === 0 ? "" : token.slice(Math.min(...starts));
}

const REFUSED_HINT = "The file is outside the session folder or in a hidden folder.";

export function fileFailureHint(status: number | null, retryWord: string): string {
  if (status === null) return `Check that SigmaShake is running, then ${retryWord}.`;
  if (status === 401) return `Your sign-in ended. Reload this page, then ${retryWord}.`;
  if (status === 403) return `${REFUSED_HINT} Ask the agent to save it in the session folder, then ${retryWord}.`;
  if (status === 404) return `The file is not on disk. Ask the agent to save it again, then ${retryWord}.`;
  if (status === 415) return "SigmaShake cannot show this type of file. Open it in the Terminal view.";
  return `The server could not send the file. Wait a moment, then ${retryWord}.`;
}

export function isTextFile(path: string): boolean {
  return TEXT_FILE.test(path);
}

export function extractLoopbackUrls(text: string): string[] {
  const out: string[] = [];
  for (const raw of text.split(URL_DELIMITERS)) {
    if (out.length >= LOOPBACK_MAX_URLS) break;
    const url = trimTrailingPunct(fromLoopbackPrefix(raw));
    if (isLoopbackUrl(url) && !out.includes(url)) out.push(url);
  }
  return out;
}
