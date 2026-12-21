import type { CSSProperties, ReactElement } from "react";
import type { SessionState } from "../sessionState";
import type { ChatPending } from "./chatApi";

export interface PromptBarProps {
  pending: ChatPending | undefined;
  sessionState: SessionState | undefined;
  notice: string | undefined;
  onAnswer: (digit: string) => void;
  onInterrupt: () => void;
}

const WORKING_TEXT = "The agent is busy.";
const AWAITING_TEXT = "The agent waits for your answer. If the pane has no buttons, use the Terminal view.";
const DEAD_TEXT = "The agent session ended.";

function stateMessage(state: SessionState | undefined, hasPending: boolean): string | null {
  if (state === "working") return WORKING_TEXT;
  if (state === "dead") return DEAD_TEXT;
  if (state === "awaiting" && !hasPending) return AWAITING_TEXT;
  return null;
}

export function PromptBar(props: PromptBarProps): ReactElement | null {
  const { pending, sessionState, notice, onAnswer, onInterrupt } = props;
  const message = stateMessage(sessionState, pending !== undefined);
  const showNotice = notice !== undefined && notice !== "";
  if (pending === undefined && message === null && !showNotice) return null;
  return (
    <div data-testid="chat-prompt-bar" style={BAR}>
      {pending === undefined ? null : <Question pending={pending} onAnswer={onAnswer} />}
      {message === null ? null : <p role="status" style={STATUS}>{message}</p>}
      {sessionState === "working" ? <StopButton onInterrupt={onInterrupt} /> : null}
      {showNotice ? <p role="status" style={STATUS}>{notice}</p> : null}
    </div>
  );
}

function Question({ pending, onAnswer }: { pending: ChatPending; onAnswer: (digit: string) => void }): ReactElement {
  return (
    <div role="group" aria-label="Agent question" style={QUESTION}>
      <pre style={EXCERPT}>{pending.excerpt}</pre>
      <div style={OPTIONS}>
        {pending.options.map((option) => (
          <OptionButton key={option.digit} digit={option.digit} label={option.label} recommended={option.recommended} onAnswer={onAnswer} />
        ))}
      </div>
    </div>
  );
}

function OptionButton(props: {
  digit: string;
  label: string;
  recommended: boolean;
  onAnswer: (digit: string) => void;
}): ReactElement {
  const { digit, label, recommended, onAnswer } = props;
  return (
    <button
      type="button"
      data-recommended={recommended ? "true" : undefined}
      style={recommended ? RECOMMENDED : OPTION}
      onClick={() => onAnswer(digit)}
    >
      {`${digit}. ${label}`}
    </button>
  );
}

function StopButton({ onInterrupt }: { onInterrupt: () => void }): ReactElement {
  return (
    <button type="button" aria-label="Stop the agent" style={STOP} onClick={() => onInterrupt()}>
      Stop
    </button>
  );
}

const BAR: CSSProperties = {
  display: "flex",
  flexDirection: "column",
  gap: 8,
  padding: "8px 10px",
  borderTop: "1px solid var(--ds-border-subtle)",
  color: "var(--ds-text-primary)",
  fontFamily: "var(--ss-font-ui)",
  fontSize: "var(--ss-fs-sm)",
};
const QUESTION: CSSProperties = { display: "flex", flexDirection: "column", gap: 6 };
const EXCERPT: CSSProperties = {
  margin: 0,
  padding: 8,
  maxHeight: 200,
  overflow: "auto",
  whiteSpace: "pre-wrap",
  background: "var(--ds-bg-canvas)",
  borderRadius: 6,
  fontFamily: "var(--ss-font-code)",
  fontSize: 12,
};
const OPTIONS: CSSProperties = { display: "flex", flexWrap: "wrap", gap: 6 };
const OPTION: CSSProperties = {
  padding: "6px 10px",
  color: "var(--ds-text-primary)",
  background: "var(--ds-bg-surface)",
  border: "1px solid var(--ds-border-subtle)",
  borderRadius: 6,
  font: "inherit",
  cursor: "pointer",
};
const RECOMMENDED: CSSProperties = {
  ...OPTION,
  fontWeight: 600,
  border: "2px solid var(--ds-border-strong)",
};
const STATUS: CSSProperties = { margin: 0, color: "var(--ds-text-muted)" };
const STOP: CSSProperties = {
  alignSelf: "flex-start",
  padding: "6px 10px",
  color: "var(--ds-text-primary)",
  background: "var(--ds-bg-surface)",
  border: "1px solid var(--ds-border-strong)",
  borderRadius: 6,
  font: "inherit",
  cursor: "pointer",
};
