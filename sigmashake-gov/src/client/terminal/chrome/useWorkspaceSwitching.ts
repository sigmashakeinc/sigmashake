import { useCallback, useRef } from "react";
import type { MuxState } from "../paneTree";
import { hostedSessionIds } from "../useBridgeWindows";
import { announceWorkspaceChange } from "./workspaceBroadcast";
import { switchWorkspace, type FreshStart, type WorkspaceSwitchDeps } from "./workspaceSwitch";

export type SwitchReads<S extends { id: string }, W extends { layout: unknown }> = Pick<
  WorkspaceSwitchDeps<S, MuxState, W>,
  "fetchSessions" | "fetchLayout" | "hydrate" | "startFresh"
>;

export interface WorkspaceSwitchingDeps<S extends { id: string }, W extends { layout: unknown }> {
  reads: SwitchReads<S, W>;
  adopt: (wsId: string, hydrated: MuxState, sessions: readonly S[], workspace: W) => void;
  activate: (wsId: string) => void;
  clearLayout: () => void;
  activeDeleted: () => boolean;
  showFresh: (wsId: string, state: MuxState) => void;
  endFresh: (sessionId: string) => void;
  createRequest: (name: string) => Promise<string | null>;
  muxStateRef: { readonly current: MuxState | null };
  flushPendingLayoutSave: () => Promise<void>;
  refreshWorkspaces: () => Promise<void>;
  refreshFactoryInputs: () => void;
  showNotice: (message: string) => void;
}

export interface SwitchOptions {
  fresh?: boolean;
}

export type SwitchStatus = "switched" | "failed" | "replaced";

export const SWITCH_FAILED_TEXT = "Couldn't switch workspace — try again.";

export interface SwitchDetail {
  status: SwitchStatus;
  message: string | null;
}

export interface WorkspaceSwitching {
  switchFromChromeHosted: (wsId: string, showSessionId?: string, options?: SwitchOptions) => Promise<ReadonlySet<string> | null>;
  switchFromChromeStatus: (wsId: string, options?: SwitchOptions) => Promise<SwitchStatus>;
  switchFromChromeDetailed: (wsId: string, options?: SwitchOptions) => Promise<SwitchDetail>;
  switchFromChrome: (wsId: string, options?: SwitchOptions) => Promise<boolean>;
  switchesInFlightRef: { readonly current: number };
  switchFailedRef: { current: (() => void) | null };
  createWorkspace: (name: string, options?: SwitchOptions) => Promise<boolean>;
}

interface SwitchOutcome {
  hosted: ReadonlySet<string> | null;
  ownedSession: string | null;
  freshStarted: boolean;
  adopted: boolean;
  refusal: string | null;
}

function recordFresh<S extends { id: string }, W extends { layout: unknown }>(
  reads: SwitchReads<S, W>,
  outcome: SwitchOutcome,
): SwitchReads<S, W> {
  return {
    ...reads,
    startFresh: async (id, showSessionId) => {
      const fresh = await reads.startFresh(id, showSessionId);
      if (fresh.kind === "started") {
        outcome.ownedSession = fresh.ownedSessionId;
        outcome.freshStarted = true;
      } else outcome.refusal = fresh.message;
      return fresh;
    },
  };
}

function endUnadopted(outcome: SwitchOutcome, endFresh: (sessionId: string) => void): void {
  if (outcome.ownedSession !== null && !outcome.adopted) endFresh(outcome.ownedSession);
}

function hostedAfterAdopt(hydrated: MuxState | null, current: MuxState | null, cleared: boolean): ReadonlySet<string> {
  return hostedSessionIds(hydrated ?? (cleared ? null : current));
}

type CreateSteps<S extends { id: string }, W extends { layout: unknown }> = Pick<
  WorkspaceSwitchingDeps<S, W>,
  | "reads"
  | "activate"
  | "clearLayout"
  | "activeDeleted"
  | "showFresh"
  | "endFresh"
  | "createRequest"
  | "flushPendingLayoutSave"
  | "refreshFactoryInputs"
  | "refreshWorkspaces"
  | "showNotice"
> & { newest: () => number; isNewest: (mine: number) => boolean };

type CreatedShow = "shown" | "replaced" | "failed";

