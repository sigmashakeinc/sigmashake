import { type Dispatch, type SetStateAction, useCallback, useEffect, useRef, useState } from "react";
import { CountUp } from "../components/bits";
import { FolderBrowser } from "../components/FolderBrowser";
import { csrfHeaders } from "../lib/csrf";
import { after } from "../lib/timers";
import { readJsonAny } from "../lib/utils";
import { roleLimit, useCan } from "../lib/whoami";
import { Badge } from "../components/ui/badge";
import { Button, IconButton, buttonClass } from "../components/ui/button";
import { Card } from "../components/ui/card";
import { EmptyState } from "../components/ui/empty-state";
import { Input, Select } from "../components/ui/field";
import { Eyebrow, SectionHeader } from "../components/ui/section-header";
import { Tabs } from "../components/ui/tabs";
import { Toast } from "../components/ui/toast";
import { ReportListingButton } from "../components/ReportListingButton";
import {
	RULE_CATEGORIES,
	getCategoryMeta,
} from "../core/categories";

interface HubRuleset {
	id: string;
	title: string;
	author: string;
	rule_count: number;
	technologies: string[];
	download_count: number;
	version: number;
	tested_versions: string[];
	installed: boolean;
	categories?: {id: string; count: number}[];
}

interface HubListResponse {
	data: HubRuleset[];
	page: number;
	limit: number;
	has_more: boolean;
}

interface HubInstall {
	id: string;
	version: string;
	hash: string;
	path: string;
	files: string[];
	installed_at: number;
	in_sync: boolean;
	drift_reason?: string;
}

interface InstalledResponse {
	installed: string[];
	installs: HubInstall[];
}

interface InstallResult {
	ok: boolean;
	already_installed?: boolean;
	ruleset_id?: string;
	title?: string;
	files_written?: string[];
	path?: string;
	message?: string;
	error?: string;
	code?: string;
}

interface PickDirResponse {
	ok: boolean;
	path?: string;
	reason?: string;
	error?: string;
}

interface RulesDirResponse {
	ok: boolean;
	dir: string;
	builtin_default: string;
	is_custom: boolean;
	error?: string;
}

function fmtCount(n: number): string {
	if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
	if (n >= 1_000) return `${(n / 1_000).toFixed(1)}k`;
	return String(n);
}

const RULES_LEAF_POSIX = "/.sigmashake/rules";
const RULES_LEAF_WIN = "\\.sigmashake\\rules";
const HOME_RULES_DISPLAY = "~/.sigmashake/rules";

function knownHomePrefixes(homeHint?: string): string[] {
	const homes: string[] = [];
	const push = (raw: string | undefined) => {
		if (!raw) return;
		const trimmed = raw.replace(/[/\\]+$/, "");
		if (trimmed && !homes.includes(trimmed)) homes.push(trimmed);
	};
	push(homeHint);
	const env = (globalThis as { process?: { env?: Record<string, string | undefined> } })
		.process?.env;
	push(env?.HOME);
	push(env?.USERPROFILE);
	return homes;
}

function stripRulesLeaf(p: string): string {
	if (p.endsWith(RULES_LEAF_POSIX)) return p.slice(0, -RULES_LEAF_POSIX.length);
	if (p.endsWith(RULES_LEAF_WIN)) return p.slice(0, -RULES_LEAF_WIN.length);
	return p;
}

function tildeFromHome(stripped: string, home: string): string | null {
	if (stripped === home) return HOME_RULES_DISPLAY;
	if (stripped.startsWith(`${home}/`)) return `~/${stripped.slice(home.length + 1)}`;
	if (stripped.startsWith(`${home}\\`)) return `~\\${stripped.slice(home.length + 1)}`;
	return null;
}

export function prettifyPath(p: string, homeHint?: string): string {
	const s = stripRulesLeaf(p);
	for (const home of knownHomePrefixes(homeHint)) {
		const pretty = tildeFromHome(s, home);
		if (pretty) return pretty;
	}
	const posixHome = "/home/";
	const winHome = "C:\\Users\\";
	if (s.startsWith(posixHome)) {
		const rest = s.slice(posixHome.length);
		const slash = rest.indexOf("/");
		if (slash >= 0) return `~/${rest.slice(slash + 1)}`;
		return HOME_RULES_DISPLAY;
	}
	if (s.startsWith(winHome)) {
		const rest = s.slice(winHome.length);
		const slash = rest.indexOf("\\");
		if (slash >= 0) return `~\\${rest.slice(slash + 1)}`;
		return HOME_RULES_DISPLAY;
	}
	if (s.length > 40) {
		const segs = s.split(/[/\\]/);
		if (segs.length > 2) return `…/${segs[segs.length - 1]}`;
	}
	return s;
}

const SORT_OPTIONS = [
	{ value: "downloads", label: "most downloaded" },
	{ value: "newest", label: "newest" },
	{ value: "rules", label: "most rules" },
];
const SEVERITY_OPTIONS = ["", "critical", "high", "medium", "low"];
const DECISION_OPTIONS = ["", "deny", "ask", "allow", "log"];

function SkeletonCard() {
	return (
		<Card className="p-4 space-y-3 shimmer">
			<div className="h-4 bg-[var(--color-surface-3)] rounded-sm w-2/3" />
			<div className="h-3 bg-[var(--color-surface-2)] rounded-sm w-1/3" />
			<div className="flex gap-1.5">
				<div className="h-5 bg-[var(--color-surface-3)] rounded-sm w-14" />
				<div className="h-5 bg-[var(--color-surface-3)] rounded-sm w-10" />
			</div>
			<div className="h-7 bg-[var(--color-surface-3)] rounded-sm" />
		</Card>
	);
}

function TechPill({ tech }: { tech: string }) {
	return (
		<Badge variant="gray" className="font-mono uppercase tracking-wider">
			{tech}
		</Badge>
	);
}

