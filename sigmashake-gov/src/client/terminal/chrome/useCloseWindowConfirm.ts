import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { allLeaves, findLeaf, type MuxState } from "../paneTree";
import { forgetWindowSessionEnv } from "../windowSessionEnv";
import { realWorktreesApi, type WorktreesApi, type WorktreesView } from "../hostStatus/worktrees";
import {
  closesWithoutDialog,
  planWindowClose,
  resolveConfirmedClose,
  routePaneClose,
  LAST_WINDOW_ERROR,
  makeBatchCloser,
  makeSessionEnder,
  planBatchClose,
  planPaneEnd,
  planSessionEnds,
  runBatchClose,
  shownSessions,
  type BatchCloseResult,
  type EndSessionAnswer,
  type PaneCloseRoute,
  type WorktreeSection,
} from "./CloseWindowConfirm";
import {
  closesOnArrival,
  confirmPath,
  doomedRows,
  drawnRowsOf,
  drawnViewOf,
  linkedFor,
  mergeSplits,
  removalNotice,
  removeLinked,
  unclosedSessions,
  withoutKeptSessions,
  type DrawnRows,
  type LinkedWorktree,
  type LoadedView,
  type SessionSplit,
} from "./closeWorktrees";
import { clearUserClosedSessions } from "./useLayoutRev";

export type WindowClosedHandler = (keptSessions: readonly string[]) => void;

export type CloseMuxAction =
  | { type: "close-window"; windowId: string }
  | { type: "close-pane"; leafId: string };

export type EndSessionResult = EndSessionAnswer;

export interface ReopenMuxAction {
  type: "new-window";
  sessionId: string;
  background: true;
  title: string;
}

export interface UseCloseWindowConfirmOptions {
  mux: MuxState | null;
  muxRef: { readonly current: MuxState | null };
  dispatch: (action: CloseMuxAction | ReopenMuxAction) => void;
  restoreFocus: () => void;
  showLastPaneNotice: () => void;
  restoreListFocus?: () => void;
  onBatchResult?: (result: BatchCloseResult) => void;
  endSession?: (sessionId: string, workspaceId: string | null) => Promise<EndSessionResult>;
  getWorkspaceId?: () => string | null;
  onNotice?: (text: string) => void;
  worktreeSection?: boolean;
  worktrees?: Pick<WorktreesApi, "fetch" | "remove">;
  noteUserClose?: (action: CloseMuxAction | readonly CloseMuxAction[]) => void;
  forgetUserClose?: (sessionIds: readonly string[]) => void;
}

export interface CloseWindowConfirmApi {
  windowId: string | null;
  paneLeafId: string | null;
  batchWindowIds: string[] | null;
  open: boolean;
  requestCloseWindow: (windowId: string) => void;
  requestCloseWindows: (windowIds: readonly string[]) => void;
  requestClosePane: (leafId: string) => void;
  closeWindowNow: (windowId: string, onClosed?: WindowClosedHandler) => void;
  closePaneNow: (leafId: string) => void;
  worktrees: WorktreeSection | null;
  confirm: () => void;
  cancel: () => void;
}

interface PaneCloseIo {
  closePreviewNow: (leafId: string) => void;
  requestClosePaneConfirm: (leafId: string) => void;
  requestCloseWindow: (windowId: string) => void;
  restoreFocus: () => void;
  showLastPaneNotice: () => void;
}

function runPaneRoute(route: PaneCloseRoute, leafId: string, io: PaneCloseIo): void {
  switch (route.kind) {
    case "confirm-window":
      io.requestCloseWindow(route.windowId);
      break;
    case "close-pane":
      io.requestClosePaneConfirm(leafId);
      break;
    case "close-preview":
      io.closePreviewNow(leafId);
      break;
    case "last-pane":
      io.showLastPaneNotice();
      io.restoreFocus();
      break;
    case "none":
      break;
  }
}

function knownWindowIds(mux: MuxState | null | undefined, ids: readonly string[]): string[] {
  return ids.filter((id) => mux?.windows.some((w) => w.id === id));
}

function planBatchRequest(mux: MuxState | null | undefined, ids: readonly string[]): string[] | string | null {
  const known = knownWindowIds(mux, ids);
  if (known.length === 0) return null;
  return planBatchClose(mux, known).closable.length === 0 ? LAST_WINDOW_ERROR : known;
}

