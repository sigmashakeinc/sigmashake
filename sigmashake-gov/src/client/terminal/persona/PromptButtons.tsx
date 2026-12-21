import type { ReactElement } from "react";
import type { Decision } from "./personaApi";
import { ASK_SHOW_CHARS, clip, hasBlindChoices, nativeChoices, type NativeChoice, type PersonaSession } from "./personaModel";

export const ARM_MIN_MS = 500;

export interface ArmTarget {
  id: string;
  key: string;
  label: string;
  control: string;
}

export interface Armed extends ArmTarget {
  at: number;
}

export interface PromptHandlers {
  onAnswer: (id: string, key: string, decision: Decision) => void;
  onChoice: (id: string, key: string, choice: NativeChoice) => void;
  armed: Armed | null;
  onArm: (a: ArmTarget) => void;
  now: () => number;
}

export interface HandlerEnv {
  armed: Armed | null;
  setArmed: (a: Armed | null) => void;
  focus: (id: string) => void;
  answer: PromptHandlers["onAnswer"];
  choice: PromptHandlers["onChoice"];
  now: () => number;
}

export function buildHandlers(e: HandlerEnv): PromptHandlers {
  return {
    armed: e.armed,
    now: e.now,
    onArm: (a) => {
      e.focus(a.id);
      e.setArmed({ ...a, at: e.now() });
    },
    onAnswer: (id, key, decision) => {
      e.setArmed(null);
      e.answer(id, key, decision);
    },
    onChoice: (id, key, choice) => {
      e.setArmed(null);
      e.choice(id, key, choice);
    },
  };
}

export const NO_DETAILS = "No details from the session.";

export function shownAsk(s: Pick<PersonaSession, "ask">): string {
  return clip(s.ask, ASK_SHOW_CHARS);
}

export function isArmedFor(armed: Armed | null, s: PersonaSession, label: string, control: string): armed is Armed {
  return (
    armed !== null && armed.id === s.id && armed.key === s.attentionKey && armed.label === label && armed.control === control
  );
}

export type ClickStep = "send" | "arm" | "wait";

export interface ClickInput {
  s: PersonaSession;
  armed: Armed | null;
  label: string;
  control: string;
  now: number;
  blind?: boolean;
}

export function clickStep(c: ClickInput): ClickStep {
  if (shownAsk(c.s) !== "" && c.blind !== true) return "send";
  if (!isArmedFor(c.armed, c.s, c.label, c.control)) return "arm";
  return c.now - c.armed.at >= ARM_MIN_MS ? "send" : "wait";
}

export function buttonName(verb: string, s: PersonaSession): string {
  const text = shownAsk(s);
  return text === "" ? `${verb} ${s.title}` : `${verb} ${s.title}: ${text}`;
}

function PromptText({ s }: { s: PersonaSession }): ReactElement {
  const text = shownAsk(s);
  return (
    <p className="persona-ask" data-empty={text === ""}>
      {text === "" ? NO_DETAILS : text}
    </p>
  );
}

export function armHintText(label: string): string {
  return `Shown in the terminal. Click again to send ${label}.`;
}

export function armHintId(control: string): string {
  return `persona-arm-hint-${control.replace(/\s+/g, "_")}`;
}

export function ArmHint({
  s,
  armed,
  labels,
  control,
}: {
  s: PersonaSession;
  armed: Armed | null;
  labels: readonly string[];
  control: string;
}): ReactElement | null {
  if (armed === null || armed.control !== control || armed.id !== s.id || armed.key !== s.attentionKey) return null;
  if (!labels.includes(armed.label)) return null;
  return (
    <span className="persona-arm-hint" id={armHintId(control)}>
      {armHintText(armed.label)}
    </span>
  );
}

export function armAnnouncement(armed: Armed | null, sessions: readonly PersonaSession[]): string {
  if (armed === null) return "";
  const now = sessions.find((x) => x.id === armed.id);
  return now !== undefined && now.attentionKey === armed.key ? armHintText(armed.label) : "";
}

export function ArmAnnouncer({ armed, sessions }: { armed: Armed | null; sessions: readonly PersonaSession[] }): ReactElement {
  return (
    <div className="persona-sr-only" aria-live="polite" data-testid="persona-arm-announcer">
      {armAnnouncement(armed, sessions)}
    </div>
  );
}

function AnswerButton({
  s,
  h,
  label,
  name,
  className,
  control,
  blind,
  send,
}: {
  s: PersonaSession;
  h: PromptHandlers;
  label: string;
  name: string;
  className: string;
  control: string;
  blind: boolean;
  send: () => void;
}): ReactElement {
  const onClick = (): void => {
    const step = clickStep({ s, armed: h.armed, label, control, now: h.now(), blind });
    if (step === "send") send();
    else if (step === "arm") h.onArm({ id: s.id, key: s.attentionKey, label, control });
  };
  const armed = isArmedFor(h.armed, s, label, control);
  return (
    <button
      type="button"
      className={className}
      aria-label={name}
      aria-describedby={armed ? armHintId(control) : undefined}
      data-armed={armed}
      onClick={onClick}
    >
      {label}
    </button>
  );
}

const ALLOW_LABEL = "Allow";
const BLOCK_LABEL = "Block";
const DECISION_LABELS: readonly string[] = [ALLOW_LABEL, BLOCK_LABEL];

function DecisionButtons({ s, h, control }: { s: PersonaSession; h: PromptHandlers; control: string }): ReactElement {
  return (
    <span className="persona-actions">
      <AnswerButton
        s={s}
        h={h}
        label={ALLOW_LABEL}
        name={buttonName(ALLOW_LABEL, s)}
        className="ss-btn ss-btn--primary ss-btn--sm"
        control={control}
        blind={false}
        send={() => h.onAnswer(s.id, s.attentionKey, "allow")}
      />
      <AnswerButton
        s={s}
        h={h}
        label={BLOCK_LABEL}
        name={buttonName(BLOCK_LABEL, s)}
        className="ss-btn ss-btn--secondary ss-btn--sm"
        control={control}
        blind={false}
        send={() => h.onAnswer(s.id, s.attentionKey, "block")}
      />
    </span>
  );
}

function ChoiceButtons({ s, h, control }: { s: PersonaSession; h: PromptHandlers; control: string }): ReactElement {
  const blind = hasBlindChoices(s.ask);
  return (
    <span className="persona-actions">
      {nativeChoices(s.ask).map((c) => (
        <AnswerButton
          key={c.label}
          s={s}
          h={h}
          label={c.label}
          name={buttonName(`Answer ${c.label} in`, s)}
          className="ss-btn ss-btn--secondary ss-btn--sm"
          control={control}
          blind={blind}
          send={() => h.onChoice(s.id, s.attentionKey, c)}
        />
      ))}
    </span>
  );
}

export default function PromptButtons({
  s,
  native,
  h,
  showAsk,
  control,
}: {
  s: PersonaSession;
  native: boolean;
  h: PromptHandlers;
  showAsk: boolean;
  control: string;
}): ReactElement {
  const decision = s.approve !== null && !native;
  const labels = decision ? DECISION_LABELS : nativeChoices(s.ask).map((c) => c.label);
  return (
    <div className="persona-prompt">
      {showAsk && <PromptText s={s} />}
      {decision ? <DecisionButtons s={s} h={h} control={control} /> : <ChoiceButtons s={s} h={h} control={control} />}
      <ArmHint s={s} armed={h.armed} labels={labels} control={control} />
    </div>
  );
}
