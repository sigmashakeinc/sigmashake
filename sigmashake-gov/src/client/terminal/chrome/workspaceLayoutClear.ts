import { allLeaves, emptyMuxState, type MuxState } from "../paneTree";
import { isUnownedSessionLeaf } from "../previewSessions";

export interface ClearLayoutAction {
  type: "hydrate";
  state: MuxState;
}

export function clearedLayoutAction(): ClearLayoutAction {
  return { type: "hydrate", state: emptyMuxState() };
}

export function makeClearLayout(
  dispatch: (action: ClearLayoutAction) => void,
  muxStateRef: { current: MuxState | null },
): () => void {
  return () => {
    const action = clearedLayoutAction();
    muxStateRef.current = action.state;
    dispatch(action);
  };
}

export function layoutSessionIds(state: MuxState): string[] {
  return state.windows.flatMap((w) => allLeaves(w.root).filter((l) => !isUnownedSessionLeaf(l)).map((l) => l.sessionId));
}