interface BatchRun {
  mux: MuxState | null;
  ids: string[];
  dispatch: UseCloseWindowConfirmOptions["dispatch"];
  endSession: UseCloseWindowConfirmOptions["endSession"];
  getWorkspaceId: UseCloseWindowConfirmOptions["getWorkspaceId"];
  noteUserClose: UseCloseWindowConfirmOptions["noteUserClose"];
  forgetUserClose?: UseCloseWindowConfirmOptions["forgetUserClose"];
  onBatchResult: UseCloseWindowConfirmOptions["onBatchResult"];
  onClosed?: WindowClosedHandler | undefined;
}

export function startBatchClose({
  mux,
  ids,
  dispatch,
  endSession,
  getWorkspaceId,
  noteUserClose,
  forgetUserClose,
  onBatchResult,
  onClosed,
}: BatchRun): void {
  const workspaceId = getWorkspaceId?.() ?? null;
  const closable = planBatchClose(mux, ids).closable;
  const plans = planSessionEnds(mux, closable);
  const shown = shownSessions(mux, closable);
  const keptByServer: string[] = [];
  const actions = closable.map((windowId): CloseMuxAction => ({ type: "close-window", windowId }));
  const endSessions = makeSessionEnder({
    sessions: plans,
    endSession: noteKeptAnswers(
      recoveringEnd({ endSession, getWorkspaceId, dispatch, forgetUserClose, names: windowSessionNames(mux, closable) }),
      workspaceId,
      keptByServer,
    ),
  });
  if (actions.length > 0) noteUserClose?.(actions);
  for (const action of actions) dispatch(action);
  void runBatchClose(mux, ids, endSessions)
    .then((result) => {
      onBatchResult?.(result);
      onClosed?.([...keptByServer, ...unclosedSessions(shown, result.closed)]);
    })
    .catch((error: unknown) => console.error("The batch close result failed. No worktree was removed.", error));
}

type EndSessionFn = NonNullable<UseCloseWindowConfirmOptions["endSession"]>;

function windowSessionNames(mux: MuxState | null, windowIds: readonly string[]): Map<string, string> {
  const names = new Map<string, string>();
  for (const win of (mux?.windows ?? []).filter((w) => windowIds.includes(w.id))) {
    for (const leaf of allLeaves(win.root)) if (!names.has(leaf.sessionId)) names.set(leaf.sessionId, win.name);
  }
  return names;
}

function paneSessionNames(mux: MuxState | null, leafId: string): Map<string, string> {
  const leaf = mux?.windows.map((win) => findLeaf(win.root, leafId)).find((found) => found != null);
  return leaf ? new Map([[leaf.sessionId, leaf.title]]) : new Map();
}

function endOnce(endSession: EndSessionFn, sessionId: string, workspaceId: string | null): Promise<EndSessionResult> {
  return Promise.resolve()
    .then(() => endSession(sessionId, workspaceId))
    .catch((error: unknown): EndSessionResult => ({
      ok: false,
      error: error instanceof Error ? error.message : "Close failed.",
    }));
}

export const stillRunningNotice = (name: string): string => `Could not end ${name}; it is still running.`;

interface Recovery {
  endSession: UseCloseWindowConfirmOptions["endSession"];
  getWorkspaceId: UseCloseWindowConfirmOptions["getWorkspaceId"];
  dispatch: UseCloseWindowConfirmOptions["dispatch"];
  forgetUserClose?: UseCloseWindowConfirmOptions["forgetUserClose"];
  names: ReadonlyMap<string, string>;
}

function recoveringEnd({ endSession, getWorkspaceId, dispatch, forgetUserClose, names }: Recovery): EndSessionFn | undefined {
  if (!endSession) return undefined;
  return async (sessionId, workspaceId) => {
    let answer = await endOnce(endSession, sessionId, workspaceId);
    if (!answer.ok) answer = await endOnce(endSession, sessionId, workspaceId);
    if (answer.ok) return answer;
    const name = names.get(sessionId) ?? "the session";
    if (workspaceId !== null) clearUserClosedSessions(workspaceId, [sessionId]);
    if ((getWorkspaceId?.() ?? null) === workspaceId) {
      dispatch({ type: "new-window", sessionId, background: true, title: name });
    } else {
      forgetUserClose?.([sessionId]);
    }
    return { ok: false, error: stillRunningNotice(name) };
  };
}

