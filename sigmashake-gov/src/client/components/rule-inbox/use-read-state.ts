import { useCallback, useEffect, useMemo, useState } from "react";
import type { InboxProposal } from "./inbox-types";
import { setAllRead, setRead } from "./read-client";

export type ReadOverlay = ReadonlyMap<string, boolean>;

const NO_OVERLAY: ReadOverlay = new Map();

export interface ReadState {
	overlay: ReadOverlay;
	unread: number;
	markRead(id: string): void;
	markUnread(id: string): void;
	markAllRead(ids: readonly string[]): Promise<void>;
}

export function overlayAfter(prev: ReadOverlay, ids: readonly string[], read: boolean): ReadOverlay {
	const next = new Map(prev);
	for (const id of ids) next.set(id, read);
	return next;
}

export function pruneOverlay(prev: ReadOverlay, live: readonly InboxProposal[]): ReadOverlay {
	if (prev.size === 0) return prev;
	const byId = new Map(live.map((p) => [p.id, p] as const));
	const keep = [...prev].filter(([id, read]) => {
		const p = byId.get(id);
		return p !== undefined && p.read !== read;
	});
	return keep.length === prev.size ? prev : new Map(keep);
}

export function unreadAdjust(pending: readonly InboxProposal[], overlay: ReadOverlay): number {
	let delta = 0;
	for (const p of pending) {
		const local = overlay.get(p.id);
		if (local === true && !p.read) delta -= 1;
		else if (local === false && p.read) delta += 1;
	}
	return delta;
}

export function useReadState(live: readonly InboxProposal[], pending: readonly InboxProposal[], base: number): ReadState {
	const [overlay, setOverlay] = useState<ReadOverlay>(NO_OVERLAY);
	useEffect(() => {
		setOverlay((prev) => pruneOverlay(prev, live));
	}, [live]);
	const markRead = useCallback((id: string): void => {
		setOverlay((prev) => overlayAfter(prev, [id], true));
		void setRead(id, true);
	}, []);
	const markUnread = useCallback((id: string): void => {
		setOverlay((prev) => overlayAfter(prev, [id], false));
		void setRead(id, false);
	}, []);
	const markAllRead = useCallback(async (ids: readonly string[]): Promise<void> => {
		if (ids.length === 0) return;
		setOverlay((prev) => overlayAfter(prev, ids, true));
		await setAllRead(ids);
	}, []);
	const unread = useMemo(() => Math.max(0, base + unreadAdjust(pending, overlay)), [base, pending, overlay]);
	return { overlay, unread, markRead, markUnread, markAllRead };
}
