import type { KeyboardEvent as ReactKeyboardEvent, ReactElement, ReactNode } from "react";
import { csrfHeaders } from "../lib/csrf";
import type { TerminalConfig } from "./keymap/types";
import { resetToPreset } from "./config";
import { prettyChord } from "./prefixHud";
import { LEADER_QUICK_PICKS } from "./leaderControlHelpers";
import {
  buildWizardSteps,
  validateStepChord,
  applyStep,
  applyAgentStep,
  AGENT_WIZARD_STEP,
  type WizardStep,
  type AgentInfo,
  type AgentResolveResult,
} from "./wizardSteps";

export type PracticePhase =
  | { state: "idle" }
  | { state: "waiting" }
  | { state: "ok" }
  | { state: "retry" };

export type StepPhase = {
  kind: "step";
  stepIdx: number;
  capturing: boolean;
  captureError: string | null;
  practice: PracticePhase;
};

export type Phase = { kind: "reset" } | StepPhase | { kind: "done" };

export function stepPhase(
  stepIdx: number,
  capturing: boolean,
  captureError: string | null,
  practice: PracticePhase,
): StepPhase {
  return { kind: "step", stepIdx, capturing, captureError, practice };
}

export interface AgentStepState {
  agentList: AgentInfo[];
  agentListLoading: boolean;
  selectedAgentId: string;
  setSelectedAgentId: (id: string) => void;
  customPath: string;
  setCustomPath: (path: string) => void;
  resolveResult: AgentResolveResult | null;
  setResolveResult: (result: AgentResolveResult | null) => void;
  resolveLoading: boolean;
  setResolveLoading: (loading: boolean) => void;
  resolveError: string | null;
  setResolveError: (message: string | null) => void;
}

export interface WizardCtx {
  working: TerminalConfig;
  setWorking: (cfg: TerminalConfig) => void;
  steps: WizardStep[];
  setPhase: (phase: Phase) => void;
  goToStep: (idx: number) => void;
  goNext: (currentIdx: number) => void;
  goBack: (currentIdx: number) => void;
  exitHandlers: { dismiss(): void; complete(): void };
  handleSave: () => void;
  handleCaptureKeyDown: (e: ReactKeyboardEvent, step: WizardStep, stepIdx: number) => void;
  handlePracticeKeyDown: (e: ReactKeyboardEvent, step: WizardStep, stepIdx: number) => void;
  setConfirmClose: (confirm: boolean) => void;
  agent: AgentStepState;
}

export const DEFAULT_AGENT_ID = "claude";

function AgentBadge({ available }: { available: boolean }) {
  return (
    <span className="term-wiz-badge">
      <span
        className={`ss-presence ${available ? "ss-presence--online" : "ss-presence--offline"}`}
        aria-hidden="true"
      />
      {available ? "installed" : "not found"}
    </span>
  );
}

function WizardHeader({ title, stepLabel }: { title: string; stepLabel?: string }) {
  return (
    <div className="ss-modal-header">
      <span>
        SigmaShake Terminal <span className="term-set-muted">{title}</span>
      </span>
      {stepLabel && <span className="term-set-hint">{stepLabel}</span>}
    </div>
  );
}

function ChordChip({ chord }: { chord: string }) {
  return <kbd className="ss-kbd">{prettyChord(chord)}</kbd>;
}

const RESET_PRESETS: Array<{ name: string; label: string; description: string }> = [
  {
    name: "colemak-tmux",
    label: "Colemak-tmux",
    description: "Ctrl+Space prefix, Colemak pane navigation (h/n/e/i), recommended for Colemak users.",
  },
  {
    name: "tmux",
    label: "tmux",
    description: "Classic C-b prefix with standard tmux key assignments.",
  },
  {
    name: "ghostty",
    label: "Ghostty",
    description: "Direct Ctrl+Shift+* bindings, no prefix needed.",
  },
];

export function renderReset(ctx: WizardCtx): ReactElement {
  return (
    <>
      <WizardHeader title="keybinding setup" />
      <div className="ss-modal-body term-wiz-body">
        <p className="term-wiz-text">
          Welcome to the SigmaShake Terminal keybinding wizard. Walk through each shortcut
          step-by-step, practice pressing them, and finish with a saved config.
        </p>
        <p className="term-wiz-text">
          Start from a preset, or keep your current bindings and tweak them.
        </p>

        <div className="term-wiz-presets">
          {RESET_PRESETS.map((p) => (
            <button
              key={p.name}
              className="ss-btn ss-btn--secondary term-wiz-preset"
              onClick={() => {
                const base = resetToPreset(p.name as "tmux" | "ghostty" | "colemak-tmux");
                ctx.setWorking(base);
                ctx.goToStep(0);
              }}
              type="button"
            >
              <span className="term-wiz-preset-label">{p.label}</span>
              <span className="term-wiz-preset-desc">{p.description}</span>
            </button>
          ))}
        </div>
      </div>
      <div className="ss-modal-footer">
        <button
          className="ss-btn ss-btn--danger"
          onClick={() => ctx.exitHandlers.dismiss()}
          type="button"
        >
          Cancel
        </button>
        <button
          className="ss-btn ss-btn--secondary"
          onClick={() => { ctx.goToStep(0); }}
          type="button"
        >
          Tweak my current bindings
        </button>
      </div>
    </>
  );
}