function CategoryBadge({ categoryId }: { categoryId: string }) {
	const meta = getCategoryMeta(categoryId);
	return (
		<span
			title={meta.description}
			aria-label={meta.title}
			className="inline-flex items-center gap-0.5 px-1 py-0.5 rounded-sm text-[9px] font-mono uppercase tracking-wider border border-[var(--ds-border-subtle)] text-[var(--ds-text-secondary)]"
		>
			<span aria-hidden>{meta.icon}</span>
			{meta.title}
		</span>
	);
}

function InstallChip({
	install,
	onRemove,
	removing,
}: {
	install: HubInstall;
	onRemove(path: string): void;
	removing: boolean;
}) {
	const canAdmin = useCan("config_admin");
	const display = prettifyPath(install.path);
	const dotClass = install.in_sync
		? "bg-[var(--ds-decision-allow)]"
		: "bg-[var(--ds-decision-ask)] animate-pulse";
	const title = install.in_sync
		? `In sync — files present in ${install.path}`
		: `Drift — ${install.drift_reason ?? "files missing or empty"} (${install.path})`;
	return (
		<div
			className="group/chip inline-flex items-center gap-1.5 max-w-full pl-1.5 pr-0.5 py-0.5 rounded-sm bg-[var(--ds-bg-subtle)] border border-[var(--ds-border-strong)] text-[10px] font-mono text-[var(--color-fg-2)]"
			title={title}
		>
			<span
				className={`w-1.5 h-1.5 rounded-full shrink-0 ${dotClass}`}
				aria-hidden
			/>
			<span className="truncate" title={install.path}>
				{display}
			</span>
			<IconButton
				size="sm"
				variant="danger"
				onClick={(e) => {
					e.preventDefault();
					e.stopPropagation();
					if (!removing) onRemove(install.path);
				}}
				disabled={removing || !canAdmin}
				title={roleLimit("config_admin", "Remove from this location")}
				aria-label={`Uninstall from ${install.path}`}
				className="shrink-0 !size-6"
			>
				{removing ? (
					<svg
						className="animate-spin"
						width="9"
						height="9"
						viewBox="0 0 24 24"
						fill="none"
						stroke="currentColor"
						strokeWidth="2.5"
					>
						<path d="M21 12a9 9 0 1 1-6.219-8.56" />
					</svg>
				) : (
					<svg
						width="9"
						height="9"
						viewBox="0 0 24 24"
						fill="none"
						stroke="currentColor"
						strokeWidth="3"
					>
						<line x1="18" y1="6" x2="6" y2="18" />
						<line x1="6" y1="6" x2="18" y2="18" />
					</svg>
				)}
			</IconButton>
		</div>
	);
}

function swallow(e: React.MouseEvent): void {
	e.preventDefault();
	e.stopPropagation();
}

function SpinnerIcon() {
	return (
		<svg
			className="animate-spin"
			width="11"
			height="11"
			viewBox="0 0 24 24"
			fill="none"
			stroke="currentColor"
			strokeWidth="2.5"
		>
			<path d="M21 12a9 9 0 1 1-6.219-8.56" />
		</svg>
	);
}

function InstallLabel({ isInstalling, hasInstalls }: { isInstalling: boolean; hasInstalls: boolean }) {
	if (isInstalling) {
		return (
			<span className="flex items-center justify-center gap-1.5">
				<SpinnerIcon />
				installing…
			</span>
		);
	}
	return <>{hasInstalls ? "install elsewhere" : "install"}</>;
}

interface InstallMenuProps {
	onInstallDefault(): void;
	onPickPath(): void;
	onClose(): void;
}

export function InstallMenu({ onInstallDefault, onPickPath, onClose }: InstallMenuProps) {
	const canAdmin = useCan("config_admin");
	return (
		<div className="absolute z-20 bottom-full right-0 mb-1 min-w-[180px] rounded-sm bg-[var(--ds-bg-surface)] border border-[var(--ds-border-strong)] shadow-[var(--ds-shadow-mid)] overflow-hidden">
			<Button
				variant="ghost"
				size="sm"
				onClick={(e) => {
					swallow(e);
					onClose();
					onInstallDefault();
				}}
				disabled={!canAdmin}
				title={roleLimit("config_admin", "Install to the default rules folder")}
				className="w-full justify-start rounded-none font-mono text-[11px] uppercase tracking-wider"
			>
				default rules dir
			</Button>
			<Button
				variant="ghost"
				size="sm"
				onClick={(e) => {
					swallow(e);
					onClose();
					onPickPath();
				}}
				disabled={!canAdmin}
				title={roleLimit("config_admin", "Choose a custom folder to install this ruleset into")}
				className="w-full justify-start rounded-none border-t border-[var(--ds-border-strong)] font-mono text-[11px] uppercase tracking-wider"
			>
				pick folder…
			</Button>
		</div>
	);
}

function useCloseOnOutsideClick(open: boolean, wrapRef: React.RefObject<HTMLDivElement | null>, close: () => void) {
	useEffect(() => {
		if (!open) return;
		function onDoc(e: MouseEvent) {
			if (!wrapRef.current) return;
			if (!wrapRef.current.contains(e.target as Node)) close();
		}
		document.addEventListener("mousedown", onDoc);
		return () => document.removeEventListener("mousedown", onDoc);
	}, [open, wrapRef, close]);
}

