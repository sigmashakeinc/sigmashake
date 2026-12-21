import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
	ClickSpark,
	CountUp,
	ElectricBorder,
	Noise,
	SpotlightCard,
} from "../components/bits";
import { Alert } from "../components/ui/alert";
import { Badge, type BadgeProps } from "../components/ui/badge";
import { Button, buttonClass, IconButton } from "../components/ui/button";
import { SegmentedControl } from "../components/ui/SegmentedControl";
import { Card, CardContent, CardHeader } from "../components/ui/card";
import { Checkbox } from "../components/ui/check";
import { FieldError, Input, Select } from "../components/ui/field";
import { Eyebrow } from "../components/ui/section-header";
import { Tabs } from "../components/ui/tabs";
import { DECISION_TEXT_CLASS } from "../components/ui/tone";
import { Sheet } from "../components/ui/sheet";
import {
	BUILTIN_FEATURES,
	type BuiltinFeatureId,
	type BuiltinFeatureMap,
	useBuiltinFeatures,
} from "../hooks/useBuiltinFeatures";
import { csrfToken } from "../lib/csrf";
import { isUgcGatedWebview } from "../lib/mas";
import { after } from "../lib/timers";
import { ReportListingButton } from "../components/ReportListingButton";
import { probeS2S, type S2sStatus } from "../lib/voice-s2s";
import { roleLimit, useCan } from "../lib/whoami";
import { VOICE_FEATURE_ID } from "../components/VoiceNavigator";
import {
	type AvailablePlugin,
	type AvailableSortOrder,
	type CategoriesResponse,
	disablePlugin,
	dispatchPluginsManifestChanged,
	enablePlugin,
	fetchAvailablePlugins,
	fetchInstalledPlugins,
	fetchPluginCategories,
	fetchPluginUpdates,
	grantPluginCapabilities,
	type InstalledPlugin,
	installPlugin,
	type PluginUpdateInfo,
	pluginsFetchFailure,
	revokePluginCapabilities,
	uninstallPlugin,
	updatePlugin,
} from "../lib/plugins";

interface BusyMap {
	[id: string]:
		| "install"
		| "uninstall"
		| "toggle"
		| "update"
		| "capabilities"
		| undefined;
}

type Tab = "browse" | "installed" | "builtin";

const STATUS_AUTOCLEAR_MS = 5_000;
const SEARCH_DEBOUNCE_MS = 200;
const SORT_THRESHOLD = 5;
const CONFIRM_WINDOW_MS = 12_000;
const TERMINAL_FEATURED_ROUTE = "/plugins/terminal/";

const INSTALL_DISCLOSURE =
		"Runs in an opaque-origin sandbox with read-only access to health, counters, rule statistics, and current mode. It cannot modify rules, read workspace files, or run processes. Reviewed first-party integrations may reach only an explicitly listed fixed plugin-specific local sidecar or model-service origin. Plugins never receive wildcard network access or ambient external network access.";

const CATEGORY_VARIANT: Record<string, BadgeProps["variant"]> = {
	tools: "info",
	observability: "purple",
	productivity: "success",
	integrations: "warning",
	developer: "error",
};

function categoryVariant(cat: string | null | undefined): BadgeProps["variant"] {
	if (!cat) return "gray";
	return CATEGORY_VARIANT[cat] ?? "gray";
}

const CATEGORY_BADGE_CLASS =
	"h-auto w-fit px-1.5 py-px text-[9px] font-mono font-medium uppercase tracking-wide";

function relativeTime(iso: string | null | undefined): string {
	if (!iso) return "";
	const t = Date.parse(iso);
	if (Number.isNaN(t)) return "";
	const delta = Date.now() - t;
	const min = Math.floor(delta / 60_000);
	if (min < 1) return "just now";
	if (min < 60) return `${min}m ago`;
	const hr = Math.floor(min / 60);
	if (hr < 24) return `${hr}h ago`;
	const day = Math.floor(hr / 24);
	if (day < 30) return `${day}d ago`;
	const mo = Math.floor(day / 30);
	if (mo < 12) return `${mo}mo ago`;
	return `${Math.floor(mo / 12)}y ago`;
}

function fmtInstalls(n: number): string {
	if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
	if (n >= 1_000) return `${(n / 1_000).toFixed(1)}k`;
	return String(n);
}

function initials(name: string): string {
	const parts = name.split(/[\s\-_]+/).filter(Boolean);
	if (parts.length === 0) return "?";
	if (parts.length === 1) return parts[0]!.slice(0, 2).toUpperCase();
	return (parts[0]![0]! + parts[1]![0]!).toUpperCase();
}

function PluginAvatar({
	icon,
	name,
	avatarUrl,
	large,
}: {
	icon?: string | null;
	name: string;
	avatarUrl?: string | null;
	large?: boolean;
}) {
	const sz = large ? "h-14 w-14 text-2xl" : "h-10 w-10 text-lg";
	const initSz = large ? "text-sm" : "text-[11px]";
	if (icon) {
		return (
			<div
				className={`flex ${sz} shrink-0 items-center justify-center rounded-md bg-[var(--color-surface-2)] leading-none`}
			>
				<span aria-hidden>{icon}</span>
			</div>
		);
	}
	if (avatarUrl) {
		return (
			<img
				src={avatarUrl}
				alt=""
				className={`${sz} shrink-0 rounded-md object-cover`}
				loading="lazy"
			/>
		);
	}
	return (
		<div
			className={`flex ${sz} shrink-0 items-center justify-center rounded-md bg-[var(--color-surface-2)] ${initSz} font-mono uppercase text-[var(--color-fg-3)]`}
		>
			{initials(name)}
		</div>
	);
}

function VerifiedMark() {
	return (
		<svg
			aria-label="Verified publisher"
			width="12"
			height="12"
			viewBox="0 0 12 12"
			fill="none"
			className={`inline-block shrink-0 ${DECISION_TEXT_CLASS.force}`}
		>
			<circle cx="6" cy="6" r="5.5" stroke="currentColor" strokeWidth="1" />
			<path
				d="M3.5 6l1.8 1.8 3.2-3.6"
				stroke="currentColor"
				strokeWidth="1.2"
				strokeLinecap="round"
				strokeLinejoin="round"
			/>
		</svg>
	);
}

function SkeletonCard() {
	return (
		<Card>
			<CardContent>
				<div className="flex animate-pulse items-start gap-3">
					<div className="h-10 w-10 shrink-0 rounded-md bg-[var(--color-surface-2)]" />
					<div className="flex-1 space-y-2">
						<div className="h-3 w-1/3 rounded bg-[var(--color-surface-2)]" />
						<div className="h-3 w-2/3 rounded bg-[var(--color-surface-2)]" />
						<div className="h-3 w-1/4 rounded bg-[var(--color-surface-2)]" />
					</div>
					<div className="h-7 w-20 shrink-0 rounded bg-[var(--color-surface-2)]" />
				</div>
			</CardContent>
		</Card>
	);
}

function VisibilityPanel() {
	return (
		<Card className="p-3 text-xs">
			<div className="flex flex-wrap items-center gap-2">
				<span className="font-medium text-[var(--color-fg-2)]">
					Publishing visibility
				</span>
				<Badge
					variant="success"
					className="font-mono text-[10px] uppercase tracking-wide"
				>
					🌐 public by default
				</Badge>
			</div>
			<p className="mt-1.5 leading-relaxed text-[var(--color-fg-3)]">
				Plugins and rulesets you publish go to the public marketplace so others can install and fork them. Keep one private with{" "}
				<code className="rounded bg-[var(--color-surface-2)] px-1 py-px font-mono text-[10px]">
					ssg plugins publish --private
				</code>
				.
			</p>
		</Card>
	);
}

type PluginStatus = { kind: "ok" | "err"; message: string } | null;
type ShowStatus = (kind: "ok" | "err", message: string) => void;

function errMessage(e: unknown): string {
	return e instanceof Error ? e.message : String(e);
}

function useStatusLine() {
	const [status, setStatus] = useState<PluginStatus>(null);
	const statusTimeoutRef = useRef<(() => void) | null>(null);

	const showStatus = useCallback((kind: "ok" | "err", message: string) => {
		setStatus({ kind, message });
		statusTimeoutRef.current?.();
		statusTimeoutRef.current = after(STATUS_AUTOCLEAR_MS, () => {
			setStatus(null);
			statusTimeoutRef.current = null;
		});
	}, []);

	useEffect(() => {
		return () => {
			statusTimeoutRef.current?.();
		};
	}, []);

	return { status, showStatus };
}

function useCopyForkCommand(showStatus: ShowStatus) {
	return useCallback(
		(id: string) => {
			const cmd = `ssg plugins fork ${id}`;
			const clip = (
				navigator as Navigator & {
					clipboard?: { writeText?: (t: string) => Promise<void> };
				}
			).clipboard;
			if (clip?.writeText) {
				void clip
					.writeText(cmd)
					.then(() => showStatus("ok", `Copied: ${cmd}`))
					.catch(() => showStatus("ok", cmd));
			} else {
				showStatus("ok", cmd);
			}
		},
		[showStatus],
	);
}

function useDebouncedQuery() {
	const [query, setQuery] = useState("");
	const [debouncedQuery, setDebouncedQuery] = useState("");

	useEffect(() => {
		return after(SEARCH_DEBOUNCE_MS, () => setDebouncedQuery(query));
	}, [query]);

	return { query, setQuery, debouncedQuery };
}

function indexUpdates(list: PluginUpdateInfo[]): Record<string, PluginUpdateInfo> {
	const map: Record<string, PluginUpdateInfo> = {};
	for (const it of list) map[it.id] = it;
	return map;
}