function leaderQuickPicks(
  ctx: WizardCtx,
  step: WizardStep,
  p: StepPhase,
): ReactNode {
  if (step.kind !== "leader" || p.capturing) return null;
  return (
    <div className="term-set-field">
      <span className="ss-label">Quick picks</span>
      <div className="term-set-inline">
        {LEADER_QUICK_PICKS.map((qp) => (
          <button
            key={qp.chord}
            className="ss-btn ss-btn--sm ss-btn--secondary"
            onClick={() => {
              const validation = validateStepChord(step, qp.chord);
              if (validation.ok) {
                const next = applyStep(ctx.working, step, qp.chord);
                ctx.setWorking(next);
                ctx.setPhase(stepPhase(p.stepIdx, false, null, { state: "waiting" }));
              }
            }}
            type="button"
          >
            {qp.label}
          </button>
        ))}
      </div>
    </div>
  );
}

function captureStartButton(ctx: WizardCtx, step: WizardStep, p: StepPhase): ReactNode {
  if (p.capturing || p.practice.state !== "idle") return null;
  return (
    <div>
      <button
        className="ss-btn ss-btn--secondary"
        onClick={() => ctx.setPhase(stepPhase(p.stepIdx, true, null, { state: "idle" }))}
        type="button"
      >
        {step.kind === "leader" ? "Press a combination to set leader…" : "Set a different key…"}
      </button>
    </div>
  );
}

function captureZone(ctx: WizardCtx, step: WizardStep, p: StepPhase): ReactNode {
  if (!p.capturing) return null;
  return (
    <div
      className="term-wiz-zone ss-input"
      tabIndex={0}
      onKeyDown={(e) => ctx.handleCaptureKeyDown(e, step, p.stepIdx)}
      ref={(el) => el?.focus()}
      aria-label="Press the key combination you want to use"
    >
      <span>Press a key combination now…</span>
      {p.captureError && <span className="term-set-error">{p.captureError}</span>}
      <button
        className="ss-btn ss-btn--sm ss-btn--danger"
        onClick={() => ctx.setPhase(stepPhase(p.stepIdx, false, null, { state: "idle" }))}
        type="button"
      >
        Cancel
      </button>
    </div>
  );
}

function practiceZone(ctx: WizardCtx, step: WizardStep, p: StepPhase): ReactNode {
  switch (p.practice.state) {
    case "waiting":
      return (
        <div
          key="waiting"
          className="term-wiz-zone ss-input"
          tabIndex={0}
          onKeyDown={(e) => ctx.handlePracticeKeyDown(e, step, p.stepIdx)}
          ref={(el) => el?.focus()}
          aria-live="polite"
          aria-label="Practice: press the key you just set"
        >
          <span>Practice: press it now to confirm</span>
        </div>
      );
    case "ok":
      return (
        <p key="ok" className="term-wiz-ok" role="status">
          Confirmed — binding is set.
        </p>
      );
    case "retry":
      return (
        <div
          key="retry"
          className="term-wiz-zone term-wiz-zone--retry ss-input"
          tabIndex={0}
          onKeyDown={(e) => ctx.handlePracticeKeyDown(e, step, p.stepIdx)}
          ref={(el) => el?.focus()}
          aria-live="polite"
          aria-label="Retry: press the key again"
        >
          <span>That did not match — try again</span>
        </div>
      );
    case "idle":
      return null;
  }
}

function stepFooter(ctx: WizardCtx, p: StepPhase): ReactElement {
  const { stepIdx, capturing, practice } = p;
  return (
    <div className="ss-modal-footer">
      <button className="ss-btn ss-btn--ghost" onClick={() => ctx.goBack(stepIdx)} type="button">
        Back
      </button>
      {practice.state === "idle" && !capturing && (
        <button className="ss-btn ss-btn--secondary" onClick={() => ctx.goNext(stepIdx)} type="button">
          Keep
        </button>
      )}
      {(practice.state === "ok" || practice.state === "idle" || practice.state === "retry") && !capturing && (
        <button className="ss-btn ss-btn--primary" onClick={() => ctx.goNext(stepIdx)} type="button">
          {stepIdx + 1 < ctx.steps.length ? "Next" : "Review"}
        </button>
      )}
    </div>
  );
}

