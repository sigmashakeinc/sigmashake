import { useCallback, useId, useRef, useState } from "react";
import { after } from "../../lib/timers";
import { validateConfig } from "../config";
import type { LayoutName } from "../keymap/layouts";
import type {
  KeyBinding,
  ModeKeymap,
  ModmapEntry,
  TerminalConfig,
} from "../keymap/types";
import {
  chordFromEvent,
  isBareInsertDangerous,
  MUX_ACTION_LABELS,
  MUX_ACTION_SET,
} from "../keymap/capture";

const MODE_LABELS: Record<string, string> = {
  insert: "Insert mode",
  prefix: "Prefix mode",
  copy: "Copy mode",
  normal: "Normal mode",
};

const MODE_ORDER = ["insert", "prefix", "copy", "normal"] as const;

export function KeymapsEditor({
  config,
  onChange,
}: {
  config: TerminalConfig;
  onChange: (cfg: TerminalConfig) => void;
}) {
  const existingModes = new Set(config.keymaps.map((km) => km.mode));

  const commitKeymaps = useCallback(
    (newKeymaps: ModeKeymap[]) => {
      const updated: TerminalConfig = { ...config, preset: "custom", keymaps: newKeymaps };
      if (validateConfig(updated as unknown).length === 0) onChange(updated);
    },
    [config, onChange],
  );

  return (
    <div className="term-set-stack">
      {MODE_ORDER.map((mode) => {
        const kmIndex = config.keymaps.findIndex((km) => km.mode === mode);
        const km: ModeKeymap = (kmIndex >= 0 ? config.keymaps[kmIndex] : undefined)
          ?? { mode, bindings: [] };

        const handleBindingsChange = (newBindings: KeyBinding[]) => {
          const newKeymaps =
            kmIndex >= 0
              ? config.keymaps.map((k, i) =>
                  i === kmIndex ? { ...k, bindings: newBindings } : k,
                )
              : [...config.keymaps, { mode, bindings: newBindings }];
          commitKeymaps(newKeymaps);
        };

        return (
          <ModeKeymapSection
            key={mode}
            keymap={km}
            isNew={!existingModes.has(mode)}
            layout={config.layout}
            onBindingsChange={handleBindingsChange}
          />
        );
      })}
    </div>
  );
}

interface ModeKeymapSectionProps {
  keymap: ModeKeymap;
  isNew: boolean;
  layout: LayoutName;
  onBindingsChange: (bindings: KeyBinding[]) => void;
}

interface EditingBinding {
  index: number | null;
  sequence: string[];
  action: string;
  isPassthrough: boolean;
  description: string;
  captureActive: boolean;
  captureError: string | null;
}

function makeBlankEdit(): EditingBinding {
  return {
    index: null,
    sequence: [],
    action: MUX_ACTION_LABELS[0]?.value ?? "",
    isPassthrough: false,
    description: "",
    captureActive: false,
    captureError: null,
  };
}

const MODIFIER_ONLY = new Set([
  "Control",
  "Alt",
  "Shift",
  "Meta",
  "CapsLock",
  "NumLock",
  "ScrollLock",
]);

function editingFromBinding(b: KeyBinding, index: number): EditingBinding {
  return {
    index,
    sequence: [...b.sequence],
    action: b.action,
    isPassthrough: !MUX_ACTION_SET.has(b.action),
    description: b.description ?? "",
    captureActive: false,
    captureError: null,
  };
}

interface EditorCtx {
  editing: EditingBinding;
  baseId: string;
  captureRef: React.RefObject<HTMLDivElement | null>;
  handleCaptureKeyDown: (evt: React.KeyboardEvent<HTMLDivElement>) => void;
  activateCapture: () => void;
  patch: (change: Partial<EditingBinding>) => void;
  saveEdit: () => void;
  cancelEdit: () => void;
}

function capturedChords(editing: EditingBinding) {
  if (editing.captureActive) return <span>Press keys…</span>;
  if (editing.sequence.length === 0) {
    return <span className="term-set-muted">No chord captured</span>;
  }
  return editing.sequence.map((chord, ci) => (
    <span key={ci}>
      {ci > 0 && <span className="term-set-muted"> → </span>}
      <kbd className="ss-kbd">{chord}</kbd>
    </span>
  ));
}

