import {
  useCallback,
  useEffect,
  useId,
  useRef,
  useState,
  type CSSProperties,
  type KeyboardEvent as ReactKeyboardEvent,
  type ReactElement,
  type ReactNode,
  type RefObject,
} from "react";
import { createPortal } from "react-dom";
import type { ApiResult } from "./apiResult";
import { trapTab } from "./ClaudeUsageBar";
import {
  OBJECTIVE_MAX_BYTES,
  brainControl,
  failureText,
  fetchBrainStatus,
  getBrainObjective,
  objectiveByteLength,
  objectiveFailureText,
  setBrainObjective,
  type BrainStatusView,
} from "./persona/personaApi";
import { brainIsOffline, clockTime } from "./persona/personaModel";

const BRAIN_CHIP_POLL_MS = 10_000;

export type BrainChipState = "loading" | "on" | "off" | "unreachable";

export function brainChipState(result: ApiResult<BrainStatusView> | null): BrainChipState {
  if (result === null) return "loading";
  if (result.kind !== "success" || brainIsOffline(result.data)) return "unreachable";
  return result.data.paused === true ? "off" : "on";
}

const CHIP_TEXT: Record<BrainChipState, string> = {
  loading: "Brain: checking",
  on: "Brain: On",
  off: "Brain: Off",
  unreachable: "Brain: unreachable",
};

function brainToggleLabel(state: BrainChipState): string {
  return state === "off" ? "Turn brain on" : "Turn brain off";
}

function brainToggleAction(state: BrainChipState): "resume" | "pause" | null {
  if (state === "off") return "resume";
  if (state === "on") return "pause";
  return null;
}

function objectiveSetOf(result: ApiResult<BrainStatusView> | null): boolean {
  return result !== null && result.kind === "success" && result.data.objectiveSet;
}

const chipStyle: CSSProperties = {
  display: "inline-flex",
  alignItems: "center",
  gap: 6,
  fontSize: 12,
  whiteSpace: "nowrap",
};

const dotStyle: CSSProperties = {
  display: "inline-block",
  width: 6,
  height: 6,
  borderRadius: "50%",
  background: "currentColor",
};

const dialogCardStyle: CSSProperties = {
  width: "min(90vw, 560px)",
  height: "auto",
  maxHeight: "min(85vh, 560px)",
};

const dialogBodyStyle: CSSProperties = {
  display: "flex",
  flexDirection: "column",
  gap: 8,
  padding: 12,
  fontSize: 12,
};

const dialogRowStyle: CSSProperties = {
  display: "flex",
  justifyContent: "space-between",
  gap: 8,
};

const dialogActionsStyle: CSSProperties = {
  display: "flex",
  justifyContent: "flex-end",
  gap: 8,
};

export interface BrainChipViewProps {
  state: BrainChipState;
  busy: boolean;
  note: string | null;
  objectiveSet: boolean;
  dialogOpen: boolean;
  triggerRef?: RefObject<HTMLButtonElement | null>;
  onToggle: () => void;
  onOpenObjective: () => void;
  dialog?: ReactNode;
}

export function BrainChipView({
  state,
  busy,
  note,
  objectiveSet,
  dialogOpen,
  triggerRef,
  onToggle,
  onOpenObjective,
  dialog,
}: BrainChipViewProps): ReactElement {
  const toggleEnabled = state === "on" || state === "off";
  const toggleLabel = brainToggleLabel(state);
  return (
    <div className="brain-chip" data-state={state} style={chipStyle}>
      <span role="status">{CHIP_TEXT[state]}</span>
      <button
        type="button"
        className="ss-btn ss-btn--secondary ss-btn--sm"
        disabled={!toggleEnabled || busy}
        aria-label={toggleLabel}
        title={toggleLabel}
        onClick={onToggle}
      >
        {toggleLabel}
      </button>
      <button
        ref={triggerRef}
        type="button"
        className="ss-btn ss-btn--secondary ss-btn--sm"
        aria-haspopup="dialog"
        aria-expanded={dialogOpen}
        onClick={onOpenObjective}
      >
        Objective
        {objectiveSet && <span aria-hidden="true" style={dotStyle} />}
        {objectiveSet && <span className="sr-only"> (set)</span>}
      </button>
      {note !== null && <span role="alert">{note}</span>}
      {dialog}
    </div>
  );
}