export function renderStep(ctx: WizardCtx, p: StepPhase): ReactNode {
  const { stepIdx } = p;
  const step = ctx.steps[stepIdx];
  if (!step) return null;

  if (step.kind === "agent") {
    return renderAgentStep(ctx, stepIdx);
  }

  const stepLabel = `Step ${stepIdx + 1} / ${ctx.steps.length}`;

  return (
    <>
      <WizardHeader title="keybinding setup" stepLabel={stepLabel} />
      <div className="ss-modal-body term-wiz-body">
        <div>
          <h3 className="term-wiz-step-title">{step.title}</h3>
          <p className="term-wiz-text">{step.explanation}</p>
        </div>

        <div className="term-set-inline">
          <span className="ss-label term-wiz-inline-label">current</span>
          {step.currentChord ? (
            <ChordChip chord={step.currentChord} />
          ) : (
            <span className="term-set-muted">unset</span>
          )}
        </div>

        {leaderQuickPicks(ctx, step, p)}

        {captureStartButton(ctx, step, p)}
        {captureZone(ctx, step, p)}

        {practiceZone(ctx, step, p)}
      </div>

      {stepFooter(ctx, p)}
    </>
  );
}

async function resolveCustomPath(agent: AgentStepState): Promise<void> {
  if (!agent.customPath.trim()) return;
  agent.setResolveLoading(true);
  agent.setResolveError(null);
  agent.setResolveResult(null);
  try {
    const resp = await fetch("/api/terminal/agents/resolve", {
      method: "POST",
      headers: { "Content-Type": "application/json", ...csrfHeaders() },
      body: JSON.stringify({ id: agent.selectedAgentId, path: agent.customPath.trim() }),
    });
    if (!resp.ok) {
      agent.setResolveError(`Server returned ${resp.status}.`);
      return;
    }
    const result = await resp.json() as AgentResolveResult;
    agent.setResolveResult(result);
  } catch {
    agent.setResolveError("Could not reach the resolve endpoint.");
  } finally {
    agent.setResolveLoading(false);
  }
}

function commitAgentChoice(ctx: WizardCtx): void {
  const { agent } = ctx;
  const path = (agent.resolveResult?.available ? agent.resolveResult.resolvedPath : agent.customPath).trim();
  ctx.setWorking(applyAgentStep(ctx.working, agent.selectedAgentId, path));
}

function selectAgent(ctx: WizardCtx, id: string): void {
  const { agent } = ctx;
  agent.setSelectedAgentId(id);
  agent.setCustomPath(ctx.working.agentPaths?.[id] ?? "");
  agent.setResolveResult(null);
  agent.setResolveError(null);
}

function defaultAgentRow(ctx: WizardCtx): ReactElement {
  const { agent } = ctx;
  return (
    <div className="term-set-field">
      <span className="ss-label">Default</span>
      <label className="term-wiz-radio-row">
        <input
          type="radio"
          name="agent"
          className="ss-input term-wiz-radio"
          value={DEFAULT_AGENT_ID}
          checked={agent.selectedAgentId === DEFAULT_AGENT_ID}
          onChange={() => selectAgent(ctx, DEFAULT_AGENT_ID)}
        />
        <span>Claude Code</span>
        <code className="term-set-code">claude</code>
        {agent.agentListLoading ? null : (
          <AgentBadge available={agent.agentList.find((a) => a.id === DEFAULT_AGENT_ID)?.available ?? false} />
        )}
      </label>
    </div>
  );
}

function alternativeAgents(ctx: WizardCtx): ReactNode {
  const { agent } = ctx;
  const availableAlternatives = agent.agentList.filter(
    (a) => a.id !== DEFAULT_AGENT_ID && a.available,
  );
  if (availableAlternatives.length === 0) return null;
  return (
    <div className="term-set-field">
      <span className="ss-label">Other installed agents</span>
      {availableAlternatives.map((a) => (
        <label key={a.id} className="term-wiz-radio-row">
          <input
            type="radio"
            name="agent"
            className="ss-input term-wiz-radio"
            value={a.id}
            checked={agent.selectedAgentId === a.id}
            onChange={() => selectAgent(ctx, a.id)}
          />
          <span>{a.label}</span>
          <code className="term-set-code">{a.id}</code>
          <AgentBadge available={true} />
        </label>
      ))}
    </div>
  );
}

function resolveFeedback(agent: AgentStepState): ReactElement {
  const { resolveResult, resolveError } = agent;
  return (
    <>
      {resolveResult &&
        (resolveResult.available ? (
          <p className="term-wiz-ok" role="status">
            Found: <code className="term-set-code">{resolveResult.resolvedPath}</code>
          </p>
        ) : (
          <p className="term-set-error" role="alert">
            Binary not executable at that path.
          </p>
        ))}
      {resolveError && (
        <p className="term-set-error" role="alert">
          {resolveError}
        </p>
      )}
    </>
  );
}

