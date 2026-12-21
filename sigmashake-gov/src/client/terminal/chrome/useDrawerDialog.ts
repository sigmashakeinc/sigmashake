import { useEffect, useRef, type KeyboardEvent, type RefObject } from "react";
import { trapTabTarget, visibleFocusables } from "../../lib/focus-trap";

export function panelTabTarget(panel: HTMLElement, shift: boolean): HTMLElement | null {
  const items = visibleFocusables([panel]);
  const at = document.activeElement;
  const active = items.find((item) => item === at) ?? (at === panel ? panel : null);
  return active === null ? null : trapTabTarget(items, active, shift);
}

function moveTab(panel: HTMLElement | null, e: KeyboardEvent<HTMLElement>): void {
  const target = panel === null ? null : panelTabTarget(panel, e.shiftKey);
  if (target === null) return;
  e.preventDefault();
  target.focus();
}

export function panelKeyDown(e: KeyboardEvent<HTMLElement>, panel: HTMLElement | null, close: () => void): void {
  if (e.key === "Tab") {
    moveTab(panel, e);
    return;
  }
  if (e.key !== "Escape" || e.defaultPrevented) return;
  e.stopPropagation();
  close();
}

function reenterPanel(e: globalThis.KeyboardEvent, panel: HTMLElement | null): void {
  if (e.key !== "Tab" || panel === null || panel.contains(document.activeElement)) return;
  e.preventDefault();
  (visibleFocusables([panel])[0] ?? panel).focus();
}

function documentKeyDown(e: globalThis.KeyboardEvent, panel: HTMLElement | null, close: () => void): void {
  if (e.defaultPrevented) return;
  if (e.key !== "Escape") {
    reenterPanel(e, panel);
    return;
  }
  e.preventDefault();
  e.stopPropagation();
  close();
}

export function useDrawerDocumentKeys(panelRef: RefObject<HTMLElement | null>, onClose: () => void): void {
  const closeRef = useRef(onClose);
  useEffect(() => {
    closeRef.current = onClose;
  }, [onClose]);

  useEffect(() => {
    const onKey = (e: globalThis.KeyboardEvent) => documentKeyDown(e, panelRef.current, () => closeRef.current());
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [panelRef]);
}

export function useDrawerInitialFocus(
  createDefault: string | undefined,
  panelRef: RefObject<HTMLElement | null>,
  createRef: RefObject<HTMLInputElement | null>,
): void {
  useEffect(() => {
    if (createDefault === undefined) {
      panelRef.current?.focus();
      return;
    }
    createRef.current?.focus();
    createRef.current?.select();
  }, [createDefault, panelRef, createRef]);
}
