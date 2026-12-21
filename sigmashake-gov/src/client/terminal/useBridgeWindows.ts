import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  BRIDGE_MAP_READ_CONCURRENCY,
  BRIDGE_MAP_WORKSPACE_CAP,
  applyBridgePlan,
  bridgeRemovedIds,
  bridgeRowInScope,
  UNKNOWN_BRIDGE_SCOPE,
  forEachLimited,
  markBridgeManual,
  markBridgeUserClosed,
  mergeBridgeAuto,
  nextBridgePrevState,
  planBridgeWindows,
  pruneBridgeAuto,
  readBridgeAuto,
  resolveBridgeScope,
  type BridgeAutoMap,
  type BridgeAutoState,
  type BridgeScope,
  type BridgeScopeFn,
  type BridgeSessionRow,
  type BridgeState,
  type BridgeWindowPlan,
} from "./sessionChooser";
import {
  allLeaves,
  closePane,
  closeWindow,
  detachSessions,
  newWindowInBackground,
  type MuxState,
} from "./paneTree";

export type BridgeMuxAction =
  | { type: "new-window"; sessionId: string; background?: boolean; title?: string }
  | { type: "detach-sessions"; sessionIds: readonly string[] };

export type UserCloseAction =
  | { type: "close-window"; windowId: string }
  | { type: "close-pane"; leafId: string };

export type UserCloseInput = UserCloseAction | readonly UserCloseAction[];

function isUserCloseBatch(input: UserCloseInput): input is readonly UserCloseAction[] {
  return Array.isArray(input);
}

export function applyUserClose(state: MuxState, action: UserCloseAction): MuxState {
  return action.type === "close-window"
    ? closeWindow(state, action.windowId)
    : closePane(state, action.leafId);
}

export function userClosedSessionIds(state: MuxState | null, input: UserCloseInput): string[] {
  if (state === null) return [];
  const actions: readonly UserCloseAction[] = isUserCloseBatch(input) ? input : [input];
  const after = hostedSessionIds(actions.reduce<MuxState>(applyUserClose, state));
  return [...hostedSessionIds(state)].filter((id) => !after.has(id));
}

export function closeActionsForSessions(
  state: MuxState,
  sessionIds: ReadonlySet<string>,
): UserCloseAction[] {
  return state.windows.flatMap((win): UserCloseAction[] => {
    const leaves = allLeaves(win.root);
    const hit = leaves.filter((leaf) => sessionIds.has(leaf.sessionId));
    if (hit.length === 0) return [];
    if (hit.length === leaves.length) return [{ type: "close-window", windowId: win.id }];
    return hit.map((leaf): UserCloseAction => ({ type: "close-pane", leafId: leaf.id }));
  });
}

export function bridgeMapAfterUserClose(
  auto: BridgeAutoMap,
  state: MuxState | null,
  input: UserCloseInput,
): Map<string, BridgeAutoState> {
  return markBridgeUserClosed(auto, userClosedSessionIds(state, input));
}

export function bridgeMapForSave(
  stored: BridgeAutoMap,
  tabMap: BridgeAutoMap,
  sessionsLoaded: boolean,
  rows: readonly { readonly id: string }[],
  hostedIds: ReadonlySet<string>,
): Map<string, BridgeAutoState> {
  const merged = mergeBridgeAuto(stored, tabMap);
  return sessionsLoaded ? pruneBridgeAuto(merged, rows, hostedIds) : merged;
}

export function hostedSessionIds(state: MuxState | null): Set<string> {
  return new Set(
    state === null ? [] : state.windows.flatMap((w) => allLeaves(w.root).map((l) => l.sessionId)),
  );
}

export function prevStateForEpoch(
  prev: ReadonlyMap<string, BridgeState>,
  passEpoch: string | null,
  rowsEpoch: string | null,
): ReadonlyMap<string, BridgeState> {
  return passEpoch === rowsEpoch ? prev : new Map<string, BridgeState>();
}

export interface BridgePass {
  readonly plan: BridgeWindowPlan;
  readonly removed: string[];
  readonly prevState: Map<string, BridgeState>;
  readonly auto: Map<string, BridgeAutoState>;
  readonly openTitles: ReadonlyMap<string, string>;
}

export function bridgeScopeFn(scoped: boolean, scope: BridgeScope): BridgeScopeFn | undefined {
  return scoped ? (row) => bridgeRowInScope(row, scope) : undefined;
}

