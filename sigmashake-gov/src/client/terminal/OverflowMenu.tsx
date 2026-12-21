import {
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type CSSProperties,
  type KeyboardEvent as ReactKeyboardEvent,
  type RefObject,
} from "react";
import { placeMenuUnderAnchor, type AnchorRect } from "./contextMenuPosition";

export interface OverflowMenuItem {
  id: string;
  label: string;
  onSelect: () => void;
  disabled?: boolean;
  danger?: boolean;
  shortcut?: string | undefined;
  ariaLabel?: string | undefined;
}

export interface OverflowWireItem {
  id: string;
  label: string;
  disabled?: boolean;
  danger?: boolean;
  shortcut?: string;
  ariaLabel?: string;
}

export const OVERFLOW_WIRE_MAX_ITEMS = 64;
export const OVERFLOW_WIRE_MAX_STRING = 200;

const OVERFLOW_WIRE_KEYS: ReadonlySet<string> = new Set([
  "id",
  "label",
  "disabled",
  "danger",
  "shortcut",
  "ariaLabel",
]);

export function serializeOverflowItems(
  items: readonly OverflowMenuItem[],
): OverflowWireItem[] {
  return items.map((item) => {
    const wire: OverflowWireItem = { id: item.id, label: item.label };
    if (item.disabled !== undefined) wire.disabled = item.disabled;
    if (item.danger !== undefined) wire.danger = item.danger;
    if (item.shortcut !== undefined) wire.shortcut = item.shortcut;
    if (item.ariaLabel !== undefined) wire.ariaLabel = item.ariaLabel;
    return wire;
  });
}

const OPTIONAL_WIRE_FIELDS: ReadonlyArray<readonly [string, "string" | "boolean"]> = [
  ["disabled", "boolean"],
  ["danger", "boolean"],
  ["shortcut", "string"],
  ["ariaLabel", "string"],
];

function isWireString(value: unknown): value is string {
  return typeof value === "string" && value.length <= OVERFLOW_WIRE_MAX_STRING;
}

function isWireValue(value: unknown, kind: "string" | "boolean"): boolean {
  return kind === "boolean" ? typeof value === "boolean" : isWireString(value);
}

function isKnownWireRecord(raw: unknown): raw is Record<string, unknown> {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return false;
  return Object.keys(raw).every((key) => OVERFLOW_WIRE_KEYS.has(key));
}

function readOptionalWireFields(
  record: Record<string, unknown>,
): Record<string, unknown> | null {
  const fields: Record<string, unknown> = {};
  for (const [key, kind] of OPTIONAL_WIRE_FIELDS) {
    const value = record[key];
    if (value === undefined) continue;
    if (!isWireValue(value, kind)) return null;
    fields[key] = value;
  }
  return fields;
}

export function parseOverflowWireItem(raw: unknown): OverflowWireItem | null {
  if (!isKnownWireRecord(raw)) return null;
  const id = raw["id"];
  const label = raw["label"];
  if (!isWireString(id) || id === "" || !isWireString(label)) return null;
  const fields = readOptionalWireFields(raw);
  return fields === null ? null : Object.assign({ id, label }, fields);
}

export function parseOverflowWireItems(
  value: unknown,
): OverflowWireItem[] | null {
  if (!Array.isArray(value) || value.length > OVERFLOW_WIRE_MAX_ITEMS) {
    return null;
  }
  const ids = new Set<string>();
  const result: OverflowWireItem[] = [];
  for (const raw of value as unknown[]) {
    const item = parseOverflowWireItem(raw);
    if (item === null || ids.has(item.id)) return null;
    ids.add(item.id);
    result.push(item);
  }
  return result;
}

function parentShellMessage(
  event: Pick<MessageEvent, "source" | "data">,
  parentWindow: Window,
): Record<string, unknown> | null {
  if (event.source !== parentWindow) return null;
  const data = event.data;
  if (!data || typeof data !== "object" || Array.isArray(data)) return null;
  const message = data as Record<string, unknown>;
  return message["source"] === "ssg-shell" ? message : null;
}

