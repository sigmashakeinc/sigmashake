import { useEffect, useId, useState, type ReactElement } from "react";
import type { ClaudeAgentBudgetSettings } from "./claudeAccountsClient";
import { SESSION_CAP_MAX, parsePerAccountMax } from "./claudeAccountsModel";
import { caError, caFieldLabel, caHint, caInput } from "./claudeAccountsStyles";

export function ClaudeSessionCapField({
  value,
  effectiveCap,
  busy,
  onCommit,
}: {
  value: number | undefined;
  effectiveCap: number | undefined;
  busy: boolean;
  onCommit: (max: number) => void;
}): ReactElement | null {
  const id = useId();
  const saved = value !== undefined && value > 0 ? value : 0;
  const [text, setText] = useState(String(saved));
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    setText(String(saved));
  }, [saved]);

  if (value === undefined) return null;

  const commit = (): void => {
    if (busy) return;
    const parsed = parsePerAccountMax(text);
    if (!parsed.ok) {
      setError(parsed.error);
      return;
    }
    setError(null);
    setText(String(parsed.value));
    if (parsed.value !== saved) onCommit(parsed.value);
  };

  const auto = saved === 0;
  return (
    <div>
      <label htmlFor={id} className={caFieldLabel}>
        Sessions per account (0 = auto)
      </label>
      <input
        id={id}
        type="number"
        inputMode="numeric"
        min={0}
        max={SESSION_CAP_MAX}
        step={1}
        value={text}
        disabled={busy}
        aria-invalid={error !== null}
        aria-describedby={`${id}-hint${error !== null ? ` ${id}-err` : ""}`}
        onChange={(e) => {
          setText(e.target.value);
        }}
        onBlur={commit}
        onKeyDown={(e) => {
          if (e.key === "Enter") {
            e.preventDefault();
            commit();
          }
        }}
        className={caInput}
      />
      <div id={`${id}-hint`} className={caHint}>
        The most live sessions that one account takes from a move or a failover. Range 0 to{" "}
        {SESSION_CAP_MAX}.{autoNowNote(auto, effectiveCap)}
      </div>
      {error !== null && (
        <div id={`${id}-err`} role="alert" className={caError}>
          {error}
        </div>
      )}
    </div>
  );
}

function autoNowNote(auto: boolean, effectiveCap: number | undefined): string {
  return auto && effectiveCap !== undefined && effectiveCap > 0 ? ` Auto now: ${effectiveCap}.` : "";
}

export function ClaudeAgentBudgetNote({
  budget,
}: {
  budget: ClaudeAgentBudgetSettings | undefined;
}): ReactElement | null {
  if (budget === undefined) return null;
  return (
    <div className={caHint}>
      {budget.enabled
        ? `Agent budget: ${budget.high} agents at ${budget.highPct}% left or more, ${budget.mid} at ${budget.lowPct}% or more, else ${budget.low}.`
        : "Agent budget: off."}
    </div>
  );
}
