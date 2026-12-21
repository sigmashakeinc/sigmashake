import type { ApiResult } from "../apiResult";
import { delay } from "../../lib/timers";

export type FreshStart<M> =
  | { kind: "started"; state: M; ownedSessionId: string | null }
  | { kind: "refused"; message: string | null };

export interface Fetched<T> {
  kind: string;
  data: T | null;
}

export interface WorkspaceSwitchDeps<
  S extends { id: string },
  M,
  W extends { layout: unknown } = { layout: unknown },
> {
  fetchSessions: () => Promise<Fetched<readonly S[]>>;
  fetchLayout: (wsId: string) => Promise<Fetched<W>>;
  hydrate: (layout: unknown, liveIds: Set<string>) => M | null;
  startFresh: (wsId: string, showSessionId?: string) => Promise<FreshStart<M>>;
  adopt: (wsId: string, hydrated: M, sessions: readonly S[], workspace: W) => void;
}

export type WorkspaceSwitchPlan<M> =
  | { kind: "hydrate"; state: M }
  | { kind: "empty" }
  | { kind: "refuse" };

export function planWorkspaceSwitch<M>(
  workspace: { layout: unknown } | null,
  hydrate: (layout: unknown) => M | null,
): WorkspaceSwitchPlan<M> {
  if (workspace === null) return { kind: "refuse" };
  const layout = workspace.layout;
  if (layout === null || layout === undefined) return { kind: "empty" };
  const state = hydrate(layout);
  return state === null ? { kind: "refuse" } : { kind: "hydrate", state };
}

export async function switchWorkspace<S extends { id: string }, M, W extends { layout: unknown }>(
  deps: WorkspaceSwitchDeps<S, M, W>,
  wsId: string,
  showSessionId?: string,
): Promise<boolean> {
  const sessions = await deps.fetchSessions();
  const workspace = await deps.fetchLayout(wsId);
  if (sessions.kind !== "success" || sessions.data === null) return false;
  if (workspace.kind !== "success" || workspace.data === null) return false;
  const live = sessions.data;
  const liveIds = new Set(live.map((s) => s.id));
  const plan = planWorkspaceSwitch(workspace.data, (layout) => deps.hydrate(layout, liveIds));
  if (plan.kind === "refuse") return false;
  const state = plan.kind === "hydrate" ? plan.state : await startEmpty(deps, wsId, showSessionId, liveIds);
  if (state === null) return false;
  deps.adopt(wsId, state, live, workspace.data);
  return true;
}

async function startEmpty<M>(
  deps: Pick<WorkspaceSwitchDeps<{ id: string }, M>, "startFresh">,
  wsId: string,
  showSessionId: string | undefined,
  liveIds: ReadonlySet<string>,
): Promise<M | null> {
  const show = showSessionId !== undefined && liveIds.has(showSessionId) ? showSessionId : undefined;
  const fresh = await deps.startFresh(wsId, show);
  return fresh.kind === "started" ? fresh.state : null;
}

export interface FreshStartDeps<M> {
  create: (wsId: string, requestId: string) => Promise<ApiResult<{ id: string; governed: boolean }>>;
  cancel: (requestId: string) => Promise<ApiResult<unknown>>;
  noteGoverned: (sessionId: string, governed: boolean) => void;
  stateOf: (sessionId: string) => M;
  refusalText: (result: Exclude<ApiResult<unknown>, { kind: "success" }>) => string | null;
  newRequestId?: () => string;
  wait?: (ms: number) => Promise<void>;
}

export const CANCEL_RETRY_MS = 1500;

export function newCreateRequestId(): string {
  const c = globalThis.crypto as Crypto | undefined;
  if (c !== undefined && typeof c.randomUUID === "function") return c.randomUUID();
  const bytes = new Uint8Array(16);
  if (c !== undefined && typeof c.getRandomValues === "function") {
    c.getRandomValues(bytes);
  } else {
    for (let i = 0; i < bytes.length; i++) bytes[i] = Math.floor(Math.random() * 256);
  }
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

function sleep(ms: number): Promise<void> {
  return delay(ms);
}

async function cancelAnswered(cancel: (requestId: string) => Promise<ApiResult<unknown>>, requestId: string): Promise<boolean> {
  try {
    return (await cancel(requestId)).kind !== "transport";
  } catch {
    return false;
  }
}

async function sendCancel(
  cancel: (requestId: string) => Promise<ApiResult<unknown>>,
  requestId: string,
  wait: (ms: number) => Promise<void>,
): Promise<void> {
  try {
    if (await cancelAnswered(cancel, requestId)) return;
    await wait(CANCEL_RETRY_MS);
    await cancelAnswered(cancel, requestId);
  } catch {
  }
}

export function makeStartFresh<M>(deps: FreshStartDeps<M>): WorkspaceSwitchDeps<{ id: string }, M>["startFresh"] {
  return async (wsId, showSessionId) => {
    if (showSessionId !== undefined) {
      return { kind: "started", state: deps.stateOf(showSessionId), ownedSessionId: null };
    }
    const requestId = (deps.newRequestId ?? newCreateRequestId)();
    const created = await deps.create(wsId, requestId);
    if (created.kind === "transport") {
      void sendCancel(deps.cancel, requestId, deps.wait ?? sleep);
    }
    if (created.kind !== "success") return { kind: "refused", message: deps.refusalText(created) };
    deps.noteGoverned(created.data.id, created.data.governed);
    return { kind: "started", state: deps.stateOf(created.data.id), ownedSessionId: created.data.id };
  };
}