function InstallButton({
	isInstalling,
	hasInstalls,
	onInstallDefault,
	onPickPath,
}: {
	isInstalling: boolean;
	hasInstalls: boolean;
	onInstallDefault(): void;
	onPickPath(): void;
}) {
	const [menuOpen, setMenuOpen] = useState(false);
	const wrapRef = useRef<HTMLDivElement>(null);
	const closeMenu = useCallback(() => setMenuOpen(false), []);
	const canAdmin = useCan("config_admin");

	useCloseOnOutsideClick(menuOpen, wrapRef, closeMenu);

	return (
		<div ref={wrapRef} className="relative flex w-full">
			<Button
				variant="secondary"
				size="sm"
				onClick={(e) => {
					swallow(e);
					if (hasInstalls) onPickPath();
					else onInstallDefault();
				}}
				disabled={isInstalling || !canAdmin}
				title={roleLimit("config_admin", hasInstalls ? "Install this ruleset to another location" : "Install this ruleset to the default rules folder")}
				className="flex-1 rounded-r-none font-mono text-[11px] uppercase tracking-wider"
			>
				<InstallLabel isInstalling={isInstalling} hasInstalls={hasInstalls} />
			</Button>
			<IconButton
				size="sm"
				variant="secondary"
				onClick={(e) => {
					swallow(e);
					setMenuOpen((m) => !m);
				}}
				disabled={isInstalling || !canAdmin}
				title={roleLimit("config_admin", "Install to another folder")}
				aria-label="Install to a custom folder"
				aria-haspopup="true"
				aria-expanded={menuOpen}
				className="shrink-0 rounded-l-none"
			>
				<svg
					width="11"
					height="11"
					viewBox="0 0 24 24"
					fill="none"
					stroke="currentColor"
					strokeWidth="2.5"
				>
					<polyline points="6 9 12 15 18 9" />
				</svg>
			</IconButton>
			{menuOpen && (
				<InstallMenu
					onInstallDefault={onInstallDefault}
					onPickPath={onPickPath}
					onClose={closeMenu}
				/>
			)}
		</div>
	);
}

function cardBorderClass(anyDrift: boolean, installCount: number): string {
	if (anyDrift) return "border-[var(--ds-decision-ask)]";
	return installCount > 0
		? "border-[var(--ds-decision-allow)]"
		: "hover:border-[var(--ds-border-strong)]";
}

function InstalledBadge({ anyDrift, installCount }: { anyDrift: boolean; installCount: number }) {
	return (
		<Badge
			variant={anyDrift ? "amber" : "green"}
			className="absolute top-2 right-2 z-10 gap-1 text-[10px] font-mono uppercase tracking-wider"
			title={
				anyDrift
					? "At least one install has drifted from the recorded files"
					: "All installs are in sync with the database"
			}
		>
			{anyDrift ? (
				<svg
					width="9"
					height="9"
					viewBox="0 0 24 24"
					fill="none"
					stroke="currentColor"
					strokeWidth="3"
				>
					<path d="M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z" />
					<line x1="12" y1="9" x2="12" y2="13" />
					<line x1="12" y1="17" x2="12.01" y2="17" />
				</svg>
			) : (
				<svg
					width="9"
					height="9"
					viewBox="0 0 24 24"
					fill="none"
					stroke="currentColor"
					strokeWidth="3"
				>
					<polyline points="20 6 9 17 4 12" />
				</svg>
			)}
			{installCount === 1 ? "installed" : `${installCount}× installed`}
		</Badge>
	);
}

function TechRow({ technologies }: { technologies: string[] }) {
	if (technologies.length === 0) return null;
	return (
		<div className="flex flex-wrap gap-1 mb-2">
			{technologies.slice(0, 4).map((t) => (
				<TechPill key={t} tech={t} />
			))}
			{technologies.length > 4 && (
				<span className="text-[10px] font-mono text-[var(--color-fg-4)] self-center">
					+{technologies.length - 4}
				</span>
			)}
		</div>
	);
}

function CategoryRow({ categories }: { categories: HubRuleset["categories"] }) {
	if (!categories || categories.length === 0) return null;
	const shown = categories.filter((c) => c.id !== "uncategorized" && c.count > 0);
	return (
		<div
			className="flex flex-wrap gap-1 mb-2"
			aria-label="Governance categories covered by this ruleset"
		>
			{shown.slice(0, 3).map((c) => (
				<CategoryBadge key={c.id} categoryId={c.id} />
			))}
			{shown.length > 3 && (
				<span className="text-[9px] font-mono text-[var(--color-fg-4)] self-center">
					+
					{shown.length - 3}{" "}
					more
				</span>
			)}
		</div>
	);
}

function CardStats({ rs }: { rs: HubRuleset }) {
	return (
		<div className="flex items-center gap-3 text-[11px] font-mono text-[var(--color-fg-3)]">
			<span className="flex items-center gap-1">
				<svg
					width="10"
					height="10"
					viewBox="0 0 24 24"
					fill="none"
					stroke="currentColor"
					strokeWidth="2"
				>
					<path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
					<polyline points="14 2 14 8 20 8" />
				</svg>
				<span className="tabular-nums">{rs.rule_count}</span>
				<span className="uppercase tracking-wider text-[10px] text-[var(--color-fg-4)]">
					rules
				</span>
			</span>
			<span className="flex items-center gap-1">
				<svg
					width="10"
					height="10"
					viewBox="0 0 24 24"
					fill="none"
					stroke="currentColor"
					strokeWidth="2"
				>
					<polyline points="8 17 12 21 16 17" />
					<line x1="12" y1="12" x2="12" y2="21" />
					<path d="M20.88 18.09A5 5 0 0 0 18 9h-1.26A8 8 0 1 0 3 16.29" />
				</svg>
				<span className="tabular-nums">{fmtCount(rs.download_count)}</span>
			</span>
		</div>
	);
}

