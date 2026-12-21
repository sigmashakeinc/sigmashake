import { useCallback, useEffect, useMemo, useState } from "react";

const STORAGE_KEY = "ssg:hidden-projects:v1";
const CHANGE_EVENT = "ssg:hidden-projects-change";

function readStored(): string[] {
	try {
		const raw = localStorage.getItem(STORAGE_KEY);
		if (!raw) return [];
		const parsed = JSON.parse(raw) as unknown;
		if (!Array.isArray(parsed)) return [];
		return [
			...new Set(
				parsed.filter(
					(x): x is string => typeof x === "string" && x.length > 0,
				),
			),
		];
	} catch {
		return [];
	}
}

function writeStored(ids: string[]): void {
	try {
		localStorage.setItem(STORAGE_KEY, JSON.stringify(ids));
	} catch {
	}
}

function broadcast(ids: string[]): void {
	window.dispatchEvent(new CustomEvent(CHANGE_EVENT, { detail: ids }));
}

export function useHiddenProjects(): {
	hidden: Set<string>;
	hideProject: (id: string) => void;
	restoreProject: (id: string) => void;
	restoreAll: () => void;
} {
	const [ids, setIds] = useState<string[]>(() => readStored());

	useEffect(() => {
		const handler = (e: Event) => {
			const detail = (e as CustomEvent<string[]>).detail;
			if (Array.isArray(detail)) setIds(detail);
		};
		window.addEventListener(CHANGE_EVENT, handler);
		return () => window.removeEventListener(CHANGE_EVENT, handler);
	}, []);

	const commit = useCallback((next: string[]) => {
		setIds(next);
		writeStored(next);
		broadcast(next);
	}, []);

	const hideProject = useCallback(
		(id: string) => {
			if (!id || ids.includes(id)) return;
			commit([...ids, id]);
		},
		[ids, commit],
	);

	const restoreProject = useCallback(
		(id: string) => {
			if (!ids.includes(id)) return;
			commit(ids.filter((x) => x !== id));
		},
		[ids, commit],
	);

	const restoreAll = useCallback(() => {
		if (ids.length === 0) return;
		commit([]);
	}, [ids, commit]);

	const hidden = useMemo(() => new Set(ids), [ids]);

	return { hidden, hideProject, restoreProject, restoreAll };
}