export function parseOverflowSelectMessage(
  event: Pick<MessageEvent, "source" | "data">,
  parentWindow: Window,
): string | null {
  const message = parentShellMessage(event, parentWindow);
  if (message === null || message["type"] !== "overflow-select") return null;
  const id = message["id"];
  return typeof id === "string" ? id : null;
}

export function runOverflowSelect(
  items: readonly OverflowMenuItem[],
  id: string,
): boolean {
  const item = items.find((candidate) => candidate.id === id);
  if (!item || item.disabled) return false;
  item.onSelect();
  return true;
}

export function isOverflowItemsRequest(
  event: Pick<MessageEvent, "source" | "data">,
  parentWindow: Window,
): boolean {
  return parentShellMessage(event, parentWindow)?.["type"] ===
    "overflow-items-request";
}

export interface OverflowMenuProps {
  items: OverflowMenuItem[];
  label?: string;
  open: boolean;
  onClose: () => void;
  anchor?: "sidebar" | "header" | "remote" | "pane";
  anchorRect?: AnchorRect | null | undefined;
}

export function nextMenuIndex(
  current: number,
  direction: 1 | -1,
  disabled: boolean[],
): number {
  if (disabled.length === 0 || disabled.every(Boolean)) return -1;
  let next = current;
  for (let checked = 0; checked < disabled.length; checked += 1) {
    next = (next + direction + disabled.length) % disabled.length;
    if (!disabled[next]) return next;
  }
  return -1;
}

export function menuKeyTarget(
  event: { key: string },
  current: number,
  disabled: boolean[],
): number | null {
  if (event.key === "ArrowDown") return nextMenuIndex(current, 1, disabled);
  if (event.key === "ArrowUp") return nextMenuIndex(current < 0 ? 0 : current, -1, disabled);
  if (event.key === "Home") return disabled.findIndex((value) => !value);
  if (event.key === "End") return nextMenuIndex(0, -1, disabled);
  return null;
}

function focusFirstUnlessInside(
  root: HTMLElement | null,
  buttons: ReadonlyArray<HTMLButtonElement | null>,
  index: number,
): void {
  if (root?.contains(document.activeElement)) return;
  buttons[index]?.focus();
}

function postOverflowItems(items: OverflowWireItem[]): void {
  if (typeof window === "undefined" || window.parent === window) return;
  try {
    window.parent.postMessage(
      { source: "ssg-terminal", type: "overflow-items", items },
      "*",
    );
  } catch {
  }
}

export function useOverflowItemsRelay(
  items: readonly OverflowMenuItem[],
  refreshClaudeList: () => void,
): void {
  const wire = serializeOverflowItems(items);
  const wireKey = JSON.stringify(wire);
  const itemsRef = useRef(items);
  const wireRef = useRef(wire);
  useEffect(() => {
    itemsRef.current = items;
    wireRef.current = wire;
  });
  useEffect(() => {
    postOverflowItems(wireRef.current);
  }, [wireKey]);
  useEffect(() => {
    if (typeof window === "undefined" || window.parent === window) return undefined;
    const onMessage = (event: MessageEvent) => {
      const id = parseOverflowSelectMessage(event, window.parent);
      if (id !== null) {
        runOverflowSelect(itemsRef.current, id);
        return;
      }
      if (!isOverflowItemsRequest(event, window.parent)) return;
      refreshClaudeList();
      postOverflowItems(wireRef.current);
    };
    window.addEventListener("message", onMessage);
    return () => window.removeEventListener("message", onMessage);
  }, [refreshClaudeList]);
}

type Placement = { left: number; top: number };

