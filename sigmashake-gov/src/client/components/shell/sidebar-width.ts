export const SIDEBAR_WIDTH_KEY = "ssg:ui:sidebar-width:v1";
export const SIDEBAR_MIN = 200;
export const SIDEBAR_MAX = 360;
export const SIDEBAR_DEFAULT = 248;
export const SIDEBAR_STEP = 8;

export function clampSidebarWidth(px: number): number {
	if (!Number.isFinite(px)) return SIDEBAR_DEFAULT;
	return Math.min(SIDEBAR_MAX, Math.max(SIDEBAR_MIN, Math.round(px)));
}

export function sidebarWidthForKey(key: string, current: number): number | null {
	if (key === "ArrowLeft") return clampSidebarWidth(current - SIDEBAR_STEP);
	if (key === "ArrowRight") return clampSidebarWidth(current + SIDEBAR_STEP);
	if (key === "Home") return SIDEBAR_MIN;
	if (key === "End") return SIDEBAR_MAX;
	return null;
}

export function parseSidebarWidth(raw: string | null): number {
	if (raw === null || raw.trim() === "") return SIDEBAR_DEFAULT;
	return clampSidebarWidth(Number(raw));
}

export function readSidebarWidth(): number {
	if (typeof localStorage === "undefined") return SIDEBAR_DEFAULT;
	try {
		return parseSidebarWidth(localStorage.getItem(SIDEBAR_WIDTH_KEY));
	} catch {
		return SIDEBAR_DEFAULT;
	}
}

export function writeSidebarWidth(px: number): void {
	if (typeof localStorage === "undefined") return;
	try {
		localStorage.setItem(SIDEBAR_WIDTH_KEY, String(clampSidebarWidth(px)));
	} catch {
		return;
	}
}
