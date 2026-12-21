import { useCallback, useEffect, useRef } from "react";
import { createSaveGate, openSaveGate, type SaveGate, type SaveGateDeps } from "./saveGate";
import { useActiveWorkspaceCheck } from "./useActiveWorkspaceCheck";
import { onWorkspaceChange } from "./workspaceBroadcast";
import { onWorkspaceGone, workspaceGoneNotice } from "./workspaceGone";
import { remainingNewestFirst, type OwnDeleteNotices } from "./workspaceManage";

export interface WorkspaceListEntry {
  id: string;
  updated?: string;
}

export function newestOther(list: readonly WorkspaceListEntry[], excludeId: string): WorkspaceListEntry | undefined {
  return remainingNewestFirst(list, excludeId)[0];
}

const DELETED_NOTICE = "This workspace was deleted in another window.";
export const NO_NEXT_NOTICE =
  "This workspace was deleted and no other workspace could be opened. Create a workspace from the workspace list, or try again.";

export interface WorkspaceSyncDeps {
  activeWorkspaceIdRef: { readonly current: string | null };
  deletedWorkspaceIdRef: { current: string | null };
  saveTimerRef: { current: (() => void) | null };
  savePendingRef: { current: boolean };
  fetchList: () => Promise<readonly WorkspaceListEntry[]>;
  reclaimActive?: (id: string) => Promise<boolean>;
  refreshWorkspaces: () => Promise<void>;
  switchFromChrome: (wsId: string, options?: { fresh?: boolean }) => Promise<boolean>;
  switchesInFlightRef: { readonly current: number };
  switchFailedRef: { current: (() => void) | null };
  saveGateRef: { current: SaveGate };
  showNotice: (message: string) => void;
  workspaceNameOf?: (id: string) => string | undefined;
  ownDeleteNotices?: Pick<OwnDeleteNotices, "has" | "remove">;
}

export function cancelPendingSave(
  timerRef: WorkspaceSyncDeps["saveTimerRef"],
  pendingRef: WorkspaceSyncDeps["savePendingRef"],
): void {
  if (timerRef.current !== null) {
    timerRef.current();
    timerRef.current = null;
  }
  pendingRef.current = false;
}

function useSaveGateRef(gateRef: WorkspaceSyncDeps["saveGateRef"], deps: SaveGateDeps): void {
  const { activeWorkspaceIdRef, fetchList, onGone } = deps;
  useEffect(() => {
    gateRef.current = createSaveGate({ activeWorkspaceIdRef, fetchList, onGone });
    return () => {
      gateRef.current = openSaveGate;
    };
  }, [gateRef, activeWorkspaceIdRef, fetchList, onGone]);
}

interface LeaveAfterFailDeps {
  activeWorkspaceIdRef: WorkspaceSyncDeps["activeWorkspaceIdRef"];
  deletedWorkspaceIdRef: WorkspaceSyncDeps["deletedWorkspaceIdRef"];
  leaveStartedRef: { readonly current: string | null };
  leave: (deletedId: string) => Promise<void>;
}

function makeLeaveAfterFail(deps: LeaveAfterFailDeps): () => void {
  return () => {
    const id = deps.deletedWorkspaceIdRef.current;
    if (id === null || deps.activeWorkspaceIdRef.current !== id) return;
    if (deps.leaveStartedRef.current !== id) void deps.leave(id);
  };
}

function useLeaveAfterFailedSwitch(failedRef: WorkspaceSyncDeps["switchFailedRef"], deps: LeaveAfterFailDeps): void {
  const { activeWorkspaceIdRef, deletedWorkspaceIdRef, leaveStartedRef, leave } = deps;
  useEffect(() => {
    failedRef.current = makeLeaveAfterFail({ activeWorkspaceIdRef, deletedWorkspaceIdRef, leaveStartedRef, leave });
    return () => {
      failedRef.current = null;
    };
  }, [failedRef, activeWorkspaceIdRef, deletedWorkspaceIdRef, leaveStartedRef, leave]);
}

interface GoneDeps {
  activeWorkspaceIdRef: WorkspaceSyncDeps["activeWorkspaceIdRef"];
  leaveStartedRef: { readonly current: string | null };
  leaveFailedRef: { readonly current: string | null };
  refreshWorkspaces: () => Promise<void>;
  leave: (deletedId: string, notice?: string, userRefused?: boolean) => Promise<void>;
  workspaceNameOf: WorkspaceSyncDeps["workspaceNameOf"];
}

function useLeaveOnGone(deps: GoneDeps): void {
  const { activeWorkspaceIdRef, leaveStartedRef, leaveFailedRef, refreshWorkspaces, leave } = deps;
  const nameOfRef = useRef(deps.workspaceNameOf);
  nameOfRef.current = deps.workspaceNameOf;
  useEffect(
    () =>
      onWorkspaceGone((id) => {
        if (activeWorkspaceIdRef.current !== id) return;
        if (leaveStartedRef.current === id && leaveFailedRef.current !== id) return;
        const name = nameOfRef.current?.(id) ?? id;
        void refreshWorkspaces();
        void leave(id, workspaceGoneNotice(name), true);
      }),
    [activeWorkspaceIdRef, leaveStartedRef, leaveFailedRef, refreshWorkspaces, leave],
  );
}

const noNotice = (): void => {};

