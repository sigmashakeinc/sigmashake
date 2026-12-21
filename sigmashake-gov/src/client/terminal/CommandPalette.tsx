import {
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type KeyboardEvent as ReactKeyboardEvent,
  type ReactElement,
  type RefObject,
} from "react";
import type { MuxAction, TerminalConfig } from "./keymap/types";
import { MUX_ACTION_LABELS } from "./keymap/capture";
import { actionSequences } from "./prefixHud";

export interface CommandPaletteAvailability {
  available: boolean;
  reason?: string;
}

export interface CommandPaletteProps {
  config: TerminalConfig;
  onDispatch: (action: MuxAction) => void;
  onClose: () => void;
  isAvailable?: (action: MuxAction) => CommandPaletteAvailability;
}

export interface PaletteRow {
  action: MuxAction;
  label: string;
  sequences: string[];
  available: boolean;
  reason: string | undefined;
}

const ALWAYS_AVAILABLE: CommandPaletteAvailability = { available: true };

export function buildPaletteRows(
  config: TerminalConfig,
  isAvailable?: (action: MuxAction) => CommandPaletteAvailability,
): PaletteRow[] {
  return MUX_ACTION_LABELS.map(({ value, label }) => {
    const av = isAvailable ? isAvailable(value) : ALWAYS_AVAILABLE;
    return {
      action: value,
      label,
      sequences: actionSequences(config, value),
      available: av.available,
      reason: av.reason,
    };
  });
}

export function filterPaletteRows(rows: PaletteRow[], query: string): PaletteRow[] {
  const q = query.trim().toLowerCase();
  if (!q) return rows;
  return rows.filter(
    (r) => r.label.toLowerCase().includes(q) || r.action.toLowerCase().includes(q),
  );
}

export interface ContainerLike {
  contains(target: unknown): boolean;
}

export function shouldRefocusPaletteInput(
  dialogEl: ContainerLike | null,
  focusTarget: unknown,
): boolean {
  if (!dialogEl) return true;
  return !dialogEl.contains(focusTarget);
}

function usePaletteInputFocus(
  inputRef: RefObject<HTMLInputElement | null>,
  dialogRef: RefObject<HTMLDivElement | null>,
): void {
  useLayoutEffect(() => {
    inputRef.current?.focus();
  }, [inputRef]);

  useEffect(() => {
    const onDocumentFocusIn = (event: FocusEvent) => {
      if (shouldRefocusPaletteInput(dialogRef.current, event.target)) {
        inputRef.current?.focus();
      }
    };
    document.addEventListener("focusin", onDocumentFocusIn);

    return () => {
      document.removeEventListener("focusin", onDocumentFocusIn);
    };
  }, [inputRef, dialogRef]);
}

function handleBackdropKey(
  e: ReactKeyboardEvent<HTMLDivElement>,
  onClose: () => void,
  inputRef: RefObject<HTMLInputElement | null>,
): void {
  if (e.key === "Escape") {
    e.preventDefault();
    onClose();
    return;
  }
  if (e.key === "Tab") {
    e.preventDefault();
    inputRef.current?.focus();
  }
}

function handleInputKey(
  e: ReactKeyboardEvent<HTMLInputElement>,
  moveActive: (direction: 1 | -1) => void,
  activateActive: () => void,
): void {
  if (e.key === "ArrowDown") {
    e.preventDefault();
    moveActive(1);
  } else if (e.key === "ArrowUp") {
    e.preventDefault();
    moveActive(-1);
  } else if (e.key === "Enter") {
    e.preventDefault();
    activateActive();
  }
}

const KBD_LAYOUT: CSSProperties = { whiteSpace: "nowrap" };

function sequencesNode(sequences: readonly string[]): ReactElement {
  return (
    <span style={{ display: "flex", gap: 6, flexShrink: 0 }}>
      {sequences.length > 0 ? (
        sequences.map((seq) => (
          <kbd key={seq} className="ss-kbd" style={KBD_LAYOUT}>
            {seq}
          </kbd>
        ))
      ) : (
        <span style={{ fontSize: 10.5, color: "var(--color-fg-4)" }}>unbound</span>
      )}
    </span>
  );
}

interface PaletteRowContext {
  listboxId: string;
  activeIndex: number;
  rowRefs: { current: Array<HTMLDivElement | null> };
  setActiveIndex: (index: number) => void;
  activate: (row: PaletteRow | undefined) => void;
}

