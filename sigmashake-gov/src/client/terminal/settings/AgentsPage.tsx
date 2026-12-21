import { useEffect, useState } from "react";
import { csrfHeaders } from "../../lib/csrf";
import type { TerminalConfig } from "../keymap/types";
import { ClaudeAccountsPanel } from "../ClaudeAccountsPanel";
import type { ClaudeLoginLaunch } from "../claudeAccountsClient";
import { WorkingDirEditor } from "../chrome/WorkingDirChip";
import { CompletionSoundSettings } from "./CompletionSoundSettings";
import { ErrorText, Hint, Setting } from "./SettingsControls";
import { settingLabelId } from "./settingsModel";
import type { SimpleChange } from "./types";

interface AgentInfo {
  id: string;
  label: string;
  available: boolean;
  launch: string;
}

function useAgentList(): { agents: AgentInfo[]; loading: boolean; fetchError: string | null } {
  const [agents, setAgents] = useState<AgentInfo[]>([]);
  const [loading, setLoading] = useState(true);
  const [fetchError, setFetchError] = useState<string | null>(null);

  useEffect(() => {
    setLoading(true);
    setFetchError(null);
    fetch("/api/terminal/agents", { headers: { ...csrfHeaders() } })
      .then((r) => {
        if (!r.ok) throw new Error(`HTTP ${r.status}`);
        return r.json() as Promise<{ agents: AgentInfo[] }>;
      })
      .then((data) => {
        setAgents(data.agents ?? []);
        setLoading(false);
      })
      .catch((err: unknown) => {
        setFetchError(String(err));
        setLoading(false);
      });
  }, []);
  return { agents, loading, fetchError };
}

function defaultAgentSetting(
  state: { agents: AgentInfo[]; loading: boolean; fetchError: string | null },
  currentAgent: string,
  onSimpleChange: SimpleChange,
) {
  const { agents, loading, fetchError } = state;
  return (
    <Setting
      id="defaultAgent"
      label="Default agent"
      hint={
        <>
          Choose an agent to auto-launch in the focused session when you click &quot;Start
          agent&quot; or fire the <code className="term-set-code">sigmashake:agent-launch</code>{" "}
          event. The agent command goes through the governed PTY, the same as typed input.
          {currentAgent !== "none" && (
            <>
              {" "}
              The agent is <strong>never</strong> launched automatically on session start. If the
              agent binary is not found at launch time, the terminal shows a &quot;not
              found&quot; notice and keeps the plain shell open.
            </>
          )}
        </>
      }
    >
      {loading && <Hint>Loading agents…</Hint>}
      {fetchError && <ErrorText>Could not fetch agents: {fetchError}</ErrorText>}
      {!loading && (
        <select
          className="ss-select"
          aria-labelledby={settingLabelId("defaultAgent")}
          value={currentAgent}
          onChange={(e) => onSimpleChange("defaultAgent", e.target.value)}
        >
          <option value="none">None (plain shell)</option>
          {agents.map((a) => (
            <option key={a.id} value={a.id} disabled={!a.available}>
              {a.label}
              {!a.available ? " — not installed" : " — available"}
            </option>
          ))}
        </select>
      )}
    </Setting>
  );
}

function shellSetting(config: TerminalConfig, onSimpleChange: SimpleChange) {
  return (
    <Setting
      id="shell"
      label="Shell"
      hint="Auto picks the best governed shell for your OS. cmd.exe cannot be governed and will be refused (fail-closed)."
    >
      <select
        className="ss-select"
        aria-labelledby={settingLabelId("shell")}
        value={config.shell ?? ""}
        onChange={(e) => onSimpleChange("shell", e.target.value)}
      >
        <option value="">Auto (default)</option>
        <option value="pwsh">PowerShell Core (pwsh)</option>
        <option value="powershell">Windows PowerShell (powershell)</option>
        <option value="cmd">cmd.exe</option>
        <option value="bash">bash</option>
        <option value="zsh">zsh</option>
      </select>
    </Setting>
  );
}

function defaultCwdSetting(config: TerminalConfig, onSimpleChange: SimpleChange) {
  return (
    <Setting id="defaultCwd" label="Default folder for new sessions">
      <WorkingDirEditor
        value={config.defaultCwd ?? ""}
        onSave={(path) => onSimpleChange("defaultCwd", path)}
        labelledBy={settingLabelId("defaultCwd")}
      />
    </Setting>
  );
}

function agentListSetting(
  state: { agents: AgentInfo[]; loading: boolean; fetchError: string | null },
  currentAgent: string,
) {
  const { agents, loading, fetchError } = state;
  return (
    <Setting id="agentList" label="Agents">
      {!loading && agents.length > 0 && (
        <ul className="ss-members" aria-labelledby={settingLabelId("agentList")}>
          {agents.map((a) => (
            <li
              key={a.id}
              className="ss-member"
              data-selected={currentAgent === a.id ? "" : undefined}
            >
              <span
                className={`ss-presence ${a.available ? "ss-presence--online" : "ss-presence--offline"}`}
                aria-hidden="true"
              />
              <span className="ss-member-name">{a.label}</span>
              <code className="term-set-code">{a.launch}</code>
              <span className="ss-member-meta">
                {a.available ? "available" : "not installed"}
              </span>
            </li>
          ))}
        </ul>
      )}
      {loading && <Hint>Loading agents…</Hint>}
      {!loading && agents.length === 0 && !fetchError && (
        <Hint>
          No agents registered. The daemon endpoint{" "}
          <code className="term-set-code">/api/terminal/agents</code> returned an empty list.
        </Hint>
      )}
    </Setting>
  );
}

export function AgentsPage({
  config,
  onSimpleChange,
  onClaudeSignIn,
}: {
  config: TerminalConfig;
  onSimpleChange: SimpleChange;
  onClaudeSignIn: ((login: ClaudeLoginLaunch) => void) | undefined;
}) {
  const state = useAgentList();
  const currentAgent = config.defaultAgent ?? "none";

  return (
    <div className="term-set-page">
      {defaultAgentSetting(state, currentAgent, onSimpleChange)}

      {shellSetting(config, onSimpleChange)}

      {defaultCwdSetting(config, onSimpleChange)}

      {agentListSetting(state, currentAgent)}

      <CompletionSoundSettings />

      {onClaudeSignIn !== undefined && (
        <section className="term-set-block" data-setting="claudeAccounts">
          <ClaudeAccountsPanel onOpenLoginSession={onClaudeSignIn} />
        </section>
      )}
    </div>
  );
}
