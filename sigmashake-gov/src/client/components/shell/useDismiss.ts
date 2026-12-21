import { type RefObject, useEffect } from "react";

export function attachDismiss(
	setOpen: (open: boolean) => void,
	rootRef: RefObject<HTMLElement | null>,
	triggerRef: RefObject<HTMLElement | null>,
): () => void {
	function onDown(e: MouseEvent) {
		if (rootRef.current && !rootRef.current.contains(e.target as Node)) {
			setOpen(false);
		}
	}
	function onKey(e: KeyboardEvent) {
		if (e.key !== "Escape") return;
		setOpen(false);
		triggerRef.current?.focus({ preventScroll: true });
	}
	document.addEventListener("mousedown", onDown);
	document.addEventListener("keydown", onKey);
	return () => {
		document.removeEventListener("mousedown", onDown);
		document.removeEventListener("keydown", onKey);
	};
}

export function useDismiss(
	open: boolean,
	setOpen: (open: boolean) => void,
	rootRef: RefObject<HTMLElement | null>,
	triggerRef: RefObject<HTMLElement | null>,
): void {
	useEffect(() => {
		if (!open) return;
		return attachDismiss(setOpen, rootRef, triggerRef);
	}, [open, setOpen, rootRef, triggerRef]);
}