function chordSequenceField(ctx: EditorCtx) {
  const { editing, handleCaptureKeyDown } = ctx;
  return (
    <div className="term-set-field">
      <span className="ss-label">Chord sequence</span>
      <div className="term-set-inline">
        <div
          ref={ctx.captureRef}
          tabIndex={-1}
          onKeyDown={handleCaptureKeyDown}
          className="term-set-capture-sink"
          aria-hidden
        />
        <div
          className="term-set-capture"
          data-active={editing.captureActive ? "" : undefined}
          aria-live="polite"
        >
          {capturedChords(editing)}
        </div>
        <button
          type="button"
          className={`ss-btn ss-btn--sm ${editing.captureActive ? "ss-btn--primary" : "ss-btn--secondary"}`}
          onClick={ctx.activateCapture}
        >
          {editing.captureActive ? "Listening…" : "Press keys"}
        </button>
        {editing.sequence.length > 0 && (
          <button
            type="button"
            className="ss-btn ss-btn--sm ss-btn--ghost"
            onClick={() => ctx.patch({ sequence: [], captureActive: false, captureError: null })}
          >
            Clear
          </button>
        )}
      </div>
      {editing.captureError && (
        <p className="term-set-warn" role="status">
          {editing.captureError}
        </p>
      )}
    </div>
  );
}

function actionInput(ctx: EditorCtx) {
  const { editing, baseId } = ctx;
  if (editing.isPassthrough) {
    return (
      <input
        type="text"
        className="ss-input term-set-mono"
        aria-labelledby={`${baseId}-action`}
        placeholder="e.g. C-b (chord sent to shell)"
        value={editing.action}
        onChange={(e) => ctx.patch({ action: e.target.value })}
      />
    );
  }
  return (
    <select
      className="ss-select"
      aria-labelledby={`${baseId}-action`}
      value={editing.action}
      onChange={(e) => ctx.patch({ action: e.target.value })}
    >
      {MUX_ACTION_LABELS.map(({ value, label }) => (
        <option key={value} value={value}>
          {label}
        </option>
      ))}
    </select>
  );
}

function actionField(ctx: EditorCtx) {
  const { editing, baseId } = ctx;
  return (
    <div className="term-set-field">
      <span className="ss-label" id={`${baseId}-action`}>Action</span>
      <label className="term-set-switch">
        <input
          type="checkbox"
          role="switch"
          className="ss-switch"
          checked={editing.isPassthrough}
          onChange={(e) =>
            ctx.patch({
              isPassthrough: e.target.checked,
              action: e.target.checked ? "" : (MUX_ACTION_LABELS[0]?.value ?? ""),
            })
          }
        />
        <span>Raw passthrough</span>
      </label>
      {actionInput(ctx)}
    </div>
  );
}

function descriptionField(ctx: EditorCtx) {
  return (
    <div className="term-set-field">
      <label className="ss-label" htmlFor={`${ctx.baseId}-desc`}>
        Description (optional)
      </label>
      <input
        id={`${ctx.baseId}-desc`}
        type="text"
        className="ss-input"
        placeholder="Short note shown in binding list"
        value={ctx.editing.description}
        onChange={(e) => ctx.patch({ description: e.target.value })}
      />
    </div>
  );
}

function editorCard(ctx: EditorCtx) {
  const { editing } = ctx;
  return (
    <div className="ss-card term-set-editor">
      <h5 className="ss-card-title">
        {editing.index === null ? "Add binding" : "Edit binding"}
      </h5>

      {chordSequenceField(ctx)}
      {actionField(ctx)}
      {descriptionField(ctx)}

      <div className="term-set-actions">
        <button type="button" className="ss-btn ss-btn--sm ss-btn--ghost" onClick={ctx.cancelEdit}>
          Cancel
        </button>
        <button type="button" className="ss-btn ss-btn--sm ss-btn--primary" onClick={ctx.saveEdit}>
          {editing.index === null ? "Add" : "Save"}
        </button>
      </div>
    </div>
  );
}

function sectionHeading(keymap: ModeKeymap, isNew: boolean) {
  return (
    <>
      <h4 className="term-set-subhead">
        {MODE_LABELS[keymap.mode] ?? keymap.mode}
        {isNew && <span className="term-set-muted"> (no bindings yet)</span>}
      </h4>

      {keymap.prefix && (
        <p className="term-set-hint">
          Prefix: <kbd className="ss-kbd">{keymap.prefix}</kbd>
        </p>
      )}
    </>
  );
}

function bindingList(
  keymap: ModeKeymap,
  editing: EditingBinding | null,
  startEdit: (i: number) => void,
  onBindingsChange: (bindings: KeyBinding[]) => void,
) {
  if (keymap.bindings.length === 0) return <p className="term-set-hint">No bindings.</p>;
  return (
    <ul className="term-set-list">
      {keymap.bindings.map((b, i) => (
        <BindingRow
          key={i}
          binding={b}
          isEditing={editing?.index === i}
          onEdit={() => startEdit(i)}
          onRemove={() =>
            onBindingsChange(keymap.bindings.filter((_, idx) => idx !== i))
          }
        />
      ))}
    </ul>
  );
}