export function computeBridgePass(
  ms: MuxState,
  rows: readonly BridgeSessionRow[],
  auto: BridgeAutoMap,
  prevState: ReadonlyMap<string, BridgeState>,
  listLoaded: boolean,
  inScope?: BridgeScopeFn,
): BridgePass {
  const plan = planBridgeWindows(rows, hostedSessionIds(ms), auto, prevState, listLoaded, inScope);
  const openTitles = new Map<string, string>();
  for (const row of rows) {
    if (row.title !== undefined && plan.open.includes(row.id)) openTitles.set(row.id, row.title);
  }
  const opened = plan.open.reduce(
    (state, id) => newWindowInBackground(state, id, openTitles.get(id)),
    ms,
  );
  const detached =
    plan.close.length > 0 ? detachSessions(opened, new Set(plan.close)) : opened;
  const removed = bridgeRemovedIds(plan.close, hostedSessionIds(opened), hostedSessionIds(detached));
  const applied = applyBridgePlan(auto, plan, removed);
  return {
    plan,
    removed,
    prevState: nextBridgePrevState(rows, prevState, plan, removed),
    auto: listLoaded ? pruneBridgeAuto(applied, rows, hostedSessionIds(detached)) : applied,
    openTitles,
  };
}

export function dispatchBridgePass(dispatch: (action: BridgeMuxAction) => void, pass: BridgePass): void {
  for (const id of pass.plan.open) {
    const title = pass.openTitles.get(id);
    dispatch({ type: "new-window", sessionId: id, background: true, ...(title !== undefined ? { title } : {}) });
  }
  if (pass.removed.length > 0) {
    dispatch({ type: "detach-sessions", sessionIds: pass.plan.close });
  }
}

interface WorkspaceListHolder {
  readonly workspaces: readonly { readonly id: string }[];
}

interface LayoutHolder {
  readonly layout: unknown;
}

export interface UseBridgeWindowsOptions {
  readonly sessions: readonly BridgeSessionRow[];
  readonly booting: boolean;
  readonly muxState: MuxState | null;
  readonly muxStateRef: { readonly current: MuxState | null };
  readonly dispatch: (action: BridgeMuxAction) => void;
  readonly fetchLayout: (id: string) => Promise<LayoutHolder | null>;
  readonly sessionsEpochRef: { readonly current: string | null };
  readonly onUserClose?: (sessionIds: readonly string[]) => void;
  readonly activeWorkspaceId?: string | null;
  readonly activeWorkspaceScope?: BridgeScope;
}

export interface BridgeWindows {
  readonly adoptBridgeDetail: (detail: LayoutHolder | null) => void;
  readonly adoptListedBridgeMaps: (list: Promise<WorkspaceListHolder>) => void;
  readonly noteManualBridgeAttach: (id: string, rows: readonly BridgeSessionRow[]) => void;
  readonly noteUserClose: (action: UserCloseInput) => void;
  readonly forgetUserClose: (sessionIds: readonly string[]) => void;
  readonly openManualBridgeWindow: (id: string, rows: readonly BridgeSessionRow[]) => void;
  readonly resolveBridgeMapForSave: (wsId: string) => Promise<BridgeAutoMap>;
  readonly markSessionsLoaded: () => void;
  readonly bridgeMapForUnload: () => Map<string, BridgeAutoState>;
}

