import { useEffect } from "react";
import { after } from "../../lib/timers";

export const CHECK_DEBOUNCE_MS = 400;

export const checkTiming = { debounceMs: CHECK_DEBOUNCE_MS };

export interface ActiveWorkspaceCheckDeps {
  activeWorkspaceIdRef: { readonly current: string | null };
  fetchList: () => Promise<readonly { id: string }[]>;
  onGone: (id: string) => void;
}

export async function checkActiveWorkspace(deps: ActiveWorkspaceCheckDeps): Promise<void> {
  const id = deps.activeWorkspaceIdRef.current;
  if (id === null) return;
  const list = await deps.fetchList();
  if (deps.activeWorkspaceIdRef.current !== id) return;
  if (list.length === 0 || list.some((ws) => ws.id === id)) return;
  deps.onGone(id);
}

export function useActiveWorkspaceCheck(deps: ActiveWorkspaceCheckDeps): void {
  const { activeWorkspaceIdRef, fetchList, onGone } = deps;

  useEffect(() => {
    let running = false;
    let cancelTimer: (() => void) | null = null;
    const run = () => {
      cancelTimer = null;
      if (running) return;
      running = true;
      checkActiveWorkspace({ activeWorkspaceIdRef, fetchList, onGone })
        .catch(() => {})
        .finally(() => {
          running = false;
        });
    };
    const schedule = () => {
      if (document.visibilityState === "hidden") return;
      cancelTimer?.();
      cancelTimer = after(checkTiming.debounceMs, run);
    };
    window.addEventListener("focus", schedule);
    document.addEventListener("visibilitychange", schedule);
    return () => {
      window.removeEventListener("focus", schedule);
      document.removeEventListener("visibilitychange", schedule);
      cancelTimer?.();
    };
  }, [activeWorkspaceIdRef, fetchList, onGone]);
}