function patched(e: EditingBinding | null, change: Partial<EditingBinding>): EditingBinding | null {
  return e ? { ...e, ...change } : e;
}

function bindingOfEdit(editing: EditingBinding): KeyBinding {
  return {
    sequence: editing.sequence,
    action: editing.action,
    ...(editing.description ? { description: editing.description } : {}),
  };
}

function bindingsAfterSave(bindings: KeyBinding[], editing: EditingBinding): KeyBinding[] {
  const newBinding = bindingOfEdit(editing);
  return editing.index === null
    ? [...bindings, newBinding]
    : bindings.map((b, i) => (i === editing.index ? newBinding : b));
}

function insertWarningFor(mode: ModeKeymap["mode"], chord: string): string | null {
  return mode === "insert" && isBareInsertDangerous(chord)
    ? `Warning: "${chord}" will capture ordinary input in insert mode.`
    : null;
}

function ModeKeymapSection({
  keymap,
  isNew,
  layout,
  onBindingsChange,
}: ModeKeymapSectionProps) {
  const [editing, setEditing] = useState<EditingBinding | null>(null);
  const captureRef = useRef<HTMLDivElement>(null);
  const baseId = useId();

  const startEdit = (i: number) => {
    const b = keymap.bindings[i];
    if (b === undefined) return;
    setEditing(editingFromBinding(b, i));
  };

  const saveEdit = () => {
    if (!editing) return;
    if (editing.sequence.length === 0) {
      setEditing((e) => patched(e, { captureError: "Capture a chord first." }));
      return;
    }
    onBindingsChange(bindingsAfterSave(keymap.bindings, editing));
    setEditing(null);
  };

  const handleCaptureKeyDown = useCallback(
    (evt: React.KeyboardEvent<HTMLDivElement>) => {
      if (!editing?.captureActive) return;
      evt.preventDefault();
      evt.stopPropagation();
      if (MODIFIER_ONLY.has(evt.key)) return;

      const chord = chordFromEvent(evt.nativeEvent, layout);
      const insertWarning = insertWarningFor(keymap.mode, chord);

      setEditing((e) =>
        patched(e, {
          sequence: [chord],
          captureActive: false,
          captureError: insertWarning,
        }),
      );
    },
    [editing, layout, keymap.mode],
  );

  const activateCapture = () => {
    setEditing((e) => patched(e, { captureActive: true, captureError: null }));
    after(0, () => captureRef.current?.focus());
  };

  const patch = (change: Partial<EditingBinding>) => setEditing((e) => patched(e, change));

  return (
    <section className="term-set-mode" aria-label={MODE_LABELS[keymap.mode] ?? keymap.mode}>
      {sectionHeading(keymap, isNew)}

      {bindingList(keymap, editing, startEdit, onBindingsChange)}

      {editing !== null &&
        editorCard({
          editing,
          baseId,
          captureRef,
          handleCaptureKeyDown,
          activateCapture,
          patch,
          saveEdit,
          cancelEdit: () => setEditing(null),
        })}

      {editing === null && (
        <button
          type="button"
          className="ss-btn ss-btn--sm ss-btn--secondary"
          onClick={() => setEditing(makeBlankEdit())}
        >
          + Add binding
        </button>
      )}
    </section>
  );
}

function BindingRow({
  binding,
  isEditing,
  onEdit,
  onRemove,
}: {
  binding: KeyBinding;
  isEditing: boolean;
  onEdit: () => void;
  onRemove: () => void;
}) {
  const actionLabel =
    MUX_ACTION_LABELS.find((a) => a.value === binding.action)?.label ?? binding.action;

  return (
    <li className="term-set-row" data-editing={isEditing ? "" : undefined}>
      <span className="term-set-chords">
        {binding.sequence.map((chord, i) => (
          <span key={i}>
            {i > 0 && <span className="term-set-muted"> → </span>}
            <kbd className="ss-kbd">{chord}</kbd>
          </span>
        ))}
      </span>
      <span className="term-set-muted" aria-hidden="true">→</span>
      <span className="term-set-row-text">
        {actionLabel}
        {binding.description && (
          <span className="term-set-muted term-set-note">{binding.description}</span>
        )}
      </span>
      <button
        type="button"
        className="ss-iconbtn"
        title="Edit binding"
        aria-label={`Edit binding ${binding.sequence.join(" ")}`}
        onClick={onEdit}
      >
        <span aria-hidden="true">✎</span>
      </button>
      <button
        type="button"
        className="ss-iconbtn term-set-remove"
        title="Remove binding"
        aria-label={`Remove binding ${binding.sequence.join(" ")}`}
        onClick={onRemove}
      >
        <span aria-hidden="true">×</span>
      </button>
    </li>
  );
}

