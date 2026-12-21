import { useCallback, useEffect, useId, useRef, useState } from "react";
import type { ChangeEvent, FormEvent, KeyboardEvent as ReactKeyboardEvent, RefObject } from "react";
import {
  applyDirChoice,
  createWorkspaceWithDir,
  dirErrorText,
  fetchDirListing,
  patchWorkspaceDir,
  type DirListing,
} from "./workspaceDirApi";
import "./workspaceDir.css";

export type WorkspaceFormMode =
  | { kind: "create"; activate?: boolean }
  | { kind: "edit"; workspaceId: string };

export interface WorkspaceFormDone {
  id: string;
  dir: string;
  name: string;
}

export interface WorkspaceCreateFormProps {
  mode: WorkspaceFormMode;
  initialDir?: string;
  initialName?: string;
  nameRef?: RefObject<HTMLInputElement | null>;
  onDone: (done: WorkspaceFormDone) => void;
  onCancel?: () => void;
}

export function WorkspaceCreateForm({ mode, initialDir = "", initialName = "", nameRef, onDone, onCancel }: WorkspaceCreateFormProps) {
  const uid = useId();
  const nameId = `${uid}-name`;
  const dirId = `${uid}-dir`;
  const listId = `${uid}-list`;
  const errId = `${uid}-err`;
  const [name, setName] = useState(initialName);
  const [dir, setDir] = useState(initialDir);
  const [listing, setListing] = useState<DirListing | null>(null);
  const [listedFor, setListedFor] = useState<string | null>(null);
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(-1);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const abortRef = useRef<AbortController | null>(null);
  const editing = mode.kind === "edit";

  const load = useCallback((path: string) => {
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    void fetchDirListing(path, controller.signal).then((result) => {
      if (controller.signal.aborted) return;
      if (result.kind === "success") {
        setListing(result.data);
        setListedFor(path);
        setActive(-1);
        setError("");
      } else {
        setListing(null);
        setListedFor(null);
        setError(dirErrorText(result));
      }
    });
  }, []);

  useEffect(() => () => abortRef.current?.abort(), []);

  const entries = listing?.dirs ?? [];
  const showList = open && entries.length > 0;

  const onDirInput = (e: ChangeEvent<HTMLInputElement>) => {
    setDir(e.target.value);
    setOpen(true);
    load(e.target.value);
  };

  const choose = (index: number) => {
    const picked = entries[index];
    if (picked === undefined || listedFor !== dir) return;
    const next = applyDirChoice(dir, picked);
    setDir(next);
    setActive(-1);
    load(next);
  };

  const goUp = () => {
    if (listing?.parent == null) return;
    const next = listing.parent.endsWith("/") ? listing.parent : `${listing.parent}/`;
    setDir(next);
    setOpen(true);
    load(next);
  };

  const onDirKey = (e: ReactKeyboardEvent<HTMLInputElement>) => {
    if (e.key === "Escape") {
      if (showList) {
        e.preventDefault();
        e.stopPropagation();
        setOpen(false);
        setActive(-1);
      }
      return;
    }
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      if (entries.length === 0) return;
      e.preventDefault();
      setOpen(true);
      const step = e.key === "ArrowDown" ? 1 : -1;
      setActive((cur) => (cur + step + entries.length + (cur < 0 && step < 0 ? 1 : 0)) % entries.length);
      return;
    }
    if (e.key === "Enter" && showList && active >= 0) {
      e.preventDefault();
      choose(active);
    }
  };

  const onKey = (e: ReactKeyboardEvent<HTMLFormElement>) => {
    if (e.key === "Escape" && !e.defaultPrevented && onCancel !== undefined) {
      e.preventDefault();
      onCancel();
    }
  };

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    const trimmedDir = dir.trim();
    const trimmedName = name.trim();
    if (!editing && trimmedName === "") {
      setError("Enter a workspace name.");
      return;
    }
    if (trimmedDir === "") {
      setError("Choose a working directory.");
      return;
    }
    setBusy(true);
    setError("");
    const result =
      mode.kind === "edit"
        ? await patchWorkspaceDir(mode.workspaceId, trimmedDir)
        : await createWorkspaceWithDir(trimmedName, trimmedDir, mode.activate === true);
    setBusy(false);
    if (result.kind !== "success") {
      setError(dirErrorText(result));
      return;
    }
    onDone({ id: result.data.id, dir: result.data.dir ?? trimmedDir, name: trimmedName });
  };

  return (
    <form className="ws-dir-form" onSubmit={submit} onKeyDown={onKey} noValidate>
      {!editing && (
        <div className="ws-dir-row">
          <label htmlFor={nameId}>Workspace name</label>
          <input id={nameId} ref={nameRef} aria-label="New workspace name" type="text" value={name} onChange={(e) => setName(e.target.value)} autoComplete="off" />
        </div>
      )}
      <div className="ws-dir-row">
        <label htmlFor={dirId}>Working directory</label>
        <div className="ws-dir-combo">
          <input
            id={dirId}
            type="text"
            role="combobox"
            aria-autocomplete="list"
            aria-expanded={showList}
            aria-controls={listId}
            aria-required="true"
            aria-invalid={error !== ""}
            aria-describedby={error !== "" ? errId : undefined}
            aria-activedescendant={showList && active >= 0 ? `${listId}-${active}` : undefined}
            value={dir}
            placeholder="~/projects/my-app"
            autoComplete="off"
            spellCheck={false}
            onChange={onDirInput}
            onKeyDown={onDirKey}
            onFocus={() => {
              setOpen(true);
              load(dir);
            }}
          />
          <button
            type="button"
            className="ws-dir-up"
            aria-label="Up one folder"
            disabled={listing?.parent == null}
            onClick={goUp}
          >
            Up
          </button>
          <ul id={listId} role="listbox" aria-label="Matching folders" className="ws-dir-list" hidden={!showList}>
            {entries.map((entry, i) => (
              <li
                key={entry}
                id={`${listId}-${i}`}
                role="option"
                aria-selected={i === active}
                className={i === active ? "ws-dir-opt ws-dir-opt-active" : "ws-dir-opt"}
                onMouseDown={(ev) => {
                  ev.preventDefault();
                  choose(i);
                }}
              >
                {entry}
              </li>
            ))}
          </ul>
        </div>
        {listing?.truncated === true && <p className="ws-dir-hint">Showing the first folders. Keep typing to narrow.</p>}
      </div>
      {error !== "" && (
        <p id={errId} role="alert" className="ws-dir-error">
          {error}
        </p>
      )}
      <div className="ws-dir-actions">
        {onCancel !== undefined && (
          <button type="button" onClick={onCancel}>
            Cancel
          </button>
        )}
        <button type="submit" disabled={busy} aria-label={editing ? "Save directory" : "Create workspace"}>
          {editing ? "Save directory" : "Create workspace"}
        </button>
      </div>
    </form>
  );
}
