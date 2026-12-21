import {
	PANEL_CONSTRAINTS,
	PANEL_IDS,
	type PanelId,
	type PanelLayout,
} from "../components/grid-layout/types";

export function addPanelToLayout(
	panels: PanelLayout[],
	id: PanelId,
): PanelLayout[] {
	if (panels.some((p) => p.id === id)) return panels;
	const cons = PANEL_CONSTRAINTS[id];
	const bottomY = panels.reduce((max, p) => Math.max(max, p.y + p.h), 0);
	return [
		...panels,
		{ id, x: 0, y: bottomY, w: cons.defaultW, h: cons.defaultH },
	];
}

export function removePanelFromLayout(
	panels: PanelLayout[],
	id: PanelId,
): PanelLayout[] {
	if (panels.length <= 1) return panels;
	return panels.filter((p) => p.id !== id);
}

export function computeParkedIds(panels: PanelLayout[]): PanelId[] {
	const activeIds = new Set(panels.map((p) => p.id));
	return PANEL_IDS.filter((id) => !activeIds.has(id));
}
