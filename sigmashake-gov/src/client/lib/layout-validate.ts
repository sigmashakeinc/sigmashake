import {
	GRID_COLS,
	type Layout,
	type LayoutConfig,
	MAX_LAYOUT_NAME_LENGTH,
	MAX_USER_LAYOUTS,
	PANEL_CONSTRAINTS,
	PANEL_IDS,
	type PanelId,
	type PanelLayout,
} from "../components/grid-layout/types";
import { BUILTIN_LAYOUTS, defaultLayoutConfig } from "./layout-presets";

export interface ValidateResult {
	config: LayoutConfig;
	droppedPanels: number;
	prunedLayouts: number;
	fellBackToDefault: boolean;
	backfilledPanels?: number;
	refreshedBuiltins?: number;
}

const PANEL_ID_SET: ReadonlySet<string> = new Set(PANEL_IDS);
const BUILTIN_IDS: ReadonlySet<string> = new Set(
	BUILTIN_LAYOUTS.map((l) => l.id),
);

function isRecord(v: unknown): v is Record<string, unknown> {
	return typeof v === "object" && v !== null && !Array.isArray(v);
}

function clampInt(
	v: unknown,
	min: number,
	max: number,
	fallback: number,
): number {
	if (typeof v !== "number" || !Number.isFinite(v)) return fallback;
	const n = Math.floor(v);
	if (n < min) return min;
	if (n > max) return max;
	return n;
}

function sanitizeName(v: unknown, fallback: string): string {
	const raw = typeof v === "string" ? v : "";
	// eslint-disable-next-line no-control-regex
	const cleaned = raw.replace(/[\u0000-\u001F\u007F]/g, "").trim();
	if (cleaned.length === 0) return fallback;
	return cleaned.slice(0, MAX_LAYOUT_NAME_LENGTH);
}

function migrateSystemPulseHeight(panels: PanelLayout[]): PanelLayout[] {
	const pulse = panels.find((p) => p.id === "system-pulse");
	if (!pulse || pulse.h >= 3) return panels;
	const delta = 3 - pulse.h;
	const pulseBottom = pulse.y + pulse.h;
	return panels.map((p) => {
		if (p.id === "system-pulse") return { ...p, h: 3 };
		if (p.y >= pulseBottom) return { ...p, y: p.y + delta };
		return p;
	});
}

function panelsOverlap(panels: readonly PanelLayout[]): boolean {
	for (let i = 0; i < panels.length; i++) {
		const a = panels[i]!;
		for (let j = i + 1; j < panels.length; j++) {
			const b = panels[j]!;
			if (
				a.x < b.x + b.w &&
				a.x + a.w > b.x &&
				a.y < b.y + b.h &&
				a.y + a.h > b.y
			) {
				return true;
			}
		}
	}
	return false;
}

function validatePanel(v: unknown): PanelLayout | null {
	if (!isRecord(v)) return null;
	const { id } = v;
	if (typeof id !== "string" || !PANEL_ID_SET.has(id)) return null;
	const panelId = id as PanelId;
	const cons = PANEL_CONSTRAINTS[panelId];
	const x = clampInt(v.x, 0, GRID_COLS - 1, 0);
	const w = clampInt(v.w, cons.minW, GRID_COLS, cons.defaultW);
	const xClamped = x + w > GRID_COLS ? GRID_COLS - w : x;
	const y = clampInt(v.y, 0, 999, 0);
	const h = clampInt(v.h, cons.minH, 99, cons.defaultH);
	return { id: panelId, x: xClamped, y, w, h };
}

function validateLayout(
	v: unknown,
	fallbackName: string,
): { layout: Layout | null; droppedPanels: number } {
	if (!isRecord(v)) return { layout: null, droppedPanels: 0 };
	const id = typeof v.id === "string" && v.id.length > 0 ? v.id : null;
	if (!id) return { layout: null, droppedPanels: 0 };
	const name = sanitizeName(v.name, fallbackName);
	const builtIn = BUILTIN_IDS.has(id);

	const panelsRaw = v.panels;
	if (!Array.isArray(panelsRaw)) return { layout: null, droppedPanels: 0 };

	const seen = new Set<PanelId>();
	const panels: PanelLayout[] = [];
	let dropped = 0;
	for (const p of panelsRaw) {
		const valid = validatePanel(p);
		if (!valid) {
			dropped += 1;
			continue;
		}
		if (seen.has(valid.id)) {
			dropped += 1;
			continue;
		}
		seen.add(valid.id);
		panels.push(valid);
	}
	if (panels.length === 0) return { layout: null, droppedPanels: dropped };

	const migrated = migrateSystemPulseHeight(panels);

	return {
		layout: { id, name, builtIn, panels: migrated },
		droppedPanels: dropped,
	};
}

