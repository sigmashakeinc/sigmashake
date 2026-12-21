import { isThemeId, type ThemeId } from "../../hooks/useTheme";
import type { NavItem, NavSection } from "../../lib/nav-sections";
import { badgeLabel } from "../../lib/secrets-model";

export type UnreadByPath = Readonly<Record<string, number>>;

export type Presence = "online" | "idle" | "dnd" | "offline";

export function isActivePath(itemPath: string, pathname: string): boolean {
	if (itemPath === "/") return pathname === "/";
	if (pathname === itemPath) return true;
	const prefix = itemPath.endsWith("/") ? itemPath : `${itemPath}/`;
	return pathname.startsWith(prefix);
}

export function activeItem(
	sections: readonly NavSection[],
	pathname: string,
): { sectionIndex: number; item: NavItem } | null {
	let best: { sectionIndex: number; item: NavItem } | null = null;
	sections.forEach((section, sectionIndex) => {
		for (const item of section.items) {
			if (!isActivePath(item.path, pathname)) continue;
			if (best === null || item.path.length > best.item.path.length) {
				best = { sectionIndex, item };
			}
		}
	});
	return best;
}

export function activeSectionIndex(
	sections: readonly NavSection[],
	pathname: string,
): number {
	return activeItem(sections, pathname)?.sectionIndex ?? -1;
}

export function visibleSectionIndex(
	sections: readonly NavSection[],
	pathname: string,
): number {
	return Math.max(0, activeSectionIndex(sections, pathname));
}

export function railMonogram(title: string): string {
	const clean = title.trim();
	if (clean.length === 0) return "?";
	return clean.charAt(0).toUpperCase() + clean.charAt(1).toLowerCase();
}

const DANGER_PATHS: ReadonlySet<string> = new Set(["/audit", "/secrets"]);

export function badgeAriaLabel(path: string, count: number): string {
	if (path === "/secrets") return badgeLabel(count);
	return `${count} unread`;
}

export function isDangerPath(path: string): boolean {
	return DANGER_PATHS.has(path);
}

export function sectionHasDanger(
	section: NavSection,
	unread: UnreadByPath,
): boolean {
	return section.items.some(
		(item) => isDangerPath(item.path) && (unread[item.path] ?? 0) > 0,
	);
}

export function sectionUnread(
	section: NavSection,
	unread: UnreadByPath,
): number {
	return section.items.reduce((sum, item) => sum + (unread[item.path] ?? 0), 0);
}

export function adjacentChannelPath(
	sections: readonly NavSection[],
	pathname: string,
	delta: -1 | 1,
	visibleIndex?: number,
): string | null {
	const sectionIndex = visibleIndex ?? visibleSectionIndex(sections, pathname);
	const items = sections[sectionIndex]?.items ?? [];
	if (items.length === 0) return null;
	const current = activeItem(sections, pathname);
	const at =
		current === null || current.sectionIndex !== sectionIndex
			? -1
			: items.findIndex((item) => item.path === current.item.path);
	return neighborPath(items, at, delta);
}

function neighborPath(
	items: readonly { path: string }[],
	at: number,
	delta: -1 | 1,
): string | null {
	if (at < 0) return (delta === 1 ? items[0] : items[items.length - 1])?.path ?? null;
	return items[(at + delta + items.length) % items.length]?.path ?? null;
}

export function nextRovingIndex(
	key: string,
	index: number,
	count: number,
): number | null {
	if (count <= 0) return null;
	switch (key) {
		case "ArrowDown":
		case "ArrowRight":
			return (index + 1) % count;
		case "ArrowUp":
		case "ArrowLeft":
			return (index - 1 + count) % count;
		case "Home":
			return 0;
		case "End":
			return count - 1;
		default:
			return null;
	}
}

export interface KeyLike {
	key: string;
	altKey: boolean;
	ctrlKey: boolean;
	metaKey: boolean;
	shiftKey: boolean;
	defaultPrevented: boolean;
}

export function channelKeyDelta(e: KeyLike): -1 | 1 | null {
	if (!e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return null;
	if (e.key === "ArrowUp") return -1;
	if (e.key === "ArrowDown") return 1;
	return null;
}

export interface EscapeContext {
	panelOpen: boolean;
	drawerOpen: boolean;
	drawerIsModal: boolean;
	modalOpen: boolean;
}

export function escapeTarget(
	e: Pick<KeyLike, "key" | "defaultPrevented">,
	ctx: EscapeContext,
): "panel" | "drawer" | null {
	if (e.key !== "Escape" || e.defaultPrevented || ctx.modalOpen) return null;
	if (ctx.drawerOpen && ctx.drawerIsModal) return "drawer";
	if (ctx.panelOpen) return "panel";
	if (ctx.drawerOpen) return "drawer";
	return null;
}

export function presenceFor(
	status: string | null | undefined,
	unreachable: boolean,
): Presence {
	if (unreachable) return "offline";
	switch (status) {
		case "running":
			return "online";
		case "starting":
		case "degraded":
			return "idle";
		case undefined:
		case null:
			return "idle";
		default:
			return "offline";
	}
}

export function presenceShort(presence: Presence): string {
	switch (presence) {
		case "online":
			return "Online";
		case "idle":
			return "Starting";
		case "dnd":
			return "Do not disturb";
		case "offline":
			return "Offline";
	}
}

export function presenceLabel(presence: Presence): string {
	switch (presence) {
		case "online":
			return "Daemon online";
		case "idle":
			return "Daemon starting";
		case "dnd":
			return "Do not disturb";
		case "offline":
			return "Daemon offline";
	}
}

export function resolveShellTheme(
	rootAttr: string | null,
	prefersContrast = false,
): ThemeId {
	if (isThemeId(rootAttr)) return rootAttr;
	return prefersContrast ? "contrast" : "dark";
}

export const DRAWER_MEDIA_QUERY = "(max-width: 767px)";

export function drawerIsModal(terminal: boolean, narrow: boolean): boolean {
	return terminal || narrow;
}

export interface DrawerCloseTracker {
	markNavigation(drawerOpen: boolean): void;
	takeFocusReturn(): boolean;
}

export function createDrawerCloseTracker(): DrawerCloseTracker {
	let navigationClose = false;
	return {
		markNavigation(drawerOpen) {
			if (drawerOpen) navigationClose = true;
		},
		takeFocusReturn() {
			const explicit = !navigationClose;
			navigationClose = false;
			return explicit;
		},
	};
}
