import type {Phase} from "./VoiceNavigator";

export type VoiceHotkeyAction = "start" | "close" | "none";

export interface VoiceHotkeyInput {
	key: string;
	metaKey: boolean;
	ctrlKey: boolean;
	shiftKey: boolean;
	altKey: boolean;
	targetEditable: boolean;
	targetInsidePanel: boolean;
	phase: Phase;
	panelOpen: boolean;
	s2sLive: boolean;
}

function isVoiceActive(i: VoiceHotkeyInput): boolean {
	return i.panelOpen || i.phase !== "idle" || i.s2sLive;
}

function isToggleChord(i: VoiceHotkeyInput): boolean {
	if (!i.metaKey && !i.ctrlKey) return false;
	if (i.shiftKey || i.altKey) return false;
	return i.key.toLowerCase() === "m";
}

export function voiceHotkeyAction(i: VoiceHotkeyInput): VoiceHotkeyAction {
	const active = isVoiceActive(i);
	if (i.key === "Escape") {
		if (i.targetEditable && !i.targetInsidePanel) return "none";
		return active ? "close" : "none";
	}
	if (!isToggleChord(i) || i.targetEditable) return "none";
	return active ? "close" : "start";
}
