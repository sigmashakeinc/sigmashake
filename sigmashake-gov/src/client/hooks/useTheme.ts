import { useCallback, useEffect, useState } from "react";

export const THEME_STORAGE_KEY = "ssg:ui:theme:v1";

export const THEME_OPTIONS = [
	{ label: "Dark", value: "dark" },
	{ label: "Ash", value: "ash" },
	{ label: "Onyx", value: "onyx" },
	{ label: "Light", value: "light" },
	{ label: "Light, dark sidebar", value: "light-dark-sidebar" },
	{ label: "Contrast", value: "contrast" },
] as const;

export type ThemeId = (typeof THEME_OPTIONS)[number]["value"];

const LIGHT_THEMES: ReadonlySet<string> = new Set<ThemeId>([
	"light",
	"light-dark-sidebar",
]);

export function isLightTheme(id: string | null): boolean {
	return id !== null && LIGHT_THEMES.has(id);
}

export const LEGACY_THEME_MAP: Readonly<Record<string, ThemeId>> = {
	"sigma-noir": "dark",
	"apple-dark": "dark",
	dracula: "dark",
	"gruvbox-dark": "dark",
	"tokyo-night": "dark",
	"catppuccin-mocha": "dark",
	nord: "dark",
	"one-dark-pro": "dark",
	"apple-light": "light",
	"gruvbox-light": "light",
	"high-contrast": "contrast",
};

export const DEFAULT_THEME: ThemeId = "dark";

function osAsksForContrast(): boolean {
	try {
		return (
			typeof matchMedia === "function" &&
			matchMedia("(prefers-contrast: more)").matches
		);
	} catch {
		return false;
	}
}

function fallbackTheme(): ThemeId {
	return osAsksForContrast() ? "contrast" : DEFAULT_THEME;
}

export function isThemeId(v: unknown): v is ThemeId {
	return typeof v === "string" && THEME_OPTIONS.some((o) => o.value === v);
}

export function migrateThemeId(raw: unknown): ThemeId | null {
	if (isThemeId(raw)) return raw;
	if (typeof raw === "string" && Object.hasOwn(LEGACY_THEME_MAP, raw)) {
		return LEGACY_THEME_MAP[raw] ?? null;
	}
	return null;
}

export function resolveThemeId(raw: unknown): ThemeId {
	return migrateThemeId(raw) ?? fallbackTheme();
}

function readStored(): ThemeId {
	if (typeof localStorage === "undefined") return DEFAULT_THEME;
	try {
		const raw = localStorage.getItem(THEME_STORAGE_KEY);
		const migrated = raw === null ? null : migrateThemeId(raw);
		if (migrated !== null) {
			if (migrated !== raw) writeStored(migrated);
			return migrated;
		}
		const fallback = fallbackTheme();
		if (fallback === DEFAULT_THEME) writeStored(fallback);
		return fallback;
	} catch {
		return DEFAULT_THEME;
	}
}

function writeStored(v: ThemeId): void {
	if (typeof localStorage === "undefined") return;
	try {
		localStorage.setItem(THEME_STORAGE_KEY, v);
	} catch {
	}
}

function applyToRoot(id: ThemeId): void {
	if (typeof document === "undefined") return;
	document.documentElement.setAttribute("data-theme", id);
	document.documentElement.style.colorScheme = isLightTheme(id) ? "light" : "dark";
}

export function applyStoredTheme(): void {
	applyToRoot(readStored());
	startPluginThemeSync();
}

export const PLUGIN_THEME_COOKIE = "ssg_theme";

export const PLUGIN_FRAME_SELECTOR = 'iframe[src^="/plugins/"]';

export type PluginThemeId = "dark" | "light" | "contrast";

export function pluginThemeFor(id: ThemeId): PluginThemeId {
	if (id === "contrast") return "contrast";
	return isLightTheme(id) ? "light" : "dark";
}

export function syncPluginTheme(): void {
	if (typeof document === "undefined") return;
	try {
		const preset = pageThemeId();
		const theme = pluginThemeFor(preset);
		document.cookie = `${PLUGIN_THEME_COOKIE}=${preset}; Path=/; SameSite=Lax; Max-Age=31536000`;
		const frames = document.querySelectorAll<HTMLIFrameElement>(
			PLUGIN_FRAME_SELECTOR,
		);
		for (const frame of frames) {
			frame.contentWindow?.postMessage({ type: "theme", theme, preset }, "*");
		}
	} catch {
	}
}

let stopPluginThemeSync: (() => void) | null = null;

function startPluginThemeSync(): void {
	if (stopPluginThemeSync) return;
	syncPluginTheme();
	stopPluginThemeSync = subscribeTheme(syncPluginTheme);
}

export function shownTheme(): "light" | "dark" {
	return isLightTheme(document.documentElement.getAttribute("data-theme"))
		? "light"
		: "dark";
}

export function subscribeTheme(onChange: () => void): () => void {
	if (typeof document === "undefined") return () => {};
	const observer =
		typeof MutationObserver === "function"
			? new MutationObserver(onChange)
			: null;
	observer?.observe(document.documentElement, {
		attributes: true,
		attributeFilter: ["data-theme"],
	});
	return () => {
		observer?.disconnect();
	};
}

function pageThemeId(): ThemeId {
	return resolveThemeId(document.documentElement.getAttribute("data-theme"));
}

export function currentThemeId(): ThemeId {
	return pageThemeId();
}

export function nextThemeId(current: string | null): ThemeId {
	const at = THEME_OPTIONS.findIndex((o) => o.value === resolveThemeId(current));
	const next = THEME_OPTIONS[(at + 1) % THEME_OPTIONS.length];
	return (next ?? THEME_OPTIONS[0]).value;
}

export function pageThemeToFollow(): ThemeId | null {
	const raw = document.documentElement.getAttribute("data-theme");
	if (raw === null) return resolveThemeId(raw);
	return migrateThemeId(raw);
}

export function followPageTheme(setState: (id: ThemeId) => void): void {
	const next = pageThemeToFollow();
	if (next !== null) setState(next);
}

export function applyAndStoreTheme(id: ThemeId): void {
	writeStored(id);
	applyToRoot(id);
}

export interface UseThemeReturn {
	theme: ThemeId;
	setTheme: (id: ThemeId) => void;
}

export function useTheme(): UseThemeReturn {
	const [theme, setThemeState] = useState<ThemeId>(() => {
		const v = readStored();
		applyToRoot(v);
		return v;
	});

	useEffect(() => {
		applyToRoot(theme);
	}, [theme]);

	useEffect(
		() =>
			subscribeTheme(() => followPageTheme(setThemeState)),
		[],
	);

	const setTheme = useCallback((next: ThemeId) => {
		setThemeState(next);
		writeStored(next);
		applyToRoot(next);
	}, []);

	return { theme, setTheme };
}