function usePluginCategories(): CategoriesResponse["categories"] {
	const [categories, setCategories] = useState<CategoriesResponse["categories"]>([]);
	useEffect(() => {
		fetchPluginCategories()
			.then((r) => setCategories(r.categories))
			.catch(() => {
				setCategories([]);
			});
	}, []);
	return categories;
}

function useInstalledData(showStatus: ShowStatus) {
	const [installed, setInstalled] = useState<InstalledPlugin[]>([]);
	const [loadErrors, setLoadErrors] = useState<
		Array<{ id: string; error: string }>
	>([]);
	const [loadingInstalled, setLoadingInstalled] = useState(true);
	const [updates, setUpdates] = useState<Record<string, PluginUpdateInfo>>({});

	const refreshInstalled = useCallback(async () => {
		setLoadingInstalled(true);
		try {
			const res = await fetchInstalledPlugins();
			setInstalled(res.plugins);
			setLoadErrors(res.errors);
			try {
				const u = await fetchPluginUpdates();
				setUpdates(indexUpdates(u.updates));
			} catch (e) {
				showStatus("err", `Update check failed: ${errMessage(e)}`);
			}
		} catch (e) {
			showStatus("err", errMessage(e));
		} finally {
			setLoadingInstalled(false);
		}
	}, [showStatus]);

	return {
		installed,
		loadErrors,
		loadingInstalled,
		updates,
		setUpdates,
		refreshInstalled,
	};
}

function useAvailableData() {
	const [available, setAvailable] = useState<AvailablePlugin[]>([]);
	const [hubError, setHubError] = useState<string | null>(null);
	const [loadingAvailable, setLoadingAvailable] = useState(true);

	const refreshAvailable = useCallback(
		async (q: string, cat: string, sort: AvailableSortOrder) => {
			setLoadingAvailable(true);
			setHubError(null);
			try {
				const res = await fetchAvailablePlugins(q, {
					category: cat !== "all" ? cat : undefined,
					sort,
				});
				setAvailable(res.data ?? []);
			} catch (e) {
				setHubError(pluginsFetchFailure(e).message);
				setAvailable([]);
			} finally {
				setLoadingAvailable(false);
			}
		},
		[],
	);

	return { available, hubError, loadingAvailable, refreshAvailable };
}

function usePluginsData() {
	const [tab, setTab] = useState<Tab>(isUgcGatedWebview() ? "installed" : "browse");
	const [selectedCategory, setSelectedCategory] = useState<string>("all");
	const [sortOrder, setSortOrder] = useState<AvailableSortOrder>("popular");
	const categories = usePluginCategories();
	const { features, setFeature } = useBuiltinFeatures();
	const builtinEnabledCount = useMemo(
		() => BUILTIN_FEATURES.filter((f) => features[f.id]).length,
		[features],
	);
	const { status, showStatus } = useStatusLine();
	const copyForkCommand = useCopyForkCommand(showStatus);
	const search = useDebouncedQuery();
	const inst = useInstalledData(showStatus);
	const avail = useAvailableData();
	const { refreshInstalled } = inst;
	const { refreshAvailable } = avail;
	const { debouncedQuery } = search;

	useEffect(() => {
		void refreshInstalled();
	}, [refreshInstalled]);

	useEffect(() => {
		void refreshAvailable(debouncedQuery, selectedCategory, sortOrder);
	}, [debouncedQuery, selectedCategory, sortOrder, refreshAvailable]);

	return {
		tab,
		setTab,
		selectedCategory,
		setSelectedCategory,
		sortOrder,
		setSortOrder,
		categories,
		features,
		setFeature,
		builtinEnabledCount,
		status,
		showStatus,
		copyForkCommand,
		search,
		inst,
		avail,
	};
}

type PluginsData = ReturnType<typeof usePluginsData>;

type BusyKind = NonNullable<BusyMap[string]>;

function usePluginActions(data: PluginsData) {
	const { showStatus, selectedCategory, sortOrder } = data;
	const { refreshInstalled } = data.inst;
	const { refreshAvailable } = data.avail;
	const { debouncedQuery } = data.search;
	const [busy, setBusy] = useState<BusyMap>({});

	const withBusy = async (
		id: string,
		kind: BusyKind,
		op: () => Promise<unknown>,
		successMessage: string,
	) => {
		setBusy((b) => ({ ...b, [id]: kind }));
		try {
			await op();
			showStatus("ok", successMessage);
			await Promise.all([
				refreshInstalled(),
				refreshAvailable(debouncedQuery, selectedCategory, sortOrder),
			]);
		} catch (e) {
			showStatus("err", errMessage(e));
		} finally {
			setBusy((b) => ({ ...b, [id]: undefined }));
		}
	};

	return { busy, withBusy };
}

type WithBusy = ReturnType<typeof usePluginActions>["withBusy"];

function usePluginUpdates(data: PluginsData) {
	const { showStatus } = data;
	const { installed, updates, setUpdates, refreshInstalled } = data.inst;

	const updateCount = useMemo(
		() => installed.filter((p) => updates[p.id]?.hasUpdate).length,
		[installed, updates],
	);

	const [checkingUpdates, setCheckingUpdates] = useState(false);
	const checkForUpdates = useCallback(async () => {
		setCheckingUpdates(true);
		try {
			const u = await fetchPluginUpdates();
			setUpdates(indexUpdates(u.updates));
			const n = u.updates.filter((it) => it.hasUpdate).length;
			showStatus("ok", updateCheckMessage(n));
		} catch (e) {
			showStatus("err", `Update check failed: ${pluginsFetchFailure(e).message}`);
		} finally {
			setCheckingUpdates(false);
		}
	}, [showStatus]);

	const [updatingAll, setUpdatingAll] = useState(false);
	const updateAll = useCallback(async () => {
		const outdated = installed.filter((p) => updates[p.id]?.hasUpdate);
		if (outdated.length === 0) return;
		setUpdatingAll(true);
		const { ok, failures } = await updateInSeries(outdated);
		await refreshInstalled();
		setUpdatingAll(false);
		showStatus(
			failures.length === 0 ? "ok" : "err",
			updateAllMessage(ok, failures),
		);
	}, [installed, updates, refreshInstalled, showStatus]);

	return { updateCount, checkingUpdates, checkForUpdates, updatingAll, updateAll };
}

function updateCheckMessage(n: number): string {
	if (n === 0) return "All plugins are up to date.";
	return `${n} plugin${n === 1 ? "" : "s"} ${n === 1 ? "has" : "have"} an update available.`;
}

async function updateInSeries(
	outdated: InstalledPlugin[],
): Promise<{ ok: number; failures: string[] }> {
	let ok = 0;
	const failures: string[] = [];
	for (const p of outdated) {
		try {
			await updatePlugin(p.source_pack_id ?? p.id);
			ok++;
		} catch (e) {
			failures.push(`${p.name}: ${errMessage(e)}`);
		}
	}
	return { ok, failures };
}

function updateAllMessage(ok: number, failures: string[]): string {
	return failures.length === 0
		? `Updated ${ok} plugin${ok === 1 ? "" : "s"}.`
		: `Updated ${ok}, failed ${failures.length}: ${failures.join("; ")}`;
}

function grantMessage(p: InstalledPlugin, api: string[], connect: string[]): string {
	return api.length === 0 && connect.length === 0
		? `Cleared all granted capabilities for ${p.name}`
		: `Updated granted capabilities for ${p.name}`;
}

function installedHandlers(withBusy: WithBusy) {
	return {
		onUpdate: (p: InstalledPlugin) =>
			withBusy(p.id, "update", () => updatePlugin(p.source_pack_id ?? p.id), `Updated ${p.name}`),
		onEnable: (p: InstalledPlugin) =>
			withBusy(p.id, "toggle", () => enablePlugin(p.id), `Enabled ${p.name}`),
		onDisable: (p: InstalledPlugin) =>
			withBusy(p.id, "toggle", () => disablePlugin(p.id), `Disabled ${p.name}`),
		onUninstall: (p: InstalledPlugin) =>
			withBusy(p.id, "uninstall", () => uninstallPlugin(p.id), `Uninstalled ${p.name}`),
		onGrant: (p: InstalledPlugin, api: string[], connect: string[]) =>
			withBusy(
				p.id,
				"capabilities",
				() => grantPluginCapabilities(p.id, api, connect),
				grantMessage(p, api, connect),
			),
		onRevoke: (p: InstalledPlugin) =>
			withBusy(
				p.id,
				"capabilities",
				() => revokePluginCapabilities(p.id),
				`Revoked all capabilities for ${p.name}`,
			),
	};
}

function PluginsTitle() {
	return (
		<div className="flex flex-wrap items-end justify-between gap-3">
			<div className="flex flex-col gap-1">
				<h1 className="text-xl font-semibold">
					{isUgcGatedWebview() ? "Installed Plugins" : "Plugin Marketplace"}
				</h1>
				{!isUgcGatedWebview() && (
					<p className="max-w-2xl text-sm text-[var(--color-fg-3)]">
						Extend the dashboard with Ed25519-signed plugins. Each plugin is hash-verified and signature-checked before
						extraction; disable to hide from the sidebar without
						uninstalling.
					</p>
				)}
			</div>
			{!isUgcGatedWebview() && (
				<a
					href="/publish-plugin"
					className="text-xs text-[var(--ds-link)] hover:underline"
				>
					Publish a plugin →
				</a>
			)}
		</div>
	);
}

interface TabItemsInput {
	availableCount: number;
	installedCount: number;
	enabledCount: number;
	updateCount: number;
	builtinEnabledCount: number;
}

