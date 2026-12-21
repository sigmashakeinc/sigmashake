import { useState, type ReactElement } from "react";
import {
  answerHeld,
  plainYesDigit,
  pinnedPrompts,
  refreshHeld,
  useHeldDialogs,
  type AnswerOutcome,
  type EmergencyState,
  type HeldDialog,
  type PinnedPrompt,
} from "../emergency";
import "./emergency.css";

export interface PinnedPromptItem {
  prompt: PinnedPrompt;
  name: string;
  busy: boolean;
  error: string | null;
  notice: string | null;
}

export interface PinnedPromptsViewProps {
  items: readonly PinnedPromptItem[];
  onApprove: (sessionId: string) => void;
  onDecline: (sessionId: string) => void;
  onAnswerInPane: (sessionId: string) => void;
}

function promptText(held: HeldDialog | null): string {
  if (held === null) return "";
  return held.command !== null && held.command !== "" ? held.command : held.excerpt;
}

function approveBlocked(held: HeldDialog): boolean {
  return held.declineOnly || plainYesDigit(held) === null;
}

function PaneButton({ name, onClick }: { name: string; onClick: () => void }): ReactElement {
  return (
    <button
      type="button"
      className="term-emergency-btn"
      data-testid="emergency-answer-in-pane"
      aria-label={`Answer in pane for ${name}`}
      onClick={onClick}
    >
      Answer in pane
    </button>
  );
}

function AnswerButtons({
  item,
  held,
  props,
}: {
  item: PinnedPromptItem;
  held: HeldDialog;
  props: PinnedPromptsViewProps;
}): ReactElement {
  const id = item.prompt.sessionId;
  const blocked = approveBlocked(held);
  return (
    <>
      <button
        type="button"
        className="term-emergency-btn"
        data-testid="emergency-approve"
        aria-label={`Approve the prompt in ${item.name}`}
        disabled={item.busy || blocked}
        title={blocked ? "Approve is off: a person must answer in the pane" : "Approve this prompt once"}
        onClick={() => props.onApprove(id)}
      >
        Approve
      </button>
      <button
        type="button"
        className="term-emergency-btn"
        data-testid="emergency-decline"
        aria-label={`Decline the prompt in ${item.name}`}
        disabled={item.busy}
        title="Decline this prompt"
        onClick={() => props.onDecline(id)}
      >
        Decline
      </button>
      {blocked && <PaneButton name={item.name} onClick={() => props.onAnswerInPane(id)} />}
    </>
  );
}

function PromptCard({ item, props }: { item: PinnedPromptItem; props: PinnedPromptsViewProps }): ReactElement {
  const { prompt } = item;
  const held = prompt.held;
  const text = promptText(held);
  const answerMode = prompt.mode === "answer" && held !== null;
  return (
    <div
      className="term-emergency-prompt"
      role="group"
      aria-label={`Emergency prompt in ${item.name}`}
      data-session-id={prompt.sessionId}
    >
      <div className="term-emergency-prompt-head">
        <span className="term-emergency-badge" role="img" aria-label="Emergency session">
          EMERGENCY
        </span>
        <span className="term-emergency-prompt-name">{item.name}</span>
      </div>
      {text !== "" && <p className="term-emergency-prompt-text">{text}</p>}
      {answerMode && held.declineOnly && (
        <p className="term-emergency-prompt-hint">Decline only: a person must approve in the pane.</p>
      )}
      <div className="term-emergency-prompt-actions">
        {answerMode ? (
          <AnswerButtons item={item} held={held} props={props} />
        ) : (
          <PaneButton name={item.name} onClick={() => props.onAnswerInPane(prompt.sessionId)} />
        )}
      </div>
      {item.notice !== null && (
        <p className="term-emergency-prompt-notice" role="status">
          {item.notice}
        </p>
      )}
      {item.error !== null && (
        <p className="term-emergency-prompt-notice" role="alert" data-testid="emergency-prompt-error">
          {item.error}
        </p>
      )}
    </div>
  );
}