function RulesetCardLink({ rs }: { rs: HubRuleset }) {
	return (
		<a href={`/hub/${rs.id}`} className="block p-3 flex-1 min-h-0">
			<div className="flex items-start justify-between gap-2 mb-2">
				<div className="min-w-0 flex-1 pr-20">
					<div className="flex items-center gap-1.5 flex-wrap">
						<span className="text-sm font-medium text-[var(--color-fg-0)] leading-snug">
							{rs.title}
						</span>
						{rs.tested_versions && rs.tested_versions.length > 0 && (
							<span
								title="Certified ruleset"
								className="text-[var(--color-brand-text)] text-[11px]"
							>
								★
							</span>
						)}
					</div>
					<p className="text-[11px] text-[var(--color-fg-3)] mt-0.5 font-mono">
						@{rs.author}
					</p>
				</div>
				<span className="text-[10px] font-mono text-[var(--color-fg-4)] shrink-0 mt-0.5">
					v{rs.version}
				</span>
			</div>

			<TechRow technologies={rs.technologies} />
			<CategoryRow categories={rs.categories} />
			<CardStats rs={rs} />
		</a>
	);
}

function InstallChips({ rs, installs, uninstallingKey, onUninstall }: { rs: HubRuleset; installs: HubInstall[]; uninstallingKey: string | null; onUninstall: (id: string, path: string) => void }) {
	if (installs.length === 0) return null;
	return (
		<div className="px-3 pb-2 flex flex-wrap gap-1">
			{installs.map((inst) => (
				<InstallChip
					key={inst.path}
					install={inst}
					onRemove={(path) => onUninstall(rs.id, path)}
					removing={uninstallingKey === `${rs.id}::${inst.path}`}
				/>
			))}
		</div>
	);
}

function RulesetCard({
	rs,
	installs,
	installingId,
	uninstallingKey,
	onInstall,
	onUninstall,
	onPickAndInstall,
	flashId,
}: {
	rs: HubRuleset;
	installs: HubInstall[];
	installingId: string | null;
	uninstallingKey: string | null;
	onInstall: (id: string) => void;
	onUninstall: (id: string, path: string) => void;
	onPickAndInstall: (id: string) => void;
	flashId: string | null;
}) {
	const isInstalling = installingId === rs.id;
	const isFlashing = flashId === rs.id;
	const installCount = installs.length;
	const anyDrift = installs.some((i) => !i.in_sync);

	const borderClass = cardBorderClass(anyDrift, installCount);

	return (
		<Card
			className={`group relative h-full transition-colors
        ${borderClass}
        ${isFlashing ? "ring-1 ring-[var(--ds-decision-allow)]" : ""}`}
		>
			{installCount > 0 && (
				<InstalledBadge anyDrift={anyDrift} installCount={installCount} />
			)}

			<RulesetCardLink rs={rs} />

			<InstallChips
				rs={rs}
				installs={installs}
				uninstallingKey={uninstallingKey}
				onUninstall={onUninstall}
			/>

			<div className="px-3 pb-3 pt-0">
				<InstallButton
					isInstalling={isInstalling}
					hasInstalls={installCount > 0}
					onInstallDefault={() => onInstall(rs.id)}
					onPickPath={() => onPickAndInstall(rs.id)}
				/>
				<ReportListingButton
					kind="ruleset"
					id={rs.id}
					name={rs.title}
					version={String(rs.version)}
					author={rs.author}
					className="mt-1"
				/>
			</div>
		</Card>
	);
}

type HubToastState = {
	msg: string;
	type: "ok" | "error";
	url?: string | undefined;
	urlLabel?: string | undefined;
} | null;

type HubListRead =
	| { kind: "skip" }
	| { kind: "page"; data: HubListResponse };

async function readHubList(res: Response): Promise<HubListRead> {
	if (!res.ok) return { kind: "skip" };
	return { kind: "page", data: (await res.json()) as HubListResponse };
}

interface HubFilters {
	search: string;
	sort: string;
	decision: string;
	severity: string;
	category: string;
}

function hubQuery(f: HubFilters, p: number): URLSearchParams {
	const params = new URLSearchParams({ page: String(p) });
	if (f.search) params.set("search", f.search);
	if (f.sort && f.sort !== "downloads") params.set("sort", f.sort);
	if (f.decision) params.set("decision", f.decision);
	if (f.severity) params.set("severity", f.severity);
	if (f.category) params.set("category", f.category);
	return params;
}

interface ListSinks {
	setRulesets: Dispatch<SetStateAction<HubRuleset[]>>;
	setHasMore: (v: boolean) => void;
	setPage: (n: number) => void;
}

interface ApplyOptions {
	append: boolean;
	page: number;
}

function applyHubList(out: HubListRead, s: ListSinks, o: ApplyOptions): void {
	if (out.kind === "skip") return;
	s.setRulesets((prev) => (o.append ? [...prev, ...out.data.data] : out.data.data));
	s.setHasMore(out.data.has_more);
	s.setPage(o.page);
}

function useHubList(buildParams: (p?: number) => URLSearchParams) {
	const [rulesets, setRulesets] = useState<HubRuleset[]>([]);
	const [hasMore, setHasMore] = useState(false);
	const [page, setPage] = useState(0);
	const [loading, setLoading] = useState(true);
	const sinks: ListSinks = { setRulesets, setHasMore, setPage };

	useEffect(() => {
		let cancelled = false;
		setLoading(true);
		setPage(0);

		fetch(`/api/json/hub?${buildParams(0)}`)
			.then(async (res) => {
				if (cancelled) return;
				const out = await readHubList(res);
				if (cancelled) return;
				applyHubList(out, sinks, { append: false, page: 0 });
			})
			.catch(() => {
			})
			.finally(() => {
				if (!cancelled) setLoading(false);
			});

		return () => {
			cancelled = true;
		};
	}, [buildParams]);

	async function loadMore() {
		const nextPage = page + 1;
		setLoading(true);
		try {
			const res = await fetch(`/api/json/hub?${buildParams(nextPage)}`);
			const out = await readHubList(res);
			applyHubList(out, sinks, { append: true, page: nextPage });
		} catch {
		} finally {
			setLoading(false);
		}
	}

	async function refetchAll() {
		const res = await fetch(`/api/json/hub?${buildParams(0)}`);
		const out = await readHubList(res);
		applyHubList(out, sinks, { append: false, page: 0 });
	}

	return { rulesets, hasMore, loading, loadMore, refetchAll };
}