function pluginTabItems(t: TabItemsInput) {
	return [
		...(isUgcGatedWebview()
			? []
			: [
					{
						value: "browse" as const,
						title: "Browse all available plugins on the hub",
						label: (
							<span>
								Browse
								{t.availableCount > 0 && (
									<>
										{" · "}
										<CountUp to={t.availableCount} duration={0.5} />
									</>
								)}
							</span>
						),
					},
				]),
		{
			value: "installed" as const,
			title: "View and manage your installed plugins",
			label: (
				<span>
					Installed ·{" "}
					<CountUp to={t.installedCount} duration={0.5} />
					{t.installedCount > 0 && t.enabledCount < t.installedCount && (
						<span className={`ml-1 ${DECISION_TEXT_CLASS.ask}`}>
							({t.installedCount - t.enabledCount} off)
						</span>
					)}
					{t.updateCount > 0 && (
						<Badge
							variant="info"
							className="ml-1 h-auto px-1.5 py-0"
							title={`${t.updateCount} update${
								t.updateCount === 1 ? "" : "s"
							} available`}
						>
							↑{t.updateCount}
						</Badge>
					)}
				</span>
			),
		},
		{
			value: "builtin" as const,
			title: "Bundled features that behave like plugins — opt-in",
			label: (
				<span>
					Built-in · {t.builtinEnabledCount}/{BUILTIN_FEATURES.length}
				</span>
			),
		},
	];
}

interface BrowseControlsProps {
	query: string;
	setQuery: (q: string) => void;
	showSort: boolean;
	sortOrder: AvailableSortOrder;
	setSortOrder: (s: AvailableSortOrder) => void;
}

function BrowseControls({ query, setQuery, showSort, sortOrder, setSortOrder }: BrowseControlsProps) {
	return (
		<>
			<div className="relative ml-auto">
				<Input
					data-tutorial="plugins-search"
					type="search"
					placeholder="Search plugins…"
					controlSize="sm"
					className="w-64 text-xs"
					value={query}
					onChange={(e) => setQuery(e.target.value)}
					aria-label="Search plugins"
				/>
				{query && (
					<IconButton
						size="sm"
						className="absolute right-0 top-1/2 -translate-y-1/2"
						onClick={() => setQuery("")}
						aria-label="Clear search"
						title="Clear search query"
					>
						×
					</IconButton>
				)}
			</div>
			{showSort && (
				<Select
					controlSize="sm"
					value={sortOrder}
					onChange={(e) =>
						setSortOrder(e.target.value as AvailableSortOrder)
					}
					aria-label="Sort plugins"
					className="text-xs"
				>
					<option value="popular">Popular</option>
					<option value="recent">Recent</option>
					<option value="name">Name</option>
				</Select>
			)}
		</>
	);
}

interface InstalledControlsProps {
	checkingUpdates: boolean;
	onCheck: () => void;
	onRefresh: () => void;
}

function InstalledControls({ checkingUpdates, onCheck, onRefresh }: InstalledControlsProps) {
	return (
		<div className="ml-auto flex items-center gap-1.5">
			<Button
				variant="ghost"
				size="sm"
				disabled={checkingUpdates}
				onClick={onCheck}
				title="Re-check the hub for newer plugin versions"
			>
				{checkingUpdates ? "Checking…" : "Check for updates"}
			</Button>
			<Button variant="ghost" size="sm" onClick={onRefresh}>
				Refresh
			</Button>
		</div>
	);
}

function CategoryChips({
	categories,
	selected,
	onSelect,
}: {
	categories: ReturnType<typeof usePluginCategories>;
	selected: string;
	onSelect: (name: string) => void;
}) {
	return (
		<div data-tutorial="plugins-categories" className="flex flex-wrap">
			<SegmentedControl
				aria-label="Filter by category"
				className="max-w-full !overflow-x-auto"
				value={selected}
				onChange={(name) => onSelect(name !== "all" && name === selected ? "all" : name)}
				items={[
					{ value: "all", label: "All", title: "Show plugins from all categories" },
					...categories.map((cat) => ({
						value: cat.name,
						label: (
							<span className="inline-flex items-center gap-1 whitespace-nowrap">
								<span className="capitalize">{cat.name}</span>
								<span className="text-[10px]">{cat.count}</span>
							</span>
						),
						title:
							selected === cat.name
								? `Showing ${cat.name} plugins — click to clear filter`
								: `Filter by ${cat.name} plugins`,
					})),
				]}
			/>
		</div>
	);
}

function LoadErrorsCard({ loadErrors }: { loadErrors: Array<{ id: string; error: string }> }) {
	if (loadErrors.length === 0) return null;
	return (
		<ElectricBorder color="var(--color-warning)" borderRadius={12}>
			<Card>
				<CardHeader>
					<Eyebrow className={DECISION_TEXT_CLASS.ask}>
						Load errors ({loadErrors.length})
					</Eyebrow>
				</CardHeader>
				<CardContent>
					<ul className="space-y-1 text-xs text-[var(--ds-text-secondary)]">
						{loadErrors.map((e) => (
							<li key={e.id}>
								<span className={`font-mono ${DECISION_TEXT_CLASS.ask}`}>{e.id}</span> ·{" "}
								{e.error}
							</li>
						))}
					</ul>
				</CardContent>
			</Card>
		</ElectricBorder>
	);
}

interface PluginsHeaderProps {
	data: PluginsData;
	updates: ReturnType<typeof usePluginUpdates>;
	enabledCount: number;
}

function PluginsHeader({ data, updates, enabledCount }: PluginsHeaderProps) {
	const { tab, setTab, categories, selectedCategory, setSelectedCategory } = data;
	const { installed } = data.inst;
	const { available } = data.avail;
	return (
		<header className="flex flex-col gap-3">
			<PluginsTitle />

			<div className="flex flex-wrap items-center gap-2">
				<div data-tutorial="plugins-tabs">
					<Tabs<Tab>
						aria-label="Plugin views"
						value={tab}
						onChange={setTab}
						items={pluginTabItems({
							availableCount: available.length,
							installedCount: installed.length,
							enabledCount,
							updateCount: updates.updateCount,
							builtinEnabledCount: data.builtinEnabledCount,
						})}
					/>
				</div>

				{tab === "browse" && (
					<BrowseControls
						query={data.search.query}
						setQuery={data.search.setQuery}
						showSort={available.length > SORT_THRESHOLD}
						sortOrder={data.sortOrder}
						setSortOrder={data.setSortOrder}
					/>
				)}
				{tab === "installed" && (
					<InstalledControls
						checkingUpdates={updates.checkingUpdates}
						onCheck={() => void updates.checkForUpdates()}
						onRefresh={() => void data.inst.refreshInstalled()}
					/>
				)}
			</div>

			{tab === "browse" && categories.length > 0 && (
				<CategoryChips
					categories={categories}
					selected={selectedCategory}
					onSelect={setSelectedCategory}
				/>
			)}
		</header>
	);
}

function BrowseTab({ data, busy, withBusy }: { data: PluginsData; busy: BusyMap; withBusy: WithBusy }) {
	const { available } = data.avail;
	const featuredPlugins = useMemo(
		() => available.filter((p) => p.featured),
		[available],
	);
	const { debouncedQuery } = data.search;
	const { selectedCategory, sortOrder } = data;
	const installedIds = useMemo(
		() => new Set(data.inst.installed.map((p) => p.id)),
		[data.inst.installed],
	);
	return (
		<BrowseSection
			loading={data.avail.loadingAvailable}
			error={data.avail.hubError}
			available={available}
			featuredPlugins={featuredPlugins}
			showFeatured={selectedCategory === "all"}
			installedIds={installedIds}
			busy={busy}
			query={debouncedQuery}
			selectedCategory={selectedCategory}
			onInstall={(p) =>
				withBusy(
					p.id,
					"install",
					() => installPlugin(p.id),
					`Installed ${p.name}`,
				)
			}
			onRetry={() =>
				void data.avail.refreshAvailable(debouncedQuery, selectedCategory, sortOrder)
			}
			onFork={(p) => data.copyForkCommand(p.id)}
		/>
	);
}

export function PluginsPage() {
	const data = usePluginsData();
	const { installed } = data.inst;
	const { available } = data.avail;
	const enabledCount = useMemo(
		() => installed.filter((p) => p.enabled).length,
		[installed],
	);
	const { busy, withBusy } = usePluginActions(data);
	const updates = usePluginUpdates(data);
	const handlers = installedHandlers(withBusy);

	const installedIconById = useMemo(() => {
		const m = new Map<string, string | null>();
		for (const a of available) m.set(a.id, a.icon);
		return m;
	}, [available]);

	return (
		<div className="flex flex-col gap-5 p-6">
			<PluginsHeader data={data} updates={updates} enabledCount={enabledCount} />

			{data.status && (
				<Alert
					role="status"
					tone={data.status.kind === "ok" ? "success" : "critical"}
					className="px-3 py-2 text-xs"
				>
					{data.status.message}
				</Alert>
			)}

			<VisibilityPanel />

			<LoadErrorsCard loadErrors={data.inst.loadErrors} />

			{data.tab === "browse" && (
				<BrowseTab data={data} busy={busy} withBusy={withBusy} />
			)}
			{data.tab === "installed" && (
				<InstalledSection
					loading={data.inst.loadingInstalled}
					installed={installed}
					iconById={installedIconById}
					busy={busy}
					updates={data.inst.updates}
					updateCount={updates.updateCount}
					updatingAll={updates.updatingAll}
					onUpdateAll={() => void updates.updateAll()}
					{...handlers}
				/>
			)}
			{data.tab === "builtin" && (
				<BuiltinSection
					features={data.features}
					onToggle={(id, enabled) => {
						data.setFeature(id, enabled);
						const meta = BUILTIN_FEATURES.find((f) => f.id === id);
						const name = meta ? meta.name : id;
						data.showStatus("ok", enabled ? `Enabled ${name}` : `Disabled ${name}`);
					}}
				/>
			)}
		</div>
	);
}

