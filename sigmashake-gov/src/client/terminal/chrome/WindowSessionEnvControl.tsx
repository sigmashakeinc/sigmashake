import {useId, useRef, useState} from "react";
import {Glyph} from "./Glyph";
import {EnvStepperRows} from "./EnvStepper";
import {useDismiss} from "../../components/shell/useDismiss";
import {
  loadWindowSessionEnv,
  saveWindowSessionEnv,
  type WindowSessionEnv,
} from "../windowSessionEnv";

export function WindowSessionEnvControl({windowId}: {windowId: string}) {
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState<WindowSessionEnv>({});
  const rootRef = useRef<HTMLDivElement>(null);
  const buttonRef = useRef<HTMLButtonElement>(null);
  const panelId = useId();
  useDismiss(open, setOpen, rootRef, buttonRef);

  const toggle = () => {
    if (!open) setDraft(loadWindowSessionEnv(windowId));
    setOpen((value) => !value);
  };
  const save = () => {
    saveWindowSessionEnv(windowId, draft);
    setOpen(false);
    buttonRef.current?.focus();
  };

  return (
    <div className="term-sessenv-wrap" ref={rootRef}>
      <button
        type="button"
        className="ss-iconbtn term-sessenv-btn"
        aria-label="New session settings"
        title="New session settings"
        aria-expanded={open}
        aria-controls={open ? panelId : undefined}
        ref={buttonRef}
        onClick={toggle}
      >
        <Glyph name="gear" size={16} />
      </button>
      {open && (
        <form
          id={panelId}
          className="term-sessenv"
          aria-label="New session settings"
          onKeyDown={(event) => {
            if (event.key !== "Escape") event.stopPropagation();
          }}
          onSubmit={(event) => {
            event.preventDefault();
            save();
          }}
        >
          <p className="term-sessenv-hint">
            Values here override the new-session defaults for sessions created in this window. A row set to default uses the new-session defaults.
          </p>
          <EnvStepperRows env={draft} onChange={setDraft} idPrefix={panelId} />
          <div className="term-sessenv-actions">
            <button type="submit" className="term-sessenv-save">
              Save
            </button>
          </div>
        </form>
      )}
    </div>
  );
}