function useDeleteMarks(deletedRef: WorkspaceSyncDeps["deletedWorkspaceIdRef"]) {
  const hookMarkedRef = useRef<string | null>(null);
  const isOwnDelete = useCallback((id: string): boolean => deletedRef.current === id && hookMarkedRef.current !== id, [deletedRef]);
  const markDeleted = useCallback(
    (id: string): boolean => {
      const own = isOwnDelete(id);
      if (!own) hookMarkedRef.current = id;
      deletedRef.current = id;
      return own;
    },
    [deletedRef, isOwnDelete],
  );
  return { isOwnDelete, markDeleted };
}

function isOwnLeave(markedOwn: boolean, notices: Pick<OwnDeleteNotices, "has"> | undefined, id: string): boolean {
  return markedOwn || notices?.has(id) === true;
}

function noticeFor(own: boolean, showNotice: WorkspaceSyncDeps["showNotice"]): WorkspaceSyncDeps["showNotice"] {
  return own ? noNotice : showNotice;
}

type LeaveOutcome = "switch" | "quiet" | "no-next";

function leaveOutcome(next: WorkspaceListEntry | undefined, inFlight: number, activeId: string | null, deletedId: string, userRefused: boolean): LeaveOutcome {
  const stuck = activeId === deletedId && inFlight === 0;
  if (next && stuck) return "switch";
  return !next && userRefused && stuck ? "no-next" : "quiet";
}

interface LeaveMarks {
  markDeleted: (id: string) => boolean;
  leaveStartedRef: { current: string | null };
  leaveFailedRef: { current: string | null };
}

function useLeaveDeletedWorkspace(deps: WorkspaceSyncDeps, marks: LeaveMarks) {
  const { activeWorkspaceIdRef, saveTimerRef, savePendingRef, fetchList, switchFromChrome, switchesInFlightRef, showNotice, ownDeleteNotices } = deps;
  const { markDeleted, leaveStartedRef, leaveFailedRef } = marks;
  return useCallback(
    async (deletedId: string, notice: string = DELETED_NOTICE, userRefused = false): Promise<void> => {
      const notify = noticeFor(isOwnLeave(markDeleted(deletedId), ownDeleteNotices, deletedId), showNotice);
      cancelPendingSave(saveTimerRef, savePendingRef);
      notify(notice);
      leaveStartedRef.current = deletedId;
      leaveFailedRef.current = null;
      const next = newestOther(await fetchList(), deletedId);
      const outcome = leaveOutcome(next, switchesInFlightRef.current, activeWorkspaceIdRef.current, deletedId, userRefused);
      if (!next || outcome !== "switch") {
        leaveStartedRef.current = null;
        if (outcome === "no-next") showNotice(NO_NEXT_NOTICE);
        return;
      }
      if (await switchFromChrome(next.id, { fresh: true })) {
        leaveStartedRef.current = null;
        ownDeleteNotices?.remove(deletedId);
      } else {
        leaveFailedRef.current = deletedId;
        notify(notice);
      }
    },
    [markDeleted, leaveStartedRef, leaveFailedRef, ownDeleteNotices, activeWorkspaceIdRef, saveTimerRef, savePendingRef, fetchList, switchFromChrome, switchesInFlightRef, showNotice],
  );
}

export function useWorkspaceSync(deps: WorkspaceSyncDeps): void {
  const { activeWorkspaceIdRef, deletedWorkspaceIdRef, fetchList, refreshWorkspaces, reclaimActive } = deps;
  const { switchFailedRef, saveGateRef } = deps;
  const leaveStartedRef = useRef<string | null>(null);
  const leaveFailedRef = useRef<string | null>(null);
  const { isOwnDelete, markDeleted } = useDeleteMarks(deletedWorkspaceIdRef);
  const leaveDeletedWorkspace = useLeaveDeletedWorkspace(deps, { markDeleted, leaveStartedRef, leaveFailedRef });

  const reclaimingRef = useRef(false);
  const onActiveGone = useCallback(
    (id: string) => {
      if (leaveStartedRef.current === id || reclaimingRef.current) return;
      reclaimingRef.current = true;
      void (async () => {
        try {
          const kept = deletedWorkspaceIdRef.current !== id && (await reclaimActive?.(id)) === true;
          void refreshWorkspaces();
          if (!kept && activeWorkspaceIdRef.current === id) await leaveDeletedWorkspace(id);
        } finally {
          reclaimingRef.current = false;
        }
      })();
    },
    [refreshWorkspaces, leaveDeletedWorkspace, reclaimActive, deletedWorkspaceIdRef, activeWorkspaceIdRef],
  );
  useActiveWorkspaceCheck({ activeWorkspaceIdRef, fetchList, onGone: onActiveGone });

  useSaveGateRef(saveGateRef, { activeWorkspaceIdRef, fetchList, onGone: onActiveGone });
  useLeaveOnGone({ activeWorkspaceIdRef, leaveStartedRef, leaveFailedRef, refreshWorkspaces, leave: leaveDeletedWorkspace, workspaceNameOf: deps.workspaceNameOf });
  useLeaveAfterFailedSwitch(switchFailedRef, { activeWorkspaceIdRef, deletedWorkspaceIdRef, leaveStartedRef, leave: leaveDeletedWorkspace });

  useEffect(
    () =>
      onWorkspaceChange((change) => {
        void refreshWorkspaces();
        if (change.kind === "deleted" && change.id === activeWorkspaceIdRef.current && !isOwnDelete(change.id)) {
          void leaveDeletedWorkspace(change.id);
        }
      }),
    [refreshWorkspaces, leaveDeletedWorkspace, activeWorkspaceIdRef, isOwnDelete],
  );
}
