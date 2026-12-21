export type MonoTab = "launch" | "swarm" | "mailbox" | "factory" | "parity";

export const DEFAULT_TAB: MonoTab = "launch";

export const MONO_TABS: readonly { id: MonoTab; label: string }[] = [
	{ id: "launch", label: "Launch" },
	{ id: "swarm", label: "Swarm" },
	{ id: "mailbox", label: "Mailbox" },
	{ id: "factory", label: "Factory" },
	{ id: "parity", label: "Parity" },
];

export const TAB_PARAM = "tab";

export function isMonoTab(value: unknown): value is MonoTab {
	return MONO_TABS.some((tab) => tab.id === value);
}

export function parseTab(search: string): MonoTab {
	const value = new URLSearchParams(search).get(TAB_PARAM);
	return isMonoTab(value) ? value : DEFAULT_TAB;
}

export function tabSearch(search: string, tab: MonoTab): string {
	const params = new URLSearchParams(search);
	if (tab === DEFAULT_TAB) params.delete(TAB_PARAM);
	else params.set(TAB_PARAM, tab);
	const text = params.toString();
	return text === "" ? "" : `?${text}`;
}

export function tabIds(tab: MonoTab): { tab: string; panel: string } {
	return { tab: `mono-tab-${tab}`, panel: `mono-panel-${tab}` };
}

export function nextTab(current: MonoTab, key: string): MonoTab | null {
	const last = MONO_TABS.length - 1;
	const index = MONO_TABS.findIndex((tab) => tab.id === current);
	let target: number;
	switch (key) {
		case "ArrowRight":
			target = index >= last ? 0 : index + 1;
			break;
		case "ArrowLeft":
			target = index <= 0 ? last : index - 1;
			break;
		case "Home":
			target = 0;
			break;
		case "End":
			target = last;
			break;
		default:
			return null;
	}
	return MONO_TABS[target]?.id ?? null;
}
