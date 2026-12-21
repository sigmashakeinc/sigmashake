import { useEffect, useId, useRef, useState, type CSSProperties } from "react";
import {
  paneApiChoiceLabel,
  paneApiVertexConfirmText,
  type PaneApiBackendChoice,
} from "./paneApiBackend";
import type { PaneApiUsageReply } from "./paneApiUsage";

const buttonStyle: CSSProperties = { pointerEvents: "auto" };

export type PaneApiToggleOutcome =
  | { readonly ok: true; readonly reply: PaneApiUsageReply }
  | { readonly ok: false; readonly message: string; readonly code: string | undefined };

export interface PaneApiBackendChooserProps {
  readonly choices: readonly [PaneApiBackendChoice, PaneApiBackendChoice];
  readonly pending: boolean;
  readonly onAnthropic: (choice: PaneApiBackendChoice) => void;
  readonly onVertex: (choice: PaneApiBackendChoice) => Promise<PaneApiToggleOutcome>;
  readonly onCancel: () => void;
}

type Step = "pick" | "confirm";

export function PaneApiBackendChooser({
  choices,
  pending,
  onAnthropic,
  onVertex,
  onCancel,
}: PaneApiBackendChooserProps) {
  const [anthropic, vertex] = choices;
  const baseId = useId();
  const [step, setStep] = useState<Step>("pick");
  const [error, setError] = useState<string | null>(null);
  const confirming = step === "confirm" && vertex.usable && vertex.restarts;
  const anthropicRef = useRef<HTMLButtonElement>(null);
  const vertexRef = useRef<HTMLButtonElement>(null);
  const cancelRef = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (confirming) {
      cancelRef.current?.focus();
      return;
    }
    const target = anthropic.usable ? anthropicRef : vertex.usable ? vertexRef : cancelRef;
    target.current?.focus();
  }, [confirming, anthropic.usable, vertex.usable]);

  const restart = async (): Promise<void> => {
    setError(null);
    const outcome = await onVertex(vertex);
    if (outcome.ok) return;
    setError(outcome.message);
    if (outcome.code !== "credential_changed") setStep("pick");
  };

  const pickVertex = (): void => {
    setError(null);
    if (vertex.restarts) {
      setStep("confirm");
      return;
    }
    void restart();
  };

  const rows: ReadonlyArray<{
    choice: PaneApiBackendChoice;
    ref: typeof anthropicRef;
    onPick: () => void;
  }> = [
    { choice: anthropic, ref: anthropicRef, onPick: () => onAnthropic(anthropic) },
    { choice: vertex, ref: vertexRef, onPick: pickVertex },
  ];

  return (
    <div
      className="ghostmux-pane-api-chooser term-pane-confirm"
      role="group"
      aria-label="Choose the API for this window"
      data-testid="pane-api-chooser"
      onClick={(e) => e.stopPropagation()}
      onKeyDown={(e) => {
        if (e.key !== "Escape") return;
        e.stopPropagation();
        if (!pending) onCancel();
      }}
    >
      {!confirming &&
        rows.map(({ choice, ref, onPick }) => {
          const reasonId = `${baseId}-${choice.id}-reason`;
          return (
            <span key={choice.id} className="ghostmux-pane-api-choice">
              <button
                ref={ref}
                type="button"
                className="ss-btn ss-btn--secondary ss-btn--sm"
                style={buttonStyle}
                data-testid={`pane-api-choice-${choice.id}`}
                disabled={!choice.usable || pending}
                aria-describedby={choice.usable ? undefined : reasonId}
                onClick={(e) => {
                  e.stopPropagation();
                  onPick();
                }}
              >
                {paneApiChoiceLabel(choice)}
              </button>
              {!choice.usable && (
                <span
                  id={reasonId}
                  className="term-pane-confirm-text"
                  data-testid={`pane-api-choice-${choice.id}-reason`}
                >
                  {choice.reason}
                </span>
              )}
            </span>
          );
        })}
      {confirming && (
        <>
          <span className="term-pane-confirm-text" data-testid="pane-api-vertex-confirm">
            {paneApiVertexConfirmText(vertex)}
          </span>
          <button
            type="button"
            className="ss-btn ss-btn--secondary ss-btn--sm"
            style={buttonStyle}
            data-testid="pane-api-vertex-yes"
            disabled={pending}
            onClick={(e) => {
              e.stopPropagation();
              void restart();
            }}
          >
            {pending ? "Restarting…" : "Restart as Gemini"}
          </button>
        </>
      )}
      <button
        ref={cancelRef}
        type="button"
        className="ss-btn ss-btn--ghost ss-btn--sm"
        style={buttonStyle}
        disabled={pending}
        onClick={(e) => {
          e.stopPropagation();
          onCancel();
        }}
      >
        Cancel
      </button>
      {error !== null && (
        <span className="term-pane-confirm-text" role="status" data-testid="pane-api-chooser-status">
          {error}
        </span>
      )}
    </div>
  );
}
