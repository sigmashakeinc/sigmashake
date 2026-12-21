import { type CSSProperties, type KeyboardEvent as ReactKeyboardEvent, type ReactNode, useEffect, useState } from "react";
import { INBOX_ARIA_KEYSHORTCUTS } from "./triage-model";
import { ConversationList, type ConversationListProps } from "./ConversationList";
import { INBOX_PANEL_ID } from "./inbox-store";
import { ReadingPane, type ReadingPaneProps } from "./ReadingPane";
import { MAX_WIDTH, MIN_WIDTH, useResizablePanel } from "./useResizablePanel";
import type { RefSetter } from "./card-parts";

export const NARROW_MAX_WIDTH = 767;
export const NARROW_QUERY = `(max-width: ${NARROW_MAX_WIDTH}px)`;

export function useNarrow(): boolean {
	const [narrow, setNarrow] = useState<boolean>(() => typeof window.matchMedia === "function" && window.matchMedia(NARROW_QUERY).matches);
	useEffect(() => {
		if (typeof window.matchMedia !== "function") return undefined;
		const query = window.matchMedia(NARROW_QUERY);
		const onChange = (event: { matches: boolean }): void => setNarrow(event.matches);
		setNarrow(query.matches);
		query.addEventListener("change", onChange);
		return () => query.removeEventListener("change", onChange);
	}, []);
	return narrow;
}

const FOCUSABLE = "a, button, input, select, textarea, [tabindex]";

function isTabStop(el: HTMLElement): boolean {
	if (el.hasAttribute("disabled") || el.getAttribute("tabindex") === "-1") return false;
	return el.getClientRects().length > 0;
}

export function tabStops(root: ParentNode): HTMLElement[] {
	return Array.from(root.querySelectorAll<HTMLElement>(FOCUSABLE)).filter(isTabStop);
}

export function trapTab(event: { shiftKey: boolean; preventDefault(): void }, root: HTMLElement): void {
	const stops = tabStops(root);
	const first = stops[0];
	const last = stops[stops.length - 1];
	if (first === undefined || last === undefined) {
		event.preventDefault();
		return;
	}
	const active = document.activeElement;
	const edge = event.shiftKey ? first : last;
	if (active !== edge && active !== root) return;
	event.preventDefault();
	(event.shiftKey ? last : first).focus();
}

export interface InboxPanelProps {
	list: Omit<ConversationListProps, "onClosePanel">;
	pane: Omit<ReadingPaneProps, "narrow" | "onBack"> | null;
	region: RefSetter;
	onKeyDown(event: ReactKeyboardEvent<HTMLElement>): void;
	onClose(): void;
	onBack(): void;
	footer: ReactNode;
}

function EmptyPane() {
	return (
		<div className="ri-dm-pane ri-dm-pane-empty">
			<p className="ri-dm-empty" role="status">
				Select a rule proposal to read it
			</p>
		</div>
	);
}

function Splitter({ panel }: { panel: ReturnType<typeof useResizablePanel> }) {
	return (
		<div
			role="separator"
			aria-orientation="vertical"
			aria-label="Resize the conversation list"
			aria-valuemin={MIN_WIDTH}
			aria-valuemax={MAX_WIDTH}
			aria-valuenow={panel.width}
			tabIndex={0}
			className="ri-dm-splitter"
			onKeyDown={panel.onKeyDown}
			onPointerDown={panel.onPointerDown}
			onPointerMove={panel.onPointerMove}
			onPointerUp={panel.onPointerEnd}
			onPointerCancel={panel.onPointerEnd}
		/>
	);
}

function view(narrow: boolean, hasPane: boolean): string {
	if (!narrow) return "split";
	return hasPane ? "pane" : "list";
}

export function InboxPanel(p: InboxPanelProps) {
	const narrow = useNarrow();
	const panel = useResizablePanel();
	const hasPane = p.pane !== null;
	const shown = view(narrow, hasPane);
	const style = { "--ri-dm-list-w": `${panel.width}px` } as CSSProperties;
	const onKeyDown = (event: ReactKeyboardEvent<HTMLElement>): void => {
		if (event.key === "Escape") {
			event.preventDefault();
			p.onClose();
			return;
		}
		if (event.key === "Tab") trapTab(event, event.currentTarget);
		p.onKeyDown(event);
	};
	return (
		<section
			id={INBOX_PANEL_ID}
			ref={p.region}
			role="dialog"
			aria-modal="true"
			aria-label="SSG rule inbox"
			aria-keyshortcuts={INBOX_ARIA_KEYSHORTCUTS}
			tabIndex={-1}
			className="ri-dm-panel"
			data-view={shown}
			style={style}
			onKeyDown={onKeyDown}
		>
			<div className="ri-dm-body">
				{shown !== "pane" && <ConversationList {...p.list} onClosePanel={p.onClose} />}
				{shown === "split" && <Splitter panel={panel} />}
				{shown !== "list" && (p.pane === null ? <EmptyPane /> : <ReadingPane {...p.pane} narrow={narrow} onBack={p.onBack} />)}
			</div>
			{p.footer}
		</section>
	);
}
