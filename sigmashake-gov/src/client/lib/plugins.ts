import type {
	SsgPluginNavEntry,
	SsgPluginsManifestAction,
	SsgPluginsSnapshot,
} from "../types/ssg-plugins";
import { csrfHeaders } from "./csrf";
import { assertCallAllowed } from "./whoami";

export function pluginsFetchFailure(e: unknown): { message: string } {
	return { message: e instanceof Error ? e.message : String(e) };
}

async function throwIfNotOk(res: Pick<Response, "ok" | "status">): Promise<void> {
	if (!res.ok) throw new Error(`HTTP ${res.status}`);
}

export interface PluginCapabilitySet {
	api: string[];
	connect: string[];
}

export interface PluginCapabilityReport {
	requested: PluginCapabilitySet;
	granted: PluginCapabilitySet;
	scope: string;
	grantable: boolean;
	catalog: string[];
}

export interface InstalledPlugin {
	id: string;
	name: string;
	version: string;
	description: string;
	enabled: boolean;
	nav: Array<{ label: string; path: string; section?: string; order?: number }>;
	icon: string | null;
	installed_at: string;
	source_pack_id: string | null;
	source_repo: string | null;
	signing_fingerprint: string;
	category: string | null;
	author_github: string | null;
	homepage_url: string | null;
	repo_url: string | null;
	capabilities: PluginCapabilityReport;
}

export interface InstalledPluginsResponse {
	plugins: InstalledPlugin[];
	errors: Array<{ id: string; error: string }>;
}

export type PluginCategory =
	| "tools"
	| "observability"
	| "productivity"
	| "integrations"
	| "developer";

export interface AvailablePlugin {
	id: string;
	name: string;
	description: string;
	version: string;
	author_github: string;
	category: PluginCategory;
	featured: boolean;
	verified: boolean;
	icon: string | null;
	preview: string | null;
	install_count: number;
	platforms: string[];
	min_ssg_version: string;
	manifest_url: string;
	artifact_url: string;
	artifact_sha256: string;
	signing_fingerprint: string;
}

export interface AvailablePluginListResponse {
	data: AvailablePlugin[];
	total: number;
	page: number;
	limit: number;
}

export interface CategoriesResponse {
	categories: Array<{ name: string; count: number }>;
}

export interface PluginUpdateInfo {
	id: string;
	name: string;
	installed: string;
	latest: string | null;
	hasUpdate: boolean;
}

export interface PluginUpdatesResponse {
	updates: PluginUpdateInfo[];
}

export type AvailableSortOrder = "popular" | "recent" | "name";

export interface FetchAvailableOpts {
	category?: string;
	featured?: boolean;
	sort?: AvailableSortOrder;
	page?: number;
}

const EMPTY_PLUGINS_SNAPSHOT: SsgPluginsSnapshot = { plugins: [], nav: [] };
const PLUGIN_ID_RE = /^[a-z0-9][a-z0-9-]{0,63}$/;

const QUERY_KEY_RE = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/u;
const QUERY_VALUE_RE = /^[A-Za-z0-9._~:+-]{1,255}$/u;

function isBadQueryPart(part: string): boolean {
	const equals = part.indexOf("=");
	if (equals < 1 || equals === part.length - 1) return true;
	const key = part.slice(0, equals);
	const valuePart = part.slice(equals + 1);
	return !QUERY_KEY_RE.test(key) || !QUERY_VALUE_RE.test(valuePart);
}

function isPlainQueryString(query: string): boolean {
	return query !== "" && !query.split("&").some(isBadQueryPart);
}

function hasForbiddenPathChars(value: string): boolean {
	return (
		value.length > 512 ||
		value.includes("%") ||
		value.includes("\\") ||
		value.includes("#") ||
		[...value].some((char) => char.charCodeAt(0) <= 0x20 || char === "\u007f")
	);
}

function hasDotSegment(pathname: string): boolean {
	return pathname.split("/").some((segment) => segment === "." || segment === "..");
}

function hasEmptySegment(suffix: string): boolean {
	return suffix !== "" && suffix.split("/").some((segment) => segment === "");
}

function readsBackSame(
	value: string,
	pathname: string,
	query: string | null,
): boolean {
	try {
		const parsed = new URL(value, "http://ssg.invalid");
		return (
			parsed.pathname === pathname &&
			parsed.search === (query === null ? "" : `?${query}`)
		);
	} catch {
		return false;
	}
}

