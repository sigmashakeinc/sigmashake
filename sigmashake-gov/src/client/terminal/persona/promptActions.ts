import type { ApiResult } from "../apiResult";
import type { LogKind } from "./chatLogStore";
import { failureText, type Decision } from "./personaApi";
import { alertText, isWaiting, type PersonaApprove, type PersonaSession } from "./personaModel";

export const CHANGED_LINE = "That prompt changed. Nothing was sent.";

const HELD_PANE_STATUS: ReadonlySet<number> = new Set([404, 422, 423]);

export interface PromptDeps {
  current: (id: string) => PersonaSession | undefined;
  decideAsk: (id: string, attentionKey: string, decision: Decision) => Promise<ApiResult<unknown>>;
  answerHeld: (id: string, approve: PersonaApprove, decision: Decision) => Promise<ApiResult<unknown>>;
  refresh: () => void;
  post: (kind: LogKind, text: string, sessionId?: string, key?: string) => void;
  markNative: (key: string) => void;
}

async function answerSsgAsk(deps: PromptDeps, s: PersonaSession, seenKey: string, decision: Decision): Promise<void> {
  const r = await deps.decideAsk(s.id, seenKey, decision);
  deps.refresh();
  if (r.kind === "success") {
    deps.post("bot", `${decision === "allow" ? "Allowed" : "Blocked"}: ${s.title}.`);
  } else if (r.kind === "http" && r.status === 409) {
    deps.post("bot", "That prompt changed. I refreshed the list.");
  } else if (r.kind === "http" && r.status === 422) {
    deps.markNative(seenKey);
    deps.post("bot", `The prompt of ${s.title} is not an SSG ask. Use the choices of the prompt.`);
  } else {
    deps.post("error", failureText(r, "The answer"));
  }
}

async function answerHeld(deps: PromptDeps, s: PersonaSession, seenKey: string, decision: Decision): Promise<void> {
  if (s.approve === null) return;
  const r = await deps.answerHeld(s.id, s.approve, decision);
  deps.refresh();
  if (r.kind === "success") {
    deps.post("bot", `${decision === "allow" ? "Allowed once" : "Blocked"}: ${s.title}.`);
  } else if (r.kind === "http" && r.status === 409) {
    deps.post("bot", "That prompt changed. I refreshed the list.");
  } else if (r.kind === "http" && HELD_PANE_STATUS.has(r.status)) {
    deps.markNative(seenKey);
    deps.post("bot", `The daemon cannot answer the prompt of ${s.title}. Use the choices of the prompt.`);
  } else {
    deps.post("error", failureText(r, "The answer"));
  }
}

function sameWaiting(s: PersonaSession | undefined, seenKey: string): s is PersonaSession {
  return s !== undefined && seenKey !== "" && isWaiting(s) && s.attentionKey === seenKey;
}

export async function answerPrompt(
  deps: PromptDeps,
  id: string,
  seenKey: string,
  decision: Decision,
  native: boolean,
): Promise<void> {
  const s = deps.current(id);
  if (!sameWaiting(s, seenKey)) {
    deps.refresh();
    deps.post("bot", CHANGED_LINE);
    return;
  }
  const kind = native ? undefined : s.approve?.kind;
  if (kind === "ssg-ask") return answerSsgAsk(deps, s, seenKey, decision);
  if (kind === "held-once") return answerHeld(deps, s, seenKey, decision);
  deps.post("alert", alertText(s), s.id, s.attentionKey);
}
