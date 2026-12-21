import { useEffect, useRef, useState, type KeyboardEvent, type MutableRefObject } from "react";
import { nextRovingIndex } from "../../components/shell/shell-model";

export interface RailKeyNav {
  itemRefs: MutableRefObject<Array<HTMLButtonElement | null>>;
  tabStop: number;
  setRoving: (index: number) => void;
  onKeyDown: (e: KeyboardEvent<HTMLElement>) => void;
}

export function useRailKeyNav(stops: number, activeIdx: number, activeId: string | null): RailKeyNav {
  const [roving, setRoving] = useState<number | null>(null);
  const itemRefs = useRef<Array<HTMLButtonElement | null>>([]);
  const tabStop = Math.min(roving ?? Math.max(activeIdx, 0), stops - 1);

  useEffect(() => {
    if (activeIdx >= 0) itemRefs.current[activeIdx]?.scrollIntoView({ block: "nearest" });
  }, [activeId, activeIdx]);

  function onKeyDown(e: KeyboardEvent<HTMLElement>) {
    if (e.altKey || e.ctrlKey || e.metaKey) return;
    const next = nextRovingIndex(e.key, tabStop, stops);
    if (next === null) return;
    e.preventDefault();
    setRoving(next);
    itemRefs.current[next]?.focus();
  }

  return { itemRefs, tabStop, setRoving, onKeyDown };
}