function TerminalFeaturedCard() {
	return (
		<div className="flex w-56 shrink-0 flex-col gap-2 rounded-lg border border-[var(--color-line-1)] bg-[var(--color-surface-1)] p-3">
			<div className="flex items-start justify-between gap-2">
				<PluginAvatar name="Terminal" icon=">_" large />
				<Badge variant="gray">Built-in</Badge>
			</div>
			<div className="flex flex-col gap-0.5">
				<span className="truncate text-sm font-semibold leading-tight">
					Terminal
				</span>
				<Badge variant={categoryVariant("tools")} className={CATEGORY_BADGE_CLASS}>
					tools
				</Badge>
			</div>
			<p className="line-clamp-2 text-[11px] leading-relaxed text-[var(--color-fg-3)]">
				GHOSTMUX terminal multiplexer built into the SigmaShake dashboard.
			</p>
			<div className="mt-auto flex items-center justify-between gap-2">
				<div className="text-[10px] text-[var(--color-fg-4)]">No install</div>
				<a
					href={TERMINAL_FEATURED_ROUTE}
					className={buttonClass({ variant: "primary", size: "sm" })}
					aria-label="Open Terminal, built-in GHOSTMUX terminal"
				>
					Open
				</a>
			</div>
		</div>
	);
}

export function FeaturedInstallConfirm({ onCancel, onInstall }: { onCancel: () => void; onInstall: () => void }) {
	const canAdmin = useCan("config_admin");
	return (
		<div className="mt-auto flex flex-col gap-1.5">
			<p className={`text-[10px] leading-snug ${DECISION_TEXT_CLASS.ask}`}>
				{INSTALL_DISCLOSURE}
			</p>
			<div className="flex items-center justify-end gap-1.5">
				<Button variant="ghost" size="sm" onClick={onCancel}>
					Cancel
				</Button>
				<Button variant="primary" size="sm" disabled={!canAdmin} title={roleLimit("config_admin")} onClick={onInstall}>
					Confirm install
				</Button>
			</div>
		</div>
	);
}

function installButtonText(installed: boolean, busy: boolean): string {
	if (installed) return "Installed";
	return busy ? "Installing…" : "Install";
}

interface FeaturedFooterProps {
	plugin: AvailablePlugin;
	installed: boolean;
	busy: boolean;
	onArm: () => void;
	onFork: () => void;
}

function FeaturedFooter({ plugin, installed, busy, onArm, onFork }: FeaturedFooterProps) {
	const canAdmin = useCan("config_admin");
	return (
		<div className="mt-auto flex items-center justify-between gap-2">
			<div className="flex items-center gap-2 text-[10px] text-[var(--color-fg-4)]">
				<span>{fmtInstalls(plugin.install_count)} installs</span>
				<Button
					type="button"
					variant="ghost"
					size="sm"
					onClick={onFork}
					className="min-h-0 px-1 py-0 text-[10px] font-normal hover:underline"
					title={`Copy: ssg plugins fork ${plugin.id}`}
				>
					Fork
				</Button>
			</div>
			<Button
				variant={installed ? "ghost" : "primary"}
				size="sm"
				disabled={installed || busy || !canAdmin}
				title={installed ? undefined : roleLimit("config_admin", INSTALL_DISCLOSURE)}
				onClick={onArm}
			>
				{installButtonText(installed, busy)}
			</Button>
		</div>
	);
}

function FeaturedCard({
	plugin,
	installed,
	busy,
	confirming,
	onArm,
	onCancel,
	onInstall,
	onFork,
}: {
	plugin: AvailablePlugin;
	installed: boolean;
	busy: boolean;
	confirming: boolean;
	onArm: () => void;
	onCancel: () => void;
	onInstall: () => void;
	onFork: () => void;
}) {
	return (
		<div className="flex w-56 shrink-0 flex-col gap-2 rounded-lg border border-[var(--color-line-1)] bg-[var(--color-surface-1)] p-3">
			<div className="flex items-start justify-between gap-2">
				<PluginAvatar name={plugin.name} icon={plugin.icon} large />
				{plugin.verified && (
					<span className="mt-0.5">
						<VerifiedMark />
					</span>
				)}
			</div>
			<div className="flex flex-col gap-0.5">
				<span className="truncate text-sm font-semibold leading-tight">
					{plugin.name}
				</span>
				{plugin.category && (
					<Badge
						variant={categoryVariant(plugin.category)}
						className={CATEGORY_BADGE_CLASS}
					>
						{plugin.category}
					</Badge>
				)}
			</div>
			{plugin.description && (
				<p className="line-clamp-2 text-[11px] leading-relaxed text-[var(--color-fg-3)]">
					{plugin.description}
				</p>
			)}
			{confirming && !installed ? (
				<FeaturedInstallConfirm onCancel={onCancel} onInstall={onInstall} />
			) : (
				<FeaturedFooter
					plugin={plugin}
					installed={installed}
					busy={busy}
					onArm={onArm}
					onFork={onFork}
				/>
			)}
			<ReportListingButton
				kind="plugin"
				id={plugin.id}
				name={plugin.name}
				version={plugin.version}
				author={plugin.author_github ?? undefined}
			/>
		</div>
	);
}

function TerminalOnlyFeatured({ show }: { show: boolean }) {
	if (!show) return null;
	return (
		<section data-tutorial="plugins-featured">
			<div className="mb-2 text-xs font-medium uppercase tracking-wider text-[var(--color-fg-4)]">
				Featured
			</div>
			<div className="flex gap-3 overflow-x-auto pb-2">
				<TerminalFeaturedCard />
			</div>
		</section>
	);
}

function useArmedId() {
	const [confirmId, setConfirmId] = useState<string | null>(null);
	const confirmTimer = useRef<(() => void) | null>(null);
	const armConfirm = useCallback((id: string) => {
		setConfirmId(id);
		confirmTimer.current?.();
		confirmTimer.current = after(CONFIRM_WINDOW_MS, () => setConfirmId(null));
	}, []);
	const cancelConfirm = useCallback(() => {
		confirmTimer.current?.();
		confirmTimer.current = null;
		setConfirmId(null);
	}, []);
	useEffect(
		() => () => {
			confirmTimer.current?.();
		},
		[],
	);
	return { confirmId, armConfirm, cancelConfirm };
}

function FeaturedCaption() {
	return (
		<div className="mb-2 text-xs font-medium uppercase tracking-wider text-[var(--color-fg-4)]">
			Featured
		</div>
	);
}

function BrowseLoading({ showFeatured }: { showFeatured: boolean }) {
	return (
		<div
			role="status"
			aria-busy="true"
			aria-label="Loading plugins"
			className="flex flex-col gap-5"
		>
			{showFeatured && (
				<section data-tutorial="plugins-featured">
					<FeaturedCaption />
					<div className="flex gap-3 overflow-x-auto pb-2">
						<TerminalFeaturedCard />
						{Array.from({ length: 2 }).map((_, i) => (
							<div
								key={i}
								className="h-40 w-56 shrink-0 animate-pulse rounded-lg bg-[var(--color-surface-2)]"
							/>
						))}
					</div>
				</section>
			)}
			<div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
				{Array.from({ length: 4 }).map((_, i) => (
					<SkeletonCard key={i} />
				))}
			</div>
		</div>
	);
}

function BrowseError({ showFeatured, error, onRetry }: { showFeatured: boolean; error: string; onRetry: () => void }) {
	return (
		<div className="flex flex-col gap-5">
			<TerminalOnlyFeatured show={showFeatured} />
			<Card>
				<CardContent>
					<div className="flex flex-col items-start gap-2">
						<div className="text-sm font-medium text-[var(--color-fg-1)]">
							Hub unreachable
						</div>
						<FieldError className="mt-0 text-xs">{error}</FieldError>
						<Button variant="secondary" size="sm" onClick={onRetry}>
							Retry
						</Button>
					</div>
				</CardContent>
			</Card>
		</div>
	);
}

function EmptyBrowseText({ query, selectedCategory }: { query: string; selectedCategory: string }) {
	if (query) {
		return (
			<>
				<div className="font-medium text-[var(--color-fg-1)]">
					No plugins match "{query}".
				</div>
				<div>
					Try a different search term, or browse the full catalog by
					clearing the search box.
				</div>
			</>
		);
	}
	if (selectedCategory !== "all") {
		return (
			<>
				<div className="font-medium text-[var(--color-fg-1)]">
					No plugins in this category yet.
				</div>
				<div>Try another category or view all plugins.</div>
			</>
		);
	}
	return (
		<>
			<div className="font-medium text-[var(--color-fg-1)]">
				No plugins on the hub yet.
			</div>
			<div>
				The marketplace is brand new.{" "}
				<a
					href="/publish-plugin"
					className="text-[var(--ds-link)] hover:underline"
				>
					Publish the first plugin →
				</a>
			</div>
		</>
	);
}

function BrowseEmpty({ showFeatured, query, selectedCategory }: { showFeatured: boolean; query: string; selectedCategory: string }) {
	return (
		<div className="flex flex-col gap-5">
			<TerminalOnlyFeatured show={showFeatured} />
			<Card>
				<CardContent>
					<div className="bits-empty-state-surface flex flex-col gap-2 rounded-md border-0 py-4 text-sm text-[var(--color-fg-3)]">
						<div className="absolute inset-0 opacity-15 pointer-events-none">
							<Noise patternAlpha={6} />
						</div>
						<div className="relative flex flex-col gap-2">
							<EmptyBrowseText query={query} selectedCategory={selectedCategory} />
						</div>
					</div>
				</CardContent>
			</Card>
		</div>
	);
}

function AvailableMeta({ p }: { p: AvailablePlugin }) {
	return (
		<div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-[var(--color-fg-4)]">
			{p.author_github && (
				<>
					<span>
						by{" "}
						<a
							href={`https://github.com/${p.author_github}`}
							target="_blank"
							rel="noreferrer"
							className="hover:text-[var(--color-fg-2)] hover:underline"
						>
							@{p.author_github}
						</a>
					</span>
					<span>·</span>
				</>
			)}
			<span>{fmtInstalls(p.install_count)} installs</span>
			{p.platforms.length > 0 && (
				<>
					<span>·</span>
					<span title={`Supports ${p.platforms.join(", ")}`}>
						{p.platforms.length === 1
							? p.platforms[0]
							: `${p.platforms.length} platforms`}
					</span>
				</>
			)}
		</div>
	);
}

