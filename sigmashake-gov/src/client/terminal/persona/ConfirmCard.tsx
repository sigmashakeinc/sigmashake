import type { ReactElement } from "react";
import { confirmLabel, type Intent, type PersonaSession } from "./personaModel";
import {
  ArmHint,
  NO_DETAILS,
  armHintId,
  buttonName,
  clickStep,
  isArmedFor,
  shownAsk,
  type PromptHandlers,
} from "./PromptButtons";

export interface Pending {
  intent: Intent;
  target: PersonaSession | null;
}

export const CONFIRM_LABEL = "Confirm";

export const CONFIRM_CONTROL = "confirm";

export const CHANGED_CARD_TEXT = "That prompt changed.";

type AnswerIntent = Extract<Intent, { kind: "approve" | "deny" }>;

function isAnswer(intent: Intent): intent is AnswerIntent {
  return intent.kind === "approve" || intent.kind === "deny";
}

export function confirmAsk(seen: PersonaSession, current: PersonaSession | undefined): string {
  const own = shownAsk(seen);
  if (own !== "") return own;
  return current !== undefined && current.attentionKey === seen.attentionKey ? shownAsk(current) : "";
}

export function promptChanged(seen: PersonaSession, current: PersonaSession | undefined): boolean {
  return current !== undefined && current.attentionKey !== seen.attentionKey;
}

function CancelButton({ onCancel }: { onCancel: () => void }): ReactElement {
  return (
    <button type="button" className="ss-btn ss-btn--ghost ss-btn--sm" onClick={onCancel}>
      Cancel
    </button>
  );
}

function CardButtons({
  onConfirm,
  onCancel,
  confirmName,
  describedBy,
}: {
  onConfirm: () => void;
  onCancel: () => void;
  confirmName?: string;
  describedBy?: string;
}): ReactElement {
  return (
    <>
      <button
        type="button"
        className="ss-btn ss-btn--primary ss-btn--sm"
        aria-label={confirmName}
        aria-describedby={describedBy}
        onClick={onConfirm}
      >
        {CONFIRM_LABEL}
      </button>
      <CancelButton onCancel={onCancel} />
    </>
  );
}

function ChangedCard({ title, onCancel }: { title: string; onCancel: () => void }): ReactElement {
  return (
    <fieldset className="persona-confirm" aria-label="Confirm">
      <span>{`The prompt of ${title}:`}</span>
      <p className="persona-ask" role="status">
        {CHANGED_CARD_TEXT}
      </p>
      <CancelButton onCancel={onCancel} />
    </fieldset>
  );
}

interface AnswerCardProps {
  intent: AnswerIntent;
  current: PersonaSession | undefined;
  h: PromptHandlers;
  onConfirm: () => void;
  onCancel: () => void;
}

function AnswerCard({ intent, current, h, onConfirm, onCancel }: AnswerCardProps): ReactElement {
  const seen = intent.session;
  if (promptChanged(seen, current)) return <ChangedCard title={seen.title} onCancel={onCancel} />;
  const text = confirmAsk(seen, current);
  const step: PersonaSession = { ...(current ?? seen), ask: text };
  const armed = h.armed?.control === CONFIRM_CONTROL ? h.armed : null;
  const onClick = (): void => {
    const next = clickStep({ s: step, armed, label: CONFIRM_LABEL, control: CONFIRM_CONTROL, now: h.now() });
    if (next === "send") onConfirm();
    else if (next === "arm") h.onArm({ id: step.id, key: step.attentionKey, label: CONFIRM_LABEL, control: CONFIRM_CONTROL });
  };
  const describedBy = isArmedFor(armed, step, CONFIRM_LABEL, CONFIRM_CONTROL) ? armHintId(CONFIRM_CONTROL) : undefined;
  const verb = intent.kind === "approve" ? "Confirm allow of" : "Confirm block of";
  return (
    <fieldset className="persona-confirm" aria-label="Confirm">
      <span>{confirmLabel({ ...intent, session: { ...seen, ask: "" } })}</span>
      <p className="persona-ask" data-empty={text === ""}>
        {text === "" ? NO_DETAILS : text}
      </p>
      <CardButtons onConfirm={onClick} onCancel={onCancel} confirmName={buttonName(verb, step)} describedBy={describedBy} />
      <ArmHint s={step} armed={armed} labels={[CONFIRM_LABEL]} control={CONFIRM_CONTROL} />
    </fieldset>
  );
}

export function ConfirmCard({
  pending,
  sessions,
  h,
  onConfirm,
  onCancel,
}: {
  pending: Pending;
  sessions: readonly PersonaSession[];
  h: PromptHandlers;
  onConfirm: () => void;
  onCancel: () => void;
}): ReactElement {
  const { intent } = pending;
  if (isAnswer(intent)) {
    const current = sessions.find((x) => x.id === intent.session.id);
    return <AnswerCard intent={intent} current={current} h={h} onConfirm={onConfirm} onCancel={onCancel} />;
  }
  return (
    <fieldset className="persona-confirm" aria-label="Confirm">
      <span>{confirmLabel(intent, pending.target ?? undefined)}</span>
      <CardButtons onConfirm={onConfirm} onCancel={onCancel} />
    </fieldset>
  );
}
