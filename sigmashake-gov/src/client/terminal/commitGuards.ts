import { useCallback, useRef, useState, type Dispatch, type SetStateAction } from "react";
import { findLeaf, type MuxState } from "./paneTree";

export function useDedupedState<S>(initial: S | (() => S)): [S, Dispatch<SetStateAction<S>>] {
  const [value, setValue] = useState<S>(initial);
  const mirror = useRef<{ v: S }>({ v: value });
  const set = useCallback((action: SetStateAction<S>) => {
    const next = typeof action === "function" ? (action as (prev: S) => S)(mirror.current.v) : action;
    if (Object.is(next, mirror.current.v)) return;
    mirror.current.v = next;
    setValue(next);
  }, []);
  return [value, set];
}

export function isRedundantTitleUpdate(
  mux: MuxState | null,
  lastDispatched: ReadonlyMap<string, string>,
  leafId: string,
  title: string,
): boolean {
  if (mux === null || lastDispatched.get(leafId) !== title) return false;
  for (const win of mux.windows) {
    const leaf = findLeaf(win.root, leafId);
    if (leaf !== null) return leaf.title === title;
  }
  return false;
}