interface AvailableActionsProps {
	p: AvailablePlugin;
	already: boolean;
	isBusy: boolean;
	armed: boolean;
	onArm: () => void;
	onCancel: () => void;
	onConfirm: () => void;
	onFork: () => void;
}

function AvailableActions({ p, already, isBusy, armed, onArm, onCancel, onConfirm, onFork }: AvailableActionsProps) {
	const canAdmin = useCan("config_admin");
	return (
		<div className="flex shrink-0 flex-col items-end gap-1">
			{!already && !isBusy && armed ? (
				<div className="flex w-40 flex-col items-end gap-1">
					<p className={`text-right text-[10px] leading-snug ${DECISION_TEXT_CLASS.ask}`}>
						{INSTALL_DISCLOSURE}
					</p>
					<Button variant="primary" size="sm" disabled={!canAdmin} title={roleLimit("config_admin")} onClick={onConfirm}>
						Confirm install
					</Button>
					<Button variant="ghost" size="sm" onClick={onCancel}>
						Cancel
					</Button>
				</div>
			) : (
				<span className="inline-block">
					<ClickSpark sparkColor="var(--color-brand)">
						<Button
							variant={already ? "ghost" : "primary"}
							size="sm"
							disabled={already || isBusy || !canAdmin}
							title={already ? undefined : roleLimit("config_admin", INSTALL_DISCLOSURE)}
							onClick={onArm}
						>
							{installButtonText(already, isBusy)}
						</Button>
					</ClickSpark>
				</span>
			)}
			<div className="flex items-center gap-2 text-[10px] text-[var(--color-fg-4)]">
				<Button
					type="button"
					variant="ghost"
					size="sm"
					onClick={onFork}
					className="min-h-0 px-1 py-0 text-[10px] font-normal hover:underline"
					title={`Copy: ssg plugins fork ${p.id}`}
				>
					Fork
				</Button>
			</div>
		</div>
	);
}

interface AvailableCardProps {
	p: AvailablePlugin;
	already: boolean;
	isBusy: boolean;
	armed: boolean;
	onArm: () => void;
	onCancel: () => void;
	onConfirm: () => void;
	onFork: () => void;
}

function AvailableCard(props: AvailableCardProps) {
	const { p, already } = props;
	return (
		<SpotlightCard
			className="!p-0 !rounded-md !border-0 !bg-transparent !overflow-visible flex h-full"
			spotlightColor="var(--color-accent-tint)"
		>
		<Card
			variant={already ? "default" : "interactive"}
			className="h-full w-full flex-1"
		>
			<CardContent>
				<div className="flex items-start gap-3">
					<PluginAvatar name={p.name} icon={p.icon} />
					<div className="min-w-0 flex-1">
						<div className="flex flex-wrap items-center gap-1.5">
							<span className="truncate font-medium">{p.name}</span>
							{p.verified && <VerifiedMark />}
							<Badge variant="outline">v{p.version}</Badge>
							{already && <Badge variant="green">Installed</Badge>}
						</div>
						{p.category && (
							<div className="mt-1">
								<Badge
									variant={categoryVariant(p.category)}
									className={CATEGORY_BADGE_CLASS}
								>
									{p.category}
								</Badge>
							</div>
						)}
						{p.description && (
							<p className="mt-1 line-clamp-2 text-xs text-[var(--color-fg-3)]">
								{p.description}
							</p>
						)}
						<AvailableMeta p={p} />
					</div>
					<AvailableActions {...props} />
				</div>
				<ReportListingButton
					kind="plugin"
					id={p.id}
					name={p.name}
					version={p.version}
					author={p.author_github ?? undefined}
					className="mt-2"
				/>
			</CardContent>
		</Card>
		</SpotlightCard>
	);
}

interface BrowseSectionProps {
	loading: boolean;
	error: string | null;
	available: AvailablePlugin[];
	featuredPlugins: AvailablePlugin[];
	showFeatured: boolean;
	installedIds: Set<string>;
	busy: BusyMap;
	query: string;
	selectedCategory: string;
	onInstall: (p: AvailablePlugin) => void;
	onRetry: () => void;
	onFork: (p: AvailablePlugin) => void;
}

export function BrowseSection({
	loading,
	error,
	available,
	featuredPlugins,
	showFeatured,
	installedIds,
	busy,
	query,
	selectedCategory,
	onInstall,
	onRetry,
	onFork,
}: BrowseSectionProps) {
	const { confirmId, armConfirm, cancelConfirm } = useArmedId();

	if (loading && available.length === 0) return <BrowseLoading showFeatured={showFeatured} />;

	if (error) return <BrowseError showFeatured={showFeatured} error={error} onRetry={onRetry} />;

	if (available.length === 0) {
		return (
			<BrowseEmpty
				showFeatured={showFeatured}
				query={query}
				selectedCategory={selectedCategory}
			/>
		);
	}

	return (
		<div className="flex flex-col gap-5">
			{showFeatured && (
				<section data-tutorial="plugins-featured">
					<FeaturedCaption />
					<div className="flex gap-3 overflow-x-auto pb-2">
						<TerminalFeaturedCard />
						{featuredPlugins.map((p) => (
							<FeaturedCard
								key={`hub-${p.id}`}
								plugin={p}
								installed={installedIds.has(p.id)}
								busy={busy[p.id] === "install"}
								confirming={confirmId === p.id}
								onArm={() => armConfirm(p.id)}
								onCancel={cancelConfirm}
								onInstall={() => {
									cancelConfirm();
									onInstall(p);
								}}
								onFork={() => onFork(p)}
							/>
						))}
					</div>
				</section>
			)}

			<section>
				{showFeatured && (
					<div className="mb-2 text-xs font-medium uppercase tracking-wider text-[var(--color-fg-4)]">
						All Plugins
					</div>
				)}
				<div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
					{available.map((p) => (
						<AvailableCard
							key={p.id}
							p={p}
							already={installedIds.has(p.id)}
							isBusy={busy[p.id] === "install"}
							armed={confirmId === p.id}
							onArm={() => armConfirm(p.id)}
							onCancel={cancelConfirm}
							onConfirm={() => {
								cancelConfirm();
								onInstall(p);
							}}
							onFork={() => onFork(p)}
						/>
					))}
				</div>
			</section>
		</div>
	);
}

const VOICE_MUTE_KEY = "ssg:voice:muted";

interface VoiceS2SSettings {
	enabled: boolean;
	endpoint: string;
	talkback: string;
	model: string;
}

function readVoiceMuted(): boolean {
	try {
		return localStorage.getItem(VOICE_MUTE_KEY) === "1";
	} catch {
		return false;
	}
}

function parseVoiceSettings(j: Partial<VoiceS2SSettings>): VoiceS2SSettings {
	return {
		enabled: j.enabled === true,
		endpoint: typeof j.endpoint === "string" ? j.endpoint : "",
		talkback: typeof j.talkback === "string" ? j.talkback : "command",
		model: typeof j.model === "string" ? j.model : "",
	};
}

function parseVoiceStatus(s: Partial<S2sStatus>): S2sStatus {
	return {
		available: s.available === true,
		talkback: typeof s.talkback === "string" ? s.talkback : "command",
		configured: s.configured === true,
		enabled: s.enabled === true,
		model: typeof s.model === "string" ? s.model : "",
		eligible: s.eligible === true,
		unavailableReason:
			typeof s.unavailableReason === "string" ? s.unavailableReason : undefined,
	};
}

function voiceHeaders(json: boolean): Record<string, string> {
	const tok = csrfToken();
	const headers: Record<string, string> = json
		? { "Content-Type": "application/json" }
		: {};
	if (tok) headers["X-SigmaShake-Token"] = tok;
	return headers;
}

async function postVoiceSettings(patch: Partial<VoiceS2SSettings>) {
	const res = await fetch("/api/voice/s2s/settings", {
		method: "POST",
		headers: voiceHeaders(true),
		credentials: "same-origin",
		body: JSON.stringify(patch),
	});
	if (!res.ok) {
		const j = (await res.json().catch(() => ({}))) as { error?: string };
		throw new Error(j.error ?? `Save failed (${res.status})`);
	}
	return (await res.json()) as {
		settings?: Partial<VoiceS2SSettings>;
		status?: Partial<S2sStatus>;
	};
}

function useVoiceMute() {
	const [muted, setMuted] = useState<boolean>(() => readVoiceMuted());

	const toggleMute = useCallback(() => {
		setMuted((m) => {
			const next = !m;
			try {
				localStorage.setItem(VOICE_MUTE_KEY, next ? "1" : "0");
			} catch {
			}
			return next;
		});
	}, []);

	return { muted, toggleMute };
}

