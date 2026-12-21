import { useCallback, useEffect, useRef, useState } from "react";
import { switchedMessage, type WorkspaceSummary } from "./workspaceRailModel";

export interface RailStatus {
  text: string;
  count: number;
}

export function useRailStatus(
  activeId: string | null,
  shown: readonly WorkspaceSummary[],
): { status: RailStatus; say: (text: string) => void } {
  const [status, setStatus] = useState<RailStatus>({ text: "", count: 0 });
  const say = useCallback(
    (text: string) => setStatus((previous) => ({ text, count: previous.count + 1 })),
    [],
  );
  const announced = useRef<string | null>(activeId);

  useEffect(() => {
    if (activeId === announced.current) return;
    if (announced.current === null) {
      announced.current = activeId;
      return;
    }
    const name = shown.find((ws) => ws.id === activeId)?.name;
    if (activeId === null || name === undefined) return;
    announced.current = activeId;
    say(switchedMessage(name));
  }, [activeId, shown, say]);

  return { status, say };
}