function noteKeptAnswers(
  endSession: UseCloseWindowConfirmOptions["endSession"],
  workspaceId: string | null,
  kept: string[],
): ((sessionId: string) => Promise<EndSessionResult>) | undefined {
  if (!endSession) return undefined;
  return async (sid) => {
    const answer = await endSession(sid, workspaceId);
    if (answer.ok && answer.kept) kept.push(sid);
    return answer;
  };
}

interface BatchClose {
  ids: string[] | null;
  request: (ids: readonly string[]) => void;
  confirm: () => void;
  cancel: () => void;
  dismiss: () => void;
  worktrees: WorktreeSection | null;
}

const batchTargetKey = (ids: readonly string[]): string => `batch:${ids.join(",")}`;

function batchSplit(mux: MuxState | null, ids: readonly string[]): SessionSplit {
  const plans = planSessionEnds(mux, planBatchClose(mux, ids).closable);
  return mergeSplits([...plans.values()].map((plan) => ({ ending: plan.end, kept: plan.keep })));
}

interface BatchWorktrees {
  section: WorktreeSection | null;
  closeBatch: (close: CloseStep) => void;
}

function useBatchWorktrees(opts: UseCloseWindowConfirmOptions, ids: string[] | null): BatchWorktrees {
  const { mux, muxRef, worktrees, worktreeSection, onNotice } = opts;
  const key = worktreeSection === true && ids !== null ? batchTargetKey(ids) : null;
  const splitOf = useCallback((m: MuxState | null) => batchSplit(m, ids ?? []), [ids]);
  const work = useWindowWorktrees({ windowId: key, splitOf, mux, muxRef, worktrees, onNotice });
  const { closeWindow } = work;
  const closeBatch = useCallback(
    (close: CloseStep) => (key === null ? close(undefined) : closeWindow(key, close)),
    [key, closeWindow],
  );
  return { section: work.section, closeBatch };
}

type BatchFields = Pick<BatchRun, "dispatch" | "endSession" | "getWorkspaceId" | "noteUserClose" | "forgetUserClose" | "onBatchResult">;

function batchRunOf(fields: BatchFields, mux: MuxState | null, ids: string[], onClosed?: WindowClosedHandler): BatchRun {
  return { ...fields, mux, ids, onClosed };
}

function useBatchClose(opts: UseCloseWindowConfirmOptions): BatchClose {
  const { mux, muxRef, restoreFocus, restoreListFocus, onNotice } = opts;
  const { dispatch, endSession, getWorkspaceId, noteUserClose, forgetUserClose, onBatchResult } = opts;
  const fields = useMemo<BatchFields>(
    () => ({ dispatch, endSession, getWorkspaceId, noteUserClose, forgetUserClose, onBatchResult }),
    [dispatch, endSession, getWorkspaceId, noteUserClose, forgetUserClose, onBatchResult],
  );
  const [batchIds, setBatchIds] = useState<string[] | null>(null);
  const batchOpen =
    batchIds !== null && planBatchClose(mux, batchIds).closable.some((id) => !closesWithoutDialog(mux, id));
  useEffect(() => {
    if (batchIds !== null && !batchOpen) setBatchIds(null);
  }, [batchIds, batchOpen]);

  const request = useCallback(
    (ids: readonly string[]) => {
      const current = muxRef.current ?? mux;
      const plan = planBatchRequest(current, ids);
      if (typeof plan === "string") {
        onNotice?.(plan);
        return;
      }
      if (plan === null) return;
      if (planBatchClose(current, plan).closable.every((id) => closesWithoutDialog(current, id))) {
        startBatchClose(batchRunOf(fields, current, plan));
        (restoreListFocus ?? restoreFocus)();
        return;
      }
      setBatchIds(plan);
    },
    [mux, muxRef, onNotice, restoreFocus, restoreListFocus, fields],
  );

  const { closeBatch, section } = useBatchWorktrees(opts, batchOpen ? batchIds : null);
  const confirmOpen = useCallback(() => {
    const ids = batchIds ?? [];
    closeBatch((afterClose) => {
      setBatchIds(null);
      startBatchClose(batchRunOf(fields, muxRef.current ?? mux, ids, afterClose));
      (restoreListFocus ?? restoreFocus)();
    });
  }, [closeBatch, batchIds, mux, muxRef, fields, restoreFocus, restoreListFocus]);

  const cancelOpen = useCallback(() => {
    setBatchIds(null);
    (restoreListFocus ?? restoreFocus)();
  }, [restoreFocus, restoreListFocus]);

  const dismissOpen = useCallback(() => {
    setBatchIds(null);
  }, []);

  return { ids: batchOpen ? batchIds : null, request, confirm: confirmOpen, cancel: cancelOpen, dismiss: dismissOpen, worktrees: section };
}