function useVoiceSettings() {
	const [settings, setSettings] = useState<VoiceS2SSettings | null>(null);
	const [status, setStatus] = useState<S2sStatus | null>(null);
	const [loading, setLoading] = useState(true);
	const [saving, setSaving] = useState(false);
	const [error, setError] = useState<string | null>(null);
	const [modelDraft, setModelDraft] = useState("");

	const refresh = useCallback(async () => {
		setLoading(true);
		setError(null);
		try {
			const [sRes, probeResult] = await Promise.all([
				fetch("/api/voice/s2s/settings", {
					headers: voiceHeaders(false),
					credentials: "same-origin",
				}),
				probeS2S(),
			]);
			if (sRes.ok) {
				const next = parseVoiceSettings(
					(await sRes.json()) as Partial<VoiceS2SSettings>,
				);
				setSettings(next);
				setModelDraft(next.model);
			}
			setStatus(probeResult.kind === "status" ? probeResult.status : null);
		} catch (e) {
			setError(errMessage(e));
		} finally {
			setLoading(false);
		}
	}, []);

	useEffect(() => {
		void refresh();
	}, [refresh]);

	const save = useCallback(async (patch: Partial<VoiceS2SSettings>) => {
		setSaving(true);
		setError(null);
		try {
			const j = await postVoiceSettings(patch);
			if (j.settings) {
				const next = parseVoiceSettings(j.settings);
				setSettings(next);
				setModelDraft(next.model);
			}
			if (j.status) setStatus(parseVoiceStatus(j.status));
			if (Object.prototype.hasOwnProperty.call(patch, "enabled")) {
				dispatchPluginsManifestChanged("voice", "voice-dictation");
			}
		} catch (e) {
			setError(errMessage(e));
		} finally {
			setSaving(false);
		}
	}, []);

	return { settings, status, loading, saving, error, modelDraft, setModelDraft, refresh, save };
}

const VOICE_NOTE_CLASS =
	"mt-3 border-t border-[var(--color-line-1)] pt-3 text-[11px] text-[var(--color-fg-4)]";

function VoiceReadiness({ status }: { status: S2sStatus | null }) {
	if (status?.available === true) return <Badge variant="green">Ready</Badge>;
	if (status?.configured === true) return <Badge variant="amber">Configured · not ready</Badge>;
	return <Badge variant="gray">Not configured</Badge>;
}

function VoiceNavigatorSettings() {
	const voice = useVoiceSettings();
	const { settings, status, loading, saving, error, modelDraft } = voice;
	const { muted, toggleMute } = useVoiceMute();
	const canAdmin = useCan("config_admin");

	if (loading) {
		return (
			<div className={VOICE_NOTE_CLASS}>
				Loading speech-to-speech settings…
			</div>
		);
	}

	if (!settings) {
		return (
			<div className={VOICE_NOTE_CLASS}>
				Speech-to-speech settings aren't available from this daemon. Voice
				Navigator uses your browser's built-in voice.
				<div className="mt-1.5 flex items-center gap-2">
					<span>Spoken replies</span>
					<Button variant="ghost" size="sm" onClick={toggleMute}>
						{muted ? "Unmute" : "Mute"}
					</Button>
				</div>
			</div>
		);
	}

	return (
		<div className="mt-3 flex flex-col gap-2.5 border-t border-[var(--color-line-1)] pt-3">
			<div className="flex flex-wrap items-center gap-2">
				<span className="text-[11px] font-medium uppercase tracking-wide text-[var(--color-fg-3)]">
					Speech-to-speech (Nemotron)
				</span>
				<VoiceReadiness status={status} />
			</div>

			<p className="text-[11px] leading-relaxed text-[var(--color-fg-4)]">
				Voice uses NVIDIA Nemotron speech-to-speech through the SigmaShake
				hosted relay — the NVIDIA key never reaches your machine or the
				daemon (the relay holds it and injects it server-side). If the relay
				is not reachable, Voice Navigator falls back to your browser's
				built-in voice automatically.
			</p>

			{error && (
				<Alert tone="critical" className="px-2 py-1 text-[11px]">
					{error}
				</Alert>
			)}

			<label className="flex flex-col gap-1">
				<span className="text-[11px] text-[var(--color-fg-3)]">
					Talkback
				</span>
				<Select
					controlSize="sm"
					className="text-xs"
					value={settings.talkback}
					disabled={saving || !canAdmin}
					title={roleLimit("config_admin")}
					onChange={(e) => void voice.save({ talkback: e.target.value })}
				>
					<option value="command">Command — short confirmation</option>
					<option value="conversational">
						Conversational — free-form reply
					</option>
				</Select>
			</label>

			<label className="flex flex-col gap-1">
				<span className="text-[11px] text-[var(--color-fg-3)]">Model</span>
				<Input
					type="text"
					placeholder="nemotron-voicechat"
					controlSize="sm"
					className="text-xs"
					value={modelDraft}
					disabled={saving || !canAdmin}
					title={roleLimit("config_admin")}
					onChange={(e) => voice.setModelDraft(e.target.value)}
					onBlur={() => {
						if (modelDraft.trim() !== settings.model)
							void voice.save({ model: modelDraft.trim() });
					}}
				/>
			</label>

			<div className="flex items-center justify-between gap-2">
				<div className="text-xs font-medium text-[var(--color-fg-2)]">
					Spoken replies
				</div>
				<Button variant="ghost" size="sm" onClick={toggleMute}>
					{muted ? "Muted" : "On"}
				</Button>
			</div>

			<div className="flex items-center gap-2">
				<Button
					variant="ghost"
					size="sm"
					disabled={saving}
					onClick={() => void voice.refresh()}
				>
					{saving ? "Saving…" : "Refresh status"}
				</Button>
			</div>
		</div>
	);
}

function BuiltinSection({
	features,
	onToggle,
}: {
	features: BuiltinFeatureMap;
	onToggle: (id: BuiltinFeatureId, enabled: boolean) => void;
}) {
	return (
		<div className="flex flex-col gap-3">
			<p className="text-xs text-[var(--color-fg-3)]">
				Bundled with the dashboard but opt-in. These features ship inside the
				ssg binary and run in-process; they don't need a separate install but
				stay dormant until enabled here.
			</p>
			<div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
				{BUILTIN_FEATURES.map((feat) => {
					const enabled = features[feat.id];
					return (
						<Card key={feat.id}>
							<CardContent>
								<div className="flex items-start gap-3">
									<div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-md bg-[var(--color-surface-2)] text-lg leading-none">
										<span aria-hidden>{feat.icon}</span>
									</div>
									<div className="min-w-0 flex-1">
										<div className="flex flex-wrap items-center gap-2">
											<span className="truncate font-medium">{feat.name}</span>
											<Badge variant="gray">Built-in</Badge>
											{enabled ? (
												<Badge variant="green">Enabled</Badge>
											) : (
												<Badge variant="amber">Disabled</Badge>
											)}
										</div>
										<p className="mt-1 text-xs text-[var(--color-fg-3)]">
											{feat.description}
										</p>
										<div className="mt-2 text-[11px] text-[var(--color-fg-4)]">
											No download · runs in your browser
										</div>
										{feat.id === VOICE_FEATURE_ID && <VoiceNavigatorSettings />}
									</div>
									<div className="shrink-0">
										<Button
											variant={enabled ? "ghost" : "primary"}
											size="sm"
											onClick={() => onToggle(feat.id, !enabled)}
										>
											{enabled ? "Disable" : "Enable"}
										</Button>
									</div>
								</div>
							</CardContent>
						</Card>
					);
				})}
			</div>
		</div>
	);
}

function UpdateAllBanner({ updateCount, updatingAll, onUpdateAll }: { updateCount: number; updatingAll: boolean; onUpdateAll: () => void }) {
	const canAdmin = useCan("config_admin");
	if (updateCount <= 0) return null;
	return (
		<Card>
			<CardContent>
				<div className="flex flex-wrap items-center justify-between gap-2 py-1">
					<div className="text-sm text-[var(--color-fg-2)]">
						<span className={`font-medium ${DECISION_TEXT_CLASS.force}`}>{updateCount}</span>{" "}
						plugin{updateCount === 1 ? "" : "s"}{" "}
						{updateCount === 1 ? "has" : "have"} an update available.
					</div>
					<Button
						variant="primary"
						size="sm"
						disabled={updatingAll || !canAdmin}
						onClick={onUpdateAll}
						title={roleLimit("config_admin", "Update every plugin with a newer hub version")}
					>
						{updatingAll ? "Updating all…" : `Update all (${updateCount})`}
					</Button>
				</div>
			</CardContent>
		</Card>
	);
}

function InstalledMeta({ p }: { p: InstalledPlugin }) {
	return (
		<div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-[var(--color-fg-4)]">
			<span className="font-mono">{p.id}</span>
			<span>·</span>
			<span title={p.signing_fingerprint}>
				sig{" "}
				<span className="font-mono">
					{p.signing_fingerprint.slice(0, 12)}…
				</span>
			</span>
			<span>·</span>
			<span title={p.installed_at}>
				installed {relativeTime(p.installed_at)}
			</span>
			{p.nav.length > 0 && (
				<>
					<span>·</span>
					<span>
						{p.nav.length} nav{" "}
						{p.nav.length === 1 ? "entry" : "entries"}
					</span>
				</>
			)}
		</div>
	);
}

function InstalledLinks({ p }: { p: InstalledPlugin }) {
	if (!(p.homepage_url || p.repo_url)) return null;
	return (
		<div className="mt-1.5 flex flex-wrap gap-x-3 gap-y-0.5 text-[11px]">
			{p.homepage_url && (
				<a
					href={p.homepage_url}
					target="_blank"
					rel="noreferrer"
					className="text-[var(--ds-link)] hover:underline"
				>
					Homepage
				</a>
			)}
			{p.repo_url && (
				<a
					href={p.repo_url}
					target="_blank"
					rel="noreferrer"
					className="text-[var(--ds-link)] hover:underline"
				>
					Repository
				</a>
			)}
		</div>
	);
}

function ToggleButtons({ p, togglePending, onEnable, onDisable }: { p: InstalledPlugin; togglePending: boolean; onEnable: () => void; onDisable: () => void }) {
	const canAdmin = useCan("config_admin");
	if (!p.enabled) {
		return (
			<Button
				variant="secondary"
				size="sm"
				disabled={togglePending || !canAdmin}
				title={roleLimit("config_admin")}
				onClick={onEnable}
			>
				{togglePending ? "Enabling…" : "Enable"}
			</Button>
		);
	}
	return (
		<>
			<Button
				variant="primary"
				size="sm"
				onClick={() => {
					window.location.href = `/plugins/${p.id}`;
				}}
			>
				Open
			</Button>
			<Button
				variant="ghost"
				size="sm"
				disabled={togglePending || !canAdmin}
				title={roleLimit("config_admin")}
				onClick={onDisable}
			>
				{togglePending ? "Disabling…" : "Disable"}
			</Button>
		</>
	);
}