function fallbackResult(droppedPanels = 0, prunedLayouts = 0): ValidateResult {
	return {
		config: defaultLayoutConfig(),
		droppedPanels,
		prunedLayouts,
		fellBackToDefault: true,
	};
}

function collectLayouts(rawLayouts: readonly unknown[]): {
	layouts: Layout[];
	droppedPanels: number;
	prunedLayouts: number;
} {
	const layouts: Layout[] = [];
	let droppedPanels = 0;
	let userLayoutCount = 0;
	let prunedLayouts = 0;

	for (const raw of rawLayouts) {
		const fallback = `Layout ${layouts.length + 1}`;
		const { layout, droppedPanels: dp } = validateLayout(raw, fallback);
		droppedPanels += dp;
		if (!layout) continue;
		if (!layout.builtIn) {
			if (userLayoutCount >= MAX_USER_LAYOUTS) {
				prunedLayouts += 1;
				continue;
			}
			userLayoutCount += 1;
		}
		layouts.push(layout);
	}
	return { layouts, droppedPanels, prunedLayouts };
}

function appendMissingBuiltins(layouts: Layout[]): void {
	const presentIds = new Set(layouts.map((l) => l.id));
	for (const b of BUILTIN_LAYOUTS) {
		if (!presentIds.has(b.id)) {
			layouts.push({ ...b, panels: b.panels.map((p) => ({ ...p })) });
		}
	}
}

function backfillMissingPanels(stored: Layout, canonical: Layout): number {
	const storedIds = new Set(stored.panels.map((p) => p.id));
	const missing = canonical.panels.filter((p) => !storedIds.has(p.id));
	let nextY = stored.panels.reduce((max, p) => Math.max(max, p.y + p.h), 0);
	for (const m of missing) {
		stored.panels.push({ id: m.id, x: 0, y: nextY, w: m.w, h: m.h });
		nextY += m.h;
	}
	return missing.length;
}

function topUpBuiltins(layouts: Layout[]): {
	backfilledPanels: number;
	refreshedBuiltins: number;
} {
	const builtinById = new Map(BUILTIN_LAYOUTS.map((l) => [l.id, l]));
	let backfilledPanels = 0;
	let refreshedBuiltins = 0;
	for (let i = 0; i < layouts.length; i++) {
		const stored = layouts[i]!;
		const canonical = builtinById.get(stored.id);
		if (!canonical) continue;

		if (panelsOverlap(stored.panels)) {
			layouts[i] = {
				...canonical,
				panels: canonical.panels.map((p) => ({ ...p })),
			};
			refreshedBuiltins += 1;
			continue;
		}

		backfilledPanels += backfillMissingPanels(stored, canonical);
	}
	return { backfilledPanels, refreshedBuiltins };
}

function resolveActiveLayoutId(
	activeRaw: unknown,
	layouts: readonly Layout[],
): string {
	return typeof activeRaw === "string" && layouts.some((l) => l.id === activeRaw)
		? activeRaw
		: BUILTIN_LAYOUTS[0]!.id;
}

export function validateLayoutConfig(data: unknown): ValidateResult {
	if (!isRecord(data) || data.version !== 1) return fallbackResult();

	const rawLayouts = data.layouts;
	if (!Array.isArray(rawLayouts) || rawLayouts.length === 0) {
		return fallbackResult();
	}

	const { layouts, droppedPanels, prunedLayouts } = collectLayouts(rawLayouts);
	if (layouts.length === 0) return fallbackResult(droppedPanels, prunedLayouts);

	appendMissingBuiltins(layouts);
	const { backfilledPanels, refreshedBuiltins } = topUpBuiltins(layouts);
	const activeId = resolveActiveLayoutId(data.activeLayoutId, layouts);

	return {
		config: { version: 1, activeLayoutId: activeId, layouts },
		droppedPanels,
		prunedLayouts,
		fellBackToDefault: false,
		backfilledPanels,
		refreshedBuiltins,
	};
}