interface SingleClose {
  windowId: string | null;
  paneLeafId: string | null;
  requestCloseWindow: (windowId: string) => void;
  requestClosePane: (leafId: string) => void;
  closeWindowNow: (windowId: string, onClosed?: WindowClosedHandler) => void;
  closePaneNow: (leafId: string) => void;
  worktrees: WorktreeSection | null;
  confirm: () => void;
  cancel: () => void;
  dismiss: () => void;
}

interface CloseNow {
  closeWindowNow: (windowId: string, onClosed?: WindowClosedHandler) => void;
  closePaneNow: (leafId: string) => void;
}

type CloseDeps = Pick<
  UseCloseWindowConfirmOptions,
  "dispatch" | "endSession" | "getWorkspaceId" | "noteUserClose" | "forgetUserClose" | "onNotice" | "restoreFocus"
> & { current: MuxState | null };

function reportError(onNotice: UseCloseWindowConfirmOptions["onNotice"], error: unknown): void {
  onNotice?.(error instanceof Error ? error.message : "Close failed.");
}

function runWindowClose(deps: CloseDeps, id: string, onClosed?: WindowClosedHandler): void {
  const { current, dispatch, endSession, getWorkspaceId, noteUserClose, forgetUserClose, onNotice } = deps;
  if (resolveConfirmedClose(current, id) !== "close") return;
  const workspaceId = getWorkspaceId?.() ?? null;
  const keptByServer: string[] = [];
  const recovering = recoveringEnd({ endSession, getWorkspaceId, dispatch, forgetUserClose, names: windowSessionNames(current, [id]) });
  const closeOne = makeBatchCloser({
    closeWindow: (windowId) => {
      noteUserClose?.({ type: "close-window", windowId });
      dispatch({ type: "close-window", windowId });
      forgetWindowSessionEnv(windowId);
    },
    sessions: planSessionEnds(current, [id]),
    endSession: recovering
      ? async (sid) => {
          const answer = await recovering(sid, workspaceId);
          if (answer.ok && answer.kept) keptByServer.push(sid);
          return answer;
        }
      : undefined,
    workspaceChanged: () => (getWorkspaceId?.() ?? null) !== workspaceId,
  });
  void closeOne(id).then(
    (outcome) => {
      if (!outcome.ok) onNotice?.(outcome.error);
      else onClosed?.(keptByServer);
    },
    (error: unknown) => reportError(onNotice, error),
  );
}

function endPaneSession(deps: CloseDeps, leafId: string): Promise<EndSessionResult> {
  const plan = planPaneEnd(deps.current, leafId);
  const recovering = recoveringEnd({
    endSession: deps.endSession,
    getWorkspaceId: deps.getWorkspaceId,
    dispatch: deps.dispatch,
    forgetUserClose: deps.forgetUserClose,
    names: paneSessionNames(deps.current, leafId),
  });
  if (!plan?.end || !deps.endSession || !recovering) return Promise.resolve({ ok: true, kept: false });
  return recovering(plan.sessionId, deps.getWorkspaceId?.() ?? null);
}

function runPaneClose(deps: CloseDeps, leafId: string): void {
  const { dispatch, noteUserClose, onNotice, restoreFocus } = deps;
  const ending = endPaneSession(deps, leafId);
  noteUserClose?.({ type: "close-pane", leafId });
  dispatch({ type: "close-pane", leafId });
  restoreFocus();
  void ending.then(
    (answer) => {
      if (answer.ok) return;
      console.error(answer.error);
      onNotice?.(answer.error);
    },
    (error: unknown) => reportError(onNotice, error),
  );
}