async function showCreated<S extends { id: string }, W extends { layout: unknown }>(
  steps: CreateSteps<S, W>,
  wsId: string,
  mine: number,
  leavesDeleted: boolean,
): Promise<CreatedShow> {
  if (!leavesDeleted && !steps.activeDeleted()) {
    await steps.flushPendingLayoutSave();
    if (!steps.isNewest(mine)) return "replaced";
    steps.clearLayout();
    steps.activate(wsId);
    return "shown";
  }
  const fresh = await steps.reads.startFresh(wsId);
  if (fresh.kind !== "started") {
    if (fresh.message !== null) steps.showNotice(fresh.message);
    return "failed";
  }
  return showFreshWindow(steps, wsId, mine, leavesDeleted, fresh);
}

async function showFreshWindow<S extends { id: string }, W extends { layout: unknown }>(
  steps: CreateSteps<S, W>,
  wsId: string,
  mine: number,
  leavesDeleted: boolean,
  fresh: Extract<FreshStart<MuxState>, { kind: "started" }>,
): Promise<CreatedShow> {
  let shown = false;
  try {
    if (!steps.isNewest(mine)) return "replaced";
    if (!steps.activeDeleted()) {
      await steps.flushPendingLayoutSave();
      if (!steps.isNewest(mine)) return "replaced";
    }
    if (leavesDeleted) steps.clearLayout();
    steps.showFresh(wsId, fresh.state);
    shown = true;
    return "shown";
  } finally {
    if (!shown && fresh.ownedSessionId !== null) steps.endFresh(fresh.ownedSessionId);
  }
}

async function createAndShow<S extends { id: string }, W extends { layout: unknown }>(
  steps: CreateSteps<S, W>,
  name: string,
  leavesDeleted: boolean,
): Promise<boolean> {
  const wsId = await steps.createRequest(name);
  if (!wsId) return false;
  const shown = await showCreated(steps, wsId, steps.newest(), leavesDeleted);
  if (shown === "shown") steps.refreshFactoryInputs();
  void steps.refreshWorkspaces();
  if (shown !== "failed") announceWorkspaceChange({ kind: "created", id: wsId });
  return shown !== "failed";
}

type SwitchActiveDeps<S extends { id: string }, W extends { layout: unknown }> = Pick<
  WorkspaceSwitchingDeps<S, W>,
  "reads" | "adopt" | "clearLayout" | "muxStateRef" | "endFresh" | "flushPendingLayoutSave" | "refreshWorkspaces"
>;

type SwitchActiveResult = { hosted: ReadonlySet<string> | null; refusal: string | null };

function makeAdopt<S extends { id: string }, W extends { layout: unknown }>(
  deps: SwitchActiveDeps<S, W>,
  seq: { readonly current: number },
  mine: number,
  outcome: SwitchOutcome,
  fresh: boolean,
): SwitchActiveDeps<S, W>["adopt"] {
  const { adopt, clearLayout, muxStateRef } = deps;
  return (id, hydrated, sessions, workspace) => {
    if (mine !== seq.current) return;
    const cleared = fresh && outcome.freshStarted;
    if (cleared) clearLayout();
    adopt(id, hydrated, sessions, workspace);
    outcome.adopted = true;
    outcome.hosted = hostedAfterAdopt(hydrated, muxStateRef.current, cleared);
  };
}

async function switchActiveFlow<S extends { id: string }, W extends { layout: unknown }>(
  deps: SwitchActiveDeps<S, W>,
  seq: { current: number },
  wsId: string,
  showSessionId: string | undefined,
  fresh: boolean,
): Promise<SwitchActiveResult> {
  const { reads, endFresh, flushPendingLayoutSave, refreshWorkspaces } = deps;
  const mine = ++seq.current;
  await flushPendingLayoutSave();
  const outcome: SwitchOutcome = { hosted: null, ownedSession: null, freshStarted: false, adopted: false, refusal: null };
  const switched = await switchWorkspace(
    {
      ...recordFresh(reads, outcome),
      adopt: makeAdopt(deps, seq, mine, outcome, fresh),
    },
    wsId,
    showSessionId,
  ).finally(() => endUnadopted(outcome, endFresh));
  if (!switched || outcome.hosted === null) return { hosted: null, refusal: outcome.refusal };
  if (mine === seq.current) void refreshWorkspaces();
  return { hosted: outcome.hosted, refusal: null };
}