function useInstalls() {
	const [installsByPkg, setInstallsByPkg] = useState<
		Record<string, HubInstall[]>
	>({});

	const refreshInstalls = useCallback(async () => {
		try {
			const res = await fetch("/api/json/hub/installed");
			if (!res.ok) return;
			const data = (await res.json()) as InstalledResponse;
			const grouped: Record<string, HubInstall[]> = {};
			for (const i of data.installs ?? []) {
				if (!grouped[i.id]) grouped[i.id] = [];
				grouped[i.id]?.push(i);
			}
			setInstallsByPkg(grouped);
		} catch {
		}
	}, []);

	return { installsByPkg, refreshInstalls };
}

function useRulesDir() {
	const [rulesDir, setRulesDir] = useState<RulesDirResponse | null>(null);

	const refreshRulesDir = useCallback(async () => {
		try {
			const res = await fetch("/api/json/rules-dir");
			if (!res.ok) return;
			setRulesDir((await res.json()) as RulesDirResponse);
		} catch {
		}
	}, []);

	return { rulesDir, refreshRulesDir };
}

function useHubToast() {
	const [toast, setToast] = useState<HubToastState>(null);
	const hideSoon = () => {
		after(5000, () => setToast(null));
	};
	return { toast, setToast, hideSoon };
}

function errorMessage(e: unknown): string {
	return e instanceof Error ? e.message : "network error";
}

function postHubAction(path: string, body: unknown): Promise<Response> {
	return fetch(path, {
		method: "POST",
		headers: {
			"Content-Type": "application/json",
			Accept: "application/json",
			...csrfHeaders(),
		},
		body: JSON.stringify(body),
	});
}

function installToast(result: InstallResult, id: string): HubToastState {
	if (result.ok) {
		const where = result.path ? ` at ${prettifyPath(result.path)}` : "";
		const to = result.path ? ` → ${prettifyPath(result.path)}` : "";
		return {
			msg: result.already_installed
				? `${result.title ?? id} — already installed${where}`
				: `installed ${result.title ?? id}${to}`,
			type: "ok",
		};
	}
	return {
		msg: result.error ?? "install failed",
		type: "error",
	};
}

interface ActionDeps {
	refreshInstalls: () => Promise<void>;
	refetchAll: () => Promise<void>;
	setToast: (t: HubToastState) => void;
	hideSoon: () => void;
}

function useInstallActions({ refreshInstalls, refetchAll, setToast, hideSoon }: ActionDeps) {
	const [installingId, setInstallingId] = useState<string | null>(null);
	const [uninstallingKey, setUninstallingKey] = useState<string | null>(null);
	const [flashId, setFlashId] = useState<string | null>(null);

	async function doInstall(id: string, path?: string) {
		setInstallingId(id);
		try {
			const body: Record<string, unknown> = { id };
			if (path) body.path = path;
			const res = await postHubAction("/api/hub/install", body);
			const result = await readJsonAny<InstallResult>(res);
			if (result.ok) {
				setFlashId(id);
				after(2000, () => setFlashId(null));
			}
			setToast(installToast(result, id));
			if (result.ok) await Promise.all([refreshInstalls(), refetchAll()]);
		} catch (e) {
			setToast({ msg: errorMessage(e), type: "error" });
		} finally {
			setInstallingId(null);
			hideSoon();
		}
	}

	async function handleUninstall(id: string, path: string) {
		setUninstallingKey(`${id}::${path}`);
		try {
			const res = await postHubAction("/api/hub/uninstall", { id, path });
			const result = await readJsonAny<InstallResult>(res);
			if (result.ok) {
				setToast({
					msg: `removed ${id} from ${prettifyPath(path)}`,
					type: "ok",
				});
				await Promise.all([refreshInstalls(), refetchAll()]);
			} else {
				setToast({ msg: result.error ?? "uninstall failed", type: "error" });
			}
		} catch (e) {
			setToast({ msg: errorMessage(e), type: "error" });
		} finally {
			setUninstallingKey(null);
			hideSoon();
		}
	}

	return { installingId, uninstallingKey, flashId, doInstall, handleUninstall };
}

function rulesDirToast(body: { reset?: boolean }, dir: string): string {
	return body.reset
		? `default rules folder reset → ${prettifyPath(dir)}`
		: `default rules folder set → ${prettifyPath(dir)}`;
}

function useRulesDirSave(deps: ActionDeps & { refreshRulesDir: () => Promise<void> }) {
	const { refreshInstalls, refetchAll, refreshRulesDir, setToast, hideSoon } = deps;
	const [savingDir, setSavingDir] = useState(false);

	async function saveRulesDir(body: { path?: string; reset?: boolean }) {
		setSavingDir(true);
		try {
			const res = await postHubAction("/api/json/rules-dir", body);
			const data = await readJsonAny<RulesDirResponse>(res);
			if (data.ok) {
				setToast({ msg: rulesDirToast(body, data.dir), type: "ok" });
				await Promise.all([refreshRulesDir(), refreshInstalls(), refetchAll()]);
			} else {
				setToast({ msg: data.error ?? "could not set folder", type: "error" });
			}
		} catch (e) {
			setToast({ msg: errorMessage(e), type: "error" });
		} finally {
			setSavingDir(false);
			hideSoon();
		}
	}

	return { savingDir, saveRulesDir };
}

type NativePick =
	| { kind: "path"; path: string }
	| { kind: "cancelled" }
	| { kind: "browse" };

