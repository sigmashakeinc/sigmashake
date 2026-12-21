import { continueOnApiTarget } from "./continueOnApi";
import { shortModelName } from "./paneBackend";
import type { InferenceCredential, InferenceState } from "./useInference";

export type PaneApiBackendId = "anthropic" | "vertex";

export interface PaneApiBackendChoice {
  readonly id: PaneApiBackendId;
  readonly usable: boolean;
  readonly reason: string | null;
  readonly restarts: boolean;
  readonly applies?: boolean | undefined;
  readonly credentialId?: string | undefined;
  readonly credentialLabel?: string | undefined;
  readonly keyLast4?: string | undefined;
  readonly model?: string | undefined;
}

export type PaneApiEnablePlan = "direct" | "continue" | "choose";

export const PANE_API_DEFAULT_GEMINI_MODEL = "gemini-4-neon";

const SETTINGS_POINTER = "Terminal settings > Inference";

const REASON_GLOBAL_OFF = `API use is turned off in ${SETTINGS_POINTER}.`;
const REASON_NOT_LOADED = "The inference settings are not loaded yet. Try again in a moment.";
const REASON_GEMINI_WINDOW = "This window runs Gemini. Open a Claude window to use Anthropic.";
const REASON_NOT_CLAUDE = "Only a Claude window can restart as Gemini.";
const REASON_NO_ANTHROPIC = `No Anthropic API key is ready. Add one in ${SETTINGS_POINTER}.`;
const REASON_VERTEX_API_KEY = `The Vertex AI entry uses an API key. Gemini does not support an API key. Change it to a service-account key file or gcloud login in ${SETTINGS_POINTER}.`;
const REASON_NO_VERTEX = `No Vertex AI credential is ready for Gemini. Add one in ${SETTINGS_POINTER} and turn it on.`;

function vertexReady(list: readonly InferenceCredential[]): InferenceCredential | undefined {
  return list
    .filter(
      (c) => c.kind === "vertex" && c.enabled && c.health.state === "ok" && !c.unsupportedAuth && !c.budgetBlocks,
    )
    .sort((a, b) => a.order - b.order)[0];
}

function vertexUsableChoice(pick: InferenceCredential, restarts: boolean): PaneApiBackendChoice {
  const model: string = pick.vertexModel;
  return {
    id: "vertex",
    usable: true,
    reason: null,
    restarts,
    credentialId: pick.id,
    credentialLabel: pick.label,
    model: model === "" ? PANE_API_DEFAULT_GEMINI_MODEL : model,
  };
}

function unusable(id: PaneApiBackendId, reason: string): PaneApiBackendChoice {
  return { id, usable: false, reason, restarts: id === "vertex" };
}

function anthropicChoice(inference: InferenceState | null, agent: string | undefined): PaneApiBackendChoice {
  if (agent === "gemini") return unusable("anthropic", REASON_GEMINI_WINDOW);
  if (inference === null) return unusable("anthropic", REASON_NOT_LOADED);
  const target = continueOnApiTarget(inference);
  if (target !== null) {
    return {
      id: "anthropic",
      usable: true,
      reason: null,
      restarts: false,
      credentialId: target.credentialId,
      credentialLabel: target.credentialLabel,
      keyLast4: target.keyLast4,
    };
  }
  return unusable("anthropic", inference.apiUsageEnabled ? REASON_NO_ANTHROPIC : REASON_GLOBAL_OFF);
}

function vertexChoice(inference: InferenceState | null, agent: string | undefined): PaneApiBackendChoice {
  return { ...vertexChoiceFor(inference, agent), applies: agent === "claude" || agent === "gemini" };
}

function vertexChoiceFor(inference: InferenceState | null, agent: string | undefined): PaneApiBackendChoice {
  const list = inference?.credentials ?? [];
  if (agent === "gemini") {
    const pick = vertexReady(list);
    if (pick !== undefined) return vertexUsableChoice(pick, false);
    return { ...unusable("vertex", inference === null ? REASON_NOT_LOADED : REASON_NO_VERTEX), restarts: false };
  }
  if (agent !== "claude") return unusable("vertex", REASON_NOT_CLAUDE);
  if (inference === null) return unusable("vertex", REASON_NOT_LOADED);
  if (!inference.apiUsageEnabled) return unusable("vertex", REASON_GLOBAL_OFF);
  const pick = vertexReady(list);
  if (pick !== undefined) return vertexUsableChoice(pick, true);
  const apiKeyEntry = list.some((c) => c.kind === "vertex" && c.enabled && c.unsupportedAuth);
  return unusable("vertex", apiKeyEntry ? REASON_VERTEX_API_KEY : REASON_NO_VERTEX);
}

export function paneApiBackendChoices(
  inference: InferenceState | null,
  agent: string | undefined,
): readonly [PaneApiBackendChoice, PaneApiBackendChoice] {
  return [anthropicChoice(inference, agent), vertexChoice(inference, agent)];
}

export function paneApiEnablePlan(
  choices: readonly [PaneApiBackendChoice, PaneApiBackendChoice],
  limited: boolean,
): PaneApiEnablePlan {
  const [anthropic, vertex] = choices;
  if (vertex.applies === true) return "choose";
  if (!anthropic.usable || vertex.usable) return "choose";
  return limited ? "continue" : "direct";
}

function named(text: string | undefined): string {
  return text === undefined || text === "" ? "" : text;
}

export function paneApiChoiceLabel(choice: PaneApiBackendChoice): string {
  const label = named(choice.credentialLabel);
  const labelPart = label === "" ? "" : ` · ${label}`;
  if (choice.id === "anthropic") {
    const last4 = named(choice.keyLast4);
    return `Anthropic (Claude)${labelPart}${last4 === "" ? "" : ` · key ending ${last4}`}`;
  }
  const model = named(choice.model);
  return `Vertex AI (Gemini)${labelPart}${model === "" ? "" : ` · ${shortModelName(model)}`}`;
}

export function paneApiVertexConfirmText(choice: PaneApiBackendChoice): string {
  const label = named(choice.credentialLabel);
  const model = named(choice.model);
  const credential = label === "" ? "the Vertex AI credential" : `the credential "${label}"`;
  const modelPart = model === "" ? "" : ` (${shortModelName(model)})`;
  return `Restart this window as Gemini on Vertex AI with ${credential}${modelPart}. The Claude conversation does not carry over to Gemini. Usage is billed to that Google Cloud project.`;
}

export function paneApiDirectNote(choice: PaneApiBackendChoice): string {
  const label = named(choice.credentialLabel);
  return `API usage is on: Anthropic (Claude)${label === "" ? "" : `, credential ${label}`}.`;
}
