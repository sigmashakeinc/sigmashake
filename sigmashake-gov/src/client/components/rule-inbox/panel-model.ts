import { readOverlay } from "./conversation-model";
import type { InboxProposal, Row } from "./inbox-types";
import type { InboxPanelProps } from "./InboxPanel";
import type { ReadOverlay } from "./use-read-state";

export type PaneModel = NonNullable<InboxPanelProps["pane"]>;
export type PaneHandlers = Omit<PaneModel, "row" | "proposal" | "settled" | "nowMs" | "bindNode">;

export function openRowOf(flat: readonly Row[], openKey: string | null): Row | undefined {
	return openKey === null ? undefined : flat.find((r) => r.key === openKey);
}

export function paneProposalOf(row: Row, overlay: ReadOverlay): InboxProposal | null {
	return row.proposal === null ? null : readOverlay(row.proposal, overlay);
}

export interface PaneArgs {
	row: Row | undefined;
	overlay: ReadOverlay;
	settledFor(key: string): boolean;
	nowMs: number;
	bindNode: PaneModel["bindNode"];
	handlers: PaneHandlers;
}

export function paneOf(a: PaneArgs): PaneModel | null {
	if (a.row === undefined) return null;
	return {
		...a.handlers,
		row: a.row,
		proposal: paneProposalOf(a.row, a.overlay),
		settled: a.settledFor(a.row.key),
		nowMs: a.nowMs,
		bindNode: a.bindNode,
	};
}
