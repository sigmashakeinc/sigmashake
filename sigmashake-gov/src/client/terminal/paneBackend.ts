export type PaneBackend = "subscription" | "anthropic" | "vertex";

export type PaneBilling = "pending" | "proven";

export interface PaneBackendInfo {
  readonly backend: PaneBackend;
  readonly model: string;
  readonly billing?: PaneBilling | undefined;
  readonly credential?: string | undefined;
}

export function parsePaneBilling(value: unknown): PaneBilling | undefined {
  return value === "pending" || value === "proven" ? value : undefined;
}

export function parsePaneBackend(value: unknown): PaneBackend | undefined {
  return value === "subscription" || value === "anthropic" || value === "vertex" ? value : undefined;
}

const MODEL_PATTERN = /^claude-([a-z]+)-(\d+)-(\d+)$/;
const GEMINI_PATTERN = /^gemini-(\d+)-([a-z]+)$/;

export function shortModelName(model: string): string {
  const gemini = GEMINI_PATTERN.exec(model);
  if (gemini !== null) {
    const name = gemini[2] ?? "";
    return `Gemini ${gemini[1] ?? ""} ${name.charAt(0).toUpperCase()}${name.slice(1)}`;
  }
  const match = MODEL_PATTERN.exec(model);
  if (match === null) return model;
  const family = match[1] ?? "";
  return `${family.charAt(0).toUpperCase()}${family.slice(1)} ${match[2] ?? ""}.${match[3] ?? ""}`;
}

export const ANTHROPIC_PENDING_LABEL = "Anthropic API (pending)";

function credentialSuffix(info: PaneBackendInfo): string {
  return info.credential === undefined || info.credential === "" ? "" : ` \u00b7 ${info.credential}`;
}

export function paneBackendLabel(info: PaneBackendInfo): string {
  if (info.backend === "subscription") return "Subscription";
  const suffix = credentialSuffix(info);
  if (info.backend === "anthropic") {
    return `${info.billing === "pending" ? ANTHROPIC_PENDING_LABEL : "Anthropic API"}${suffix}`;
  }
  return `${info.model === "" ? "Vertex" : `Vertex \u00b7 ${shortModelName(info.model)}`}${suffix}`;
}

function credentialTitleSuffix(info: PaneBackendInfo): string {
  return info.credential === undefined || info.credential === "" ? "" : `, credential ${info.credential}`;
}

export function paneBackendTitle(info: PaneBackendInfo): string {
  if (info.backend === "subscription") return "Inference backend: your Claude subscription";
  const suffix = credentialTitleSuffix(info);
  if (info.backend === "anthropic") {
    return info.billing === "pending"
      ? `Inference backend: Anthropic API is set for this window, but Claude Code has not confirmed API billing yet${suffix}`
      : `Inference backend: Anthropic API${suffix}`;
  }
  const model = info.model === "" ? "" : ` (${info.model})`;
  return `Inference backend: Vertex AI on Google Cloud${model}${suffix}`;
}

export function paneBackendInfoOf(row: {
  readonly inferenceBackend?: unknown;
  readonly inferenceModel?: unknown;
  readonly inferenceBilling?: unknown;
  readonly inferenceCredential?: unknown;
}): PaneBackendInfo | null {
  const backend = parsePaneBackend(row.inferenceBackend);
  if (backend === undefined) return null;
  const model = typeof row.inferenceModel === "string" ? row.inferenceModel : "";
  const billing = parsePaneBilling(row.inferenceBilling);
  const credential =
    typeof row.inferenceCredential === "string" && row.inferenceCredential !== "" ? row.inferenceCredential : undefined;
  return {
    backend,
    model,
    ...(billing === undefined ? {} : { billing }),
    ...(credential === undefined ? {} : { credential }),
  };
}

export function apiBackendName(backend: PaneBackend | undefined, billing?: PaneBilling): string {
  if (backend === "anthropic") return billing === "pending" ? ANTHROPIC_PENDING_LABEL : "Anthropic API";
  return "API";
}