function useCloseNow(opts: UseCloseWindowConfirmOptions): CloseNow {
  const { mux, muxRef, dispatch, endSession, getWorkspaceId, noteUserClose, forgetUserClose, onNotice } = opts;
  const { restoreFocus, showLastPaneNotice } = opts;
  const depsNow = useCallback(
    (): CloseDeps => ({
      current: muxRef.current ?? mux,
      dispatch,
      endSession,
      getWorkspaceId,
      noteUserClose,
      forgetUserClose,
      onNotice,
      restoreFocus,
    }),
    [mux, muxRef, dispatch, endSession, getWorkspaceId, noteUserClose, forgetUserClose, onNotice, restoreFocus],
  );
  const closeWindowNow = useCallback(
    (id: string, onClosed?: WindowClosedHandler) => runWindowClose(depsNow(), id, onClosed),
    [depsNow],
  );
  const closePaneNow = useCallback(
    (leafId: string) => {
      const deps = depsNow();
      const route = routePaneClose(deps.current, leafId);
      if (route.kind === "confirm-window") runWindowClose(deps, route.windowId);
      else if (route.kind === "last-pane") showLastPaneNotice();
      else if (route.kind === "close-pane" || route.kind === "close-preview") runPaneClose(deps, leafId);
    },
    [depsNow, showLastPaneNotice],
  );
  return { closeWindowNow, closePaneNow };
}

function useDialogTarget(exists: (id: string) => boolean): { open: string | null; set: (id: string | null) => void } {
  const [id, setId] = useState<string | null>(null);
  const isOpen = id !== null && exists(id);
  useEffect(() => {
    if (id !== null && !isOpen) setId(null);
  }, [id, isOpen]);
  return { open: isOpen ? id : null, set: setId };
}

interface WindowWorktrees {
  section: WorktreeSection | null;
  closeWindow: (windowId: string, close: (afterClose: WindowClosedHandler | undefined) => void) => void;
}

interface ViewRead {
  windowId: string;
  view: WorktreesView | null | undefined;
  done: Promise<WorktreesView | null>;
}

function sessionSplit(mux: MuxState | null, windowId: string): { ending: string[]; kept: string[] } {
  const plan = planSessionEnds(mux, [windowId]).get(windowId);
  return { ending: plan?.end ?? [], kept: plan?.keep ?? [] };
}

function readView(api: Pick<WorktreesApi, "fetch">): Promise<WorktreesView | null> {
  return new Promise<WorktreesView | null>((resolve) => resolve(api.fetch(undefined, true))).catch(() => null);
}

function removeTrees(
  rows: readonly LinkedWorktree[],
  apiRef: { readonly current: UseCloseWindowConfirmOptions["worktrees"] },
  onNotice: UseCloseWindowConfirmOptions["onNotice"],
  alive: { readonly current: boolean },
): void {
  const api = apiRef.current ?? realWorktreesApi;
  void removeLinked(rows, api.remove, () => alive.current).then((results) => {
    const text = removalNotice(results);
    if (text !== null) onNotice?.(text);
  });
}

type SplitOf = (mux: MuxState | null) => SessionSplit;

interface WorktreeDeps {
  windowId: string | null;
  splitOf: SplitOf;
  mux: MuxState | null;
  muxRef: { readonly current: MuxState | null };
  worktrees: UseCloseWindowConfirmOptions["worktrees"];
  onNotice: UseCloseWindowConfirmOptions["onNotice"];
}

type WorktreeCalls = UseCloseWindowConfirmOptions["worktrees"];

interface ViewLoad {
  loaded: LoadedView | null;
  checked: boolean;
  setChecked: (checked: boolean) => void;
  readRef: { readonly current: ViewRead | null };
}

function useViewLoad(windowId: string | null, apiRef: { readonly current: WorktreeCalls }): ViewLoad {
  const [loaded, setLoaded] = useState<LoadedView | null>(null);
  const [checked, setChecked] = useState(true);
  const readRef = useRef<ViewRead | null>(null);
  useEffect(() => {
    if (windowId === null) {
      readRef.current = null;
      setLoaded(null);
      return undefined;
    }
    const id = windowId;
    let active = true;
    setLoaded(null);
    setChecked(true);
    const read: ViewRead = { windowId: id, view: undefined, done: readView(apiRef.current ?? realWorktreesApi) };
    readRef.current = read;
    void read.done.then((view) => {
      read.view = view;
      if (active) setLoaded({ windowId: id, view });
    });
    return () => {
      active = false;
    };
  }, [windowId, apiRef]);
  return { loaded, checked, setChecked, readRef };
}

function useDrawnRows(
  windowId: string | null,
  drawnView: WorktreesView | null | undefined,
  linked: readonly LinkedWorktree[],
): { readonly current: DrawnRows | null } {
  const drawnRef = useRef<DrawnRows | null>(null);
  useLayoutEffect(() => {
    drawnRef.current = drawnRowsOf(windowId, drawnView, linked);
  }, [windowId, drawnView, linked]);
  return drawnRef;
}

