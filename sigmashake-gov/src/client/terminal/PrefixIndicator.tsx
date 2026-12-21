import React from "react";
import type { HudState } from "./prefixHud";

interface PrefixIndicatorProps {
  state: HudState;
}

export function PrefixIndicator({ state }: PrefixIndicatorProps): React.ReactElement | null {
  if (state.phase === "idle") return null;

  const isFiring = state.phase === "firing";

  return (
    <div
      className={`ghostmux-keycast${isFiring ? " ghostmux-keycast--fade" : ""}`}
      role="status"
      aria-live="polite"
      aria-label={`Leader key: ${state.chips.join(" ")}`}
      aria-atomic="true"
    >
      {state.chips.map((chip, i) => (
        <React.Fragment key={i}>
          {i > 0 && (
            <span className="ghostmux-keycast__sep" aria-hidden="true"> </span>
          )}
          <span className="ghostmux-keycast__chip">{chip}</span>
        </React.Fragment>
      ))}
    </div>
  );
}
