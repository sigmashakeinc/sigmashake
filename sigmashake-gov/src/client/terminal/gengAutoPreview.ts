import type { ProjectPreview } from "./usePreviews";

export const GENG_DISMISSED_LIMIT = 256;
export const GENG_DISMISSED_STORAGE_KEY = "ssg.terminal.gengPreviewDismissed";

export interface SessionRow {
  id: string;
  projectDir: string;
}

export interface TerminalLeafRef {
  leafId: string;
  sessionId: string;
}

export interface GengPreviewInput {
  enabled: boolean;
  previews: readonly Pick<ProjectPreview, "key" | "kind" | "state">[];
  sessions: readonly SessionRow[];
  activeWindow: { id: string; leaves: readonly TerminalLeafRef[] };
  dismissed: ReadonlySet<string>;
  hasProjectLeaf: (project: string) => boolean;
}

export interface GengPreviewOpen {
  leafId: string;
  project: string;
}

export function dismissKey(sessionId: string, project: string): string {
  return `${sessionId}\u001f${project}`;
}

export function planGengPreviewOpens(input: GengPreviewInput): GengPreviewOpen[] {
  if (!input.enabled) return [];
  const gengKeys = new Set(input.previews.filter((p) => p.kind === "geng").map((p) => p.key));
  const projectOf = new Map(input.sessions.map((s) => [s.id, s.projectDir]));
  const planned = new Set<string>();
  const opens: GengPreviewOpen[] = [];
  for (const leaf of input.activeWindow.leaves) {
    const project = projectOf.get(leaf.sessionId);
    if (project === undefined || !gengKeys.has(project) || planned.has(project)) continue;
    if (input.hasProjectLeaf(project)) continue;
    if (input.dismissed.has(dismissKey(leaf.sessionId, project))) continue;
    planned.add(project);
    opens.push({ leafId: leaf.leafId, project });
  }
  return opens;
}

export type DismissStorage = Pick<Storage, "getItem" | "setItem">;

export interface DismissedStore {
  has(key: string): boolean;
  add(key: string): void;
  snapshot(): ReadonlySet<string>;
}

function browserSessionStorage(): DismissStorage | null {
  try {
    return (globalThis as { sessionStorage?: DismissStorage | null }).sessionStorage ?? null;
  } catch {
    return null;
  }
}

function readDismissed(storage: DismissStorage | null): string[] {
  try {
    const parsed: unknown = JSON.parse(storage?.getItem(GENG_DISMISSED_STORAGE_KEY) ?? "[]");
    if (!Array.isArray(parsed)) return [];
    const keys = parsed.filter((k): k is string => typeof k === "string");
    return [...new Set(keys)].slice(-GENG_DISMISSED_LIMIT);
  } catch {
    return [];
  }
}

function writeDismissed(storage: DismissStorage | null, keys: readonly string[]): void {
  try {
    storage?.setItem(GENG_DISMISSED_STORAGE_KEY, JSON.stringify(keys));
  } catch {
    return;
  }
}

export function createDismissedStore(storage: DismissStorage | null = browserSessionStorage()): DismissedStore {
  let keys = readDismissed(storage);
  return {
    has: (key) => keys.includes(key),
    add(key) {
      if (keys.includes(key)) return;
      keys = [...keys, key].slice(-GENG_DISMISSED_LIMIT);
      writeDismissed(storage, keys);
    },
    snapshot: () => new Set(keys),
  };
}