interface ConfirmRefs {
  api: { readonly current: WorktreeCalls };
  read: { readonly current: ViewRead | null };
  alive: { readonly current: boolean };
  drawn: { readonly current: DrawnRows | null };
  muxNow: { readonly current: MuxState | null };
  muxRef: { readonly current: MuxState | null };
  splitOf: SplitOf;
}

type CloseStep = (afterClose: WindowClosedHandler | undefined) => void;

function removalAfterClose(
  refs: ConfirmRefs,
  drawn: DrawnRows,
  checked: boolean,
  onNotice: WorktreeDeps["onNotice"],
): WindowClosedHandler | undefined {
  const splits = [refs.muxRef.current, refs.muxNow.current].map((m) => refs.splitOf(m));
  const doomed = doomedRows(checked, drawn, splits);
  if (doomed.length === 0) return undefined;
  return (keptSessions) => removeTrees(withoutKeptSessions(drawn.view, doomed, keptSessions), refs.api, onNotice, refs.alive);
}

function closeBeforeScan(
  refs: ConfirmRefs,
  read: ViewRead,
  onNotice: WorktreeDeps["onNotice"],
  close: CloseStep,
): void {
  const split = refs.splitOf(refs.muxRef.current ?? refs.muxNow.current);
  close(undefined);
  void read.done
    .then((settled) => {
      if (!closesOnArrival(settled, split)) onNotice?.("Linked worktrees were kept.");
    })
    .catch((error: unknown) => console.error("The worktree check failed. No worktree was removed.", error));
}

function confirmWindowClose(
  refs: ConfirmRefs,
  checked: boolean,
  onNotice: WorktreeDeps["onNotice"],
  windowId: string,
  close: CloseStep,
): void {
  const read = refs.read.current;
  const path = confirmPath(read, refs.drawn.current, windowId);
  if (path.kind === "plain") close(undefined);
  else if (path.kind === "removal") close(removalAfterClose(refs, path.drawn, checked, onNotice));
  else if (read !== null) closeBeforeScan(refs, read, onNotice, close);
}

function buildSection(
  linked: readonly LinkedWorktree[],
  checked: boolean,
  onToggle: (checked: boolean) => void,
): WorktreeSection | null {
  return linked.length === 0 ? null : { rows: linked, checked, onToggle };
}

function useWindowWorktrees({ windowId, splitOf, mux, muxRef, worktrees, onNotice }: WorktreeDeps): WindowWorktrees {
  const apiRef = useRef(worktrees);
  const muxNow = useRef(mux);
  useEffect(() => {
    apiRef.current = worktrees;
    muxNow.current = mux;
  });
  const { loaded, checked, setChecked, readRef } = useViewLoad(windowId, apiRef);
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);

  const split = useMemo(() => (windowId === null ? null : splitOf(mux)), [mux, windowId, splitOf]);
  const linked = useMemo(() => linkedFor(loaded, windowId, split), [loaded, windowId, split]);
  const drawnRef = useDrawnRows(windowId, drawnViewOf(loaded, windowId), linked);

  const closeWindow = useCallback(
    (id: string, close: CloseStep): void => {
      const refs: ConfirmRefs = {
        api: apiRef,
        read: readRef,
        alive,
        drawn: drawnRef,
        muxNow,
        muxRef,
        splitOf,
      };
      confirmWindowClose(refs, checked, onNotice, id, close);
    },
    [checked, muxRef, onNotice, readRef, drawnRef, splitOf, alive],
  );

  const section = buildSection(linked, checked, setChecked);
  return { section, closeWindow };
}