export function isCanonicalPluginNavPath(
	pluginId: string,
	value: string,
): boolean {
	const prefix = `/plugins/${pluginId}/`;
	const queryAt = value.indexOf("?");
	const pathname = queryAt === -1 ? value : value.slice(0, queryAt);
	const query = queryAt === -1 ? null : value.slice(queryAt + 1);
	if (
		!pathname.startsWith(prefix) ||
		hasForbiddenPathChars(value) ||
		hasDotSegment(pathname)
	) {
		return false;
	}
	if (hasEmptySegment(pathname.slice(prefix.length))) return false;
	if (query !== null && !isPlainQueryString(query)) return false;
	return readsBackSame(value, pathname, query);
}

type PluginItem = SsgPluginsSnapshot["plugins"][number];

function isBoundedText(value: unknown, max: number): boolean {
	return typeof value === "string" && value.length > 0 && value.length <= max;
}

function isValidPlugin(plugin: PluginItem, pluginIds: Set<string>): boolean {
	return (
		Boolean(plugin) &&
		typeof plugin.id === "string" &&
		PLUGIN_ID_RE.test(plugin.id) &&
		isBoundedText(plugin.name, 128) &&
		isBoundedText(plugin.version, 64) &&
		!pluginIds.has(plugin.id)
	);
}

function hasValidNavText(entry: SsgPluginNavEntry): boolean {
	return isBoundedText(entry.label, 128) && isBoundedText(entry.section, 64);
}

function hasValidNavOrder(order: number): boolean {
	return Number.isInteger(order) && order >= -10_000 && order <= 10_000;
}

function hasValidNavPath(entry: SsgPluginNavEntry, routes: Set<string>): boolean {
	return (
		typeof entry.path === "string" &&
		entry.path.length <= 512 &&
		isCanonicalPluginNavPath(entry.pluginId, entry.path) &&
		!routes.has(entry.path)
	);
}

function isValidNavEntry(
	entry: SsgPluginNavEntry,
	pluginIds: Set<string>,
	routes: Set<string>,
): boolean {
	return (
		Boolean(entry) &&
		typeof entry.pluginId === "string" &&
		pluginIds.has(entry.pluginId) &&
		hasValidNavText(entry) &&
		hasValidNavPath(entry, routes) &&
		hasValidNavOrder(entry.order)
	);
}

export function validatePluginsSnapshot(raw: unknown): SsgPluginsSnapshot {
	if (!raw || typeof raw !== "object")
		throw new Error("invalid plugin manifest");
	const candidate = raw as Partial<SsgPluginsSnapshot>;
	if (!Array.isArray(candidate.plugins) || !Array.isArray(candidate.nav)) {
		throw new Error("invalid plugin manifest");
	}
	const pluginIds = new Set<string>();
	const plugins: SsgPluginsSnapshot["plugins"] = [];
	for (const plugin of candidate.plugins.slice(0, 256)) {
		if (!isValidPlugin(plugin, pluginIds)) continue;
		pluginIds.add(plugin.id);
		plugins.push({ id: plugin.id, name: plugin.name, version: plugin.version });
	}
	const routes = new Set<string>();
	const nav: SsgPluginNavEntry[] = [];
	for (const entry of candidate.nav.slice(0, 1024)) {
		if (!isValidNavEntry(entry, pluginIds, routes)) continue;
		routes.add(entry.path);
		nav.push({
			pluginId: entry.pluginId,
			label: entry.label,
			path: entry.path,
			section: entry.section,
			order: entry.order,
		});
	}
	return { plugins, nav };
}

export function getInitialPluginsSnapshot(): SsgPluginsSnapshot {
	try {
		return validatePluginsSnapshot(
			window.__SSG_PLUGINS__ ?? EMPTY_PLUGINS_SNAPSHOT,
		);
	} catch {
		return EMPTY_PLUGINS_SNAPSHOT;
	}
}

export async function fetchInstalledPlugins(): Promise<InstalledPluginsResponse> {
	const res = await fetch("/api/json/plugins", {
		headers: { ...csrfHeaders(), Accept: "application/json" },
	});
	if (!res.ok) throw new Error(`HTTP ${res.status}`);
	return res.json();
}

