import { type KeyboardEvent as ReactKeyboardEvent, type RefObject, useCallback, useEffect, useId, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { FolderBrowser } from "../../components/FolderBrowser";
import { csrfHeaders } from "../../lib/csrf";

const MAX_LABEL = 30;

export function workingDirLabel(path: string): string {
  const trimmed = path.trim();
  if (trimmed === "") return "Default folder";
  const home = /^(?:\/home\/[^/]+|\/Users\/[^/]+|[A-Za-z]:\\Users\\[^\\]+)(?=[\\/]|$)/.exec(trimmed);
  const short = home === null ? trimmed : `~${trimmed.slice(home[0].length)}`;
  if (short.length <= MAX_LABEL) return short;
  return `${short.slice(0, 10)}…${short.slice(short.length - 17)}`;
}

interface BrowseReply {
  ok?: boolean;
  path?: string;
  error?: string;
}

export async function validateFolder(
  raw: string,
): Promise<{ ok: true; path: string } | { ok: false; error: string }> {
  try {
    const qs = new URLSearchParams({ path: raw, files: "0" });
    const res = await fetch(`/api/json/browse-dir?${qs.toString()}`, { headers: { ...csrfHeaders() } });
    const data = (await res.json()) as BrowseReply;
    if (data.ok === true && typeof data.path === "string" && data.path !== "") {
      return { ok: true, path: data.path };
    }
    return { ok: false, error: data.error || "The server did not accept that folder." };
  } catch (e) {
    return { ok: false, error: e instanceof Error ? e.message : "The folder check failed." };
  }
}

export interface WorkingDirEditorProps {
  value: string;
  onSave: (path: string) => void;
  labelledBy?: string;
}

export function WorkingDirEditor({ value, onSave, labelledBy }: WorkingDirEditorProps) {
  const [input, setInput] = useState(value);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);
  const [browsing, setBrowsing] = useState(false);
  const errorId = useId();

  useEffect(() => {
    setInput(value);
  }, [value]);

  const save = useCallback(
    async (raw: string) => {
      setSaved(false);
      if (raw.trim() === "") {
        setError(null);
        onSave("");
        setSaved(true);
        return;
      }
      setBusy(true);
      const result = await validateFolder(raw.trim());
      setBusy(false);
      if (!result.ok) {
        setError(result.error);
        return;
      }
      setError(null);
      setInput(result.path);
      onSave(result.path);
      setSaved(true);
    },
    [onSave],
  );

  return (
    <div className="term-wd-editor">
      <form
        className="term-wd-row"
        onSubmit={(e) => {
          e.preventDefault();
          void save(input);
        }}
      >
        <input
          className="term-wd-input"
          value={input}
          spellCheck={false}
          placeholder="Standard folder. Type a path such as ~/src."
          aria-label={labelledBy === undefined ? "Default folder for new sessions" : undefined}
          aria-labelledby={labelledBy}
          aria-invalid={error !== null}
          aria-describedby={error !== null ? errorId : undefined}
          disabled={busy}
          onChange={(e) => {
            setInput(e.target.value);
            setSaved(false);
          }}
        />
        <button type="button" className="ss-btn term-wd-btn" onClick={() => setBrowsing(true)}>
          Browse…
        </button>
      </form>
      <div className="term-wd-row">
        <button
          type="button"
          className="ss-btn term-wd-btn"
          disabled={busy}
          onClick={() => void save(input)}
        >
          Use this folder
        </button>
        <button
          type="button"
          className="ss-btn term-wd-btn"
          disabled={busy}
          onClick={() => {
            setInput("");
            void save("");
          }}
        >
          Reset
        </button>
      </div>
      {error !== null && (
        <p id={errorId} className="term-set-error" role="alert">
          {error}
        </p>
      )}
      {saved && error === null && (
        <p className="term-set-hint" role="status">
          Saved. New sessions start in this folder.
        </p>
      )}
      <p className="term-set-hint">
        This folder applies to new sessions only. Open sessions keep their folder.
      </p>
      {browsing &&
        createPortal(
          <FolderBrowser
            open
            title="Default folder for new sessions"
            initialPath={value}
            onSelect={(p) => {
              setBrowsing(false);
              setInput(p);
              void save(p);
            }}
            onClose={() => setBrowsing(false)}
          />,
          document.body,
        )}
    </div>
  );
}

export interface WorkingDirChipProps {
  value: string;
  onChange: (path: string) => void;
}

function FolderIcon() {
  return (
    <svg className="ss-icon" viewBox="0 0 24 24" aria-hidden="true">
      <path d="M3 6.5A1.5 1.5 0 0 1 4.5 5h4.6l2 2.5h8.4A1.5 1.5 0 0 1 21 9v9.5a1.5 1.5 0 0 1-1.5 1.5h-15A1.5 1.5 0 0 1 3 18.5z" />
    </svg>
  );
}

const MODAL_SELECTOR = '[aria-modal="true"]';

function isInsideModal(target: EventTarget | null): boolean {
  return ((target as Element | null)?.closest?.(MODAL_SELECTOR) ?? null) !== null;
}

function useOutsidePress(
  open: boolean,
  wrapRef: RefObject<HTMLDivElement | null>,
  setOpen: (open: boolean) => void,
): void {
  useEffect(() => {
    if (!open) return;
    const onDown = (e: Event) => {
      const wrap = wrapRef.current;
      if (wrap === null || !(e.target instanceof Node)) return;
      if (wrap.contains(e.target) || isInsideModal(e.target)) return;
      setOpen(false);
    };
    document.addEventListener("pointerdown", onDown);
    return () => document.removeEventListener("pointerdown", onDown);
  }, [open, wrapRef, setOpen]);
}

function onPopoverKeyDown(e: ReactKeyboardEvent, close: () => void): void {
  if (e.key !== "Escape" || isInsideModal(e.target)) return;
  e.stopPropagation();
  close();
}

export function WorkingDirChip({ value, onChange }: WorkingDirChipProps) {
  const [open, setOpen] = useState(false);
  const chipRef = useRef<HTMLButtonElement>(null);
  const wrapRef = useRef<HTMLDivElement>(null);
  const dialogId = useId();
  const titleId = useId();

  const close = useCallback(() => {
    setOpen(false);
    chipRef.current?.focus();
  }, []);

  useOutsidePress(open, wrapRef, setOpen);

  useEffect(() => {
    if (open) wrapRef.current?.querySelector<HTMLElement>(".term-wd-input")?.focus();
  }, [open]);

  const label = workingDirLabel(value);
  const full = value === "" ? "Default folder for new sessions: the standard folder" : value;
  return (
    <div className="term-wd" ref={wrapRef}>
      <button
        ref={chipRef}
        type="button"
        className="term-wd-chip"
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-controls={open ? dialogId : undefined}
        aria-label={`${label}, default folder for new sessions`}
        title={full}
        onClick={() => setOpen((o) => !o)}
      >
        <FolderIcon />
        <span className="term-wd-label">{label}</span>
      </button>
      {open && (
        <div
          id={dialogId}
          className="term-wd-pop"
          role="dialog"
          aria-labelledby={titleId}
          onKeyDown={(e) => onPopoverKeyDown(e, close)}
        >
          <h2 id={titleId} className="term-wd-title">
            Default folder for new sessions
          </h2>
          <WorkingDirEditor
            value={value}
            onSave={(p) => {
              onChange(p);
            }}
            labelledBy={titleId}
          />
        </div>
      )}
    </div>
  );
}
