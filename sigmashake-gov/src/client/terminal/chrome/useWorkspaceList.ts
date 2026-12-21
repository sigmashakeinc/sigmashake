import { useCallback, useEffect, useRef, useState } from "react";
import { mergeWorkspaceList, type WorkspaceSummary } from "./workspaceRailModel";

export interface WorkspaceListState<W extends WorkspaceSummary> {
  workspaces: readonly W[];
  loaded: boolean;
  refresh: () => Promise<void>;
}

export function useWorkspaceList<W extends WorkspaceSummary>(
  fetchList: () => Promise<readonly W[]>,
  activeId: string | null,
): WorkspaceListState<W> {
  const [workspaces, setWorkspaces] = useState<readonly W[]>([]);
  const [loaded, setLoaded] = useState(false);
  const newest = useRef(0);
  const alive = useRef(true);

  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);

  const refresh = useCallback(async () => {
    const mine = ++newest.current;
    const next = await fetchList();
    if (!alive.current || mine !== newest.current) return;
    setWorkspaces((previous) => mergeWorkspaceList(previous, next));
    setLoaded(true);
  }, [fetchList]);

  useEffect(() => {
    void refresh();
  }, [refresh, activeId]);

  return { workspaces, loaded, refresh };
}
