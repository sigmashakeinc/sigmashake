import type { ViewAnchor } from "./Terminal";
import { readSessionItem, removeSessionItem, writeSessionItem } from "./sessionStore";

export const SCROLL_ANCHOR_KEY = "ssg-terminal-scroll-anchors";
export const SCROLL_ANCHOR_MAX_AGE_MS = 60_000;

type AnchorMap = Record<string, ViewAnchor>;

interface AnchorRecord {
  savedAt: number;
  anchors: AnchorMap;
}

function isCount(v: unknown): v is number {
  return typeof v === "number" && Number.isInteger(v) && v >= 0;
}

function isAnchor(v: unknown): v is ViewAnchor {
  if (typeof v !== "object" || v === null) return false;
  return isCount(Reflect.get(v, "linesAfter")) && isCount(Reflect.get(v, "rowOffset"));
}

function parseRecord(raw: string | null): AnchorRecord | null {
  if (raw === null) return null;
  const v: unknown = JSON.parse(raw);
  if (typeof v !== "object" || v === null) return null;
  const savedAt: unknown = Reflect.get(v, "savedAt");
  const anchors: unknown = Reflect.get(v, "anchors");
  if (typeof savedAt !== "number" || typeof anchors !== "object" || anchors === null) return null;
  const clean: AnchorMap = Object.create(null);
  for (const [id, a] of Object.entries(anchors)) {
    if (isAnchor(a)) clean[id] = { linesAfter: a.linesAfter, rowOffset: a.rowOffset };
  }
  return { savedAt, anchors: clean };
}

function writeRecord(record: AnchorRecord): void {
  if (Object.keys(record.anchors).length === 0) {
    removeSessionItem(SCROLL_ANCHOR_KEY);
    return;
  }
  writeSessionItem(SCROLL_ANCHOR_KEY, JSON.stringify(record));
}

export function saveScrollAnchors(anchors: AnchorMap, now: number): void {
  try {
    writeRecord({ savedAt: now, anchors });
  } catch {
    return;
  }
}

export function takeScrollAnchor(sessionId: string, now: number): ViewAnchor | null {
  try {
    const record = parseRecord(readSessionItem(SCROLL_ANCHOR_KEY));
    const age = record === null ? Infinity : now - record.savedAt;
    if (record === null || age < 0 || age > SCROLL_ANCHOR_MAX_AGE_MS) return null;
    const anchor = record.anchors[sessionId] ?? null;
    if (anchor === null) return null;
    delete record.anchors[sessionId];
    writeRecord(record);
    return anchor;
  } catch {
    return null;
  }
}

export interface AnchorLeaf {
  id: string;
  sessionId: string;
  readOnly?: boolean;
}

type AnchorHandle = { getViewAnchor?(): ViewAnchor | null };

export function collectScrollAnchors(
  leaves: ReadonlyArray<AnchorLeaf>,
  handleOf: (leafId: string) => AnchorHandle | null,
): AnchorMap {
  const out: AnchorMap = Object.create(null);
  for (const leaf of leaves) {
    if (leaf.readOnly === true) continue;
    const anchor = handleOf(leaf.id)?.getViewAnchor?.() ?? null;
    if (anchor !== null) out[leaf.sessionId] = anchor;
  }
  return out;
}

export function saveAnchorsOnPageHide(
  event: { persisted: boolean },
  leaves: ReadonlyArray<AnchorLeaf>,
  handleOf: (leafId: string) => AnchorHandle | null,
  now: number,
): void {
  if (event.persisted) return;
  saveScrollAnchors(collectScrollAnchors(leaves, handleOf), now);
}