const COMMON_CODES = [
  "CapsLock", "ControlLeft", "ControlRight", "AltLeft", "AltRight",
  "MetaLeft", "MetaRight", "ShiftLeft", "ShiftRight",
  "Tab", "Escape", "Backspace", "Enter",
];

export function ModmapEditor({
  config,
  onChange,
}: {
  config: TerminalConfig;
  onChange: (cfg: TerminalConfig) => void;
}) {
  const modmap: ModmapEntry[] = config.modmap;
  const [adding, setAdding] = useState(false);
  const [newFrom, setNewFrom] = useState("CapsLock");
  const [newTo, setNewTo] = useState("ControlLeft");
  const [addError, setAddError] = useState<string | null>(null);
  const baseId = useId();

  const commitModmap = (next: ModmapEntry[]) => {
    const updated: TerminalConfig = { ...config, preset: "custom", modmap: next };
    if (validateConfig(updated as unknown).length === 0) onChange(updated);
  };

  const addEntry = () => {
    if (!newFrom.trim()) { setAddError("From key required."); return; }
    if (!newTo.trim()) { setAddError("To key required."); return; }
    if (newFrom === newTo) { setAddError("From and To must differ."); return; }
    commitModmap([...modmap, { from: newFrom.trim(), to: newTo.trim() }]);
    setAdding(false);
    setNewFrom("CapsLock");
    setNewTo("ControlLeft");
    setAddError(null);
  };

  return (
    <div className="term-set-stack">
      {modmap.length > 0 && (
        <ul className="term-set-list">
          {modmap.map((entry, i) => (
            <li key={i} className="term-set-row">
              <kbd className="ss-kbd">{entry.from}</kbd>
              <span className="term-set-muted" aria-hidden="true">→</span>
              <kbd className="ss-kbd">{entry.to}</kbd>
              <span className="term-set-row-text" />
              <button
                type="button"
                className="ss-iconbtn term-set-remove"
                title="Remove remap"
                aria-label={`Remove remap ${entry.from} to ${entry.to}`}
                onClick={() => commitModmap(modmap.filter((_, idx) => idx !== i))}
              >
                <span aria-hidden="true">×</span>
              </button>
            </li>
          ))}
        </ul>
      )}

      {adding ? (
        <div className="ss-card term-set-editor">
          <h5 className="ss-card-title">Add key remap</h5>
          <div className="term-set-inline">
            <div className="term-set-field term-set-grow">
              <label className="ss-label" htmlFor={`${baseId}-from`}>From (event.code)</label>
              <input
                id={`${baseId}-from`}
                list={`${baseId}-codes`}
                className="ss-input term-set-mono"
                value={newFrom}
                onChange={(e) => setNewFrom(e.target.value)}
                placeholder="e.g. CapsLock"
              />
            </div>
            <div className="term-set-field term-set-grow">
              <label className="ss-label" htmlFor={`${baseId}-to`}>To (event.code)</label>
              <input
                id={`${baseId}-to`}
                list={`${baseId}-codes`}
                className="ss-input term-set-mono"
                value={newTo}
                onChange={(e) => setNewTo(e.target.value)}
                placeholder="e.g. ControlLeft"
              />
            </div>
            <datalist id={`${baseId}-codes`}>
              {COMMON_CODES.map((c) => (
                <option key={c} value={c} />
              ))}
            </datalist>
          </div>
          {addError && (
            <p className="term-set-error" role="alert">
              {addError}
            </p>
          )}
          <div className="term-set-actions">
            <button
              type="button"
              className="ss-btn ss-btn--sm ss-btn--ghost"
              onClick={() => { setAdding(false); setAddError(null); }}
            >
              Cancel
            </button>
            <button type="button" className="ss-btn ss-btn--sm ss-btn--primary" onClick={addEntry}>
              Add
            </button>
          </div>
        </div>
      ) : (
        <button
          type="button"
          className="ss-btn ss-btn--sm ss-btn--secondary"
          onClick={() => setAdding(true)}
        >
          + Add remap
        </button>
      )}
    </div>
  );
}
