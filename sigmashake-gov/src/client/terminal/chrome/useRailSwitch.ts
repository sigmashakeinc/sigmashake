import { useState } from "react";
import type { SwitchStatus } from "./useWorkspaceSwitching";
import { switchFailedMessage } from "./workspaceRailModel";

export function useRailSwitch(
  activeId: string | null,
  onSwitch: (wsId: string) => Promise<SwitchStatus>,
  say: (text: string) => void,
): { busy: boolean; select: (ws: { id: string; name: string }) => Promise<void> } {
  const [busy, setBusy] = useState(false);

  async function select(ws: { id: string; name: string }) {
    if (busy || ws.id === activeId) return;
    setBusy(true);
    try {
      if ((await onSwitch(ws.id)) === "failed") say(switchFailedMessage(ws.name));
    } finally {
      setBusy(false);
    }
  }

  return { busy, select };
}
