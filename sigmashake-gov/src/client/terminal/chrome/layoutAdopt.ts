import { serializeMux, type MuxState } from "../paneTree";
import { applyUserClose, closeActionsForSessions, hostedSessionIds, type UserCloseAction } from "../useBridgeWindows";
import { clearUserClosedSessions, noteWorkspaceRev, userClosedSessionsOf, type LayoutDetail } from "./useLayoutRev";
import { cancelPendingSave } from "./useWorkspaceSync";

export type AdoptAction = { type: "hydrate"; state: MuxState } | UserCloseAction;

export function restoreCommandMap<S extends { id: string; restoreCommand?: string | undefined }>(
  rows: readonly S[],
): Map<string, string> {
  const out = new Map<string, string>();
  for (const row of rows) {
    if (row.restoreCommand) out.set(row.id, row.restoreCommand);
  }
  return out;
}

export interface AdoptedLayoutDeps {
  adoptBridgeDetail: (detail: { layout: unknown }) => void;
  setRestoreCommands: (commands: Map<string, string>) => void;
  muxStateRef: { current: MuxState | null };
  dispatch: (action: AdoptAction) => void;
}

export function applyAdoptedLayout(
  deps: AdoptedLayoutDeps,
  id: string,
  state: MuxState,
  liveSessions: readonly { id: string; restoreCommand?: string | undefined }[],
  detail: LayoutDetail,
): void {
  deps.adoptBridgeDetail(detail);
  noteWorkspaceRev(id, detail.rev);
  deps.setRestoreCommands(restoreCommandMap(liveSessions));
  deps.muxStateRef.current = state;
  deps.dispatch({ type: "hydrate", state });
}

export interface RemoteAdoptDeps extends AdoptedLayoutDeps {
  saveTimerRef: Parameters<typeof cancelPendingSave>[0];
  savePendingRef: Parameters<typeof cancelPendingSave>[1];
  prevStructuralKeyRef: { current: string | null };
}

function sessionsToCloseAgain(id: string, local: MuxState | null): Set<string> {
  const hosted = hostedSessionIds(local);
  return new Set([...userClosedSessionsOf(id)].filter((sid) => !hosted.has(sid)));
}

export function adoptRemoteState(
  deps: RemoteAdoptDeps,
  id: string,
  state: MuxState,
  liveSessions: readonly { id: string; restoreCommand?: string | undefined }[],
  detail: LayoutDetail,
): void {
  const closeAgain = sessionsToCloseAgain(id, deps.muxStateRef.current);
  cancelPendingSave(deps.saveTimerRef, deps.savePendingRef);
  applyAdoptedLayout(deps, id, state, liveSessions, detail);
  deps.prevStructuralKeyRef.current = JSON.stringify(serializeMux(state));
  const closes = closeActionsForSessions(state, closeAgain);
  if (closes.length === 0) return;
  deps.muxStateRef.current = closes.reduce<MuxState>(applyUserClose, state);
  for (const action of closes) deps.dispatch(action);
}

export function carriedUserClosed(id: string, state: MuxState): string[] {
  const hosted = hostedSessionIds(state);
  return [...userClosedSessionsOf(id)].filter((sid) => !hosted.has(sid));
}

export async function saveAndForgetClosed(
  id: string,
  state: MuxState,
  save: () => Promise<boolean>,
): Promise<boolean> {
  const carried = carriedUserClosed(id, state);
  let saved = false;
  try {
    saved = await save();
  } catch {
    saved = false;
  }
  if (saved) clearUserClosedSessions(id, carried);
  return saved;
}
