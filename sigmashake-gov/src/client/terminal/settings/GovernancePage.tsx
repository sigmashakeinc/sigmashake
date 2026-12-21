import { useCallback, useEffect, useState } from "react";
import { loadSsgEvalTerminal, setSsgEvalTerminal } from "../ssgEvalTerminal";
import { ErrorText, Hint, Setting, SwitchRow } from "./SettingsControls";

export function GovernancePage() {
  const [ssgEvalTerminal, setSsgEvalTerminalState] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    void loadSsgEvalTerminal().then((on) => {
      if (!cancelled) setSsgEvalTerminalState(on);
    });
    return () => {
      cancelled = true;
    };
  }, []);

  const onToggle = useCallback(async (on: boolean) => {
    setBusy(true);
    setError(null);
    setSsgEvalTerminalState(on);
    const ok = await setSsgEvalTerminal(on);
    if (!ok) {
      setError("Could not persist preference (prefs API unavailable)");
      setSsgEvalTerminalState(await loadSsgEvalTerminal());
    }
    setBusy(false);
  }, []);

  return (
    <div className="term-set-page">
      <Setting id="ssgEvalTerminal" label="Governance">
        <SwitchRow
          checked={ssgEvalTerminal}
          disabled={busy}
          onChange={(on) => {
            void onToggle(on);
          }}
        >
          Evaluate terminal commands with SSG
        </SwitchRow>
        <Hint>
          When on (default), Grok / Grok Bot Shell commands are SSG-evaluated fail-closed. When
          off, Shell/Bash passthrough for those clients only. Write, read and network rules stay
          enforced. CLI override: <code className="term-set-code">~/.sigmashake/ssg-eval-terminal</code>{" "}
          (<code className="term-set-code">on</code>/<code className="term-set-code">off</code>).
        </Hint>
        {error && <ErrorText>{error}</ErrorText>}
      </Setting>
    </div>
  );
}
