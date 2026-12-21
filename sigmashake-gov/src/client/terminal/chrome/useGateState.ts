import { useEffect, useState } from "react";
import {
  NO_GATE_FEED,
  createGateReader,
  fetchGateState,
  startGatePolling,
  type GateFeed,
} from "./gateModel";
import { afterFirstPaneUsable } from "../../lib/bootGate";
import { after } from "../../lib/timers";

export function useGateState(): GateFeed {
  const [feed, setFeed] = useState<GateFeed>(NO_GATE_FEED);
  useEffect(() => {
    const reader = createGateReader({
      fetchState: fetchGateState,
      now: Date.now,
      setTimer: (fn, ms) => after(ms, fn),
      onFeed: setFeed,
    });
    const stopPolling = startGatePolling({
      request: reader.request,
      gate: afterFirstPaneUsable,
      setRepeat: (fn, ms) => {
        const handle = setInterval(fn, ms);
        return () => clearInterval(handle);
      },
      isVisible: () => document.visibilityState !== "hidden",
      onVisibilityChange: (fn) => {
        document.addEventListener("visibilitychange", fn);
        return () => document.removeEventListener("visibilitychange", fn);
      },
    });
    return () => {
      stopPolling();
      reader.dispose();
    };
  }, []);
  return feed;
}