function useSingleClose(opts: UseCloseWindowConfirmOptions): SingleClose {
  const { mux, muxRef, restoreFocus, showLastPaneNotice, worktrees, worktreeSection, onNotice } = opts;

  const win = useDialogTarget((id) => mux?.windows.some((w) => w.id === id) ?? false);
  const pane = useDialogTarget((id) => planPaneEnd(mux, id) !== null);
  const { set: setWindowId, open: openWindowId } = win;
  const { set: setLeafId, open: openLeafId } = pane;
  const splitOf = useCallback((m: MuxState | null) => sessionSplit(m, openWindowId ?? ""), [openWindowId]);
  const worktreeWork = useWindowWorktrees({
    windowId: worktreeSection === true ? openWindowId : null,
    splitOf,
    mux,
    muxRef,
    worktrees,
    onNotice,
  });

  const { closeWindowNow, closePaneNow } = useCloseNow(opts);
  const requestCloseWindow = useCallback(
    (id: string) => {
      if (planWindowClose(muxRef.current ?? mux, id) !== "confirm") return;
      if (closesWithoutDialog(muxRef.current ?? mux, id)) {
        closeWindowNow(id);
        restoreFocus();
        return;
      }
      setLeafId(null);
      setWindowId(id);
    },
    [mux, muxRef, setLeafId, setWindowId, closeWindowNow, restoreFocus],
  );
  const requestClosePaneConfirm = useCallback(
    (id: string) => {
      setWindowId(null);
      setLeafId(id);
    },
    [setLeafId, setWindowId],
  );
  const requestClosePane = useCallback(
    (id: string) =>
      runPaneRoute(routePaneClose(muxRef.current ?? mux, id), id, {
        closePreviewNow: closePaneNow,
        requestClosePaneConfirm,
        requestCloseWindow,
        restoreFocus,
        showLastPaneNotice,
      }),
    [mux, muxRef, closePaneNow, requestClosePaneConfirm, requestCloseWindow, restoreFocus, showLastPaneNotice],
  );

  const { closeWindow: closeWindowWhenChecked } = worktreeWork;
  const confirm = useCallback(() => {
    if (openWindowId !== null) {
      closeWindowWhenChecked(openWindowId, (afterClose) => {
        setWindowId(null);
        setLeafId(null);
        closeWindowNow(openWindowId, afterClose);
        restoreFocus();
      });
      return;
    }
    setWindowId(null);
    setLeafId(null);
    if (openLeafId !== null) closePaneNow(openLeafId);
    restoreFocus();
  }, [openWindowId, openLeafId, setWindowId, setLeafId, closeWindowNow, closePaneNow, restoreFocus, closeWindowWhenChecked]);

  const cancel = useCallback(() => {
    setWindowId(null);
    setLeafId(null);
    restoreFocus();
  }, [setWindowId, setLeafId, restoreFocus]);

  const dismiss = useCallback(() => {
    setWindowId(null);
    setLeafId(null);
  }, [setWindowId, setLeafId]);

  return {
    windowId: openWindowId,
    paneLeafId: openLeafId,
    dismiss,
    requestCloseWindow,
    requestClosePane,
    closeWindowNow,
    closePaneNow,
    worktrees: worktreeWork.section,
    confirm,
    cancel,
  };
}

function useOneDialog(single: SingleClose, batch: BatchClose): void {
  const singleOpen = single.windowId !== null || single.paneLeafId !== null;
  const batchOpen = batch.ids !== null;
  const before = useRef({ batch: false });
  const { dismiss: dismissSingle } = single;
  const { dismiss: dismissBatch } = batch;
  useLayoutEffect(() => {
    const batchWasOpen = before.current.batch;
    before.current = { batch: batchOpen };
    if (!singleOpen || !batchOpen) return;
    if (batchWasOpen) dismissBatch();
    else dismissSingle();
  }, [singleOpen, batchOpen, dismissSingle, dismissBatch]);
}

export function useCloseWindowConfirm(opts: UseCloseWindowConfirmOptions): CloseWindowConfirmApi {
  const single = useSingleClose(opts);
  const batch = useBatchClose(opts);
  useOneDialog(single, batch);
  const batchOpen = batch.ids !== null;
  const confirm = useCallback(
    () => (batchOpen ? batch.confirm : single.confirm)(),
    [batchOpen, batch.confirm, single.confirm],
  );
  const cancel = useCallback(
    () => (batchOpen ? batch.cancel : single.cancel)(),
    [batchOpen, batch.cancel, single.cancel],
  );
  return {
    windowId: single.windowId,
    paneLeafId: single.paneLeafId,
    batchWindowIds: batch.ids,
    open: single.windowId !== null || single.paneLeafId !== null || batchOpen,
    requestCloseWindow: single.requestCloseWindow,
    requestCloseWindows: batch.request,
    requestClosePane: single.requestClosePane,
    closeWindowNow: single.closeWindowNow,
    closePaneNow: single.closePaneNow,
    worktrees: batchOpen ? batch.worktrees : single.worktrees,
    confirm,
    cancel,
  };
}
