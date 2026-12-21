import { useCallback, useEffect, useState } from "react";

export type BuiltinFeatureId = string;

export const TERMINAL_PERSONA_FEATURE_ID = "terminal-persona";

export interface BuiltinFeatureMeta {
	id: BuiltinFeatureId;
	name: string;
	description: string;
	icon: string;
}

export const BUILTIN_FEATURES: readonly BuiltinFeatureMeta[] = [
	{
		id: "voice-navigator",
		name: "Voice Navigator",
		description:
			"Hands-free control of the whole dashboard. Tap the orb or press Ctrl/Cmd+M, then speak to navigate pages (“go to rules”), run actions (“set mode to ask”), or dictate a .rules file (“block any command containing curl”). Uses Nemotron speech-to-speech when configured, else your browser's voice — navigate and control the whole dashboard hands-free. Replies are spoken back; destructive actions ask for a spoken “confirm” first.",
		icon: "🎙",
	},
	{
		id: TERMINAL_PERSONA_FEATURE_ID,
		name: "Terminal persona",
		description:
			"Shows the persona pane next to the terminal. The pane stays hidden until you turn this on.",
		icon: "🤖",
	},
];

const STORAGE_KEY = "ssg:builtin-features:v1";
const CHANGE_EVENT = "ssg:builtin-features-change";

export type BuiltinFeatureMap = Record<BuiltinFeatureId, boolean>;
type FeatureMap = BuiltinFeatureMap;

const DEFAULTS: FeatureMap = {
	"voice-navigator": true,
	"strike-monitoring": true,
	[TERMINAL_PERSONA_FEATURE_ID]: false,
};

function readStored(): FeatureMap {
	try {
		const raw = localStorage.getItem(STORAGE_KEY);
		if (!raw) return { ...DEFAULTS };
		const parsed = JSON.parse(raw) as unknown;
		if (typeof parsed !== "object" || parsed === null) return { ...DEFAULTS };
		const next: FeatureMap = { ...DEFAULTS };
		for (const id of Object.keys(DEFAULTS) as BuiltinFeatureId[]) {
			const v = (parsed as Record<string, unknown>)[id];
			if (typeof v === "boolean") next[id] = v;
		}
		return next;
	} catch {
		return { ...DEFAULTS };
	}
}

function writeStored(map: FeatureMap): void {
	try {
		localStorage.setItem(STORAGE_KEY, JSON.stringify(map));
	} catch {
	}
}

function broadcast(map: FeatureMap): void {
	window.dispatchEvent(new CustomEvent(CHANGE_EVENT, { detail: map }));
}

export function useBuiltinFeatures(): {
	features: FeatureMap;
	setFeature: (id: BuiltinFeatureId, enabled: boolean) => void;
} {
	const [features, setFeatures] = useState<FeatureMap>(() => readStored());

	useEffect(() => {
		const handler = (e: Event) => {
			const detail = (e as CustomEvent<FeatureMap>).detail;
			if (detail) setFeatures(detail);
		};
		window.addEventListener(CHANGE_EVENT, handler);
		return () => window.removeEventListener(CHANGE_EVENT, handler);
	}, []);

	const setFeature = useCallback(
		(id: BuiltinFeatureId, enabled: boolean) => {
			const next: FeatureMap = { ...features, [id]: enabled };
			setFeatures(next);
			writeStored(next);
			broadcast(next);
		},
		[features],
	);

	return { features, setFeature };
}

export function useBuiltinFeature(id: BuiltinFeatureId): boolean {
	const { features } = useBuiltinFeatures();
	return features[id] ?? false;
}