async function nativePickDir(): Promise<NativePick> {
	try {
		const res = await fetch("/api/json/pick-dir", { method: "POST" });
		if (!res.ok) return { kind: "browse" };
		const data = (await res.json()) as PickDirResponse;
		if (data.ok && data.path) return { kind: "path", path: data.path };
		return data.reason === "user_cancelled" ? { kind: "cancelled" } : { kind: "browse" };
	} catch {
		return { kind: "browse" };
	}
}

type FolderTarget = { kind: "install"; id: string } | { kind: "rules-dir" } | null;

function usePickFlows(
	doInstall: (id: string, path?: string) => Promise<void>,
	saveRulesDir: (body: { path?: string; reset?: boolean }) => Promise<void>,
) {
	const [folderBrowserTarget, setFolderBrowserTarget] = useState<FolderTarget>(null);

	async function handlePickAndInstall(id: string) {
		const pick = await nativePickDir();
		if (pick.kind === "path") await doInstall(id, pick.path);
		else if (pick.kind === "browse") setFolderBrowserTarget({ kind: "install", id });
	}

	async function handleChangeRulesDir() {
		const pick = await nativePickDir();
		if (pick.kind === "path") await saveRulesDir({ path: pick.path });
		else if (pick.kind === "browse") setFolderBrowserTarget({ kind: "rules-dir" });
	}

	function onFolderSelected(path: string) {
		const target = folderBrowserTarget;
		setFolderBrowserTarget(null);
		if (!target) return;
		if (target.kind === "install") {
			void doInstall(target.id, path);
		} else {
			void saveRulesDir({ path });
		}
	}

	return {
		folderBrowserTarget,
		closeFolderBrowser: () => setFolderBrowserTarget(null),
		handlePickAndInstall,
		handleChangeRulesDir,
		onFolderSelected,
	};
}

function HubHeader() {
	return (
		<div className="flex items-center justify-between gap-3">
			<div>
				<SectionHeader level={1} title="rules hub" className="[&_h1]:text-[11px] [&_h1]:uppercase [&_h1]:tracking-wider" />
				<p className="text-xs text-[var(--color-fg-3)] mt-1 font-mono">
					install community rule packs ·{" "}
					<a
						href="/plugins"
						className="text-[var(--color-fg-2)] hover:text-[var(--color-brand-text)] transition-colors underline decoration-dotted"
					>
						looking for plugins?
					</a>
				</p>
			</div>
			<a
				href="/hub/connect"
				data-tutorial="hub-connect"
				className={buttonClass({
					variant: "outline",
					size: "sm",
					className: "gap-1.5 font-mono uppercase tracking-wider",
				})}
			>
				<svg
					width="11"
					height="11"
					viewBox="0 0 24 24"
					fill="none"
					stroke="currentColor"
					strokeWidth="2"
				>
					<path d="M9 19c-5 1.5-5-2.5-7-3m14 6v-3.87a3.37 3.37 0 0 0-.94-2.61c3.14-.35 6.44-1.54 6.44-7A5.44 5.44 0 0 0 20 4.77 5.07 5.07 0 0 0 19.91 1S18.73.65 16 2.48a13.38 13.38 0 0 0-7 0C6.27.65 5.09 1 5.09 1A5.07 5.07 0 0 0 5 4.77a5.44 5.44 0 0 0-1.5 3.78c0 5.42 3.3 6.61 6.44 7A3.37 3.37 0 0 0 9 18.13V22" />
				</svg>
				connect github
			</a>
		</div>
	);
}

function RulesDirCard({ rulesDir, savingDir, onChange, onReset }: { rulesDir: RulesDirResponse | null; savingDir: boolean; onChange: () => void; onReset: () => void }) {
	const canAdmin = useCan("config_admin");
	if (!rulesDir) return null;
	return (
		<Card
			data-tutorial="hub-rules-dir"
			className="flex-row items-center justify-between gap-3 px-3 py-2.5"
		>
			<div className="min-w-0">
				<Eyebrow className="text-[10px] font-mono tracking-wider">
					rules install to
				</Eyebrow>
				<div className="mt-0.5 flex items-center gap-2">
					<span
						className="font-mono text-xs text-[var(--color-fg-1)] truncate"
						title={rulesDir.dir}
					>
						{prettifyPath(rulesDir.dir)}
					</span>
					{rulesDir.is_custom && (
						<Badge variant="blue" className="shrink-0 font-mono uppercase tracking-wider">
							custom
						</Badge>
					)}
				</div>
			</div>
			<div className="flex items-center gap-2 shrink-0">
				<Button
					variant="outline"
					size="sm"
					onClick={onChange}
					disabled={savingDir || !canAdmin}
					title={roleLimit("config_admin", "Choose a folder where all rules install by default")}
					className="font-mono text-[11px] uppercase tracking-wider"
				>
					<svg
						width="11"
						height="11"
						viewBox="0 0 24 24"
						fill="none"
						stroke="currentColor"
						strokeWidth="2"
					>
						<path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z" />
					</svg>
					{savingDir ? "saving…" : "change folder"}
				</Button>
				{rulesDir.is_custom && (
					<Button
						variant="ghost"
						size="sm"
						onClick={onReset}
						disabled={savingDir || !canAdmin}
						title={roleLimit("config_admin", "Reset to the built-in default location")}
						className="font-mono text-[11px] uppercase tracking-wider"
					>
						reset
					</Button>
				)}
			</div>
		</Card>
	);
}

function HubToastView({ toast, onDismiss }: { toast: HubToastState; onDismiss: () => void }) {
	if (!toast) return null;
	return (
		<Toast
			floating={false}
			tone={toast.type === "ok" ? "success" : "error"}
			className="max-w-none font-mono text-[11px]"
			action={
				<IconButton
					size="sm"
					onClick={onDismiss}
					title="Dismiss this notification"
					aria-label="Dismiss this notification"
				>
					✕
				</IconButton>
			}
		>
			<span className="flex items-center gap-2 min-w-0">
				<span className="truncate">
					{toast.type === "ok" ? "✓ " : "✗ "}
					{toast.msg}
				</span>
				{toast.url && (
					<a
						href={toast.url}
						target="_blank"
						rel="noreferrer"
						className="shrink-0 underline decoration-dotted hover:opacity-100 opacity-90 font-medium"
					>
						{toast.urlLabel ?? "Open →"}
					</a>
				)}
			</span>
		</Toast>
	);
}