function UninstallControl({ pending, confirming, onArm, onCancel, onConfirm }: { pending: boolean; confirming: boolean; onArm: () => void; onCancel: () => void; onConfirm: () => void }) {
	const canAdmin = useCan("config_admin");
	if (pending) {
		return (
			<Button variant="ghost" size="sm" disabled>
				Removing…
			</Button>
		);
	}
	if (confirming) {
		return (
			<div className="flex flex-col gap-1">
				<Button variant="danger" size="sm" disabled={!canAdmin} title={roleLimit("config_admin")} onClick={onConfirm}>
					Confirm remove
				</Button>
				<Button variant="ghost" size="sm" onClick={onCancel}>
					Cancel
				</Button>
			</div>
		);
	}
	return (
		<Button
			variant="ghost"
			size="sm"
			disabled={!canAdmin}
			title={roleLimit("config_admin", "Remove this plugin from disk")}
			onClick={onArm}
		>
			Uninstall
		</Button>
	);
}

interface InstalledCardProps {
	p: InstalledPlugin;
	iconById: Map<string, string | null>;
	busy: BusyMap;
	upd: PluginUpdateInfo | undefined;
	updatingAll: boolean;
	confirming: boolean;
	onArm: () => void;
	onCancel: () => void;
	onUpdate: (p: InstalledPlugin) => void;
	onEnable: (p: InstalledPlugin) => void;
	onDisable: (p: InstalledPlugin) => void;
	onUninstall: (p: InstalledPlugin) => void;
	onRevoke: (p: InstalledPlugin) => void;
	onReview: () => void;
}

function InstalledHeadline({ p, upd }: { p: InstalledPlugin; upd: PluginUpdateInfo | undefined }) {
	return (
		<div className="min-w-0 flex-1">
			<div className="flex flex-wrap items-center gap-1.5">
				<span className="truncate font-medium">{p.name}</span>
				<Badge variant="outline">v{p.version}</Badge>
				{p.enabled ? (
					<Badge variant="green">Enabled</Badge>
				) : (
					<Badge variant="amber">Disabled</Badge>
				)}
				{upd?.hasUpdate && (
					<Badge variant="amber">Update → v{upd.latest}</Badge>
				)}
			</div>
			{p.category && (
				<div className="mt-1">
					<Badge
						variant={categoryVariant(p.category)}
						className={CATEGORY_BADGE_CLASS}
					>
						{p.category}
					</Badge>
				</div>
			)}
			{p.description && (
				<p className="mt-1 line-clamp-2 text-xs text-[var(--color-fg-3)]">
					{p.description}
				</p>
			)}
			<InstalledMeta p={p} />
			<InstalledLinks p={p} />
		</div>
	);
}

function UpdateButton({ upd, pending, onClick }: { upd: PluginUpdateInfo | undefined; pending: boolean; onClick: () => void }) {
	const canAdmin = useCan("config_admin");
	if (!upd?.hasUpdate) return null;
	return (
		<Button
			variant="primary"
			size="sm"
			disabled={pending || !canAdmin}
			title={roleLimit("config_admin", `Update to v${upd.latest}`)}
			onClick={onClick}
		>
			{pending ? "Updating…" : `Update → v${upd.latest}`}
		</Button>
	);
}

function InstalledCard(c: InstalledCardProps) {
	const { p, upd, busy } = c;
	const togglePending = busy[p.id] === "toggle";
	const uninstallPending = busy[p.id] === "uninstall";
	const updatePending = busy[p.id] === "update";
	return (
		<Card>
			<CardContent>
				<div className="flex items-start gap-3">
					<PluginAvatar
						name={p.name}
						icon={p.icon ?? c.iconById.get(p.id) ?? null}
					/>
					<InstalledHeadline p={p} upd={upd} />
					<div className="flex shrink-0 flex-col gap-1.5">
						<UpdateButton
							upd={upd}
							pending={updatePending || c.updatingAll}
							onClick={() => c.onUpdate(p)}
						/>
						<ToggleButtons
							p={p}
							togglePending={togglePending}
							onEnable={() => c.onEnable(p)}
							onDisable={() => c.onDisable(p)}
						/>
						<UninstallControl
							pending={uninstallPending}
							confirming={c.confirming}
							onArm={c.onArm}
							onCancel={c.onCancel}
							onConfirm={() => {
								c.onCancel();
								c.onUninstall(p);
							}}
						/>
					</div>
				</div>
				<CapabilitiesSummary
					plugin={p}
					busy={busy[p.id] === "capabilities"}
					onReview={c.onReview}
					onRevoke={() => c.onRevoke(p)}
				/>
			</CardContent>
		</Card>
	);
}

function InstalledSection({
	loading,
	installed,
	iconById,
	busy,
	updates,
	updateCount,
	updatingAll,
	onUpdateAll,
	onUpdate,
	onEnable,
	onDisable,
	onUninstall,
	onGrant,
	onRevoke,
}: {
	loading: boolean;
	installed: InstalledPlugin[];
	iconById: Map<string, string | null>;
	busy: BusyMap;
	updates: Record<string, PluginUpdateInfo>;
	updateCount: number;
	updatingAll: boolean;
	onUpdateAll: () => void;
	onUpdate: (p: InstalledPlugin) => void;
	onEnable: (p: InstalledPlugin) => void;
	onDisable: (p: InstalledPlugin) => void;
	onUninstall: (p: InstalledPlugin) => void;
	onGrant: (p: InstalledPlugin, api: string[], connect: string[]) => void;
	onRevoke: (p: InstalledPlugin) => void;
}) {
	const [consentTargetId, setConsentTargetId] = useState<string | null>(null);
	const consentTarget = installed.find((p) => p.id === consentTargetId) ?? null;
	const { confirmId, armConfirm, cancelConfirm } = useArmedId();

	if (loading && installed.length === 0) {
		return (
			<div
				role="status"
				aria-busy="true"
				aria-label="Loading installed plugins"
				className="grid grid-cols-1 gap-3 lg:grid-cols-2"
			>
				{Array.from({ length: 2 }).map((_, i) => (
					<SkeletonCard key={i} />
				))}
			</div>
		);
	}

	if (installed.length === 0) {
		return (
			<Card>
				<CardContent>
					<div className="flex flex-col gap-2 py-4 text-sm text-[var(--color-fg-3)]">
						<div className="font-medium text-[var(--color-fg-1)]">
							No plugins installed yet.
						</div>
						<div>
							Switch to the Browse tab to discover plugins from the hub.
						</div>
					</div>
				</CardContent>
			</Card>
		);
	}

	return (
		<div className="flex flex-col gap-3">
			<UpdateAllBanner
				updateCount={updateCount}
				updatingAll={updatingAll}
				onUpdateAll={onUpdateAll}
			/>
			<div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
				{installed.map((p) => (
					<InstalledCard
						key={p.id}
						p={p}
						iconById={iconById}
						busy={busy}
						upd={updates[p.id]}
						updatingAll={updatingAll}
						confirming={confirmId === p.id}
						onArm={() => armConfirm(p.id)}
						onCancel={cancelConfirm}
						onUpdate={onUpdate}
						onEnable={onEnable}
						onDisable={onDisable}
						onUninstall={onUninstall}
						onRevoke={onRevoke}
						onReview={() => setConsentTargetId(p.id)}
					/>
				))}
			</div>
			<PluginConsentDialog
				plugin={consentTarget}
				submitting={
					consentTarget ? busy[consentTarget.id] === "capabilities" : false
				}
				onClose={() => setConsentTargetId(null)}
				onSubmit={(api, connect) => {
					if (!consentTarget) return;
					onGrant(consentTarget, api, connect);
					setConsentTargetId(null);
				}}
			/>
		</div>
	);
}

const CAPABILITY_SCOPE_LABEL: Record<string, string> = {
	ordinary: "Standard plugin",
	workspace: "Workspace (first-party)",
	terminal: "Terminal (built-in)",
};

const CAPABILITY_BASELINE_ENDPOINTS = [
	"GET /api/health",
	"GET /api/state/counters",
	"GET /api/json/rules-stats",
	"GET /api/json/mode",
];

function useArmedConfirm(): [boolean, () => void, () => void] {
	const [armed, setArmed] = useState(false);
	const timer = useRef<(() => void) | null>(null);
	const arm = useCallback(() => {
		setArmed(true);
		timer.current?.();
		timer.current = after(CONFIRM_WINDOW_MS, () => setArmed(false));
	}, []);
	const cancel = useCallback(() => {
		timer.current?.();
		timer.current = null;
		setArmed(false);
	}, []);
	useEffect(() => () => {
		timer.current?.();
	}, []);
	return [armed, arm, cancel];
}

function capabilityTotals(caps: InstalledPlugin["capabilities"]) {
	return {
		requestedTotal: caps.requested.api.length + caps.requested.connect.length,
		grantedTotal: caps.granted.api.length + caps.granted.connect.length,
	};
}

function capabilityNoun(n: number): string {
	return n === 1 ? "y" : "ies";
}

function GrantLine({ requestedTotal, grantedTotal }: { requestedTotal: number; grantedTotal: number }) {
	if (grantedTotal === 0) {
		return (
			<span className={DECISION_TEXT_CLASS.ask}>
				{requestedTotal} capabilit{capabilityNoun(requestedTotal)} requested,
				none granted — limited by default
			</span>
		);
	}
	if (grantedTotal === requestedTotal) {
		return (
			<span className={DECISION_TEXT_CLASS.allow}>
				All {requestedTotal} requested capabilit
				{capabilityNoun(requestedTotal)} granted
			</span>
		);
	}
	return (
		<span className="text-[var(--color-fg-2)]">
			{grantedTotal} of {requestedTotal} requested capabilities granted
		</span>
	);
}

