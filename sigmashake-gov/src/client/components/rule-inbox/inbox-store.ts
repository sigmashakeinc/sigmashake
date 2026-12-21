import { useSyncExternalStore } from "react";

export interface InboxPanelState {
	open: boolean;
	unread: number;
}

export const INBOX_PANEL_ID = "ssg-rule-inbox-panel";

const INITIAL: InboxPanelState = { open: false, unread: 0 };

let state: InboxPanelState = INITIAL;
let buttonEl: HTMLElement | null = null;
const listeners = new Set<() => void>();

function publish(next: InboxPanelState): void {
	if (next.open === state.open && next.unread === state.unread) return;
	state = next;
	for (const listener of [...listeners]) listener();
}

export function getInboxPanel(): InboxPanelState {
	return state;
}

export function subscribeInboxPanel(listener: () => void): () => void {
	listeners.add(listener);
	return () => {
		listeners.delete(listener);
	};
}

export function openInboxPanel(): void {
	publish({ ...state, open: true });
}

export function closeInboxPanel(): void {
	publish({ ...state, open: false });
}

export function toggleInboxPanel(): void {
	publish({ ...state, open: !state.open });
}

export function publishUnread(unread: number): void {
	publish({ ...state, unread: Math.max(0, Math.floor(unread)) });
}

export function registerInboxButton(el: HTMLElement | null): void {
	buttonEl = el;
}

export function focusInboxButton(): void {
	buttonEl?.focus();
}

export function resetInboxPanel(): void {
	state = INITIAL;
	buttonEl = null;
	for (const listener of [...listeners]) listener();
}

export function useInboxPanel(): InboxPanelState {
	return useSyncExternalStore(subscribeInboxPanel, getInboxPanel, getInboxPanel);
}