function paletteRowNode(row: PaletteRow, i: number, ctx: PaletteRowContext): ReactElement {
  const rowId = `${ctx.listboxId}-opt-${i}`;
  const reasonId = `${rowId}-reason`;
  const isActive = i === ctx.activeIndex;
  const hasReason = !row.available && !!row.reason;
  return (
    <div
      key={row.action}
      id={rowId}
      ref={(node) => { ctx.rowRefs.current[i] = node; }}
      role="option"
      aria-selected={isActive}
      aria-disabled={!row.available}
      aria-describedby={hasReason ? reasonId : undefined}
      title={!row.available ? row.reason : undefined}
      onMouseEnter={() => ctx.setActiveIndex(i)}
      onClick={() => ctx.activate(row)}
      className={`ghostmux-command-palette-row${isActive ? " ghostmux-command-palette-row--active" : ""}`}
      style={{
        display: "flex",
        alignItems: "center",
        justifyContent: "space-between",
        gap: 12,
        padding: "8px 10px",
        borderRadius: 6,
        fontSize: 12.5,
        cursor: row.available ? "pointer" : "not-allowed",
        background: isActive
          ? "color-mix(in oklab, var(--color-hig-blue) 14%, transparent)"
          : "transparent",
        opacity: row.available ? 1 : 0.5,
      }}
    >
      <span style={{ color: "var(--color-fg-1)" }}>
        {row.label}
        {hasReason && (
          <span
            id={reasonId}
            style={{ marginLeft: 8, fontSize: 10.5, color: "var(--color-fg-4)" }}
          >
            ({row.reason})
          </span>
        )}
      </span>
      {sequencesNode(row.sequences)}
    </div>
  );
}

export function CommandPalette({
  config,
  onDispatch,
  onClose,
  isAvailable,
}: CommandPaletteProps) {
  const [query, setQuery] = useState("");
  const [activeIndex, setActiveIndex] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);
  const dialogRef = useRef<HTMLDivElement>(null);
  const rowRefs = useRef<Array<HTMLDivElement | null>>([]);
  const listboxId = useId();

  const rows: PaletteRow[] = useMemo(
    () => buildPaletteRows(config, isAvailable),
    [config, isAvailable],
  );

  const filtered = useMemo(() => filterPaletteRows(rows, query), [rows, query]);

  useEffect(() => {
    setActiveIndex((prev) => (filtered.length === 0 ? 0 : Math.min(prev, filtered.length - 1)));
  }, [filtered.length]);

  usePaletteInputFocus(inputRef, dialogRef);

  useEffect(() => {
    rowRefs.current[activeIndex]?.scrollIntoView({ block: "nearest" });
  }, [activeIndex]);

  const activate = (row: PaletteRow | undefined) => {
    if (!row || !row.available) return;
    onDispatch(row.action);
    onClose();
  };

  const moveActive = (direction: 1 | -1) => {
    if (filtered.length === 0) return;
    setActiveIndex((prev) => (prev + direction + filtered.length) % filtered.length);
  };

  const activeId = filtered.length > 0 ? `${listboxId}-opt-${activeIndex}` : undefined;
  const rowCtx: PaletteRowContext = { listboxId, activeIndex, rowRefs, setActiveIndex, activate };

  return (
    <div
      className="ghostmux-page ghostmux-modal-backdrop"
      style={{
        position: "absolute",
        inset: 0,
        zIndex: 75,
        display: "flex",
        alignItems: "flex-start",
        justifyContent: "center",
        paddingTop: "10vh",
      }}
      onClick={(e) => { if (e.target === e.currentTarget) onClose(); }}
      onKeyDown={(e) => handleBackdropKey(e, onClose, inputRef)}
      // eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex
      tabIndex={-1}
    >
      <div
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-label="Command palette"
        className="ghostmux-modal ghostmux-command-palette"
        style={{
          width: "min(96vw, 520px)",
          maxHeight: "70vh",
          display: "flex",
          flexDirection: "column",
          padding: 0,
          overflow: "hidden",
          fontFamily: "var(--ss-font-code)",
        }}
        onClick={(e) => e.stopPropagation()}
      >
        <input
          ref={inputRef}
          type="text"
          role="combobox"
          aria-expanded="true"
          aria-controls={listboxId}
          aria-activedescendant={activeId}
          aria-autocomplete="list"
          aria-label="Search terminal commands"
          placeholder="Search commands…"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          onKeyDown={(e) => handleInputKey(e, moveActive, () => activate(filtered[activeIndex]))}
          style={{
            padding: "12px 16px",
            fontSize: 14,
            border: "none",
            borderBottom: "1px solid var(--color-line-0)",
            background: "transparent",
            color: "var(--color-fg-0)",
            outline: "none",
          }}
        />
        <div
          id={listboxId}
          role="listbox"
          aria-label="Terminal commands"
          style={{ overflowY: "auto", padding: 6 }}
        >
          {filtered.length === 0 && (
            <div style={{ padding: 16, fontSize: 12, color: "var(--color-fg-3)", textAlign: "center" }}>
              No matching commands
            </div>
          )}
          {filtered.map((row, i) => paletteRowNode(row, i, rowCtx))}
        </div>
      </div>
    </div>
  );
}