export function PinnedPromptsView(props: PinnedPromptsViewProps): ReactElement | null {
  if (props.items.length === 0) return null;
  return (
    <section className="term-emergency-pinned" data-testid="emergency-pinned" aria-label="Emergency prompts">
      {props.items.map((item) => (
        <PromptCard key={item.prompt.sessionId} item={item} props={props} />
      ))}
    </section>
  );
}

interface AnswerState {
  key: string;
  busy: boolean;
  pane: Extract<AnswerOutcome, { kind: "pane" }>["reason"] | null;
  error: string | null;
  answered: boolean;
}

const PANE_NOTICE: Record<NonNullable<AnswerState["pane"]>, string> = {
  "auto-accept-off": "Auto-accept is off for this session. Answer in the pane.",
  "no-dialog": "The prompt is gone or was answered. Look at the pane.",
  "dialog-changed": "The prompt changed. Look at the pane.",
  "not-answerable": "The panel cannot answer this prompt. Answer in the pane.",
};

const IDLE_ANSWER: AnswerState = { key: "", busy: false, pane: null, error: null, answered: false };

function freshState(prompt: PinnedPrompt, state: AnswerState | undefined): AnswerState {
  return state !== undefined && state.key === prompt.held?.stateKey ? state : IDLE_ANSWER;
}

function itemFor(prompt: PinnedPrompt, name: string, state: AnswerState | undefined): PinnedPromptItem {
  const fresh = freshState(prompt, state);
  if (fresh.pane !== null) {
    return {
      prompt: { ...prompt, mode: "pane" },
      name,
      busy: false,
      error: null,
      notice: PANE_NOTICE[fresh.pane],
    };
  }
  if (fresh.answered) {
    return { prompt: { ...prompt, mode: "pane" }, name, busy: false, error: null, notice: "Answered. Check the pane." };
  }
  return { prompt, name, busy: fresh.busy, error: fresh.error, notice: null };
}

export interface EmergencyPromptsProps {
  emergency: EmergencyState;
  needsYou: (sessionId: string) => boolean;
  nameOf: (sessionId: string) => string;
  onFocusSession: (sessionId: string) => void;
  held?: readonly HeldDialog[];
  fetchImpl?: typeof fetch;
}

export function EmergencyPrompts(props: EmergencyPromptsProps): ReactElement | null {
  const live = useHeldDialogs(props.held === undefined && props.emergency.sessions.length > 0);
  const held = props.held ?? live;
  const [states, setStates] = useState<Readonly<Record<string, AnswerState>>>({});
  const prompts = pinnedPrompts(props.emergency, held, props.needsYou);
  const items = prompts.map((p) => itemFor(p, props.nameOf(p.sessionId), states[p.sessionId]));

  const put = (sessionId: string, next: AnswerState): void =>
    setStates((prev) => ({ ...prev, [sessionId]: next }));

  const answer = async (sessionId: string, action: "approve" | "decline"): Promise<void> => {
    const dialog = prompts.find((p) => p.sessionId === sessionId)?.held ?? null;
    if (dialog === null) return;
    const base = { key: dialog.stateKey, pane: null, error: null, answered: false };
    put(sessionId, { ...base, busy: true });
    const out = await answerHeld(dialog, action, props.fetchImpl);
    if (out.kind === "ok") {
      put(sessionId, { ...base, busy: false, answered: true });
      refreshHeld();
    } else if (out.kind === "pane") {
      put(sessionId, { ...base, busy: false, pane: out.reason });
    } else {
      put(sessionId, { ...base, busy: false, error: out.message });
    }
  };

  return (
    <PinnedPromptsView
      items={items}
      onApprove={(id) => void answer(id, "approve")}
      onDecline={(id) => void answer(id, "decline")}
      onAnswerInPane={props.onFocusSession}
    />
  );
}
