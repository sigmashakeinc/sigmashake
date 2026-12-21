import { useEffect, useRef } from "react";
import { checkTiming } from "./useActiveWorkspaceCheck";
import { after } from "../../lib/timers";

const knownRevs = new Map<string, number>();

export const LAYOUT_CONFLICT_STATUS = 409;

export function noteWorkspaceRev(id: string, rev: unknown): void {
  if (typeof rev === "number" && Number.isSafeInteger(rev) && rev >= 0) knownRevs.set(id, rev);
}

export function knownWorkspaceRev(id: string): number | undefined {
  return knownRevs.get(id);
}

export function resetWorkspaceRevsForTest(): void {
  knownRevs.clear();
  userClosed.clear();
}

const userClosed = new Map<string, Set<string>>();

export function noteUserClosedSessions(workspaceId: string | null, ids: readonly string[]): void {
  if (workspaceId === null || ids.length === 0) return;
  const held = userClosed.get(workspaceId) ?? new Set<string>();
  for (const sid of ids) held.add(sid);
  userClosed.set(workspaceId, held);
}

export function userClosedSessionsOf(workspaceId: string): ReadonlySet<string> {
  return userClosed.get(workspaceId) ?? new Set<string>();
}

export function clearUserClosedSessions(workspaceId: string, ids: readonly string[]): void {
  const held = userClosed.get(workspaceId);
  if (held === undefined) return;
  for (const sid of ids) held.delete(sid);
  if (held.size === 0) userClosed.delete(workspaceId);
}

export interface LayoutDetail {
  layout: unknown;
  rev?: number;
}

type ConflictListener = (id: string, detail: LayoutDetail) => void;

const conflictListeners = new Set<ConflictListener>();

export function onLayoutConflict(listener: ConflictListener): () => void {
  conflictListeners.add(listener);
  return () => {
    conflictListeners.delete(listener);
  };
}

export function notifyLayoutConflict(id: string, detail: LayoutDetail): void {
  for (const listener of [...conflictListeners]) {
    try {
      listener(id, detail);
    } catch {
    }
  }
}

export async function noteRevFromSaveAnswer(id: string, resp: { json: () => Promise<unknown> }): Promise<void> {
  try {
    const body = await resp.json();
    if (typeof body === "object" && body !== null) noteWorkspaceRev(id, (body as { rev?: unknown }).rev);
  } catch {
  }
}

export interface LayoutAdoptDeps<M, S extends { id: string } = { id: string }> {
  fetchSessions: () => Promise<{ kind: string; data: readonly S[] | null }>;
  hydrate: (layout: unknown, liveIds: Set<string>) => M | null;
  adopt: (id: string, state: M, detail: LayoutDetail, live: readonly S[]) => void;
}

export async function adoptRemoteLayout<M, S extends { id: string } = { id: string }>(
  deps: LayoutAdoptDeps<M, S>,
  id: string,
  detail: LayoutDetail,
): Promise<boolean> {
  const sessions = await deps.fetchSessions();
  const live = sessions.kind === "success" && sessions.data !== null ? sessions.data : null;
  if (live === null) return false;
  noteWorkspaceRev(id, detail.rev);
  if (detail.layout === null || detail.layout === undefined) return false;
  const state = deps.hydrate(detail.layout, new Set(live.map((s) => s.id)));
  if (state === null) return false;
  deps.adopt(id, state, detail, live);
  return true;
}

export interface LayoutRevSyncDeps {
  activeWorkspaceIdRef: { readonly current: string | null };
  saveTimerRef: { readonly current: unknown };
  savePendingRef: { readonly current: boolean };
  fetchDetail: (id: string) => Promise<LayoutDetail | null>;
  adopt: (id: string, detail: LayoutDetail) => Promise<boolean>;
}

function savePending(deps: Pick<LayoutRevSyncDeps, "saveTimerRef" | "savePendingRef">): boolean {
  return deps.savePendingRef.current || deps.saveTimerRef.current !== null;
}

export async function refreshLayoutIfNewer(deps: LayoutRevSyncDeps): Promise<boolean> {
  const id = deps.activeWorkspaceIdRef.current;
  if (id === null || savePending(deps)) return false;
  const detail = await deps.fetchDetail(id);
  if (detail === null || deps.activeWorkspaceIdRef.current !== id || savePending(deps)) return false;
  const known = knownWorkspaceRev(id);
  if (typeof detail.rev !== "number") return false;
  if (known !== undefined && detail.rev <= known) return false;
  return deps.adopt(id, detail);
}

export function useLayoutRevSync(deps: LayoutRevSyncDeps): void {
  const { activeWorkspaceIdRef, saveTimerRef, savePendingRef, fetchDetail, adopt } = deps;
  const runningRef = useRef(false);

  useEffect(() => {
    let cancelTimer: (() => void) | null = null;
    const run = () => {
      cancelTimer = null;
      if (runningRef.current) return;
      runningRef.current = true;
      refreshLayoutIfNewer({ activeWorkspaceIdRef, saveTimerRef, savePendingRef, fetchDetail, adopt })
        .catch(() => {})
        .finally(() => {
          runningRef.current = false;
        });
    };
    const schedule = () => {
      if (document.visibilityState === "hidden") return;
      cancelTimer?.();
      cancelTimer = after(checkTiming.debounceMs, run);
    };
    window.addEventListener("focus", schedule);
    document.addEventListener("visibilitychange", schedule);
    const stopConflict = onLayoutConflict((id, detail) => {
      if (activeWorkspaceIdRef.current === id) void adopt(id, detail).catch(() => {});
    });
    return () => {
      window.removeEventListener("focus", schedule);
      document.removeEventListener("visibilitychange", schedule);
      stopConflict();
      cancelTimer?.();
    };
  }, [activeWorkspaceIdRef, saveTimerRef, savePendingRef, fetchDetail, adopt]);
}
