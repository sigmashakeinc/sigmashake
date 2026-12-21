import { useCallback, useEffect, useState } from "react";

export const FONT_SCALE_STORAGE_KEY = "ssg:ui:font-scale:v1";

export const FONT_SCALE_OPTIONS = [
	{ label: "S", value: 0.9 },
	{ label: "M", value: 1.0 },
	{ label: "L", value: 1.15 },
	{ label: "XL", value: 1.3 },
] as const;

export type FontScale = (typeof FONT_SCALE_OPTIONS)[number]["value"];

const DEFAULT_SCALE: FontScale = 1.0;

function clampScale(v: unknown): FontScale {
	if (typeof v !== "number" || !Number.isFinite(v)) return DEFAULT_SCALE;
	const match = FONT_SCALE_OPTIONS.find((o) => Math.abs(o.value - v) < 0.001);
	return match ? match.value : DEFAULT_SCALE;
}

function readStored(): FontScale {
	if (typeof localStorage === "undefined") return DEFAULT_SCALE;
	try {
		const raw = localStorage.getItem(FONT_SCALE_STORAGE_KEY);
		if (raw === null) return DEFAULT_SCALE;
		return clampScale(parseFloat(raw));
	} catch {
		return DEFAULT_SCALE;
	}
}

function writeStored(v: FontScale): void {
	if (typeof localStorage === "undefined") return;
	try {
		localStorage.setItem(FONT_SCALE_STORAGE_KEY, String(v));
	} catch {
	}
}

function applyToRoot(v: FontScale): void {
	if (typeof document === "undefined") return;
	document.documentElement.style.setProperty("--ssg-font-scale", String(v));
	document.documentElement.style.fontSize = `${16 * v}px`;
}

export interface UseFontScaleReturn {
	scale: FontScale;
	setScale: (v: FontScale) => void;
}

export function useFontScale(): UseFontScaleReturn {
	const [scale, setScaleState] = useState<FontScale>(() => {
		const v = readStored();
		applyToRoot(v);
		return v;
	});

	useEffect(() => {
		applyToRoot(scale);
	}, [scale]);

	const setScale = useCallback((next: FontScale) => {
		setScaleState(next);
		writeStored(next);
		applyToRoot(next);
	}, []);

	return { scale, setScale };
}
