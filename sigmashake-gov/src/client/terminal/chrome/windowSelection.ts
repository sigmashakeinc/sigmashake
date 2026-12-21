import { useEffect, useReducer, type Dispatch } from "react";

export interface WindowSelection {
  readonly mode: boolean;
  readonly selected: ReadonlySet<string>;
  readonly anchor: string | null;
}

export const EMPTY_SELECTION: WindowSelection = {
  mode: false,
  selected: new Set(),
  anchor: null,
};

export type WindowSelectionAction =
  | { type: "toggle-mode" }
  | { type: "toggle"; id: string }
  | { type: "range"; id: string; order: readonly string[] }
  | { type: "clear" }
  | { type: "prune"; live: readonly string[] };

function withId(selected: ReadonlySet<string>, id: string, on: boolean): ReadonlySet<string> {
  const next = new Set(selected);
  if (on) next.add(id);
  else next.delete(id);
  return next;
}

function toggleRow(state: WindowSelection, id: string): WindowSelection {
  return { mode: true, selected: withId(state.selected, id, !state.selected.has(id)), anchor: id };
}

function rangeIds(anchor: string | null, id: string, order: readonly string[]): readonly string[] {
  const from = anchor === null ? -1 : order.indexOf(anchor);
  const to = order.indexOf(id);
  if (from < 0 || to < 0) return [id];
  return order.slice(Math.min(from, to), Math.max(from, to) + 1);
}

function selectRange(state: WindowSelection, id: string, order: readonly string[]): WindowSelection {
  const selected = new Set(state.selected);
  for (const rangeId of rangeIds(state.anchor, id, order)) selected.add(rangeId);
  return { mode: true, selected, anchor: state.anchor ?? id };
}

function clearSelection(state: WindowSelection): WindowSelection {
  return state.mode || state.selected.size > 0 ? EMPTY_SELECTION : state;
}

function pruneSelection(state: WindowSelection, liveIds: readonly string[]): WindowSelection {
  const live = new Set(liveIds);
  const kept = [...state.selected].filter((id) => live.has(id));
  const anchor = state.anchor !== null && live.has(state.anchor) ? state.anchor : null;
  if (kept.length === state.selected.size && anchor === state.anchor) return state;
  if (kept.length === 0 && state.selected.size > 0) return EMPTY_SELECTION;
  return { mode: state.mode, selected: new Set(kept), anchor };
}

export function reduceWindowSelection(
  state: WindowSelection,
  action: WindowSelectionAction,
): WindowSelection {
  switch (action.type) {
    case "toggle-mode":
      return state.mode ? EMPTY_SELECTION : { ...state, mode: true };
    case "toggle":
      return toggleRow(state, action.id);
    case "range":
      return selectRange(state, action.id, action.order);
    case "clear":
      return clearSelection(state);
    case "prune":
      return pruneSelection(state, action.live);
  }
}

export function useWindowSelection(
  order: readonly string[],
  enabled: boolean,
): [WindowSelection, Dispatch<WindowSelectionAction>] {
  const [state, dispatch] = useReducer(reduceWindowSelection, EMPTY_SELECTION);
  const key = order.join("\u0000");
  useEffect(() => {
    dispatch(enabled ? { type: "prune", live: order } : { type: "clear" });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, enabled]);
  return [state, dispatch];
}
