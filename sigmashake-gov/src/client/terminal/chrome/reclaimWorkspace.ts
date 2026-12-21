import { allLeaves, type MuxState } from "../paneTree";

export interface ReclaimDeps {
  isActive: () => boolean;
  getMux: () => MuxState | null;
  fetchLiveSessionIds: () => Promise<ReadonlySet<string> | null>;
  save: () => Promise<boolean>;
}

export function showsLiveSession(mux: MuxState | null, live: ReadonlySet<string>): boolean {
  if (mux === null) return false;
  return mux.windows.some((w) => allLeaves(w.root).some((l) => live.has(l.sessionId)));
}

export async function reclaimActiveWorkspace(deps: ReclaimDeps): Promise<boolean> {
  const live = await deps.fetchLiveSessionIds();
  if (!deps.isActive()) return true;
  if (live === null) return true;
  if (!showsLiveSession(deps.getMux(), live)) return false;
  await deps.save();
  return true;
}
