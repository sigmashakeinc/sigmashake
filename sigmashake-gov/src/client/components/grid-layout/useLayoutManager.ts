import { useCallback, useEffect, useMemo, useState } from "react";
import {
	addPanelToLayout,
	computeParkedIds,
	removePanelFromLayout,
} from "../../lib/layout-ops";
import {
	BUILTIN_LAYOUTS,
	cloneBuiltins,
	defaultLayoutConfig,
	isBuiltinLayoutId,
} from "../../lib/layout-presets";
import {
	loadLayouts,
	onSaveError,
	saveLayouts,
	saveLayoutsImmediate,
} from "../../lib/layout-storage";
import { validateLayoutConfig } from "../../lib/layout-validate";
import {
	type Layout,
	type LayoutConfig,
	MAX_USER_LAYOUTS,
	type PanelId,
	type PanelLayout,
} from "./types";
import { compact } from "./collision";

export interface LayoutManager {
	config: LayoutConfig;
	activeLayout: Layout;
	canAddUserLayout: boolean;
	saveError: string | null;
	selectLayout: (id: string) => void;
	updateActivePanels: (panels: PanelLayout[]) => void;
	saveAs: (name: string) => void;
	renameActive: (name: string) => void;
	deleteLayout: (id: string) => void;
	resetActive: () => void;
	exportConfig: () => string;
	importConfig: (json: string) => { ok: boolean; message: string };
	addPanel: (id: PanelId) => void;
	removePanel: (id: PanelId) => void;
	parkedIds: PanelId[];
}

function userLayoutCount(cfg: LayoutConfig): number {
	let n = 0;
	for (const l of cfg.layouts) if (!l.builtIn) n += 1;
	return n;
}

function clonePanels(panels: PanelLayout[]): PanelLayout[] {
	return panels.map((p) => ({ ...p }));
}

function cloneAndCompactPanels(panels: PanelLayout[]): PanelLayout[] {
	return compact(panels);
}

function randomId(): string {
	return `user-${Math.random().toString(16).slice(2, 11)}`;
}

function mapActiveLayout(
	prev: LayoutConfig,
	update: (l: Layout) => Layout,
): LayoutConfig {
	const activeId = prev.activeLayoutId;
	return {
		...prev,
		layouts: prev.layouts.map((l) => (l.id === activeId ? update(l) : l)),
	};
}

function selectLayoutIn(prev: LayoutConfig, id: string): LayoutConfig {
	if (!prev.layouts.some((l) => l.id === id)) return prev;
	return { ...prev, activeLayoutId: id };
}

function saveAsIn(prev: LayoutConfig, name: string): LayoutConfig {
	if (userLayoutCount(prev) >= MAX_USER_LAYOUTS) return prev;
	const active =
		prev.layouts.find((l) => l.id === prev.activeLayoutId) ?? prev.layouts[0];
	if (!active) return prev;
	const newLayout: Layout = {
		id: randomId(),
		name,
		builtIn: false,
		panels: clonePanels(active.panels),
	};
	return {
		...prev,
		activeLayoutId: newLayout.id,
		layouts: [...prev.layouts, newLayout],
	};
}

function renameActiveIn(prev: LayoutConfig, name: string): LayoutConfig {
	return {
		...prev,
		layouts: prev.layouts.map((l) =>
			l.id === prev.activeLayoutId && !l.builtIn ? { ...l, name } : l,
		),
	};
}

function deleteLayoutIn(prev: LayoutConfig, id: string): LayoutConfig {
	const target = prev.layouts.find((l) => l.id === id);
	if (!target || target.builtIn) return prev;
	const remaining = prev.layouts.filter((l) => l.id !== id);
	const nextActive =
		prev.activeLayoutId === id
			? (remaining[0]?.id ?? BUILTIN_LAYOUTS[0]?.id ?? prev.activeLayoutId)
			: prev.activeLayoutId;
	return { ...prev, activeLayoutId: nextActive, layouts: remaining };
}

