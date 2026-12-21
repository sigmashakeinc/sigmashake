import { useEffect, useId, useState, type ReactElement } from "react";
import {
  SPREAD_ABOVE_DEFAULT_PCT,
  SPREAD_ABOVE_MAX_PCT,
  SPREAD_ABOVE_MIN_PCT,
  parseSpreadAbovePct,
} from "./claudeAccountsModel";
import { caError, caFieldLabel, caHint, caInput } from "./claudeAccountsStyles";

export function ClaudeSpreadField({
  value,
  busy,
  onCommit,
}: {
  value: number | undefined;
  busy: boolean;
  onCommit: (pct: number) => void;
}): ReactElement {
  const id = useId();
  const saved = value !== undefined && value > 0 ? value : SPREAD_ABOVE_DEFAULT_PCT;
  const [text, setText] = useState(String(saved));
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    setText(String(saved));
  }, [saved]);

  const commit = (): void => {
    if (busy) return;
    const parsed = parseSpreadAbovePct(text);
    if (!parsed.ok) {
      setError(parsed.error);
      return;
    }
    setError(null);
    setText(String(parsed.value));
    if (parsed.value !== saved) onCommit(parsed.value);
  };

  return (
    <div>
      <label htmlFor={id} className={caFieldLabel}>
        Spread sessions above (% of the 5-hour window)
      </label>
      <input
        id={id}
        type="number"
        inputMode="numeric"
        min={SPREAD_ABOVE_MIN_PCT}
        max={SPREAD_ABOVE_MAX_PCT}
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
        An account with more 5-hour use than this value moves its idle sessions to another account.
        Range {SPREAD_ABOVE_MIN_PCT} to {SPREAD_ABOVE_MAX_PCT}. Default {SPREAD_ABOVE_DEFAULT_PCT}.
      </div>
      {error !== null && (
        <div id={`${id}-err`} role="alert" className={caError}>
          {error}
        </div>
      )}
    </div>
  );
}
