import { isUgcGatedWebview } from "./mas";
import type { SsgPluginsSnapshot } from "../types/ssg-plugins";

export interface NavItem {
	path: string;
	label: string;
}

export interface NavSection {
	title: string;
	items: NavItem[];
}

export const PRO_NAV_SECTIONS: NavSection[] = [
	{
		title: "Overview",
		items: [
			{ path: "/", label: "Insights" },
			{ path: "/terminal", label: "Terminal" },
			{ path: "/mono", label: "Mono (concept)" },
			{ path: "/notifications", label: "Notifications" },
			{ path: "/agents", label: "Agents" },
			{ path: "/graph", label: "Graph" },
			{ path: "/sessions", label: "Sessions" },
		],
	},
	{
		title: "Rules",
		items: [
			{ path: "/rules", label: "Rules" },
			{ path: "/checklist", label: "Agent Checklist" },
			{ path: "/config-guard", label: "Config Guard" },
			{ path: "/memory-guard", label: "Memory Guard" },
			{ path: "/hub", label: "Hub" },
			{ path: "/approvals", label: "Approvals" },
			{ path: "/network", label: "Network" },
			{ path: "/firewall", label: "Firewall" },
			{ path: "/sandbox", label: "Sandbox" },
			{ path: "/spending-limits", label: "Spending & Usage" },
			{ path: "/tokenomics", label: "Tokenomics" },
			{ path: "/resource-limits", label: "Resource Limits" },
		],
	},
	{
		title: "Activity",
		items: [
			{ path: "/audit", label: "Audit" },
			{ path: "/changelog", label: "Changelog" },
			{ path: "/monitor", label: "Monitor" },
			{ path: "/observability", label: "Observability" },
			{ path: "/strike", label: "STRIKE" },
			{ path: "/anomalies", label: "Anomalies" },
			{ path: "/secrets", label: "Secrets" },
		],
	},
	{
		title: "Tools",
		items: [
			{ path: "/plugins", label: "Plugins" },
			{ path: "/debug", label: "Debug" },
			{ path: "/support", label: "Support" },
		],
	},
	{
		title: "Settings",
		items: [
			{ path: "/setup", label: "Setup" },
			{ path: "/backup", label: "Export & Import" },
			{ path: "/persistence", label: "Persistence" },
			{ path: "/profile", label: "Profile" },
		],
	},
];

export const MAS_HIDDEN_NAV_PATHS = new Set(["/hub", "/publish-plugin"]);

const DEMO_HIDDEN_NAV_PATHS = new Set<string>([]);

interface DemoWindow {
	__SSG_TERMINAL_DEMO_MODE__?: boolean;
	__SSG_SHOWCASE_DEMO_MODE__?: boolean;
	__SSG_DASHBOARD_BASE_PATH__?: string;
}

function isShowcaseBasePath(base: string | undefined): boolean {
	return (
		typeof base === "string" &&
		(base.includes("showcase") || base.startsWith("/embed/showcase"))
	);
}

function isShowcaseLocation(): boolean {
	if (typeof window.location === "undefined") return false;
	const path = window.location.pathname || "";
	return path.startsWith("/embed/showcase");
}

function isDashboardDemoMode(): boolean {
	if (typeof window === "undefined") return false;
	const win = window as unknown as DemoWindow;
	if (win.__SSG_TERMINAL_DEMO_MODE__ === true) return true;
	if (win.__SSG_SHOWCASE_DEMO_MODE__ === true) return true;
	return isShowcaseBasePath(win.__SSG_DASHBOARD_BASE_PATH__) || isShowcaseLocation();
}

function filterDemoNavSections(sections: NavSection[]): NavSection[] {
	return sections
		.map((s) => ({
			...s,
			items: s.items.filter((it) => !DEMO_HIDDEN_NAV_PATHS.has(it.path)),
		}))
		.filter((s) => s.items.length > 0);
}

export function getNavSections(
	pluginsSnapshot: SsgPluginsSnapshot,
): NavSection[] {
	if (isDashboardDemoMode()) {
		return filterDemoNavSections(
			mergePluginNavSections(PRO_NAV_SECTIONS, pluginsSnapshot),
		);
	}
	const merged = mergePluginNavSections(PRO_NAV_SECTIONS, pluginsSnapshot);
	if (!isUgcGatedWebview()) return merged;
	return merged
		.map((s) => ({
			...s,
			items: s.items.filter((it) => !MAS_HIDDEN_NAV_PATHS.has(it.path)),
		}))
		.filter((s) => s.items.length > 0);
}

