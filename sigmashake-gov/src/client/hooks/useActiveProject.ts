import { useCallback, useEffect, useState } from "react";

export const ALL_PROJECTS = "all";
export const UNSPECIFIED_PROJECT_ID = "__unspecified__";

const STORAGE_KEY = "ssg:active-project:v1";
const CHANGE_EVENT = "ssg:active-project-change";

function readStored(): string {
	try {
		const raw = localStorage.getItem(STORAGE_KEY);
		return raw && raw.length > 0 ? raw : ALL_PROJECTS;
	} catch {
		return ALL_PROJECTS;
	}
}

function writeStored(id: string): void {
	try {
		localStorage.setItem(STORAGE_KEY, id);
	} catch {
	}
}

function broadcast(id: string): void {
	window.dispatchEvent(new CustomEvent(CHANGE_EVENT, { detail: id }));
}

export function useActiveProject(): {
	activeProject: string;
	setActiveProject: (id: string) => void;
} {
	const [activeProject, setActive] = useState<string>(() => readStored());

	useEffect(() => {
		const handler = (e: Event) => {
			const detail = (e as CustomEvent<string>).detail;
			if (typeof detail === "string") setActive(detail);
		};
		window.addEventListener(CHANGE_EVENT, handler);
		return () => window.removeEventListener(CHANGE_EVENT, handler);
	}, []);

	const setActiveProject = useCallback((id: string) => {
		setActive(id);
		writeStored(id);
		broadcast(id);
	}, []);

	return { activeProject, setActiveProject };
}

export function withProject(url: string, activeProject: string): string {
	if (!activeProject || activeProject === ALL_PROJECTS) return url;
	const sep = url.includes("?") ? "&" : "?";
	return `${url}${sep}project=${encodeURIComponent(activeProject)}`;
}
