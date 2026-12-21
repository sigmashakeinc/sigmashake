import {useId, useRef, useState} from "react";
import {Glyph} from "./Glyph";
import {EnvStepperRows} from "./EnvStepper";
import {useDismiss} from "../../components/shell/useDismiss";
import {
  loadNewSessionDefaults,
  saveNewSessionDefaults,
  type WindowEnvStore,
  type WindowSessionEnv,
} from "../windowSessionEnv";

export function NewClaudeSettings({
  onStart,
  store,
}: {
  onStart: (env: WindowSessionEnv) => void;
  store?: WindowEnvStore | null;
}) {
  const [open, setOpen] = useState(false);
  const [env, setEnv] = useState<WindowSessionEnv>({});
  const rootRef = useRef<HTMLDivElement>(null);
  const buttonRef = useRef<HTMLButtonElement>(null);
  const panelId = useId();
  useDismiss(open, setOpen, rootRef, buttonRef);

  const toggle = () => {
    if (!open) setEnv(loadNewSessionDefaults(store));
    setOpen((value) => !value);
  };
  const change = (next: WindowSessionEnv) => {
    setEnv(next);
    saveNewSessionDefaults(next, store);
  };
  const start = () => {
    setOpen(false);
    onStart({...env});
    buttonRef.current?.focus();
  };

  return (
    <div className="term-sessenv-wrap term-newclaude-wrap" ref={rootRef}>
      <button
        type="button"
        className="ss-iconbtn term-newclaude-btn"
        aria-label="New Claude session settings"
        title="New Claude session settings"
        aria-expanded={open}
        aria-controls={open ? panelId : undefined}
        ref={buttonRef}
        onClick={toggle}
      >
        <Glyph name="gear" size={14} />
      </button>
      {open && (
        <div
          id={panelId}
          className="term-sessenv"
          role="dialog"
          aria-label="New Claude session settings"
          onKeyDown={(event) => {
            if (event.key !== "Escape") event.stopPropagation();
          }}
        >
          <p className="term-sessenv-hint">
            Set rows apply to the new Claude session. A row set to default uses the source window value, if it has one.
          </p>
          <EnvStepperRows env={env} onChange={change} idPrefix={panelId} />
          <div className="term-sessenv-actions">
            <button
              type="button"
              className="term-sessenv-save term-sessenv-start"
              aria-label="Start Claude session"
              onClick={start}
            >
              Start Claude session
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
