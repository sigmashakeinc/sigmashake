import { useId, type ReactElement } from "react";
import { caHint } from "./claudeAccountsStyles";

export function ClaudeWatchdogRepairField({
  value,
  forcedOff,
  busy,
  onCommit,
}: {
  value: boolean | undefined;
  forcedOff: boolean;
  busy: boolean;
  onCommit: (on: boolean) => void;
}): ReactElement {
  const hintId = useId();
  return (
    <div>
      <label className="term-ca-pick term-ca-pick--top">
        <input
          type="checkbox"
          className="ss-switch"
          checked={value !== false && !forcedOff}
          disabled={busy || forcedOff}
          aria-describedby={hintId}
          onChange={(e) => onCommit(e.target.checked)}
        />
        <span>Let the pane watchdog type continue into stalled panes</span>
      </label>
      <div id={hintId} className={caHint}>
        The watchdog lists the panes that need you. With this on it also presses continue in a
        Claude pane that stalled on an API error or at a limit that ended. With it off it types
        nothing.
        {forcedOff
          ? " The daemon environment (SSG_TERMINAL_WATCHDOG_REPAIR) forces it off, so this box cannot change it."
          : ""}
      </div>
    </div>
  );
}
