import { useCallback, useState } from "react";

export const MOTION_PREFERENCE_STORAGE_KEY = "ssg:ui:motion-preference:v1";

export const MOTION_PREFERENCE_OPTIONS = [
	{ value: "auto", label: "auto", aria: "Motion: auto — follow system reduced-motion setting" },
	{ value: "on", label: "on", aria: "Motion: on — always animate" },
	{ value: "off", label: "off", aria: "Motion: off — always reduced motion" },
] as const;

export type MotionPreference = (typeof MOTION_PREFERENCE_OPTIONS)[number]["value"];

const DEFAULT_PREFERENCE: MotionPreference = "auto";

function isMotionPreference(v: unknown): v is MotionPreference {
	return (
		typeof v === "string" &&
		MOTION_PREFERENCE_OPTIONS.some((o) => o.value === v)
	);
}

function readStored(): MotionPreference {
	if (typeof localStorage === "undefined") return DEFAULT_PREFERENCE;
	try {
		const raw = localStorage.getItem(MOTION_PREFERENCE_STORAGE_KEY);
		return isMotionPreference(raw) ? raw : DEFAULT_PREFERENCE;
	} catch {
		return DEFAULT_PREFERENCE;
	}
}

function writeStored(v: MotionPreference): void {
	if (typeof localStorage === "undefined") return;
	try {
		localStorage.setItem(MOTION_PREFERENCE_STORAGE_KEY, v);
	} catch {
	}
}

export interface UseMotionPreferenceReturn {
	preference: MotionPreference;
	setPreference: (v: MotionPreference) => void;
}

export function useMotionPreference(): UseMotionPreferenceReturn {
	const [preference, setPreferenceState] = useState<MotionPreference>(readStored);
	const setPreference = useCallback((next: MotionPreference) => {
		setPreferenceState(next);
		writeStored(next);
	}, []);
	return { preference, setPreference };
}

export interface MotionResolution {
	reducedMotion: boolean;
	reducedByAutoMediaQuery: boolean;
}

export function resolveMotion(params: {
	explicitProp: boolean | undefined;
	preference: MotionPreference;
	mediaQueryReduced: boolean;
}): MotionResolution {
	const { explicitProp, preference, mediaQueryReduced } = params;
	if (explicitProp !== undefined) {
		return { reducedMotion: explicitProp, reducedByAutoMediaQuery: false };
	}
	if (preference === "on") {
		return { reducedMotion: false, reducedByAutoMediaQuery: false };
	}
	if (preference === "off") {
		return { reducedMotion: true, reducedByAutoMediaQuery: false };
	}
	return {
		reducedMotion: mediaQueryReduced,
		reducedByAutoMediaQuery: mediaQueryReduced,
	};
}
