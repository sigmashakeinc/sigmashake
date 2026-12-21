import { useEffect } from "react";

const ITEM = ".ss-rail-item[data-tip]";
const DISMISSED = "data-tip-dismissed";

type TipHost = Pick<Document, "addEventListener" | "removeEventListener">;

function itemOf(target: EventTarget | null): HTMLElement | null {
	const hit = (target as Element | null)?.closest(ITEM);
	return (hit as HTMLElement | null | undefined) ?? null;
}

interface TipState {
	hovered: HTMLElement | null;
	focused: HTMLElement | null;
}

function dismissOnEscape(tip: TipState, e: KeyboardEvent) {
	if (e.key !== "Escape") return;
	tip.hovered?.setAttribute(DISMISSED, "");
	tip.focused?.setAttribute(DISMISSED, "");
}

function pointerEntered(tip: TipState, e: MouseEvent) {
	const item = itemOf(e.target);
	if (!item || item === tip.hovered) return;
	tip.hovered = item;
	item.removeAttribute(DISMISSED);
}

function pointerLeft(tip: TipState, e: MouseEvent) {
	const item = itemOf(e.target);
	if (!item) return;
	const to = e.relatedTarget as Node | null;
	if (to && item.contains(to)) return;
	if (tip.hovered === item) tip.hovered = null;
	item.removeAttribute(DISMISSED);
}

function focusEntered(tip: TipState, e: FocusEvent) {
	const item = itemOf(e.target);
	if (!item || item === tip.focused) return;
	tip.focused = item;
	item.removeAttribute(DISMISSED);
}

function focusLeft(tip: TipState, e: FocusEvent) {
	const item = itemOf(e.target);
	if (!item) return;
	if (tip.focused === item) tip.focused = null;
	item.removeAttribute(DISMISSED);
}

export function attachRailTipDismiss(host: TipHost): () => void {
	const tip: TipState = { hovered: null, focused: null };
	const onKey = (e: KeyboardEvent) => dismissOnEscape(tip, e);
	const onOver = (e: MouseEvent) => pointerEntered(tip, e);
	const onOut = (e: MouseEvent) => pointerLeft(tip, e);
	const onFocusIn = (e: FocusEvent) => focusEntered(tip, e);
	const onFocusOut = (e: FocusEvent) => focusLeft(tip, e);

	host.addEventListener("keydown", onKey, true);
	host.addEventListener("mouseover", onOver);
	host.addEventListener("mouseout", onOut);
	host.addEventListener("focusin", onFocusIn);
	host.addEventListener("focusout", onFocusOut);
	return () => {
		host.removeEventListener("keydown", onKey, true);
		host.removeEventListener("mouseover", onOver);
		host.removeEventListener("mouseout", onOut);
		host.removeEventListener("focusin", onFocusIn);
		host.removeEventListener("focusout", onFocusOut);
	};
}

export function useRailTipDismiss(): void {
	useEffect(() => attachRailTipDismiss(document), []);
}