type RunSwitchResult = { status: SwitchStatus; hosted: ReadonlySet<string> | null; message: string | null };

interface SwitchRefs {
  seq: { current: number };
  inFlight: { current: number };
  failedHook: { current: (() => void) | null };
}

async function runSwitchFlow(
  switchActive: (wsId: string, showSessionId: string | undefined, fresh: boolean) => Promise<SwitchActiveResult>,
  showNotice: (message: string) => void,
  refs: SwitchRefs,
  wsId: string,
  showSessionId: string | undefined,
  options: SwitchOptions,
): Promise<RunSwitchResult> {
  const before = refs.seq.current;
  refs.inFlight.current += 1;
  const { hosted, refusal } = await switchActive(wsId, showSessionId, options.fresh === true).finally(() => {
    refs.inFlight.current -= 1;
  });
  if (hosted !== null) return { status: "switched", hosted, message: null };
  if (refs.seq.current !== before + 1) return { status: "replaced", hosted, message: null };
  const message = refusal ?? SWITCH_FAILED_TEXT;
  showNotice(message);
  refs.failedHook.current?.();
  return { status: "failed", hosted, message };
}

export function useWorkspaceSwitching<S extends { id: string }, W extends { layout: unknown }>(
  deps: WorkspaceSwitchingDeps<S, W>,
): WorkspaceSwitching {
  const { reads, adopt, activate, clearLayout, activeDeleted, showFresh, endFresh, createRequest, muxStateRef } = deps;
  const { flushPendingLayoutSave, refreshWorkspaces, refreshFactoryInputs, showNotice } = deps;
  const seq = useRef(0);
  const inFlight = useRef(0);
  const failedHook = useRef<(() => void) | null>(null);

  const switchActive = useCallback(
    (wsId: string, showSessionId: string | undefined, fresh: boolean): Promise<SwitchActiveResult> =>
      switchActiveFlow(
        { reads, adopt, clearLayout, muxStateRef, endFresh, flushPendingLayoutSave, refreshWorkspaces },
        seq,
        wsId,
        showSessionId,
        fresh,
      ),
    [reads, adopt, clearLayout, muxStateRef, endFresh, flushPendingLayoutSave, refreshWorkspaces],
  );

  const runSwitch = useCallback(
    (wsId: string, showSessionId?: string, options: SwitchOptions = {}): Promise<RunSwitchResult> =>
      runSwitchFlow(switchActive, showNotice, { seq, inFlight, failedHook }, wsId, showSessionId, options),
    [switchActive, showNotice],
  );

  const switchFromChromeHosted = useCallback(
    async (wsId: string, showSessionId?: string, options?: SwitchOptions): Promise<ReadonlySet<string> | null> =>
      (await runSwitch(wsId, showSessionId, options)).hosted,
    [runSwitch],
  );

  const switchFromChromeStatus = useCallback(
    async (wsId: string, options?: SwitchOptions): Promise<SwitchStatus> => (await runSwitch(wsId, undefined, options)).status,
    [runSwitch],
  );

  const switchFromChromeDetailed = useCallback(
    async (wsId: string, options?: SwitchOptions): Promise<SwitchDetail> => {
      const { status, message } = await runSwitch(wsId, undefined, options);
      return { status, message };
    },
    [runSwitch],
  );

  const switchFromChrome = useCallback(
    async (wsId: string, options?: SwitchOptions): Promise<boolean> => (await runSwitch(wsId, undefined, options)).status === "switched",
    [runSwitch],
  );

  const createWorkspace = useCallback(
    (name: string, options: SwitchOptions = {}): Promise<boolean> =>
      createAndShow(
        {
          reads, activate, clearLayout, activeDeleted, showFresh, endFresh, createRequest, flushPendingLayoutSave, refreshFactoryInputs, refreshWorkspaces, showNotice,
          newest: () => ++seq.current,
          isNewest: (mine) => seq.current === mine,
        },
        name,
        options.fresh === true,
      ),
    [reads, activate, clearLayout, activeDeleted, showFresh, endFresh, createRequest, flushPendingLayoutSave, refreshFactoryInputs, refreshWorkspaces, showNotice],
  );

  return { switchFromChromeHosted, switchFromChromeStatus, switchFromChromeDetailed, switchFromChrome, switchesInFlightRef: inFlight, switchFailedRef: failedHook, createWorkspace };
}