type HubTab = "all" | "installed";

function HubTabs({ tab, setTab, installedCount }: { tab: HubTab; setTab: (t: HubTab) => void; installedCount: number }) {
	return (
		<div data-tutorial="hub-tabs" className="shrink-0">
			<Tabs<HubTab>
				aria-label="Hub view"
				items={[
					{ value: "all", label: "all", title: "Browse all rulesets from the hub" },
					{
						value: "installed",
						title: "Show only rulesets installed on this machine",
						label: (
							<span className="flex items-center gap-1.5">
								installed
								{installedCount > 0 && (
									<Badge variant="green" className="tabular-nums">
										<CountUp to={installedCount} duration={0.5} />
									</Badge>
								)}
							</span>
						),
					},
				]}
				value={tab}
				onChange={setTab}
			/>
		</div>
	);
}

const SELECT_CLASS = "w-auto font-mono text-[11px]";

interface FilterRowProps {
	filters: HubFilters;
	setters: {
		setSearch: (v: string) => void;
		setSort: (v: string) => void;
		setDecision: (v: string) => void;
		setSeverity: (v: string) => void;
	};
	tab: HubTab;
	setTab: (t: HubTab) => void;
	installedCount: number;
}

function FilterRow({ filters, setters, tab, setTab, installedCount }: FilterRowProps) {
	return (
		<div className="flex flex-wrap items-center gap-2">
			<HubTabs tab={tab} setTab={setTab} installedCount={installedCount} />

			<div className="relative flex-1 min-w-[160px]">
				<svg
					className="absolute left-2.5 top-1/2 -translate-y-1/2 text-[var(--color-fg-4)]"
					width="11"
					height="11"
					viewBox="0 0 24 24"
					fill="none"
					stroke="currentColor"
					strokeWidth="2"
				>
					<circle cx="11" cy="11" r="8" />
					<line x1="21" y1="21" x2="16.65" y2="16.65" />
				</svg>
				<Input
					data-tutorial="hub-search"
					aria-label="Search rulesets"
					controlSize="sm"
					type="text"
					placeholder="search rulesets…"
					value={filters.search}
					onChange={(e) => setters.setSearch(e.target.value)}
					className="pl-8 font-mono"
				/>
			</div>

			<Select
				aria-label="Sort rulesets"
				controlSize="sm"
				value={filters.sort}
				onChange={(e) => setters.setSort(e.target.value)}
				className={SELECT_CLASS}
			>
				{SORT_OPTIONS.map((o) => (
					<option key={o.value} value={o.value}>
						{o.label}
					</option>
				))}
			</Select>

			<Select
				aria-label="Filter by decision"
				controlSize="sm"
				data-tutorial="hub-filters"
				value={filters.decision}
				onChange={(e) => setters.setDecision(e.target.value)}
				className={SELECT_CLASS}
			>
				<option value="">any decision</option>
				{DECISION_OPTIONS.filter(Boolean).map((d) => (
					<option key={d} value={d}>
						{d}
					</option>
				))}
			</Select>

			<Select
				aria-label="Filter by severity"
				controlSize="sm"
				value={filters.severity}
				onChange={(e) => setters.setSeverity(e.target.value)}
				className={SELECT_CLASS}
			>
				<option value="">any severity</option>
				{SEVERITY_OPTIONS.filter(Boolean).map((s) => (
					<option key={s} value={s}>
						{s}
					</option>
				))}
			</Select>
		</div>
	);
}

function CategoryRail({ category, setCategory }: { category: string; setCategory: (c: string) => void }) {
	return (
		<div
			className="flex flex-wrap items-center gap-1.5"
			role="group"
			aria-label="Filter by governance category"
		>
			<Eyebrow className="text-[10px] font-mono tracking-wider shrink-0 mr-0.5">
				category
			</Eyebrow>
			<Button
				variant={category === "" ? "secondary" : "outline"}
				size="sm"
				onClick={() => setCategory("")}
				aria-pressed={category === ""}
				className="font-mono text-[10px] uppercase tracking-wider"
			>
				All
			</Button>
			{RULE_CATEGORIES.filter((c) => c.id !== "uncategorized").map((c) => (
				<Button
					key={c.id}
					variant={category === c.id ? "secondary" : "outline"}
					size="sm"
					onClick={() => setCategory(category === c.id ? "" : c.id)}
					aria-pressed={category === c.id}
					title={c.description}
					className="gap-1 font-mono text-[10px] uppercase tracking-wider"
				>
					<span aria-hidden>{c.icon}</span>
					{c.title}
				</Button>
			))}
		</div>
	);
}

function emptyTitle(tab: HubTab, category: string, search: string): string {
	if (tab === "installed") return "no rulesets installed yet — browse and click install";
	if (category) {
		return `no rulesets in ${getCategoryMeta(category).title}${search ? ` matching "${search}"` : ""}`;
	}
	return `no rulesets found${search ? ` matching "${search}"` : ""}`;
}

function filterDisplayed(
	rulesets: HubRuleset[],
	tab: HubTab,
	category: string,
	installsByPkg: Record<string, HubInstall[]>,
): HubRuleset[] {
	return rulesets.filter((rs) => {
		if (tab === "installed" && (installsByPkg[rs.id]?.length ?? 0) === 0) {
			return false;
		}
		if (category && !rs.categories?.some((c) => c.id === category && c.count > 0)) {
			return false;
		}
		return true;
	});
}

