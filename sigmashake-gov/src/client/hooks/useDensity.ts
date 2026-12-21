import { useCallback, useEffect, useState } from "react";
import { PLUGIN_FRAME_SELECTOR } from "./useTheme";

export const DENSITY_STORAGE_KEY = "ssg:ui:density:v1";

export const DENSITY_OPTIONS = [
	{ label: "Compact", value: "compact" },
	{ label: "Default", value: "default" },
	{ label: "Spacious", value: "spacious" },
] as const;

export type DensityId = (typeof DENSITY_OPTIONS)[number]["value"];

export const DEFAULT_DENSITY: DensityId = "default";

export function resolveDensityId(raw: unknown): DensityId {
	return DENSITY_OPTIONS.find((o) => o.value === raw)?.value ?? DEFAULT_DENSITY;
}

function readStored(): DensityId {
	if (typeof localStorage === "undefined") return DEFAULT_DENSITY;
	try {
		return resolveDensityId(localStorage.getItem(DENSITY_STORAGE_KEY));
	} catch {
		return DEFAULT_DENSITY;
	}
}

function writeStored(v: DensityId): void {
	if (typeof localStorage === "undefined") return;
	try {
		localStorage.setItem(DENSITY_STORAGE_KEY, v);
	} catch {
		return;
	}
}

export function applyDensityToRoot(id: DensityId): void {
	if (typeof document === "undefined") return;
	if (id === DEFAULT_DENSITY) {
		document.documentElement.removeAttribute("data-density");
		return;
	}
	document.documentElement.setAttribute("data-density", id);
}

export const DENSITY_COOKIE = "ssg_density";

function pageDensityId(): DensityId {
	return resolveDensityId(document.documentElement.getAttribute("data-density"));
}

export function syncPluginDensity(): void {
	if (typeof document === "undefined") return;
	try {
		const density = pageDensityId();
		document.cookie = `${DENSITY_COOKIE}=${density}; Path=/; SameSite=Lax; Max-Age=31536000`;
		const frames = document.querySelectorAll<HTMLIFrameElement>(PLUGIN_FRAME_SELECTOR);
		for (const frame of frames) {
			frame.contentWindow?.postMessage({ type: "density", density }, "*");
		}
	} catch {
		return;
	}
}

function subscribeDensity(onChange: () => void): () => void {
	if (typeof document === "undefined" || typeof MutationObserver !== "function") {
		return () => {};
	}
	const observer = new MutationObserver(onChange);
	observer.observe(document.documentElement, {
		attributes: true,
		attributeFilter: ["data-density"],
	});
	return () => {
		observer.disconnect();
	};
}

let stopDensityRelay: (() => void) | null = null;

function startPluginDensitySync(): void {
	if (stopDensityRelay) return;
	syncPluginDensity();
	stopDensityRelay = subscribeDensity(syncPluginDensity);
}

export function stopPluginDensitySync(): void {
	stopDensityRelay?.();
	stopDensityRelay = null;
}

export function applyStoredDensity(): void {
	applyDensityToRoot(readStored());
	startPluginDensitySync();
}

export function applyAndStoreDensity(id: DensityId): void {
	writeStored(id);
	applyDensityToRoot(id);
}

export interface UseDensityReturn {
	density: DensityId;
	setDensity: (id: DensityId) => void;
}

export function useDensity(): UseDensityReturn {
	const [density, setDensityState] = useState<DensityId>(() => {
		const v = readStored();
		applyDensityToRoot(v);
		return v;
	});

	useEffect(() => {
		applyDensityToRoot(density);
	}, [density]);

	const setDensity = useCallback((next: DensityId) => {
		setDensityState(next);
		applyAndStoreDensity(next);
	}, []);

	return { density, setDensity };
}