export interface BrainObjectiveDialogViewProps {
  idBase: string;
  cardRef: RefObject<HTMLDivElement | null>;
  textareaRef: RefObject<HTMLTextAreaElement | null>;
  text: string;
  ready: boolean;
  updatedAt: string | null;
  saving: boolean;
  error: string | null;
  onChange: (text: string) => void;
  onSave: () => void;
  onClear: () => void;
  onCancel: () => void;
  onKeyDown: (e: ReactKeyboardEvent<HTMLDivElement>) => void;
}

export function BrainObjectiveDialogView({
  idBase,
  cardRef,
  textareaRef,
  text,
  ready,
  updatedAt,
  saving,
  error,
  onChange,
  onSave,
  onClear,
  onCancel,
  onKeyDown,
}: BrainObjectiveDialogViewProps): ReactElement {
  const titleId = `${idBase}-title`;
  const textareaId = `${idBase}-text`;
  const countId = `${idBase}-count`;
  const bytes = objectiveByteLength(text);
  const overLimit = bytes > OBJECTIVE_MAX_BYTES;
  return (
    <div className="ghostmux-chooser-backdrop" style={{ position: "fixed" }} onClick={(e) => e.stopPropagation()}>
      <div
        ref={cardRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        className="ghostmux-chooser-card"
        style={dialogCardStyle}
        onKeyDown={onKeyDown}
      >
        <div className="ghostmux-chooser-header">
          <h2 id={titleId} className="ghostmux-chooser-title">
            Brain objective
          </h2>
        </div>
        <div style={dialogBodyStyle}>
          <label htmlFor={textareaId}>What should the brain focus on?</label>
          <textarea
            id={textareaId}
            ref={textareaRef}
            className="ghostmux-field"
            rows={6}
            readOnly={!ready}
            value={text}
            aria-describedby={countId}
            aria-invalid={overLimit}
            onChange={(e) => onChange(e.target.value)}
          />
          <div style={dialogRowStyle}>
            <span id={countId}>{`${bytes}/${OBJECTIVE_MAX_BYTES} bytes`}</span>
            <span>{`Last saved: ${clockTime(updatedAt)}`}</span>
          </div>
          {error !== null && <p role="alert">{error}</p>}
          <div style={dialogActionsStyle}>
            <button
              type="button"
              className="ss-btn ss-btn--secondary ss-btn--sm"
              disabled={!ready || saving}
              onClick={onClear}
            >
              Clear
            </button>
            <button type="button" className="ss-btn ss-btn--secondary ss-btn--sm" onClick={onCancel}>
              Cancel
            </button>
            <button
              type="button"
              className="ss-btn ss-btn--secondary ss-btn--sm"
              disabled={!ready || saving || overLimit}
              onClick={onSave}
            >
              Save
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}

function handleObjectiveKeyDown(
  e: ReactKeyboardEvent<HTMLDivElement>,
  card: HTMLDivElement | null,
  onClose: () => void,
): void {
  e.stopPropagation();
  if (e.key === "Escape") {
    e.preventDefault();
    onClose();
    return;
  }
  trapTab(e, card);
}

interface ObjectiveLoadSinks {
  onLoaded: (objective: string, updatedAt: string | null) => void;
  onError: (message: string) => void;
}

function useObjectiveLoad(
  lifeRef: { current: AbortController | null },
  textareaRef: { current: HTMLTextAreaElement | null },
  sinks: ObjectiveLoadSinks,
): void {
  useEffect(() => {
    const life = new AbortController();
    lifeRef.current = life;
    void getBrainObjective(life.signal).then((r) => {
      if (life.signal.aborted) return;
      if (r.kind !== "success") {
        sinks.onError(failureText(r, "Loading the objective"));
        return;
      }
      sinks.onLoaded(r.data.objective ?? "", r.data.updatedAt);
    });
    textareaRef.current?.focus();
    return () => {
      life.abort();
      lifeRef.current = null;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
}

function useObjectiveFields(onSaved: () => void) {
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const lifeRef = useRef<AbortController | null>(null);
  const [text, setText] = useState("");
  const [updatedAt, setUpdatedAt] = useState<string | null>(null);
  const [ready, setReady] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useObjectiveLoad(lifeRef, textareaRef, {
    onLoaded: (objective, at) => {
      setText(objective);
      setUpdatedAt(at);
      setReady(true);
    },
    onError: setError,
  });

  const submit = async (value: string): Promise<void> => {
    const life = lifeRef.current;
    if (life === null) return;
    setSaving(true);
    setError(null);
    const r = await setBrainObjective(value, life.signal);
    if (life.signal.aborted) return;
    setSaving(false);
    if (r.kind === "success") {
      setText(r.data.objective ?? "");
      setUpdatedAt(r.data.updatedAt);
      onSaved();
    } else {
      setError(objectiveFailureText(r));
    }
  };

  return { text, updatedAt, ready, saving, error, setText, submit, textareaRef };
}

function ObjectiveDialog({ onClose, onSaved }: { onClose: () => void; onSaved: () => void }): ReactElement {
  const idBase = useId();
  const cardRef = useRef<HTMLDivElement>(null);
  const f = useObjectiveFields(onSaved);

  return (
    <BrainObjectiveDialogView
      idBase={idBase}
      cardRef={cardRef}
      textareaRef={f.textareaRef}
      text={f.text}
      ready={f.ready}
      updatedAt={f.updatedAt}
      saving={f.saving}
      error={f.error}
      onChange={f.setText}
      onSave={() => void f.submit(f.text)}
      onClear={() => void f.submit("")}
      onCancel={onClose}
      onKeyDown={(e) => handleObjectiveKeyDown(e, cardRef.current, onClose)}
    />
  );
}

export function BrainChip(): ReactElement {
  const [result, setResult] = useState<ApiResult<BrainStatusView> | null>(null);
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState<string | null>(null);
  const [dialogOpen, setDialogOpen] = useState(false);
  const lifeRef = useRef<AbortController | null>(null);
  const seqRef = useRef(0);
  const triggerRef = useRef<HTMLButtonElement>(null);

  const load = useCallback(async (): Promise<void> => {
    const life = lifeRef.current;
    if (life === null) return;
    const seq = ++seqRef.current;
    const r = await fetchBrainStatus(life.signal);
    if (life.signal.aborted || seq !== seqRef.current) return;
    setResult(r);
  }, []);

  useEffect(() => {
    const life = new AbortController();
    lifeRef.current = life;
    void load();
    const id = setInterval(() => void load(), BRAIN_CHIP_POLL_MS);
    return () => {
      clearInterval(id);
      life.abort();
      lifeRef.current = null;
    };
  }, [load]);

  const state = brainChipState(result);
  const action = brainToggleAction(state);

  const toggle = async (): Promise<void> => {
    const life = lifeRef.current;
    if (life === null || action === null) return;
    setBusy(true);
    setNote(null);
    const r = await brainControl(action, life.signal);
    if (life.signal.aborted) return;
    setBusy(false);
    if (r.kind !== "success") setNote(failureText(r, `Brain ${action}`));
    else if (!r.data.ok) setNote(`Brain ${action} was refused.`);
    await load();
  };

  const closeDialog = (): void => {
    setDialogOpen(false);
    triggerRef.current?.focus();
    void load();
  };

  const dialog =
    dialogOpen && typeof document !== "undefined"
      ? createPortal(<ObjectiveDialog onClose={closeDialog} onSaved={() => void load()} />, document.body)
      : null;

  return (
    <BrainChipView
      state={state}
      busy={busy}
      note={note}
      objectiveSet={objectiveSetOf(result)}
      dialogOpen={dialogOpen}
      triggerRef={triggerRef}
      onToggle={() => void toggle()}
      onOpenObjective={() => setDialogOpen(true)}
      dialog={dialog}
    />
  );
}