export const SUPPRESSED_PLUGIN_NAV_PATHS = new Set(["/plugins/terminal/"]);

const PLUGIN_HREF_RE = /^\/plugins\/([a-z0-9][a-z0-9-]{0,63})(\/[^?#]*)?([?#].*)?$/u;
const APPS_PATH_RE = /^\/apps\/([a-z0-9][a-z0-9-]{0,63})(\/.*)?$/u;

function isSuppressedPluginId(id: string): boolean {
	return SUPPRESSED_PLUGIN_NAV_PATHS.has(`/plugins/${id}/`);
}

export function pluginHrefToAppHref(href: string): string {
	const m = PLUGIN_HREF_RE.exec(href);
	if (m === null || isSuppressedPluginId(m[1] ?? "")) return href;
	const rest = m[2] === "/" ? "" : (m[2] ?? "");
	return `/apps/${m[1]}${rest}${m[3] ?? ""}`;
}

export function parseAppsPath(
	pathname: string,
): { id: string; rest: string } | null {
	const m = APPS_PATH_RE.exec(pathname);
	return m === null ? null : { id: m[1] ?? "", rest: m[2] ?? "" };
}

export function appFramePath(
	pathname: string,
	search: string,
	hash: string,
): string | null {
	const app = parseAppsPath(pathname);
	if (app === null) return null;
	return `/plugins/${app.id}${app.rest === "" ? "/" : app.rest}${search}${hash}`;
}

export function resolveAppRoute(
	pathname: string,
	snapshot: SsgPluginsSnapshot,
	search = "",
): { id: string; label: string } | null {
	const app = parseAppsPath(pathname);
	if (app === null || isSuppressedPluginId(app.id)) return null;
	const entries = snapshot.nav.filter((e) => e.pluginId === app.id);
	if (entries.length === 0 && !snapshot.plugins.some((p) => p.id === app.id)) {
		return null;
	}
	const here = `/apps/${app.id}${app.rest}`;
	const mapped = entries.map((e) => ({
		entry: e,
		url: pluginHrefToAppHref(e.path),
	}));
	const best =
		mapped.find((m) => m.url === `${here}${search}`) ??
		mapped.find((m) => m.url === here) ??
		mapped[0];
	return { id: app.id, label: best?.entry.label ?? app.id };
}

export type PluginManifestState = "loading" | "ready" | "error";

export type AppsView =
	| { kind: "app"; id: string; label: string }
	| { kind: "loading" }
	| { kind: "error" }
	| { kind: "not-found" }
	| null;

export function appsView(
	pathname: string,
	snapshot: SsgPluginsSnapshot,
	state: PluginManifestState,
	search = "",
): AppsView {
	if (parseAppsPath(pathname) === null) return null;
	const route = resolveAppRoute(pathname, snapshot, search);
	if (route !== null) return { kind: "app", ...route };
	if (state === "loading") return { kind: "loading" };
	if (state === "error") return { kind: "error" };
	return { kind: "not-found" };
}

const NAV_SECTION_TITLES: ReadonlyMap<string, string> = new Map([
	["tools", "Tools"],
	["activity", "Activity"],
	["overview", "Overview"],
	["rules", "Rules"],
	["settings", "Settings"],
]);

function sectionTitleOf(key: string): string {
	return (
		NAV_SECTION_TITLES.get(key.toLowerCase()) ??
		key.charAt(0).toUpperCase() + key.slice(1)
	);
}

export function mergePluginNavSections(
	base: NavSection[],
	snapshot: SsgPluginsSnapshot,
): NavSection[] {
	if (snapshot.nav.length === 0) return base;
	const next = base.map((s) => ({ ...s, items: [...s.items] }));
	const builtInPaths = new Set(
		base.flatMap((section) => section.items.map((item) => item.path)),
	);
	const extras = new Map<string, NavItem[]>();
	for (const entry of snapshot.nav) {
		if (builtInPaths.has(entry.path)) continue;
		if (SUPPRESSED_PLUGIN_NAV_PATHS.has(entry.path)) continue;
		const item: NavItem = {
			path: pluginHrefToAppHref(entry.path),
			label: entry.label,
		};
		const targetTitle = sectionTitleOf(entry.section);
		const existing = next.find((s) => s.title === targetTitle);
		if (existing) {
			existing.items.push(item);
		} else {
			const list = extras.get(targetTitle) ?? [];
			list.push(item);
			extras.set(targetTitle, list);
		}
	}
	for (const [title, items] of extras) {
		next.push({ title, items });
	}
	return next;
}