function resetActiveIn(prev: LayoutConfig): LayoutConfig {
	const active = prev.layouts.find((l) => l.id === prev.activeLayoutId);
	if (!active) return prev;
	const template = isBuiltinLayoutId(active.id)
		? BUILTIN_LAYOUTS.find((b) => b.id === active.id)
		: BUILTIN_LAYOUTS[0];
	if (!template) return prev;
	return {
		...prev,
		layouts: prev.layouts.map((l) =>
			l.id === active.id ? { ...l, panels: clonePanels(template.panels) } : l,
		),
	};
}

function importMessage(droppedPanels: number, prunedLayouts: number): string {
	const parts: string[] = ["Layout imported"];
	if (droppedPanels > 0) {
		parts.push(`${droppedPanels} unrecognized panel(s) dropped`);
	}
	if (prunedLayouts > 0) {
		parts.push(`${prunedLayouts} excess layout(s) pruned`);
	}
	return parts.join(" · ");
}

export function useLayoutManager(): LayoutManager {
	const [config, setConfig] = useState<LayoutConfig>(() => {
		const result = loadLayouts();
		return result.config;
	});
	const [saveError, setSaveError] = useState<string | null>(null);

	useEffect(() => {
		return onSaveError((msg) => setSaveError(msg));
	}, []);

	useEffect(() => {
		saveLayouts(config);
	}, [config]);

	const activeLayout =
		config.layouts.find((l) => l.id === config.activeLayoutId) ??
		config.layouts[0] ??
		cloneBuiltins()[0]!;

	const canAddUserLayout = userLayoutCount(config) < MAX_USER_LAYOUTS;

	const selectLayout = useCallback((id: string) => {
		setConfig((prev) => selectLayoutIn(prev, id));
	}, []);

	const updateActivePanels = useCallback((panels: PanelLayout[]) => {
		setConfig((prev) =>
			mapActiveLayout(prev, (l) => ({
				...l,
				panels: cloneAndCompactPanels(panels),
			})),
		);
	}, []);

	const saveAs = useCallback((rawName: string) => {
		const name = rawName.trim();
		if (!name) return;
		setConfig((prev) => saveAsIn(prev, name));
	}, []);

	const renameActive = useCallback((rawName: string) => {
		const name = rawName.trim();
		if (!name) return;
		setConfig((prev) => renameActiveIn(prev, name));
	}, []);

	const deleteLayout = useCallback((id: string) => {
		setConfig((prev) => deleteLayoutIn(prev, id));
	}, []);

	const resetActive = useCallback(() => {
		setConfig((prev) => resetActiveIn(prev));
	}, []);

	const addPanel = useCallback((id: PanelId) => {
		setConfig((prev) =>
			mapActiveLayout(prev, (l) => ({
				...l,
				panels: addPanelToLayout(l.panels, id),
			})),
		);
	}, []);

	const removePanel = useCallback((id: PanelId) => {
		setConfig((prev) =>
			mapActiveLayout(prev, (l) => ({
				...l,
				panels: removePanelFromLayout(l.panels, id),
			})),
		);
	}, []);

	const parkedIds = useMemo(
		() => computeParkedIds(activeLayout.panels),
		[activeLayout.panels],
	);

	const exportConfig = useCallback((): string => {
		return JSON.stringify(config, null, 2);
	}, [config]);

	const importConfig = useCallback(
		(json: string): { ok: boolean; message: string } => {
			let parsed: unknown;
			try {
				parsed = JSON.parse(json);
			} catch {
				return { ok: false, message: "Import failed: not valid JSON" };
			}
			const result = validateLayoutConfig(parsed);
			if (result.fellBackToDefault) {
				return {
					ok: false,
					message: "Import rejected: schema invalid, no changes applied",
				};
			}
			setConfig(result.config);
			saveLayoutsImmediate(result.config);
			return {
				ok: true,
				message: importMessage(result.droppedPanels, result.prunedLayouts),
			};
		},
		[],
	);

	useEffect(() => {
		if (config.layouts.length === 0) {
			setConfig(defaultLayoutConfig());
		}
	}, [config.layouts.length]);

	return {
		config,
		activeLayout,
		canAddUserLayout,
		saveError,
		selectLayout,
		updateActivePanels,
		saveAs,
		renameActive,
		deleteLayout,
		resetActive,
		exportConfig,
		importConfig,
		addPanel,
		removePanel,
		parkedIds,
	};
}