function customPathField(ctx: WizardCtx): ReactElement {
  const { agent } = ctx;
  const { selectedAgentId, customPath, resolveLoading } = agent;
  return (
    <div className="term-set-field">
      <span className="ss-label">Custom binary path</span>
      <p className="term-set-hint">
        <code className="term-set-code">{selectedAgentId}</code> was not found on PATH. Enter
        the full path to its binary:
      </p>
      <div className="term-set-inline">
        <input
          type="text"
          value={customPath}
          onChange={(e) => {
            agent.setCustomPath(e.target.value);
            agent.setResolveResult(null);
            agent.setResolveError(null);
          }}
          placeholder="/usr/local/bin/claude"
          className="ss-input term-set-mono term-set-grow"
          aria-label={`Custom binary path for ${selectedAgentId}`}
        />
        <button
          className="ss-btn ss-btn--secondary"
          onClick={() => { void resolveCustomPath(agent); }}
          disabled={!customPath.trim() || resolveLoading}
          type="button"
        >
          {resolveLoading ? "Checking…" : "Verify"}
        </button>
      </div>

      {resolveFeedback(agent)}
    </div>
  );
}

export function renderAgentStep(ctx: WizardCtx, stepIdx: number): ReactElement {
  const { agent } = ctx;
  const stepLabel = `Step ${stepIdx + 1} / ${ctx.steps.length}`;

  const selectedInfo = agent.agentList.find((a) => a.id === agent.selectedAgentId);
  const isAvailable = selectedInfo?.available ?? (agent.selectedAgentId === DEFAULT_AGENT_ID ? undefined : false);
  const showCustomPath = isAvailable === false;

  return (
    <>
      <WizardHeader title="keybinding setup" stepLabel={stepLabel} />
      <div className="ss-modal-body term-wiz-body">
        <div>
          <h3 className="term-wiz-step-title">{AGENT_WIZARD_STEP.title}</h3>
          <p className="term-wiz-text">{AGENT_WIZARD_STEP.explanation}</p>
        </div>

        {defaultAgentRow(ctx)}

        {alternativeAgents(ctx)}

        {agent.agentListLoading && <p className="term-set-hint">Checking installed agents…</p>}

        {showCustomPath && customPathField(ctx)}
      </div>

      <div className="ss-modal-footer">
        <button className="ss-btn ss-btn--ghost" onClick={() => ctx.goBack(stepIdx)} type="button">
          Back
        </button>
        <button
          className="ss-btn ss-btn--primary"
          onClick={() => {
            commitAgentChoice(ctx);
            ctx.goNext(stepIdx);
          }}
          type="button"
        >
          {stepIdx + 1 < ctx.steps.length ? "Next" : "Review"}
        </button>
      </div>
    </>
  );
}

export function renderDone(ctx: WizardCtx): ReactElement {
  const newSteps = buildWizardSteps(ctx.working);

  return (
    <>
      <WizardHeader title="keybinding setup — summary" />
      <div className="ss-modal-body term-wiz-body">
        <p className="term-wiz-text">
          Your keybindings are ready. Click <strong>Save &amp; finish</strong> to apply them, or go
          back to adjust any step.
        </p>

        <table className="term-wiz-table" aria-label="Configured keybindings">
          <thead>
            <tr>
              <th scope="col">Binding</th>
              <th scope="col">Shortcut</th>
            </tr>
          </thead>
          <tbody>
            {newSteps.map((s, i) => (
              <tr key={i}>
                <td>{s.title}</td>
                <td>
                  {s.currentChord ? (
                    <kbd className="ss-kbd">{s.currentChord}</kbd>
                  ) : (
                    <span className="term-set-muted">unset</span>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <div className="ss-modal-footer">
        <button className="ss-btn ss-btn--ghost" onClick={() => ctx.goToStep(ctx.steps.length - 1)} type="button">
          Back
        </button>
        <button className="ss-btn ss-btn--primary" onClick={ctx.handleSave} type="button">
          Save &amp; finish
        </button>
      </div>
    </>
  );
}

export function renderConfirmClose(ctx: WizardCtx): ReactElement {
  return (
    <>
      <WizardHeader title="discard changes?" />
      <div className="ss-modal-body term-wiz-body">
        <p className="term-wiz-text">Close without saving? Your changes will be discarded.</p>
      </div>
      <div className="ss-modal-footer">
        <button className="ss-btn ss-btn--secondary" onClick={() => ctx.setConfirmClose(false)} type="button">
          Keep editing
        </button>
        <button className="ss-btn ss-btn--danger" onClick={() => ctx.exitHandlers.dismiss()} type="button">
          Discard &amp; close
        </button>
      </div>
    </>
  );
}
