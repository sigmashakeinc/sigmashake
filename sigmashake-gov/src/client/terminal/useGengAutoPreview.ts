import { useEffect, useMemo, useRef } from "react";
import {
	createDismissedStore,
	type DismissedStore,
	dismissKey,
	planGengPreviewOpens,
	type SessionRow,
	type TerminalLeafRef,
} from "./gengAutoPreview";
import {
	allLeaves,
	findProjectPreviewLeaf,
	getActiveWindow,
	isPreviewLeaf,
	type MuxState,
	splitProjectPreview,
} from "./paneTree";
import { usePreviews } from "./usePreviews";

export interface OpenProjectPreviewAction {
	type: "open-project-preview";
	leafId: string;
	project: string;
	direction: "h";
}

export interface GengTracking {
	pending: ReadonlyMap<string, string>;
	seen: ReadonlyMap<string, string>;
	workspaceId: string | null;
}

export interface GengTrackingStep {
	next: GengTracking;
	dismissals: string[];
}

export const EMPTY_GENG_TRACKING: GengTracking = {
	pending: new Map(),
	seen: new Map(),
	workspaceId: null,
};

export function reduceOpenProjectPreview(
	state: MuxState,
	action: { leafId: string; project: string; direction: "h" | "v" },
): MuxState {
	if (findProjectPreviewLeaf(state, action.project) !== null) return state;
	const split = splitProjectPreview(
		state,
		action.leafId,
		action.direction,
		action.project,
	);
	if (split === state) return state;
	const focused = getActiveWindow(state)?.focusedLeafId;
	if (focused === undefined) return split;
	return {
		...split,
		windows: split.windows.map((win) =>
			win.id === split.activeWindowId
				? { ...win, focusedLeafId: focused }
				: win,
		),
	};
}

export function projectLeafSet(state: MuxState | null): Set<string> {
	const out = new Set<string>();
	if (state === null) return out;
	for (const win of state.windows) {
		for (const leaf of allLeaves(win.root)) {
			const project = leaf.preview?.project;
			if (project !== undefined) out.add(project);
		}
	}
	return out;
}

export function activeTerminalLeaves(
	state: MuxState | null,
): TerminalLeafRef[] {
	const win = getActiveWindow(state);
	if (win === undefined) return [];
	return allLeaves(win.root)
		.filter((leaf) => !isPreviewLeaf(leaf))
		.map((leaf) => ({ leafId: leaf.id, sessionId: leaf.sessionId }));
}

function pruneSeen(
	prev: GengTracking,
	present: ReadonlySet<string>,
	switched: boolean,
): { seen: Map<string, string>; vanished: [string, string][] } {
	const seen = new Map<string, string>();
	const vanished: [string, string][] = [];
	if (switched) return { seen, vanished };
	for (const [project, source] of prev.seen) {
		if (present.has(project)) seen.set(project, source);
		else vanished.push([project, source]);
	}
	return { seen, vanished };
}

function dismissalOwners(
	project: string,
	source: string,
	activeSessionsOf: (project: string) => readonly string[],
): string[] {
	const owners = new Set(source === "" ? [] : [source]);
	for (const owner of activeSessionsOf(project)) owners.add(owner);
	return [...owners];
}

export function stepGengTracking(
	prev: GengTracking,
	present: ReadonlySet<string>,
	workspaceId: string | null = null,
	activeSessionsOf: (project: string) => readonly string[] = () => [],
): GengTrackingStep {
	const pending = new Map(prev.pending);
	const { seen, vanished } = pruneSeen(
		prev,
		present,
		prev.workspaceId !== workspaceId,
	);
	const dismissals = vanished.flatMap(([project, source]) =>
		dismissalOwners(project, source, activeSessionsOf).map((owner) =>
			dismissKey(owner, project),
		),
	);
	for (const project of present) {
		if (seen.has(project)) continue;
		seen.set(project, pending.get(project) ?? "");
		pending.delete(project);
	}
	return { next: { pending, seen, workspaceId }, dismissals };
}

export function notePending(
	prev: GengTracking,
	project: string,
	sessionId: string,
): GengTracking {
	const pending = new Map(prev.pending);
	pending.set(project, sessionId);
	return { pending, seen: prev.seen, workspaceId: prev.workspaceId };
}

export function sessionRowsOf(
	sessions: readonly {
		readonly id: string;
		readonly projectDir?: string | undefined;
	}[],
): SessionRow[] {
	const rows: SessionRow[] = [];
	for (const row of sessions) {
		if (typeof row.projectDir === "string" && row.projectDir !== "")
			rows.push({ id: row.id, projectDir: row.projectDir });
	}
	return rows;
}

export interface GengAutoPreviewArgs {
	enabled: boolean;
	sessions: readonly {
		readonly id: string;
		readonly projectDir?: string | undefined;
	}[];
	state: MuxState | null;
	dispatch: (action: OpenProjectPreviewAction) => void;
	store?: DismissedStore;
	workspaceId?: string | null;
}

export function useGengAutoPreview({
	enabled,
	sessions,
	state,
	dispatch,
	store,
	workspaceId = null,
}: GengAutoPreviewArgs): void {
	const { previews, held } = usePreviews(enabled);
	const rows = useMemo(() => sessionRowsOf(sessions), [sessions]);
	const dismissed = useMemo(() => store ?? createDismissedStore(), [store]);
	const tracking = useRef<GengTracking>(EMPTY_GENG_TRACKING);
	useEffect(() => {
		const present = projectLeafSet(state);
		const leaves = activeTerminalLeaves(state);
		const projectOf = new Map(rows.map((row) => [row.id, row.projectDir]));
		const activeSessionsOf = (project: string): string[] =>
			leaves
				.filter((leaf) => projectOf.get(leaf.sessionId) === project)
				.map((leaf) => leaf.sessionId);
		const step = stepGengTracking(
			tracking.current,
			present,
			workspaceId,
			activeSessionsOf,
		);
		tracking.current = step.next;
		for (const key of step.dismissals) dismissed.add(key);
		const opens = planGengPreviewOpens({
			enabled: enabled && !held,
			previews: previews ?? [],
			sessions: rows,
			activeWindow: { id: state?.activeWindowId ?? "", leaves },
			dismissed: dismissed.snapshot(),
			hasProjectLeaf: (project) => present.has(project),
		});
		for (const open of opens) {
			const source =
				leaves.find((leaf) => leaf.leafId === open.leafId)?.sessionId ?? "";
			tracking.current = notePending(tracking.current, open.project, source);
			dispatch({
				type: "open-project-preview",
				leafId: open.leafId,
				project: open.project,
				direction: "h",
			});
		}
	}, [enabled, held, previews, rows, state, dispatch, dismissed, workspaceId]);
}
