import React, {
  useCallback,
  useEffect,
  useRef,
  useState,
} from "react";
import type { TerminalConfig } from "./keymap/types";
import type { MuxAction } from "./keymap/types";
import {
  getLeaderChord,
  prettyChord,
  actionShortcut,
} from "./prefixHud";
import {
  chordFromEvent,
  isBrowserReservedChord,
  isBareInsertDangerous,
} from "./keymap/capture";
import {
  LEADER_QUICK_PICKS,
  LEADER_PRESET_ACTIONS,
} from "./leaderControlHelpers";

export interface LeaderControlProps {
  config: TerminalConfig;
  onSetLeader: (chord: string) => void;
  onSetAction: (action: MuxAction, key: string) => void;
  open: boolean;
  onClose: () => void;
}

const MODIFIER_KEYS = ["Control", "Alt", "Shift", "Meta"];

function useLeaderDismiss(
  open: boolean,
  popoverRef: React.RefObject<HTMLDivElement | null>,
  close: () => void,
): void {
  useEffect(() => {
    if (!open) return;
    function handlePointerDown(e: PointerEvent) {
      if (
        popoverRef.current &&
        !popoverRef.current.contains(e.target as Node)
      ) {
        close();
      }
    }
    document.addEventListener("pointerdown", handlePointerDown);
    return () => document.removeEventListener("pointerdown", handlePointerDown);
  }, [open, close, popoverRef]);

  useEffect(() => {
    if (!open) return;
    function handleKeyDown(e: KeyboardEvent) {
      if (e.key === "Escape") {
        e.preventDefault();
        close();
      }
    }
    document.addEventListener("keydown", handleKeyDown, { capture: true });
    return () =>
      document.removeEventListener("keydown", handleKeyDown, { capture: true });
  }, [open, close]);
}

function leaderChordError(chord: string): string | null {
  if (isBrowserReservedChord(chord)) {
    return `${prettyChord(chord)} is reserved by the browser — pick another`;
  }
  if (isBareInsertDangerous(chord)) return "Leader needs a modifier key (e.g. Ctrl+Space)";
  return null;
}

interface LeaderSetters {
  setCapturingLeader: (capturing: boolean) => void;
  setCaptureError: (message: string | null) => void;
  setCapturingAction: (action: MuxAction | null) => void;
}

function quickPicksNode(
  leaderChord: string | null,
  onSetLeader: (chord: string) => void,
  setters: LeaderSetters,
) {
  return (
    <div
      className="ghostmux-leader-quickpicks"
      role="group"
      aria-label="Quick-pick leader presets"
    >
      {LEADER_QUICK_PICKS.map((pick) => {
        const isCurrent = leaderChord === pick.chord;
        return (
          <button
            key={pick.chord}
            className={
              "ss-btn ss-btn--sm ghostmux-leader-pick" +
              (isCurrent ? " ghostmux-leader-pick--active" : "")
            }
            aria-pressed={isCurrent}
            onClick={() => {
              onSetLeader(pick.chord);
              setters.setCaptureError(null);
              setters.setCapturingLeader(false);
            }}
          >
            {pick.label}
          </button>
        );
      })}
    </div>
  );
}

function captureFieldNode(
  captureFieldRef: React.RefObject<HTMLDivElement | null>,
  capturingLeader: boolean,
  onKeyDown: (e: React.KeyboardEvent<HTMLDivElement>) => void,
  setters: LeaderSetters,
) {
  return (
    <div className="ghostmux-leader-capture-row">
      <div
        ref={captureFieldRef}
        className={
          "ghostmux-leader-capture-field" +
          (capturingLeader ? " ghostmux-leader-capture-field--active" : "")
        }
        tabIndex={0}
        role="textbox"
        aria-label="Press any key combination to set as leader"
        aria-live="polite"
        onFocus={() => {
          setters.setCapturingLeader(true);
          setters.setCaptureError(null);
        }}
        onBlur={() => {
          setters.setCapturingLeader(false);
          setters.setCaptureError(null);
        }}
        onKeyDown={onKeyDown}
      >
        {capturingLeader ? (
          <span className="ghostmux-leader-capture-field__prompt">
            Press any combination…
          </span>
        ) : (
          <span className="ghostmux-leader-capture-field__hint">
            Press to capture custom leader
          </span>
        )}
      </div>
    </div>
  );
}