export async function fetchPluginsManifest(
	signal?: AbortSignal,
): Promise<SsgPluginsSnapshot> {
	const init: RequestInit = {
		headers: { ...csrfHeaders(), Accept: "application/json" },
		...(signal ? { signal } : {}),
	};
	const res = await fetch("/api/json/plugins/manifest", init);
	if (!res.ok) throw new Error(`HTTP ${res.status}`);
	return validatePluginsSnapshot(await res.json());
}

export function dispatchPluginsManifestChanged(
	action: SsgPluginsManifestAction,
	pluginId?: string,
): void {
	window.dispatchEvent(
		new CustomEvent("ssg:plugins-manifest-changed", {
			detail: { action, ...(pluginId ? { pluginId } : {}) },
		}),
	);
}

export async function fetchAvailablePlugins(
	query = "",
	opts: FetchAvailableOpts = {},
): Promise<AvailablePluginListResponse> {
	const params = new URLSearchParams();
	if (query) params.set("q", query);
	if (opts.category) params.set("category", opts.category);
	if (opts.featured) params.set("featured", "1");
	if (opts.sort) params.set("sort", opts.sort);
	if (opts.page && opts.page > 1) params.set("page", String(opts.page));
	const res = await fetch(`/api/json/plugins/available?${params.toString()}`, {
		headers: { ...csrfHeaders(), Accept: "application/json" },
	});
	await throwIfNotOk(res);
	return res.json();
}

export async function fetchPluginCategories(): Promise<CategoriesResponse> {
	const res = await fetch("/api/json/plugins/categories", {
		headers: { ...csrfHeaders(), Accept: "application/json" },
	});
	await throwIfNotOk(res);
	return res.json();
}

async function postJson(
	path: string,
	body: Record<string, unknown>,
): Promise<unknown> {
	assertCallAllowed("POST", path);
	const res = await fetch(path, {
		method: "POST",
		headers: { ...csrfHeaders(), "Content-Type": "application/json" },
		body: JSON.stringify(body),
	});
	const text = await res.text();
	let parsed: unknown = null;
	if (text) {
		try {
			parsed = JSON.parse(text);
		} catch {
			parsed = { error: text };
		}
	}
	if (!res.ok) {
		const msg =
			parsed &&
			typeof parsed === "object" &&
			parsed !== null &&
			"error" in parsed &&
			typeof (parsed as { error: unknown }).error === "string"
				? (parsed as { error: string }).error
				: `HTTP ${res.status}`;
		throw new Error(msg);
	}
	return parsed;
}

async function mutatePlugin(
	action: Exclude<SsgPluginsManifestAction, "voice">,
	path: string,
	body: Record<string, unknown>,
	pluginId?: string,
) {
	const result = await postJson(path, body);
	dispatchPluginsManifestChanged(action, pluginId);
	return result;
}

export function installPlugin(packId: string) {
	return mutatePlugin(
		"install",
		"/api/json/plugins/install",
		{ packId },
		packId,
	);
}
export function uninstallPlugin(id: string) {
	return mutatePlugin("uninstall", "/api/json/plugins/uninstall", { id }, id);
}
export function enablePlugin(id: string) {
	return mutatePlugin("enable", "/api/json/plugins/enable", { id }, id);
}
export function disablePlugin(id: string) {
	return mutatePlugin("disable", "/api/json/plugins/disable", { id }, id);
}
export function updatePlugin(packId: string) {
	return mutatePlugin("update", "/api/json/plugins/update", { packId }, packId);
}
export function reloadPlugins() {
	return mutatePlugin("reload", "/api/json/plugins/reload", {});
}

export function grantPluginCapabilities(
	id: string,
	api: string[],
	connect: string[],
) {
	return mutatePlugin("grant", "/api/json/plugins/grant", { id, api, connect }, id);
}

export function revokePluginCapabilities(id: string) {
	return mutatePlugin("revoke", "/api/json/plugins/revoke", { id }, id);
}

export async function fetchPluginUpdates(): Promise<PluginUpdatesResponse> {
	const res = await fetch("/api/json/plugins/updates", {
		headers: { ...csrfHeaders(), Accept: "application/json" },
	});
	await throwIfNotOk(res);
	return res.json();
}

export type { SsgPluginNavEntry, SsgPluginsSnapshot };
