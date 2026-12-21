import type { TerminalConfig } from "./keymap/types";
import type { MuxAction } from "./keymap/types";
import { isBrowserReservedChord } from "./keymap/capture";
import { getLeaderChord, actionShortcut } from "./prefixHud";
import { setLeaderChord, setActionChord, setAgentPath } from "./config";
import { LEADER_PRESET_ACTIONS } from "./leaderControlHelpers";

export const WIZARD_DONE_FLAG = "ssg-terminal-kb-wizard-done";

export interface AgentInfo {
  id: string;
  label: string;
  available: boolean;
  launch: string;
}

export interface AgentResolveResult {
  id: string;
  available: boolean;
  launch: string;
  resolvedPath: string;
}

export type WizardStepKind = "leader" | "action" | "agent";

export interface WizardStep {
  kind: WizardStepKind;
  action?: MuxAction;
  title: string;
  explanation: string;
  currentChord: string | null;
}

const ACTION_EXPLANATIONS: Record<string, string> = {
  "new-window":  "Opens a new terminal window (tab) in the multiplexer.",
  "split-h":     "Splits the current pane horizontally, adding a new pane to the right.",
  "split-v":     "Splits the current pane vertically, adding a new pane below.",
  "next-window": "Cycles forward to the next window in the window list.",
  "prev-window": "Cycles backward to the previous window in the window list.",
};

function actionExplanation(action: MuxAction): string {
  return ACTION_EXPLANATIONS[action] ?? `Triggers the "${action}" multiplexer action.`;
}

export const AGENT_WIZARD_STEP: WizardStep = {
  kind: "agent",
  title: "Default agent",
  explanation:
    "Choose the AI coding agent that launches when you open a new terminal session. " +
    "Claude Code (`claude`) is the default. If the chosen agent is not installed, " +
    "you can provide a custom path to its binary.",
  currentChord: null,
};

export function buildWizardSteps(cfg: TerminalConfig): WizardStep[] {
  const leaderChord = getLeaderChord(cfg);

  const leaderStep: WizardStep = {
    kind: "leader",
    title: "Leader key",
    explanation:
      "The leader (prefix) key is pressed first before every SigmaShake Terminal shortcut. " +
      "Choose a key combination that is easy to reach and not intercepted by your browser.",
    currentChord: leaderChord,
  };

  const actionSteps: WizardStep[] = LEADER_PRESET_ACTIONS.map((lpa) => ({
    kind: "action",
    action: lpa.action,
    title: lpa.label,
    explanation: actionExplanation(lpa.action),
    currentChord: actionShortcut(cfg, lpa.action),
  }));

  return [leaderStep, ...actionSteps, AGENT_WIZARD_STEP];
}

export interface ValidationResult {
  ok: boolean;
  error?: string;
}

export function validateStepChord(
  step: WizardStep,
  chord: string,
): ValidationResult {
  if (!chord || chord.trim() === "") {
    return { ok: false, error: "No key captured — try again." };
  }

  if (step.kind === "leader") {
    if (isBrowserReservedChord(chord)) {
      return {
        ok: false,
        error: `"${chord}" is reserved by the browser and cannot be intercepted.`,
      };
    }
    const hasModifier = /^[CMSD]-/.test(chord);
    if (!hasModifier) {
      return {
        ok: false,
        error: "The leader must include a modifier (Ctrl, Alt, Shift, or Meta).",
      };
    }
    return { ok: true };
  }

  const bareModifierOnly = /^[CMSD]-$/.test(chord);
  if (bareModifierOnly) {
    return {
      ok: false,
      error: "Incomplete chord — include a key after the modifier.",
    };
  }

  return { ok: true };
}

export function chordMatchesStep(
  step: WizardStep,
  cfg: TerminalConfig,
  capturedChord: string,
): boolean {
  if (step.kind === "leader") {
    const leader = getLeaderChord(cfg);
    return leader !== null && leader === capturedChord;
  }

  if (!step.action) return false;
  const prefixKm = cfg.keymaps.find((km) => km.mode === "prefix");
  if (!prefixKm) return false;
  const binding = prefixKm.bindings.find((b) => b.action === step.action);
  if (!binding || binding.sequence.length === 0) return false;
  return binding.sequence[0] === capturedChord;
}

export function applyStep(
  cfg: TerminalConfig,
  step: WizardStep,
  chord: string,
): TerminalConfig {
  if (step.kind === "leader") {
    return setLeaderChord(cfg, chord);
  }
  if (step.kind === "action" && step.action) {
    return setActionChord(cfg, step.action, chord);
  }
  return cfg;
}

export function applyAgentStep(
  cfg: TerminalConfig,
  agentId: string,
  customPath: string,
): TerminalConfig {
  const withAgent = { ...cfg, defaultAgent: agentId };
  return setAgentPath(withAgent, agentId, customPath);
}