function shortcutRowNode(
  config: TerminalConfig,
  action: MuxAction,
  label: string,
  capturingAction: MuxAction | null,
  setCapturingAction: (action: MuxAction | null) => void,
  onActionKeyDown: (action: MuxAction) => (e: React.KeyboardEvent<HTMLButtonElement>) => void,
) {
  const shortcut = actionShortcut(config, action);
  const isCapturing = capturingAction === action;

  return (
    <tr key={action} className="ghostmux-leader-shortcut-row">
      <td className="ghostmux-leader-shortcut-label">{label}</td>
      <td className="ghostmux-leader-shortcut-key">
        {shortcut ? (
          <kbd className="ss-kbd ghostmux-leader-kbd">{shortcut}</kbd>
        ) : (
          <span className="ghostmux-leader-unbound">unbound</span>
        )}
      </td>
      <td className="ghostmux-leader-shortcut-set">
        <button
          className={
            "ss-btn ss-btn--sm ghostmux-leader-set-btn" +
            (isCapturing ? " ghostmux-leader-set-btn--capturing" : "")
          }
          aria-label={
            isCapturing
              ? `Press a key to bind ${label}`
              : `Set shortcut for ${label}`
          }
          aria-pressed={isCapturing}
          onClick={() => {
            setCapturingAction(isCapturing ? null : action);
          }}
          onKeyDown={
            isCapturing
              ? onActionKeyDown(action)
              : undefined
          }
        >
          {isCapturing ? "press key…" : "Set"}
        </button>
      </td>
    </tr>
  );
}

export function LeaderControl({
  config,
  onSetLeader,
  onSetAction,
  open,
  onClose,
}: LeaderControlProps) {
  const [capturingAction, setCapturingAction] = useState<MuxAction | null>(null);
  const [capturingLeader, setCapturingLeader] = useState(false);
  const [captureError, setCaptureError] = useState<string | null>(null);

  const popoverRef = useRef<HTMLDivElement | null>(null);
  const captureFieldRef = useRef<HTMLDivElement | null>(null);

  const leaderChord = getLeaderChord(config);

  const close = useCallback(() => {
    onClose();
    setCapturingAction(null);
    setCapturingLeader(false);
    setCaptureError(null);
    const page = document.querySelector<HTMLElement>(".ghostmux-page");
    page?.focus();
  }, [onClose]);

  useLeaderDismiss(open, popoverRef, close);

  const handleLeaderCaptureKeyDown = useCallback(
    (e: React.KeyboardEvent<HTMLDivElement>) => {
      if (!capturingLeader) return;
      if (MODIFIER_KEYS.includes(e.key)) return;

      e.preventDefault();
      e.stopPropagation();

      const chord = chordFromEvent(e.nativeEvent, config.layout);

      const error = leaderChordError(chord);
      if (error !== null) {
        setCaptureError(error);
        return;
      }

      setCaptureError(null);
      setCapturingLeader(false);
      onSetLeader(chord);
    },
    [capturingLeader, config.layout, onSetLeader],
  );

  const handleActionCaptureKeyDown = useCallback(
    (action: MuxAction) =>
      (e: React.KeyboardEvent<HTMLButtonElement>) => {
        if (MODIFIER_KEYS.includes(e.key)) return;

        e.preventDefault();
        e.stopPropagation();

        const chord = chordFromEvent(e.nativeEvent, config.layout);

        setCapturingAction(null);
        onSetAction(action, chord);
      },
    [config.layout, onSetAction],
  );

  if (!open) return null;

  const setters: LeaderSetters = { setCapturingLeader, setCaptureError, setCapturingAction };

  return (
    <div
      ref={popoverRef}
      className="ghostmux-leader-popover"
      role="dialog"
      aria-label="Leader key and shortcut settings"
      aria-modal="false"
    >
      <div className="ghostmux-leader-section">
        <div className="ghostmux-leader-section__title">Leader</div>

        {quickPicksNode(leaderChord, onSetLeader, setters)}

        {captureFieldNode(captureFieldRef, capturingLeader, handleLeaderCaptureKeyDown, setters)}

        {captureError && (
          <div
            className="ghostmux-leader-error"
            role="alert"
            aria-live="assertive"
          >
            {captureError}
          </div>
        )}
      </div>

      <div className="ghostmux-leader-divider" role="separator" />

      <div className="ghostmux-leader-section">
        <div className="ghostmux-leader-section__title">Shortcuts</div>

        <table className="ghostmux-leader-shortcuts" aria-label="Action shortcuts">
          <tbody>
            {LEADER_PRESET_ACTIONS.map(({ action, label }) =>
              shortcutRowNode(
                config,
                action,
                label,
                capturingAction,
                setCapturingAction,
                handleActionCaptureKeyDown,
              ),
            )}
          </tbody>
        </table>
      </div>

      <div
        className="ghostmux-leader-close-hint"
        aria-hidden="true"
      >
        Esc or click outside to close
      </div>
    </div>
  );
}