function useAnchoredPlacement(
  open: boolean,
  rootRef: RefObject<HTMLDivElement | null>,
  anchorRect: AnchorRect | null | undefined,
  itemCount: number,
): Placement | null {
  const [placement, setPlacement] = useState<Placement | null>(null);
  const rectTop = anchorRect?.top;
  const rectBottom = anchorRect?.bottom;
  const rectLeft = anchorRect?.left;
  const rectRight = anchorRect?.right;
  useLayoutEffect(() => {
    const node = rootRef.current;
    if (
      !open || !node ||
      rectTop === undefined || rectBottom === undefined ||
      rectLeft === undefined || rectRight === undefined
    ) {
      return;
    }
    const box = node.getBoundingClientRect();
    setPlacement(
      placeMenuUnderAnchor(
        { top: rectTop, bottom: rectBottom, left: rectLeft, right: rectRight },
        { width: box.width, height: box.height },
        { width: window.innerWidth, height: window.innerHeight },
      ),
    );
  }, [open, rectTop, rectBottom, rectLeft, rectRight, itemCount, rootRef]);
  return placement;
}

function anchoredStyleOf(
  anchorRect: AnchorRect | null | undefined,
  placement: Placement | null,
): CSSProperties | undefined {
  if (!anchorRect) return undefined;
  return placement
    ? { left: placement.left, top: placement.top }
    : { left: 0, top: 0, visibility: "hidden" };
}

function menuItemNode(
  item: OverflowMenuItem,
  index: number,
  itemRefs: { current: Array<HTMLButtonElement | null> },
  closeMenu: () => void,
) {
  return (
    <button
      key={item.id}
      ref={(node) => {
        itemRefs.current[index] = node;
      }}
      type="button"
      role="menuitem"
      aria-label={item.ariaLabel}
      className={`ss-menu-item${item.danger ? " ss-menu-item--danger" : ""}`}
      disabled={item.disabled}
      onClick={() => {
        item.onSelect();
        closeMenu();
      }}
    >
      <span>{item.label}</span>
      {item.shortcut && (
        <kbd className="ss-kbd">{item.shortcut}</kbd>
      )}
    </button>
  );
}

export function OverflowMenu({
  items,
  label = "More terminal actions",
  open,
  onClose,
  anchor = "remote",
  anchorRect,
}: OverflowMenuProps) {
  const rootRef = useRef<HTMLDivElement>(null);
  const placement = useAnchoredPlacement(open, rootRef, anchorRect, items.length);
  const itemRefs = useRef<Array<HTMLButtonElement | null>>([]);
  const menuId = useId();
  const disabledState = items
    .map((item) => item.disabled ? "1" : "0")
    .join("");
  const itemIdsKey = items.map((item) => item.id).join("\n");

  const itemsRef = useRef(items);
  useEffect(() => {
    itemsRef.current = items;
  }, [items]);

  const focusItem = (index: number) => {
    itemRefs.current[index]?.focus();
  };

  const closeMenu = () => {
    onClose();
    const page = document.querySelector<HTMLElement>(".ghostmux-page");
    page?.focus();
  };

  useEffect(() => {
    if (!open) return undefined;
    const firstEnabled = itemsRef.current.findIndex((item) => !item.disabled);
    requestAnimationFrame(() =>
      focusFirstUnlessInside(rootRef.current, itemRefs.current, firstEnabled),
    );

    const onPointerDown = (event: PointerEvent) => {
      if (!rootRef.current?.contains(event.target as Node)) closeMenu();
    };
    const onEscape = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.preventDefault();
      closeMenu();
    };
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("keydown", onEscape);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("keydown", onEscape);
    };
  }, [disabledState, itemIdsKey, open]);

  const onMenuKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    const disabled = items.map((item) => item.disabled ?? false);
    const current = itemRefs.current.findIndex(
      (item) => item === document.activeElement,
    );
    const next = menuKeyTarget(event, current, disabled);
    if (next === null) return;
    event.preventDefault();
    focusItem(next);
  };

  if (!open) return null;

  const anchoredStyle = anchoredStyleOf(anchorRect, placement);

  return (
    <div
      id={menuId}
      ref={rootRef}
      className={`ss-menu term-menu ${anchorRect ? "term-menu--anchored" : `term-menu--${anchor}`}`}
      style={anchoredStyle}
      role="menu"
      aria-label={label}
      onKeyDown={onMenuKeyDown}
    >
      {items.map((item, index) => menuItemNode(item, index, itemRefs, closeMenu))}
    </div>
  );
}
