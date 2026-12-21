export interface WorkspaceSummary {
  id: string;
  name: string;
  sessionCount: number;
  windowCount?: number;
  dir?: string;
}

export const WORKSPACE_NAME_FALLBACK = "Workspace";
export const WORKSPACE_NONE_LABEL = "No workspace";

export function graphemes(text: string): string[] {
  const segmenter = graphemeSegmenter();
  if (segmenter === null) return Array.from(text);
  return Array.from(segmenter.segment(text), (part) => part.segment);
}

let cachedSegmenter: { engine: unknown; segmenter: Intl.Segmenter } | null = null;

function graphemeSegmenter(): Intl.Segmenter | null {
  if (typeof Intl === "undefined" || typeof Intl.Segmenter !== "function") return null;
  if (cachedSegmenter === null || cachedSegmenter.engine !== Intl.Segmenter) {
    cachedSegmenter = {
      engine: Intl.Segmenter,
      segmenter: new Intl.Segmenter(undefined, { granularity: "grapheme" }),
    };
  }
  return cachedSegmenter.segmenter;
}

function upperHead(word: string, count: number): string[] {
  return graphemes(word)
    .slice(0, count)
    .map((g) => g.toUpperCase());
}

export function workspaceInitials(name: string): string {
  const [first, second] = name.split(/[\s._-]+/u).filter((w) => w !== "");
  if (first === undefined) return "?";
  if (second !== undefined && /^\d+$/u.test(second)) {
    return upperHead(first, 1).join("") + second.slice(-2);
  }
  const heads =
    second === undefined ? upperHead(first, 2) : [...upperHead(first, 1), ...upperHead(second, 1)];
  return graphemes(heads.join("")).slice(0, 2).join("");
}

export function workspaceWindowCount(ws: WorkspaceSummary): number {
  const count = ws.windowCount;
  return typeof count === "number" && Number.isFinite(count) && count >= 0 ? Math.floor(count) : ws.sessionCount;
}

export function withLiveWindowCount<W extends WorkspaceSummary>(
  list: readonly W[],
  activeId: string | null,
  liveCount: number | null,
): readonly W[] {
  if (activeId === null || liveCount === null || !Number.isInteger(liveCount) || liveCount < 0) return list;
  const index = list.findIndex((ws) => ws.id === activeId);
  const active = list[index];
  if (active === undefined || workspaceWindowCount(active) === liveCount) return list;
  return list.map((ws, i) => (i === index ? { ...ws, windowCount: liveCount } : ws));
}

export function windowCountText(count: number): string {
  if (count === 0) return "No windows";
  return `${count} window${count === 1 ? "" : "s"}`;
}

export function workspaceLabel(ws: WorkspaceSummary): string {
  return `${ws.name}, ${windowCountText(workspaceWindowCount(ws))}`;
}

export function railWorkspaces<W extends WorkspaceSummary>(
  list: readonly W[],
  activeId: string | null,
  hide: (ws: W) => boolean = () => false,
): W[] {
  const seen = new Set<string>();
  const out: W[] = [];
  for (const ws of list) {
    if (seen.has(ws.id)) continue;
    seen.add(ws.id);
    if (ws.id !== activeId && hide(ws)) continue;
    out.push(ws);
  }
  return out;
}

export function activeWorkspaceIndex(
  shown: readonly WorkspaceSummary[],
  activeId: string | null,
): number {
  return activeId === null ? -1 : shown.findIndex((ws) => ws.id === activeId);
}

export function activeWorkspaceName(
  list: readonly WorkspaceSummary[],
  activeId: string | null,
): string {
  if (activeId === null) return WORKSPACE_NONE_LABEL;
  return list.find((ws) => ws.id === activeId)?.name ?? WORKSPACE_NAME_FALLBACK;
}

export function nextWorkspaceName(list: readonly WorkspaceSummary[]): string {
  const taken = new Set(list.map((ws) => ws.name));
  for (let n = list.length + 1; ; n++) {
    const name = `Workspace ${n}`;
    if (!taken.has(name)) return name;
  }
}

export function mergeWorkspaceList<W extends WorkspaceSummary>(
  previous: readonly W[],
  next: readonly W[],
): readonly W[] {
  return next.length === 0 && previous.length > 0 ? previous : next;
}

export function switchedMessage(name: string): string {
  return `Switched to ${name}`;
}

export function switchFailedMessage(name: string): string {
  return `Could not switch to ${name}`;
}
