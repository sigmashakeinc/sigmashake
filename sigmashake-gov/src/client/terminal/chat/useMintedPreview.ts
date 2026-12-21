import { useEffect, useState } from "react";
import { mintChatPreview } from "./chatApi";

export type MintedPreviewState =
  | { phase: "idle" }
  | { phase: "minting" }
  | { phase: "ready"; url: string }
  | { phase: "failed"; status: number | null };

const IDLE: MintedPreviewState = { phase: "idle" };
const MINTING: MintedPreviewState = { phase: "minting" };

export function useMintedPreview(sessionId: string, path: string, enabled: boolean): MintedPreviewState {
  const [state, setState] = useState<MintedPreviewState>(IDLE);
  useEffect(() => {
    if (!enabled) {
      setState(IDLE);
      return;
    }
    let stopped = false;
    const ctrl = new AbortController();
    setState(MINTING);
    void mintChatPreview(sessionId, path, ctrl.signal).then((res) => {
      if (stopped) return;
      setState(res.kind === "success" ? { phase: "ready", url: res.url } : { phase: "failed", status: res.status });
    });
    return () => {
      stopped = true;
      ctrl.abort();
    };
  }, [sessionId, path, enabled]);
  return state;
}
