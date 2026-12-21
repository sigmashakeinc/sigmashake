import { isPeerSessionId, isPreviewLeaf, type PaneLeaf } from "./paneTree";

export interface PreviewOfRow {
  readonly id: string;
  readonly previewOf?: string | undefined;
}

export function isPreviewOfRow(row: { readonly previewOf?: string | undefined }): boolean {
  return typeof row.previewOf === "string" && row.previewOf !== "";
}

export function withoutPreviewOf<T extends { readonly previewOf?: string | undefined }>(rows: readonly T[]): T[] {
  return rows.filter((row) => !isPreviewOfRow(row));
}

let previewOfIds: ReadonlySet<string> = new Set();
let rowsVersion = 0;
const listeners = new Set<() => void>();

function notify(): void {
  for (const listener of listeners) listener();
}

function sameIds(a: ReadonlySet<string>, b: ReadonlySet<string>): boolean {
  return a.size === b.size && [...a].every((id) => b.has(id));
}

export function notePreviewOfRows(rows: readonly PreviewOfRow[]): void {
  const next = new Set(rows.filter(isPreviewOfRow).map((row) => row.id));
  if (sameIds(previewOfIds, next)) return;
  previewOfIds = next;
  touchPreviewRows();
}

export function touchPreviewRows(): void {
  rowsVersion += 1;
  notify();
}

export function registerPreviewOfSession(id: string): void {
  if (id === "" || previewOfIds.has(id)) return;
  previewOfIds = new Set([...previewOfIds, id]);
}

export function isPreviewOfSessionId(id: string): boolean {
  return previewOfIds.has(id);
}

export function previewRowsVersion(): number {
  return rowsVersion;
}

export function subscribePreviewRows(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

export function resetPreviewOfSessions(): void {
  previewOfIds = new Set();
  rowsVersion = 0;
}

export function isUnownedSessionLeaf(leaf: PaneLeaf): boolean {
  return isPreviewLeaf(leaf) || isPeerSessionId(leaf.sessionId) || isPreviewOfSessionId(leaf.sessionId);
}
