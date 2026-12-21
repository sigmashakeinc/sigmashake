import { useId, useState, type CSSProperties, type KeyboardEvent, type MutableRefObject } from "react";
import { WORKSPACE_NAME_MAX, deleteConfirmText } from "./workspaceManage";
import { windowCountText, workspaceWindowCount } from "./workspaceRailModel";
import type { DrawerWorkspace } from "./WorkspaceDrawer";

type ButtonRef = MutableRefObject<HTMLButtonElement | null>;

const actionRow: CSSProperties = { display: "flex", gap: 6, marginTop: 6 };
const summaryRow: CSSProperties = { display: "flex", alignItems: "center", gap: 8 };
const countStyle: CSSProperties = { fontSize: 10, color: "var(--color-fg-3)", marginTop: 1 };
const confirmRow: CSSProperties = { ...actionRow, alignItems: "center", flexWrap: "wrap" };
const confirmText: CSSProperties = { fontSize: 11, color: "var(--color-fg-1)" };
const renameField: CSSProperties = { fontSize: 12, padding: "4px 8px" };

function nameStyle(isActive: boolean): CSSProperties {
  return {
    fontSize: 12,
    fontWeight: 500,
    color: isActive ? "var(--color-hig-blue)" : "var(--color-fg-0)",
    whiteSpace: "nowrap",
    overflow: "hidden",
    textOverflow: "ellipsis",
  };
}

interface LoadButtonProps {
  ws: DrawerWorkspace;
  isActive: boolean;
  problemId: string | null;
  onLoad: (id: string) => Promise<void>;
}

function LoadButton({ ws, isActive, problemId, onLoad }: LoadButtonProps) {
  const [loading, setLoading] = useState(false);
  const verb = isActive ? "Reload" : "Load";

  async function load() {
    if (loading) return;
    setLoading(true);
    await onLoad(ws.id);
    setLoading(false);
  }

  return (
    <button
      type="button"
      className="ss-btn ss-btn--secondary ss-btn--sm"
      data-action="load"
      aria-disabled={loading}
      aria-label={`${verb} ${ws.name}`}
      aria-describedby={problemId ?? undefined}
      onClick={() => void load()}
    >
      {loading ? "…" : verb}
    </button>
  );
}

export interface RowSummaryProps {
  ws: DrawerWorkspace;
  isActive: boolean;
  formatUpdated: (iso: string) => string;
  problemId: string | null;
  onLoad: (id: string) => Promise<void>;
}

export function RowSummary({ ws, isActive, formatUpdated, problemId, onLoad }: RowSummaryProps) {
  return (
    <div style={summaryRow}>
      <div style={{ flex: 1, overflow: "hidden" }}>
        <div data-workspace-name="" style={nameStyle(isActive)}>
          {isActive && <span style={{ marginRight: 4, opacity: 0.7 }}>▶</span>}
          {ws.name}
        </div>
        <div style={countStyle}>
          {windowCountText(workspaceWindowCount(ws))} · {formatUpdated(ws.updated)}
        </div>
      </div>
      <LoadButton ws={ws} isActive={isActive} problemId={problemId} onLoad={onLoad} />
    </div>
  );
}

export interface RowActionsProps {
  ws: DrawerWorkspace;
  problemId: string | null;
  renameRef: ButtonRef;
  folderRef: ButtonRef;
  deleteRef: ButtonRef;
  onRename: () => void;
  onFolder: () => void;
  onDelete: () => void;
}

export function RowActions(props: RowActionsProps) {
  const { ws, problemId, renameRef, folderRef, deleteRef, onRename, onFolder, onDelete } = props;

  return (
    <div style={actionRow}>
      <button
        ref={renameRef}
        type="button"
        className="ss-btn ss-btn--secondary ss-btn--sm"
        data-action="rename"
        aria-label={`Rename ${ws.name}`}
        onClick={onRename}
      >
        Rename
      </button>
      <button
        ref={folderRef}
        type="button"
        className="ss-btn ss-btn--secondary ss-btn--sm"
        data-action="folder"
        aria-label={`Change folder of ${ws.name}`}
        title={ws.dir ?? "No working directory"}
        onClick={onFolder}
      >
        Folder
      </button>
      <button
        ref={deleteRef}
        type="button"
        className="ss-btn ss-btn--danger ss-btn--sm"
        data-action="delete"
        aria-label={`Delete ${ws.name}`}
        aria-describedby={problemId ?? undefined}
        onClick={onDelete}
      >
        Delete
      </button>
    </div>
  );
}

export interface RenameFormProps {
  ws: DrawerWorkspace;
  draft: string;
  busy: boolean;
  problemId: string | null;
  inputRef: MutableRefObject<HTMLInputElement | null>;
  onDraft: (value: string) => void;
  onKeyDown: (e: KeyboardEvent<HTMLInputElement>) => void;
  onSave: () => void;
  onCancel: () => void;
}

export function RenameForm(props: RenameFormProps) {
  const { ws, draft, busy, problemId, inputRef, onDraft, onKeyDown, onSave, onCancel } = props;
  return (
    <div style={actionRow}>
      <input
        ref={inputRef}
        value={draft}
        maxLength={WORKSPACE_NAME_MAX}
        aria-label={`New name for ${ws.name}`}
        aria-invalid={problemId !== null}
        aria-describedby={problemId ?? undefined}
        aria-busy={busy}
        className="ghostmux-field"
        style={renameField}
        readOnly={busy}
        onChange={(e) => onDraft(e.target.value)}
        onKeyDown={onKeyDown}
      />
      <button
        type="button"
        className="ss-btn ss-btn--secondary ss-btn--sm"
        data-action="save"
        aria-disabled={busy}
        onClick={onSave}
      >
        {busy ? "…" : "Save"}
      </button>
      <button type="button" className="ss-btn ss-btn--ghost ss-btn--sm" data-action="cancel" aria-disabled={busy} onClick={onCancel}>
        Cancel
      </button>
    </div>
  );
}

export interface DeleteConfirmProps {
  ws: DrawerWorkspace;
  windows: number;
  busy: boolean;
  keepRef: ButtonRef;
  onKeyDown: (e: KeyboardEvent<HTMLDivElement>) => void;
  onConfirm: () => void;
  onKeep: () => void;
}

export function DeleteConfirm({ ws, windows, busy, keepRef, onKeyDown, onConfirm, onKeep }: DeleteConfirmProps) {
  const textId = useId();
  return (
    <div
      role="group"
      aria-label={`Delete ${ws.name}?`}
      aria-describedby={textId}
      style={confirmRow}
      onKeyDown={onKeyDown}
    >
      <span id={textId} style={confirmText} aria-live="polite">
        {busy
          ? `Deleting… ${windows > 0 ? `closing ${windowCountText(windows)}` : ""}`.trim()
          : deleteConfirmText(ws.name, windows)}
      </span>
      <button
        type="button"
        className="ss-btn ss-btn--danger ss-btn--sm"
        data-action="confirm-delete"
        aria-label={`Delete workspace ${ws.name}`}
        aria-disabled={busy}
        onClick={onConfirm}
      >
        {busy ? "…" : "Delete workspace"}
      </button>
      <button
        ref={keepRef}
        type="button"
        className="ss-btn ss-btn--secondary ss-btn--sm"
        data-action="keep"
        aria-disabled={busy}
        onClick={onKeep}
      >
        Cancel
      </button>
    </div>
  );
}
