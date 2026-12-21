import { useCallback, useRef } from "react";

export interface DialogOpener {
  capture: () => void;
  restore: () => void;
}

export function openerOf(active: Element | null): HTMLElement | null {
  return active instanceof HTMLElement && active !== document.body ? active : null;
}

export function focusOpener(opener: HTMLElement | null): boolean {
  if (opener === null || !opener.isConnected) return false;
  opener.focus();
  return document.activeElement === opener;
}

export function useDialogOpener(fallbackFocus: () => void): DialogOpener {
  const openerRef = useRef<HTMLElement | null>(null);

  const capture = useCallback(() => {
    openerRef.current = openerOf(document.activeElement);
  }, []);

  const restore = useCallback(() => {
    const opener = openerRef.current;
    openerRef.current = null;
    if (!focusOpener(opener)) fallbackFocus();
  }, [fallbackFocus]);

  return { capture, restore };
}