interface HubGridProps {
	displayed: HubRuleset[];
	installsByPkg: Record<string, HubInstall[]>;
	installingId: string | null;
	uninstallingKey: string | null;
	flashId: string | null;
	onInstall: (id: string) => void;
	onUninstall: (id: string, path: string) => void;
	onPickAndInstall: (id: string) => void;
}

function HubGrid(p: HubGridProps) {
	return (
		<div
			data-tutorial="hub-grid"
			className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3"
		>
			{p.displayed.map((rs) => (
				<RulesetCard
					key={rs.id}
					rs={rs}
					installs={p.installsByPkg[rs.id] ?? []}
					installingId={p.installingId}
					uninstallingKey={p.uninstallingKey}
					onInstall={p.onInstall}
					onUninstall={p.onUninstall}
					onPickAndInstall={p.onPickAndInstall}
					flashId={p.flashId}
				/>
			))}
		</div>
	);
}

function LoadMoreButton({ show, loading, onLoadMore }: { show: boolean; loading: boolean; onLoadMore: () => void }) {
	if (!show) return null;
	return (
		<div className="flex justify-center pt-2">
			<Button
				variant="outline"
				size="sm"
				onClick={onLoadMore}
				disabled={loading}
				title="Load the next page of rulesets"
				className="px-5 font-mono text-[11px] uppercase tracking-wider"
			>
				{loading ? "loading…" : "load more"}
			</Button>
		</div>
	);
}

function EmptySearchIcon() {
	return (
		<svg
			width="36"
			height="36"
			viewBox="0 0 24 24"
			fill="none"
			stroke="currentColor"
			strokeWidth="1.5"
		>
			<circle cx="11" cy="11" r="8" />
			<line x1="21" y1="21" x2="16.65" y2="16.65" />
		</svg>
	);
}

interface HubBodyProps extends HubGridProps {
	loading: boolean;
	rulesetCount: number;
	tab: HubTab;
	category: string;
	search: string;
	hasMore: boolean;
	onLoadMore: () => void;
}

function HubBody(p: HubBodyProps) {
	if (p.loading && p.rulesetCount === 0) {
		return (
			<div
				role="status"
				aria-busy="true"
				aria-label="Loading hub"
				className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3"
			>
				{Array.from({ length: 6 }).map((_, i) => (
					<SkeletonCard key={i} />
				))}
			</div>
		);
	}
	if (p.displayed.length === 0) {
		return (
			<EmptyState
				icon={<EmptySearchIcon />}
				title={emptyTitle(p.tab, p.category, p.search)}
				className="py-16 [&_p]:text-xs [&_p]:font-mono"
			/>
		);
	}
	return (
		<>
			<HubGrid {...p} />
			<LoadMoreButton
				show={p.hasMore && p.tab === "all"}
				loading={p.loading}
				onLoadMore={p.onLoadMore}
			/>
		</>
	);
}

export function HubPage() {
	const [search, setSearch] = useState("");
	const [sort, setSort] = useState("downloads");
	const [decision, setDecision] = useState("");
	const [severity, setSeverity] = useState("");
	const [category, setCategory] = useState("");
	const [tab, setTab] = useState<HubTab>("all");

	const buildParams = useCallback(
		(p = 0) => hubQuery({ search, sort, decision, severity, category }, p),
		[search, sort, decision, severity, category],
	);

	const { installsByPkg, refreshInstalls } = useInstalls();
	const { rulesDir, refreshRulesDir } = useRulesDir();

	useEffect(() => {
		void refreshInstalls();
		void refreshRulesDir();
	}, [refreshInstalls, refreshRulesDir]);

	const list = useHubList(buildParams);
	const { toast, setToast, hideSoon } = useHubToast();

	const deps: ActionDeps = {
		refreshInstalls,
		refetchAll: list.refetchAll,
		setToast,
		hideSoon,
	};
	const installs = useInstallActions(deps);
	const { savingDir, saveRulesDir } = useRulesDirSave({ ...deps, refreshRulesDir });
	const picks = usePickFlows(installs.doInstall, saveRulesDir);

	const displayed = filterDisplayed(list.rulesets, tab, category, installsByPkg);

	const installedCount = list.rulesets.filter(
		(rs) => (installsByPkg[rs.id]?.length ?? 0) > 0,
	).length;

	return (
		<div className="space-y-5">
			<HubHeader />

			<RulesDirCard
				rulesDir={rulesDir}
				savingDir={savingDir}
				onChange={picks.handleChangeRulesDir}
				onReset={() => saveRulesDir({ reset: true })}
			/>

			<HubToastView toast={toast} onDismiss={() => setToast(null)} />

			<FilterRow
				filters={{ search, sort, decision, severity, category }}
				setters={{ setSearch, setSort, setDecision, setSeverity }}
				tab={tab}
				setTab={setTab}
				installedCount={installedCount}
			/>

			<CategoryRail category={category} setCategory={setCategory} />

			<HubBody
				loading={list.loading}
				rulesetCount={list.rulesets.length}
				tab={tab}
				category={category}
				search={search}
				hasMore={list.hasMore}
				onLoadMore={list.loadMore}
				displayed={displayed}
				installsByPkg={installsByPkg}
				installingId={installs.installingId}
				uninstallingKey={installs.uninstallingKey}
				flashId={installs.flashId}
				onInstall={(id) => void installs.doInstall(id)}
				onUninstall={installs.handleUninstall}
				onPickAndInstall={picks.handlePickAndInstall}
			/>
			<FolderBrowser
				open={picks.folderBrowserTarget !== null}
				title={
					picks.folderBrowserTarget?.kind === "rules-dir"
						? "Choose a default rules folder"
						: "Choose an install folder"
				}
				initialPath={rulesDir?.dir}
				onSelect={picks.onFolderSelected}
				onClose={picks.closeFolderBrowser}
			/>
		</div>
	);
}
