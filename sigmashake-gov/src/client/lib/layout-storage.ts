import type { LayoutConfig } from "../components/grid-layout/types";
import { defaultLayoutConfig } from "./layout-presets";
import { type ValidateResult, validateLayoutConfig } from "./layout-validate";
import { after } from "./timers";

export const LAYOUT_STORAGE_KEY = "ssg:dashboard-layout:v1";
const DEBOUNCE_MS = 300;

export interface StorageAdapter {
	getItem(key: string): string | null;
	setItem(key: string, value: string): void;
	removeItem(key: string): void;
}

function browserStorage(): StorageAdapter | null {
	if (typeof localStorage === "undefined") return null;
	try {
		const probeKey = "__ssg_probe__";
		localStorage.setItem(probeKey, "1");
		localStorage.removeItem(probeKey);
		return localStorage;
	} catch {
		return null;
	}
}

let activeStorage: StorageAdapter | null | undefined;
function getStorage(): StorageAdapter | null {
	if (activeStorage === undefined) activeStorage = browserStorage();
	return activeStorage;
}

export function __setStorageForTest(s: StorageAdapter | null): void {
	activeStorage = s;
	pendingConfig = null;
	pageHideRegistered = false;
	if (flushTimer !== null) {
		flushTimer();
		flushTimer = null;
	}
}

export function loadLayouts(): ValidateResult {
	const store = getStorage();
	if (!store) {
		return {
			config: defaultLayoutConfig(),
			droppedPanels: 0,
			prunedLayouts: 0,
			fellBackToDefault: false,
		};
	}
	let raw: string | null = null;
	try {
		raw = store.getItem(LAYOUT_STORAGE_KEY);
	} catch {
		raw = null;
	}
	if (raw === null) {
		return {
			config: defaultLayoutConfig(),
			droppedPanels: 0,
			prunedLayouts: 0,
			fellBackToDefault: false,
		};
	}
	let parsed: unknown = null;
	try {
		parsed = JSON.parse(raw);
	} catch {
		return {
			config: defaultLayoutConfig(),
			droppedPanels: 0,
			prunedLayouts: 0,
			fellBackToDefault: true,
		};
	}
	return validateLayoutConfig(parsed);
}

let pendingConfig: LayoutConfig | null = null;
let flushTimer: (() => void) | null = null;
let saveErrorListener: ((message: string) => void) | null = null;

export function onSaveError(listener: (message: string) => void): () => void {
	saveErrorListener = listener;
	return () => {
		if (saveErrorListener === listener) saveErrorListener = null;
	};
}

function emitSaveError(message: string): void {
	if (saveErrorListener) saveErrorListener(message);
	else if (typeof console !== "undefined")
		console.warn("[ssg-layout]", message);
}

function flushPending(): void {
	flushTimer = null;
	if (!pendingConfig) return;
	const store = getStorage();
	if (!store) {
		pendingConfig = null;
		return;
	}
	const config = pendingConfig;
	pendingConfig = null;
	try {
		store.setItem(LAYOUT_STORAGE_KEY, JSON.stringify(config));
	} catch (err) {
		if (err instanceof Error && err.name === "QuotaExceededError") {
			emitSaveError("Layout storage full — save skipped");
		} else {
			emitSaveError(
				`Layout save failed: ${err instanceof Error ? err.message : String(err)}`,
			);
		}
	}
}

let pageHideRegistered = false;

function flushOnPageHide(): void {
	if (pendingConfig === null) return;
	if (flushTimer !== null) {
		flushTimer();
		flushTimer = null;
	}
	flushPending();
}

function onVisibilityChange(): void {
	if (document.visibilityState === "hidden") flushOnPageHide();
}

function registerPageHideFlush(): void {
	if (pageHideRegistered) return;
	if (
		typeof window === "undefined" ||
		typeof window.addEventListener !== "function"
	)
		return;
	pageHideRegistered = true;
	window.addEventListener("pagehide", flushOnPageHide);
	if (typeof document !== "undefined")
		document.addEventListener("visibilitychange", onVisibilityChange);
}

export function saveLayouts(config: LayoutConfig): void {
	registerPageHideFlush();
	pendingConfig = config;
	if (flushTimer !== null) return;
	flushTimer = after(DEBOUNCE_MS, flushPending);
}

export function saveLayoutsImmediate(config: LayoutConfig): void {
	pendingConfig = config;
	if (flushTimer !== null) {
		flushTimer();
		flushTimer = null;
	}
	flushPending();
}

export function clearLayouts(): void {
	const store = getStorage();
	if (!store) return;
	try {
		store.removeItem(LAYOUT_STORAGE_KEY);
	} catch {
	}
}