interface RevokeControlProps {
	busy: boolean;
	confirming: boolean;
	onArm: () => void;
	onCancel: () => void;
	onConfirm: () => void;
}

function RevokeControl({ busy, confirming, onArm, onCancel, onConfirm }: RevokeControlProps) {
	const canAdmin = useCan("config_admin");
	if (!confirming) {
		return (
			<Button
				variant="ghost"
				size="sm"
				disabled={busy || !canAdmin}
				title={roleLimit("config_admin", "Remove every granted capability for this plugin")}
				onClick={onArm}
			>
				Revoke all access
			</Button>
		);
	}
	return (
		<>
			<Button variant="danger" size="sm" disabled={busy || !canAdmin} title={roleLimit("config_admin")} onClick={onConfirm}>
				{busy ? "Revoking…" : "Confirm revoke all"}
			</Button>
			<Button variant="ghost" size="sm" onClick={onCancel}>
				Cancel
			</Button>
		</>
	);
}

function CapabilitiesSummary({
	plugin,
	busy,
	onReview,
	onRevoke,
}: {
	plugin: InstalledPlugin;
	busy: boolean;
	onReview: () => void;
	onRevoke: () => void;
}) {
	const [confirmingRevoke, armRevoke, cancelRevoke] = useArmedConfirm();
	const canAdmin = useCan("config_admin");
	const caps = plugin.capabilities;
	const scopeLabel = CAPABILITY_SCOPE_LABEL[caps.scope] ?? caps.scope;
	const { requestedTotal, grantedTotal } = capabilityTotals(caps);

	if (requestedTotal === 0) {
		return (
			<div className="mt-2.5 flex items-center gap-1.5 border-t border-[var(--color-line-1)] pt-2 text-[11px] text-[var(--color-fg-4)]">
				<Badge variant="gray">{scopeLabel}</Badge>
				<span>Requests no elevated capabilities.</span>
			</div>
		);
	}

	if (!caps.grantable) {
		return (
			<div className="mt-2.5 flex flex-col gap-1 border-t border-[var(--color-line-1)] pt-2 text-[11px]">
				<div className="flex flex-wrap items-center gap-1.5">
					<Badge variant="gray">{scopeLabel}</Badge>
					<span className="text-[var(--color-fg-3)]">
						Requests {requestedTotal} capabilit{capabilityNoun(requestedTotal)} —
						grants unavailable
					</span>
				</div>
				<p className="text-[var(--color-fg-4)]">
					This is a local or unsigned install with no verifiable content hash,
					so it cannot hold a capability grant. It is limited to the 4 baseline
					read endpoints ({CAPABILITY_BASELINE_ENDPOINTS.join(", ")}) until it
					is reinstalled from a signed source.
				</p>
			</div>
		);
	}

	return (
		<div className="mt-2.5 flex flex-col gap-1.5 border-t border-[var(--color-line-1)] pt-2 text-[11px]">
			<div className="flex flex-wrap items-center gap-1.5">
				<Badge variant="gray">{scopeLabel}</Badge>
				<GrantLine requestedTotal={requestedTotal} grantedTotal={grantedTotal} />
			</div>
			{grantedTotal === 0 && (
				<p className="text-[var(--color-fg-4)]">
					Without a grant, this plugin can only reach the 4 baseline read
					endpoints ({CAPABILITY_BASELINE_ENDPOINTS.join(", ")}). If this
					plugin previously held broader access, an upgrade likely reset it —
					review and grant again below.
				</p>
			)}
			<div className="flex flex-wrap items-center gap-1.5">
				<Button variant="secondary" size="sm" disabled={busy || !canAdmin} title={roleLimit("config_admin")} onClick={onReview}>
					Review access
				</Button>
				{grantedTotal > 0 && (
					<RevokeControl
						busy={busy}
						confirming={confirmingRevoke}
						onArm={armRevoke}
						onCancel={cancelRevoke}
						onConfirm={() => {
							cancelRevoke();
							onRevoke();
						}}
					/>
				)}
			</div>
		</div>
	);
}

function ConsentCheckboxRow({
	id,
	entry,
	checked,
	onToggle,
}: {
	id: string;
	entry: string;
	checked: boolean;
	onToggle: () => void;
}) {
	return (
		<Card className="flex-row items-center gap-2 px-2 py-1.5">
			<Checkbox id={id} checked={checked} onChange={onToggle} />
			<label
				htmlFor={id}
				className="flex-1 cursor-pointer select-none truncate font-mono text-xs text-[var(--color-fg-2)]"
			>
				{entry}
			</label>
		</Card>
	);
}

function PluginConsentDialog({
	plugin,
	submitting,
	onClose,
	onSubmit,
}: {
	plugin: InstalledPlugin | null;
	submitting: boolean;
	onClose: () => void;
	onSubmit: (api: string[], connect: string[]) => void;
}) {
	const [selectedApi, setSelectedApi] = useState<Set<string>>(new Set());
	const [selectedConnect, setSelectedConnect] = useState<Set<string>>(new Set());

	useEffect(() => {
		if (!plugin) return;
		setSelectedApi(new Set(plugin.capabilities.granted.api));
		setSelectedConnect(new Set(plugin.capabilities.granted.connect));
	}, [plugin]);
	const canAdmin = useCan("config_admin");

	if (!plugin) return null;
	const caps = plugin.capabilities;
	const requestedTotal = caps.requested.api.length + caps.requested.connect.length;

	const toggle = (set: Set<string>, setSet: (s: Set<string>) => void, entry: string) => {
		const next = new Set(set);
		if (next.has(entry)) next.delete(entry);
		else next.add(entry);
		setSet(next);
	};

	const selectAll = () => {
		setSelectedApi(new Set(caps.requested.api));
		setSelectedConnect(new Set(caps.requested.connect));
	};
	const selectNone = () => {
		setSelectedApi(new Set());
		setSelectedConnect(new Set());
	};

	return (
		<Sheet
			open
			onClose={onClose}
			title={`Review access — ${plugin.name}`}
			subtitle={
				CAPABILITY_SCOPE_LABEL[caps.scope]
					? `${CAPABILITY_SCOPE_LABEL[caps.scope]} · v${plugin.version}`
					: `v${plugin.version}`
			}
			size="md"
			footer={
				<>
					<Button variant="ghost" size="sm" onClick={onClose}>
						Cancel
					</Button>
					<Button
						variant="primary"
						size="sm"
						disabled={submitting || !canAdmin}
						title={roleLimit("config_admin")}
						onClick={() =>
							onSubmit(Array.from(selectedApi), Array.from(selectedConnect))
						}
					>
						{submitting
							? "Saving…"
							: selectedApi.size + selectedConnect.size === 0
								? "Grant none (clear access)"
								: `Grant ${selectedApi.size + selectedConnect.size} selected`}
					</Button>
				</>
			}
		>
			<div className="flex flex-col gap-3">
				<p className="text-xs leading-relaxed text-[var(--color-fg-3)]">
					{plugin.name} is requesting {requestedTotal} capabilit
					{requestedTotal === 1 ? "y" : "ies"}. Nothing below is granted until
					you check it and confirm — the exact endpoint or origin checked is
					exactly what this plugin will be able to reach. Granting binds to
					this install's current build; upgrading the plugin clears every
					grant and you'll be asked again.
				</p>

				{caps.requested.api.length > 0 && (
					<div className="flex flex-col gap-1.5">
						<div className="flex items-center justify-between">
							<span className="text-[10px] font-medium uppercase tracking-wide text-[var(--color-fg-4)]">
								API endpoints
							</span>
						</div>
						<div className="flex flex-col gap-1" role="group" aria-label="Requested API endpoints">
							{caps.requested.api.map((entry) => (
								<ConsentCheckboxRow
									key={entry}
									id={`consent-api-${plugin.id}-${entry}`}
									entry={entry}
									checked={selectedApi.has(entry)}
									onToggle={() => toggle(selectedApi, setSelectedApi, entry)}
								/>
							))}
						</div>
					</div>
				)}

				{caps.requested.connect.length > 0 && (
					<div className="flex flex-col gap-1.5">
						<span className="text-[10px] font-medium uppercase tracking-wide text-[var(--color-fg-4)]">
							Network origins (CSP connect-src)
						</span>
						<div className="flex flex-col gap-1" role="group" aria-label="Requested network origins">
							{caps.requested.connect.map((entry) => (
								<ConsentCheckboxRow
									key={entry}
									id={`consent-connect-${plugin.id}-${entry}`}
									entry={entry}
									checked={selectedConnect.has(entry)}
									onToggle={() =>
										toggle(selectedConnect, setSelectedConnect, entry)
									}
								/>
							))}
						</div>
					</div>
				)}

				<div className="flex items-center gap-3 text-[11px]">
					<Button
						type="button"
						variant="ghost"
						size="sm"
						className="min-h-0 px-1 py-0.5 text-[11px] hover:underline"
						onClick={selectAll}
					>
						Select all requested
					</Button>
					<Button
						type="button"
						variant="ghost"
						size="sm"
						className="min-h-0 px-1 py-0.5 text-[11px] hover:underline"
						onClick={selectNone}
					>
						Clear selection
					</Button>
				</div>

				<p className="text-[11px] text-[var(--color-fg-4)]">
					Without any granted capability, this plugin can still reach the 4
					baseline read endpoints every plugin holds by default (
					{CAPABILITY_BASELINE_ENDPOINTS.join(", ")}).
				</p>
			</div>
		</Sheet>
	);
}
