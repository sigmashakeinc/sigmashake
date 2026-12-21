import {
  useEffect,
  useId,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
} from "react";
import { menuKeyTarget } from "./OverflowMenu";
import { clampContextMenuPosition } from "./contextMenuPosition";
import type { ContextMenuPoint, ContextMenuViewport } from "./contextMenuPosition";

export type ContextMenuCommandId =
  | "copy"
  | "copy-one-line"
  | "select-all"
  | "clear"
  | "dock-left"
  | "dock-right"
  | "dock-top"
  | "dock-bottom"
  | "dock-persona";

export interface ContextMenuCommand {
  id: ContextMenuCommandId;
  label: string;
  onSelect: () => void;
  disabled?: boolean;
  guardReason?: string | undefined;
}

export interface ContextMenuInputs {
  hasSelection: boolean;
}

export interface ContextMenuCallbacks {
  onCopy: () => void;
  onCopyOneLine: () => void;
  onSelectAll: () => void;
  onClear: () => void;
}

export function buildContextMenuCommands(
  inputs: ContextMenuInputs,
  callbacks: ContextMenuCallbacks,
): ContextMenuCommand[] {
  return [
    {
      id: "copy",
      label: "Copy",
      onSelect: callbacks.onCopy,
      guardReason: inputs.hasSelection ? undefined : "No text selected",
    },
    {
      id: "copy-one-line",
      label: "Copy as one line",
      onSelect: callbacks.onCopyOneLine,
      guardReason: inputs.hasSelection ? undefined : "No text selected",
    },
    {
      id: "select-all",
      label: "Select all",
      onSelect: callbacks.onSelectAll,
    },
    {
      id: "clear",
      label: "Clear",
      onSelect: callbacks.onClear,
    },
  ];
}

export function pasteHintText(): string {
  return "Paste: Shift+right-click for the browser's menu";
}

export interface ContextMenuProps {
  point: ContextMenuPoint;
  commands: ContextMenuCommand[];
  onClose: () => void;
  label?: string;
  hint?: string;
}

const MENU_WIDTH = 250;
const ITEM_HEIGHT = 34;
const HINT_HEIGHT = 30;
const MENU_PADDING = 12;

const FALLBACK_VIEWPORT: ContextMenuViewport = { width: 1280, height: 800 };

function readViewport(): ContextMenuViewport {
  if (typeof window === "undefined") return FALLBACK_VIEWPORT;
  return { width: window.innerWidth, height: window.innerHeight };
}

function useViewportSize(): ContextMenuViewport {
  const [viewport, setViewport] = useState<ContextMenuViewport>(() => readViewport());

  useEffect(() => {
    const onResize = () => {
      setViewport({ width: window.innerWidth, height: window.innerHeight });
    };
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, []);
  return viewport;
}

function itemColor(command: ContextMenuCommand): string {
  if (command.disabled) return "var(--color-fg-4)";
  return command.guardReason ? "var(--color-fg-3)" : "var(--color-fg-0)";
}

interface MenuItemContext {
  hintId: string;
  itemRefs: { current: Array<HTMLButtonElement | null> };
  activate: (command: ContextMenuCommand) => void;
}

function menuItemNode(command: ContextMenuCommand, index: number, ctx: MenuItemContext) {
  const describedBy = command.guardReason ? `${ctx.hintId}-${command.id}` : undefined;
  return (
    <div key={command.id}>
      <button
        ref={(node) => {
          ctx.itemRefs.current[index] = node;
        }}
        type="button"
        role="menuitem"
        disabled={command.disabled}
        aria-disabled={command.guardReason ? "true" : undefined}
        aria-describedby={describedBy}
        title={command.guardReason}
        style={{
          display: "flex",
          alignItems: "center",
          width: "100%",
          minHeight: 30,
          padding: "6px 10px",
          border: 0,
          borderRadius: 6,
          background: "transparent",
          color: itemColor(command),
          textAlign: "left",
          cursor: command.disabled ? "default" : "pointer",
          fontSize: 12.5,
        }}
        onClick={() => ctx.activate(command)}
      >
        {command.label}
      </button>
      {command.guardReason && (
        <span id={describedBy} style={{ display: "none" }}>
          {command.guardReason}
        </span>
      )}
    </div>
  );
}

function useMenuOpenEffects(
  commands: ContextMenuCommand[],
  disabledState: string,
  itemRefs: { current: Array<HTMLButtonElement | null> },
  rootRef: { current: HTMLDivElement | null },
  onClose: () => void,
): void {
  useEffect(() => {
    const firstEnabled = commands.findIndex((c) => !c.disabled);
    if (firstEnabled >= 0) {
      requestAnimationFrame(() => itemRefs.current[firstEnabled]?.focus());
    }

    const onPointerDown = (event: PointerEvent) => {
      if (!rootRef.current?.contains(event.target as Node)) onClose();
    };
    const onDocKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.preventDefault();
      onClose();
    };
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("keydown", onDocKeyDown);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("keydown", onDocKeyDown);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [disabledState, commands.length, onClose]);
}

export function ContextMenu({
  point,
  commands,
  onClose,
  label = "Terminal context menu",
  hint,
}: ContextMenuProps) {
  const rootRef = useRef<HTMLDivElement>(null);
  const itemRefs = useRef<Array<HTMLButtonElement | null>>([]);
  const menuId = useId();
  const hintId = useId();
  const viewport = useViewportSize();

  const menuHeight =
    commands.length * ITEM_HEIGHT + (hint ? HINT_HEIGHT : 0) + MENU_PADDING;
  const { left, top } = clampContextMenuPosition(
    point,
    { width: MENU_WIDTH, height: menuHeight },
    viewport,
  );

  const disabledState = commands.map((c) => (c.disabled ? "1" : "0")).join("");

  useMenuOpenEffects(commands, disabledState, itemRefs, rootRef, onClose);

  const onMenuKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    const disabled = commands.map((c) => c.disabled ?? false);
    const current = itemRefs.current.findIndex(
      (item) => item === document.activeElement,
    );
    const next = menuKeyTarget(event, current, disabled);
    if (next === null) return;
    event.preventDefault();
    itemRefs.current[next]?.focus();
  };

  const activate = (command: ContextMenuCommand) => {
    if (command.disabled) return;
    command.onSelect();
    onClose();
  };
  const itemCtx: MenuItemContext = { hintId, itemRefs, activate };

  return (
    <div
      ref={rootRef}
      id={menuId}
      role="menu"
      aria-label={label}
      className="ghostmux-overflow-menu"
      style={{
        position: "fixed",
        left,
        top,
        right: "auto",
        bottom: "auto",
        height: "auto",
        zIndex: 80,
      }}
      onKeyDown={onMenuKeyDown}
    >
      {commands.map((command, index) => menuItemNode(command, index, itemCtx))}
      {hint && (
        <div
          style={{
            marginTop: 4,
            borderTop: "1px solid var(--color-line-1)",
            padding: "6px 10px 4px",
            fontSize: 11,
            lineHeight: 1.35,
            color: "var(--color-fg-4)",
          }}
        >
          {hint}
        </div>
      )}
    </div>
  );
}