export function useBridgeWindows(options: UseBridgeWindowsOptions): BridgeWindows {
  const { sessions, booting, muxState, muxStateRef, dispatch, fetchLayout, sessionsEpochRef, onUserClose } = options;
  const { activeWorkspaceId, activeWorkspaceScope = UNKNOWN_BRIDGE_SCOPE } = options;
  const scoped = activeWorkspaceId !== undefined;
  const scopedId = activeWorkspaceId ?? null;
  const { dir: scopeDir, known: scopeKnown } = resolveBridgeScope(activeWorkspaceScope, scopedId);
  const autoRef = useRef<Map<string, BridgeAutoState>>(new Map());
  const storedRef = useRef<Map<string, BridgeAutoState>>(new Map());
  const sessionsLoadedRef = useRef(false);
  const sessionsRef = useRef<readonly BridgeSessionRow[]>([]);
  const prevStateRef = useRef<ReadonlyMap<string, BridgeState>>(new Map());
  const passEpochRef = useRef<string | null>(null);
  const [mapsReady, setMapsReady] = useState(false);

  const adoptBridgeLayout = useCallback((layout: unknown) => {
    const stored = readBridgeAuto(layout);
    if (stored.size === 0) return;
    autoRef.current = mergeBridgeAuto(autoRef.current, stored);
    storedRef.current = mergeBridgeAuto(storedRef.current, stored);
  }, []);

  const adoptBridgeDetail = useCallback(
    (detail: LayoutHolder | null) => {
      if (detail !== null) adoptBridgeLayout(detail.layout);
    },
    [adoptBridgeLayout],
  );

  const adoptAllWorkspaceBridgeMaps = useCallback(
    async (workspaces: readonly { readonly id: string }[]): Promise<void> => {
      try {
        const read = workspaces.slice(0, BRIDGE_MAP_WORKSPACE_CAP);
        const skipped = workspaces.length - read.length;
        if (skipped > 0) {
          console.debug(
            `[SigmaShake Terminal] bridge marks: skipped ${skipped} workspace layout(s) past the cap`,
          );
        }
        await forEachLimited(read, BRIDGE_MAP_READ_CONCURRENCY, async (workspace) => {
          adoptBridgeDetail(await fetchLayout(workspace.id));
        });
      } finally {
        setMapsReady(true);
      }
    },
    [adoptBridgeDetail, fetchLayout],
  );

  const adoptListedBridgeMaps = useCallback(
    (list: Promise<WorkspaceListHolder>) => {
      void list.then((listed) => adoptAllWorkspaceBridgeMaps(listed.workspaces));
    },
    [adoptAllWorkspaceBridgeMaps],
  );

  const noteManualBridgeAttach = useCallback((id: string, rows: readonly BridgeSessionRow[]) => {
    autoRef.current = markBridgeManual(
      autoRef.current,
      id,
      rows.find((row) => row.id === id),
    );
  }, []);

  const noteUserClose = useCallback(
    (input: UserCloseInput) => {
      const ids = userClosedSessionIds(muxStateRef.current, input);
      autoRef.current = markBridgeUserClosed(autoRef.current, ids);
      if (ids.length > 0) onUserClose?.(ids);
    },
    [muxStateRef, onUserClose],
  );

  const forgetUserClose = useCallback((ids: readonly string[]) => {
    const auto = new Map(autoRef.current);
    const stored = new Map(storedRef.current);
    for (const id of ids) {
      auto.delete(id);
      stored.delete(id);
    }
    autoRef.current = auto;
    storedRef.current = stored;
  }, []);

  const openManualBridgeWindow = useCallback(
    (id: string, rows: readonly BridgeSessionRow[]) => {
      noteManualBridgeAttach(id, rows);
      dispatch({ type: "new-window", sessionId: id });
    },
    [noteManualBridgeAttach, dispatch],
  );

  const resolveBridgeMapForSave = useCallback(
    async (wsId: string): Promise<BridgeAutoMap> => {
      const detail = await fetchLayout(wsId);
      if (detail === null) return autoRef.current;
      const stored = readBridgeAuto(detail.layout);
      storedRef.current = stored;
      const next = bridgeMapForSave(
        stored,
        autoRef.current,
        sessionsLoadedRef.current,
        sessionsRef.current,
        hostedSessionIds(muxStateRef.current),
      );
      autoRef.current = next;
      return next;
    },
    [fetchLayout, muxStateRef],
  );

  const markSessionsLoaded = useCallback(() => {
    sessionsLoadedRef.current = true;
  }, []);

  const bridgeMapForUnload = useCallback(
    () => mergeBridgeAuto(storedRef.current, autoRef.current),
    [],
  );

  const hostedKey = useMemo(() => [...hostedSessionIds(muxState)].sort().join("\n"), [muxState]);
  useEffect(() => {
    sessionsRef.current = sessions;
  }, [sessions]);
  useEffect(() => {
    if (booting || !mapsReady) return;
    const ms = muxStateRef.current;
    if (!ms) return;
    prevStateRef.current = prevStateForEpoch(
      prevStateRef.current,
      passEpochRef.current,
      sessionsEpochRef.current,
    );
    passEpochRef.current = sessionsEpochRef.current;
    const pass = computeBridgePass(
      ms,
      sessions,
      autoRef.current,
      prevStateRef.current,
      sessionsLoadedRef.current,
      bridgeScopeFn(scoped, { id: scopedId, dir: scopeDir, known: scopeKnown }),
    );
    prevStateRef.current = pass.prevState;
    autoRef.current = pass.auto;
    dispatchBridgePass(dispatch, pass);
  }, [sessions, booting, mapsReady, hostedKey, muxStateRef, dispatch, sessionsEpochRef, scoped, scopedId, scopeDir, scopeKnown]);

  return {
    adoptBridgeDetail,
    adoptListedBridgeMaps,
    noteManualBridgeAttach,
    noteUserClose,
    forgetUserClose,
    openManualBridgeWindow,
    resolveBridgeMapForSave,
    markSessionsLoaded,
    bridgeMapForUnload,
  };
}
