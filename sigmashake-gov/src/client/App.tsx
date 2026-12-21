import {
	Suspense,
	lazy,
	useCallback,
	useEffect,
	useLayoutEffect,
	useRef,
	useState,
	useSyncExternalStore,
} from "react";
import { enterStaggerAfterPaint } from "./lib/motion";
import {
	type ChunkLoader,
	installIntentPrefetch,
	setRequestChunkLoader,
	StableRoute,
	useRevealKick,
	useRouteFallbackMarker,
	useRouteTransition,
} from "./lib/route-nav";
import { CommandPalette } from "./components/CommandPalette";
import { MAIN_CONTENT_ID, ShellFrame } from "./components/shell/Shell";
import { headerTopic } from "./components/shell/rail-model";
import { Topbar } from "./components/shell/Topbar";
import { WizardPage } from "./pages/WizardPage";
import { DesktopUpdateBanner } from "./components/DesktopUpdateBanner";
import { DensityControl } from "./components/DensityControl";
import { FontSizeControl } from "./components/FontSizeControl";
import { McpIndicator } from "./components/McpIndicator";
import { JudgeDownBanner } from "./components/JudgeDownBanner";
import { ProjectTabBar } from "./components/ProjectTabBar";
import { OssNoticeBanner } from "./components/OssNoticeBanner";
import { SsgUpdateBanner } from "./components/SsgUpdateBanner";
import { ThemeControl } from "./components/ThemeControl";
import { TutorialLauncher } from "./components/TutorialLauncher";
import { Alert } from "./components/ui/alert";
import { Badge, StatusPill } from "./components/ui/badge";
import { Button, IconButton, buttonClass } from "./components/ui/button";
import { Card } from "./components/ui/card";
import { CodeBlock } from "./components/ui/code-block";
import { Eyebrow } from "./components/ui/section-header";
import { SseStatusChip } from "./components/ui/sse-status-chip";
import { DECISION_COLOR } from "./components/ui/tone";
import { VoiceNavigator } from "./components/VoiceNavigator";
import type { AdaptersResponse } from "./data/agentMeta";
import { useAuth } from "./hooks/useAuth";
import { useWizardState } from "./hooks/useWizardState";
import { useAutostart } from "./hooks/useAutostart";
import {
	isTerminalIslandMounted,
	markBundleChanged,
	useDaemonRestartReload,
} from "./hooks/useDaemonRestartReload";
import {
	sseStoreGetSnapshot,
	sseStoreRegister,
	sseStoreSubscribe,
	type SpaUpdatedState,
} from "./hooks/sseStore";
import { usePendingAskNotify } from "./hooks/usePendingAskNotify";
import { usePerfMonitor } from "./hooks/usePerfMonitor";
import {
	useConfigGuardHealth,
	useConfigGuardToggle,
} from "./hooks/useConfigGuard";
import {
	useMemoryGuardHealth,
	useMemoryGuardToggle,
} from "./hooks/useMemoryGuard";
import { useFetch } from "./hooks/useFetch";
import { useRuleWriteProtection } from "./hooks/useRuleWriteProtection";
import { useSelfProtection } from "./hooks/useSelfProtection";
import {
	useDaemonStatus,
	type DaemonStatusData,
} from "./hooks/useDaemonStatus";
import { useSleepMode } from "./hooks/useSleepMode";
import { useSsgMode, type SsgMode } from "./hooks/useSsgMode";
import { useTabGuard } from "./hooks/useTabGuard";
import { csrfHeaders } from "./lib/csrf";
import { roleLimit, useRoleDisabled } from "./lib/whoami";
import {
	CONFIG_GUARD_WORDS,
	MEMORY_GUARD_WORDS,
	accountSecondaryText,
	accountTitleText,
	daemonView,
	guardChipView,
	guardRailState,
	guardRailTone,
	lookup,
	modeBannerText,
	modePillLabel,
	modePillTitle,
	modePillTone,
	modeRequestBody,
	nextModeFor,
	persistenceView,
	uninstallStateText,
	type GuardChipInput,
	type GuardWords,
} from "./lib/app-shell-labels";
import { RoleChip, RoleToastHost } from "./components/RoleChip";
import { cn } from "./lib/utils";
import { fetchNoteWrite } from "./lib/shared-get";
import {
	NAV_ITEMS,
	type PaletteItem,
	visiblePaletteItems,
} from "./lib/commands";
import { hardReload } from "./lib/hard-reload";
import { installLinkRouting } from "./lib/app-links";
import { installHistoryKeys } from "./lib/history-keys";
import {
	appsView,
	getNavSections,
	parseAppsPath,
	type PluginManifestState,
} from "./lib/nav-sections";
import { PluginAppPage, PluginAppStatus } from "./pages/PluginAppPage";
import {
	fetchPluginsManifest,
	getInitialPluginsSnapshot,
} from "./lib/plugins";
import type { SsgPluginsSnapshot } from "./types/ssg-plugins";
import {
	isGraphEmbedRequest,
	resolveDashboardPathname,
	resolveHostBasePathname,
	resolveWizardSetupGate,
} from "./lib/nav-state";
export {
	draftKey,
	loadDraft,
	saveDraft,
	clearDraft,
	mergeDraft,
} from "./lib/nav-state";
import {
	isMASWebview,
	isUgcGatedWebview,
} from "./lib/mas";
import { SleepActiveBanner, SleepAtNightView } from "./pages/SleepAtNightView";
import { loadChunk } from "./lib/load-chunk";
import { RouteBoundary } from "./components/RouteBoundary";

import type * as CommandBridgeModule from "./pages/CommandBridgePage";
import type * as TerminalHomeModule from "./pages/TerminalHomePage";
import { after } from "./lib/timers";

const loadAgentChecklistPage = () => import("./pages/AgentChecklistPage");
const AgentChecklistPage = lazy(() =>
	loadChunk(loadAgentChecklistPage).then((m) => ({
		default: m.AgentChecklistPage,
	})),
);
const loadAgentsPage = () => import("./pages/AgentsPage");
const AgentsPage = lazy(() =>
	loadChunk(loadAgentsPage).then((m) => ({
		default: m.AgentsPage,
	})),
);
const loadApprovalsPage = () => import("./pages/ApprovalsPage");
const ApprovalsPage = lazy(() =>
	loadChunk(loadApprovalsPage).then((m) => ({
		default: m.ApprovalsPage,
	})),
);
const loadAuditPage = () => import("./pages/AuditPage");
const AuditPage = lazy(() =>
	loadChunk(loadAuditPage).then((m) => ({
		default: m.AuditPage,
	})),
);
const loadBackupPage = () => import("./pages/BackupPage");
const BackupPage = lazy(() =>
	loadChunk(loadBackupPage).then((m) => ({
		default: m.BackupPage,
	})),
);
const loadChangelogPage = () => import("./pages/ChangelogPage");
const ChangelogPage = lazy(() =>
	loadChunk(loadChangelogPage).then((m) => ({
		default: m.ChangelogPage,
	})),
);
let commandBridgeModule: Promise<typeof CommandBridgeModule> | null = null;
function loadCommandBridgeModule() {
	commandBridgeModule ??= loadChunk(() => import("./pages/CommandBridgePage"));
	return commandBridgeModule;
}
const CommandBridgePage = lazy(() =>
	loadCommandBridgeModule().then((m) => ({
		default: m.CommandBridgePage,
	})),
);
let terminalHomeModule: Promise<typeof TerminalHomeModule> | null = null;
function loadTerminalHomeModule() {
	terminalHomeModule ??= loadChunk(() => import("./pages/TerminalHomePage"));
	return terminalHomeModule;
}
const TerminalHomePage = lazy(() =>
	loadTerminalHomeModule().then((m) => ({
		default: m.TerminalHomePage,
	})),
);
if (typeof window !== "undefined" && window.location.pathname === "/bridge") {
	loadCommandBridgeModule().catch(() => {});
}
if (
	typeof window !== "undefined" &&
	(window.location.pathname === "/" || window.location.pathname === "/insights")
) {
	loadTerminalHomeModule().catch(() => {});
}
const loadConfigGuardPage = () => import("./pages/ConfigGuardPage");
const ConfigGuardPage = lazy(() =>
	loadChunk(loadConfigGuardPage).then((m) => ({
		default: m.ConfigGuardPage,
	})),
);
const loadMemoryGuardPage = () => import("./pages/MemoryGuardPage");
const MemoryGuardPage = lazy(() =>
	loadChunk(loadMemoryGuardPage).then((m) => ({
		default: m.MemoryGuardPage,
	})),
);
const loadDebugPage = () => import("./pages/DebugPage");
const DebugPage = lazy(() =>
	loadChunk(loadDebugPage).then((m) => ({
		default: m.DebugPage,
	})),
);
const loadGraphPage = () => import("./pages/GraphPage");
const GraphPage = lazy(() =>
	loadChunk(loadGraphPage).then((m) => ({
		default: m.GraphPage,
	})),
);
const loadMonoPage = () => import("./pages/MonoPage");
const MonoPage = lazy(() =>
	loadChunk(loadMonoPage).then((m) => ({
		default: m.MonoPage,
	})),
);
const loadHubConnectPage = () => import("./pages/HubConnectPage");
const HubConnectPage = lazy(() =>
	loadChunk(loadHubConnectPage).then((m) => ({
		default: m.HubConnectPage,
	})),
);
const loadHubDetailPage = () => import("./pages/HubDetailPage");
const HubDetailPage = lazy(() =>
	loadChunk(loadHubDetailPage).then((m) => ({
		default: m.HubDetailPage,
	})),
);
const loadHubPage = () => import("./pages/HubPage");
const HubPage = lazy(() =>
	loadChunk(loadHubPage).then((m) => ({
		default: m.HubPage,
	})),
);
const loadHubPublishPage = () => import("./pages/HubPublishPage");
const HubPublishPage = lazy(() =>
	loadChunk(loadHubPublishPage).then((m) => ({
		default: m.HubPublishPage,
	})),
);
const loadMonitorPage = () => import("./pages/MonitorPage");
const MonitorPage = lazy(() =>
	loadChunk(loadMonitorPage).then((m) => ({
		default: m.MonitorPage,
	})),
);
const loadNotificationsPage = () => import("./pages/NotificationsPage");
const NotificationsPage = lazy(() =>
	loadChunk(loadNotificationsPage).then((m) => ({
		default: m.NotificationsPage,
	})),
);
const loadObservabilityPage = () => import("./pages/ObservabilityPage");
const ObservabilityPage = lazy(() =>
	loadChunk(loadObservabilityPage).then((m) => ({
		default: m.ObservabilityPage,
	})),
);
const loadPersistencePage = () => import("./pages/PersistencePage");
const PersistencePage = lazy(() =>
	loadChunk(loadPersistencePage).then((m) => ({
		default: m.PersistencePage,
	})),
);
const loadPluginPublishPage = () => import("./pages/PluginPublishPage");
const PluginPublishPage = lazy(() =>
	loadChunk(loadPluginPublishPage).then((m) => ({
		default: m.PluginPublishPage,
	})),
);
const loadPluginsPage = () => import("./pages/PluginsPage");
const PluginsPage = lazy(() =>
	loadChunk(loadPluginsPage).then((m) => ({
		default: m.PluginsPage,
	})),
);
const loadProfilePage = () => import("./pages/ProfilePage");
const ProfilePage = lazy(() =>
	loadChunk(loadProfilePage).then((m) => ({
		default: m.ProfilePage,
	})),
);
const loadRulesPage = () => import("./pages/RulesPage");
const RulesPage = lazy(() =>
	loadChunk(loadRulesPage).then((m) => ({
		default: m.RulesPage,
	})),
);
const loadSessionsWorkspace = () => import("./pages/SessionsWorkspace");
const SessionsWorkspace = lazy(() =>
	loadChunk(loadSessionsWorkspace).then((m) => ({
		default: m.SessionsWorkspace,
	})),
);
const loadSetupStatusPage = () => import("./pages/SetupStatusPage");
const SetupStatusPage = lazy(() =>
	loadChunk(loadSetupStatusPage).then((m) => ({
		default: m.SetupStatusPage,
	})),
);
const loadSimulatorPage = () => import("./pages/SimulatorPage");
const SimulatorPage = lazy(() =>
	loadChunk(loadSimulatorPage).then((m) => ({
		default: m.SimulatorPage,
	})),
);
const loadResourceLimitsPage = () => import("./pages/ResourceLimitsPage");
const ResourceLimitsPage = lazy(() =>
	loadChunk(loadResourceLimitsPage).then((m) => ({
		default: m.ResourceLimitsPage,
	})),
);
const loadSpendingLimitsPage = () => import("./pages/SpendingLimitsPage");
const SpendingLimitsPage = lazy(() =>
	loadChunk(loadSpendingLimitsPage).then((m) => ({
		default: m.SpendingLimitsPage,
	})),
);
const loadTokenomicsPage = () => import("./pages/TokenomicsPage");
const TokenomicsPage = lazy(() =>
	loadChunk(loadTokenomicsPage).then((m) => ({
		default: m.TokenomicsPage,
	})),
);
const loadSupportPage = () => import("./pages/SupportPage");
const SupportPage = lazy(() =>
	loadChunk(loadSupportPage).then((m) => ({
		default: m.SupportPage,
	})),
);
const loadFirewallPage = () => import("./pages/FirewallPage");
const FirewallPage = lazy(() =>
	loadChunk(loadFirewallPage).then((m) => ({
		default: m.FirewallPage,
	})),
);
const loadSandboxPage = () => import("./pages/SandboxPage");
const SandboxPage = lazy(() =>
	loadChunk(loadSandboxPage).then((m) => ({
		default: m.SandboxPage,
	})),
);
const loadTrustedHostsPage = () => import("./pages/TrustedHostsPage");
const TrustedHostsPage = lazy(() =>
	loadChunk(loadTrustedHostsPage).then((m) => ({
		default: m.TrustedHostsPage,
	})),
);
const loadAllowlistManager = () => import("./components/AllowlistManager");
const AllowlistManager = lazy(() =>
	loadChunk(loadAllowlistManager).then((m) => ({
		default: m.AllowlistManager,
	})),
);
const loadHomeTerminalShell = () => import("./pages/HomeTerminalShell");
const HomeTerminalShell = lazy(() =>
	loadChunk(loadHomeTerminalShell).then((m) => ({
		default: m.HomeTerminalShell,
	})),
);
const loadStrikePage = () => import("./pages/StrikePage");
const StrikePage = lazy(() =>
	loadChunk(loadStrikePage).then((m) => ({
		default: m.StrikePage,
	})),
);

const loadSecretsPage = () => import("./pages/SecretsPage");
const SecretsPage = lazy(() =>
	loadChunk(loadSecretsPage).then((m) => ({
		default: m.SecretsPage,
	})),
);

const loadAnomaliesPage = () => import("./pages/AnomaliesPage");
const AnomaliesPage = lazy(() =>
	loadChunk(loadAnomaliesPage).then((m) => ({
		default: m.AnomaliesPage,
	})),
);

const ROUTE_CHUNKS: Record<string, ChunkLoader> = {
	"/terminal": loadHomeTerminalShell,
	"/mono": loadMonoPage,
	"/graph": loadGraphPage,
	"/sessions": loadSessionsWorkspace,
	"/debug": loadDebugPage,
	"/rules": loadRulesPage,
	"/changelog": loadChangelogPage,
	"/spending-limits": loadSpendingLimitsPage,
	"/tokenomics": loadTokenomicsPage,
	"/resource-limits": loadResourceLimitsPage,
	"/audit": loadAuditPage,
	"/approvals": loadApprovalsPage,
	"/network": loadTrustedHostsPage,
	"/firewall": loadFirewallPage,
	"/sandbox": loadSandboxPage,
	"/allowlist": loadAllowlistManager,
	"/profile": loadProfilePage,
	"/backup": loadBackupPage,
	"/agents": loadAgentsPage,
	"/notifications": loadNotificationsPage,
	"/setup": loadSetupStatusPage,
	"/persistence": loadPersistencePage,
	"/try": loadSimulatorPage,
	"/checklist": loadAgentChecklistPage,
	"/config-guard": loadConfigGuardPage,
	"/memory-guard": loadMemoryGuardPage,
	"/guardrails": loadHubPage,
	"/hub/connect": loadHubConnectPage,
	"/hub/publish": loadHubPublishPage,
	"/hub": loadHubPage,
	"/monitor": loadMonitorPage,
	"/observability": loadObservabilityPage,
	"/strike": loadStrikePage,
	"/plugins": loadPluginsPage,
	"/publish-plugin": loadPluginPublishPage,
	"/support": loadSupportPage,
	"/anomalies": loadAnomaliesPage,
	"/secrets": loadSecretsPage,
};

export function chunkForPath(pathname: string): ChunkLoader | undefined {
	const path = resolveDashboardPathname(pathname, false);
	const exact = ROUTE_CHUNKS[path];
	if (exact) return exact;
	if (path.startsWith("/sessions/")) return loadSessionsWorkspace;
	if (path.startsWith("/hub/")) return loadHubDetailPage;
	return undefined;
}

function chunkForRequest(pathname: string): ChunkLoader | undefined {
	if (pathname === "/" || pathname === "/insights") {
		return loadTerminalHomeModule;
	}
	if (pathname === "/bridge") {
		return loadCommandBridgeModule;
	}
	return chunkForPath(pathname);
}

function RouteFallback() {
	useRouteFallbackMarker();
	return (
		<div
			role="status"
			aria-busy="true"
			className="flex flex-1 items-center justify-center py-24 text-sm text-[var(--ds-text-secondary)]"
		>
			Loading…
		</div>
	);
}

function formatRetryCountdown(nextRetryAt: number): string {
	const remainingMs = Math.max(0, nextRetryAt - Date.now());
	const s = Math.floor(remainingMs / 1000);
	if (s < 60) return `${s}s`;
	const m = Math.floor(s / 60);
	if (m < 60) return `${m}m ${s % 60}s`;
	const h = Math.floor(m / 60);
	return `${h}h ${m % 60}m`;
}

const CHIP_HIT =
	"inline-flex cursor-pointer items-center rounded-full py-px no-underline " +
	"focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)] " +
	"disabled:pointer-events-none disabled:opacity-45 " +
	"[&>span]:transition-colors hover:[&>span]:bg-[var(--ds-bg-surface)]";

const BANNER_LINK =
	"cursor-pointer font-medium text-[var(--ds-text-primary)] underline underline-offset-2 " +
	"disabled:opacity-45 focus-visible:outline-2 focus-visible:outline-offset-2 " +
	"focus-visible:outline-[var(--ds-focus-ring)]";

function DaemonIndicator() {
	const { data } = useDaemonStatus();
	const [open, setOpen] = useState(false);
	const [, setTick] = useState(0);
	useEffect(() => {
		if (data?.status !== "degraded" || !data.hibernation) return;
		const id = setInterval(() => setTick((t) => t + 1), 1000);
		return () => clearInterval(id);
	}, [data?.status, data?.hibernation]);

	const status = data?.status ?? "starting";
	const countdown =
		status === "degraded" && data?.hibernation
			? formatRetryCountdown(data.hibernation.nextRetryAt)
			: null;
	const view = daemonView(status, countdown);

	return (
		<div className="relative">
			<button
				type="button"
				onClick={() => setOpen((o) => !o)}
				className={CHIP_HIT}
				title={view.full}
			>
				<StatusPill tone={view.tone} pulse={view.pulse}>
					{view.short}
				</StatusPill>
			</button>
			{open && (
				<DaemonPopover
					data={data}
					status={status}
					countdown={countdown}
					onClose={() => setOpen(false)}
				/>
			)}
		</div>
	);
}

function DaemonStatusLines({
	data,
	status,
	countdown,
}: {
	data: DaemonStatusData | null | undefined;
	status: string;
	countdown: string | null;
}) {
	return (
		<div className="space-y-1 text-[var(--ds-text-secondary)]">
			<div className="font-mono text-xs">
				status:{" "}
				<span className="font-semibold text-[var(--ds-text-primary)]">
					{status}
				</span>
			</div>
			{data?.pid && <div className="font-mono text-xs">pid: {data.pid}</div>}
			{status === "degraded" && data?.hibernation && (
				<div className="mt-2 space-y-0.5 rounded-[var(--ss-radius-md)] border border-[var(--ds-decision-ask)] bg-[color-mix(in_srgb,var(--ds-decision-ask)_12%,var(--ds-bg-surface))] p-2 text-xs text-[var(--ds-text-primary)]">
					<div>
						next retry: <span className="font-medium">{countdown}</span>
					</div>
					<div>
						episode attempt: {data.hibernation.attempt}
						{data.hibernation.reason ? ` (${data.hibernation.reason})` : ""}
					</div>
					<div className="opacity-70">
						Slow-tier supervisor is retrying at long backoff — no manual
						restart required.
					</div>
				</div>
			)}
		</div>
	);
}

function DaemonLogTail({ logTail }: { logTail: string[] | undefined }) {
	if (!logTail || logTail.length === 0) return null;
	return (
		<div className="mt-3">
			<Eyebrow className="mb-1">Recent log</Eyebrow>
			<CodeBlock className="max-h-32">{logTail.join("\n")}</CodeBlock>
		</div>
	);
}

function DaemonPopover({
	data,
	status,
	countdown,
	onClose,
}: {
	data: DaemonStatusData | null | undefined;
	status: string;
	countdown: string | null;
	onClose: () => void;
}) {
	return (
		<Card className="absolute right-0 top-9 z-50 w-72 p-3 text-xs shadow-[var(--ds-shadow-mid)]">
			<div className="flex items-center justify-between mb-2">
				<Eyebrow>Eval Daemon</Eyebrow>
				<IconButton
					size="sm"
					onClick={onClose}
					aria-label="Close daemon status popover"
					title="Close daemon status popover"
				>
					<svg
						viewBox="0 0 24 24"
						fill="none"
						stroke="currentColor"
						strokeWidth="2"
						strokeLinecap="round"
						aria-hidden="true"
					>
						<line x1="6" y1="6" x2="18" y2="18" />
						<line x1="18" y1="6" x2="6" y2="18" />
					</svg>
				</IconButton>
			</div>
			<DaemonStatusLines data={data} status={status} countdown={countdown} />
			<DaemonLogTail logTail={data?.logTail} />
		</Card>
	);
}

type AskMode = "native" | "tty" | "dashboard";

function AuditDegradedBanner() {
	const { data } = useFetch<{
		degraded: boolean;
		since?: number;
		reason?: string;
	}>("/api/state/activity-degraded");
	if (!data?.degraded) return null;
	const since = data.since
		? new Date(data.since).toLocaleTimeString()
		: "recently";
	return (
		<Alert tone="warn" role="status">
			<span title={data.reason ?? "audit-worker degraded"}>
				Audit pipeline degraded since {since} — entries may be missing. Run{" "}
				<code className="font-mono">ssg daemon --status</code> to inspect.
			</span>
		</Alert>
	);
}

function GuardChipLink({
	href,
	words,
	guard,
}: {
	href: string;
	words: GuardWords;
	guard: GuardChipInput;
}) {
	const view = guardChipView(words, guard);
	return (
		<a href={href} className={CHIP_HIT} title={view.title}>
			<StatusPill tone={view.tone}>
				{`${words.name} · `}
				{view.label}
			</StatusPill>
		</a>
	);
}

function ConfigGuardHealthChip() {
	const health = useConfigGuardHealth();
	if (health.loading && !health.present) return null;
	return (
		<GuardChipLink
			href="/config-guard"
			words={CONFIG_GUARD_WORDS}
			guard={health}
		/>
	);
}

function MemoryGuardHealthChip() {
	const health = useMemoryGuardHealth();
	if (health.loading && !health.present) return null;
	if (!health.present && (health.status === "disabled" || !health.enabled)) {
		return null;
	}
	return (
		<GuardChipLink
			href="/memory-guard"
			words={MEMORY_GUARD_WORDS}
			guard={health}
		/>
	);
}

function AskModeToggle() {
	const { data, refetch } = useFetch<{ mode: AskMode }>("/api/json/ask-mode");
	const [saving, setSaving] = useState(false);
	const locked = useRoleDisabled("config_admin", saving);
	const mode = data?.mode ?? "native";

	async function setMode(next: AskMode) {
		if (saving || next === mode) return;
		setSaving(true);
		try {
			await fetch("/api/json/ask-mode", {
				method: "POST",
				headers: { "Content-Type": "application/json", ...csrfHeaders() },
				body: JSON.stringify({ mode: next }),
			});
			refetch();
		} finally {
			setSaving(false);
		}
	}

	const isDashboard = mode === "dashboard";
	const label = isDashboard ? "Dashboard" : "Native";
	const title = isDashboard
		? "ASK decisions queue on /approvals. Click to route to native prompt."
		: "ASK decisions prompt in the native IDE/TTY. Click to route to dashboard.";

	return (
		<button
			type="button"
			onClick={() => setMode(isDashboard ? "tty" : "dashboard")}
			disabled={locked}
			className={CHIP_HIT}
			title={roleLimit("config_admin", title)}
		>
			<StatusPill tone="idle">
				<span className="hidden sm:inline">Ask · {label}</span>
				<span className="sr-only sm:hidden">Ask · {label}</span>
			</StatusPill>
		</button>
	);
}

function BannerToggle() {
	const { data, refetch } = useFetch<{ enabled: boolean }>(
		"/api/json/session-banner",
	);
	const [saving, setSaving] = useState(false);
	const locked = useRoleDisabled("config_admin", saving);
	const enabled = data?.enabled ?? true;

	async function toggle() {
		if (saving) return;
		setSaving(true);
		try {
			await fetch("/api/json/session-banner", {
				method: "POST",
				headers: { "Content-Type": "application/json", ...csrfHeaders() },
				body: JSON.stringify({ enabled: !enabled }),
			});
			refetch();
		} finally {
			setSaving(false);
		}
	}

	const title = enabled
		? "SessionStart banner is ON — every Claude Code session opens with the active-rule count + dashboard link. Click to hide it."
		: "SessionStart banner is OFF. Click to show it at the start of each session.";

	return (
		<button
			type="button"
			onClick={toggle}
			disabled={locked}
			className={CHIP_HIT}
			title={roleLimit("config_admin", title)}
		>
			<StatusPill tone={enabled ? "ok" : "idle"}>
				<span className="hidden sm:inline">
					Banner · {enabled ? "On" : "Off"}
				</span>
				<span className="sr-only sm:hidden">
					Banner · {enabled ? "On" : "Off"}
				</span>
			</StatusPill>
		</button>
	);
}

const RAIL_ROW =
	"relative flex min-h-[var(--ss-row-h)] w-full cursor-pointer items-center gap-2 rounded-[var(--ss-row-radius)] border-0 " +
	"bg-transparent px-2 py-0.5 text-left no-underline text-[var(--ds-text-primary)] " +
	"transition-colors duration-[var(--ds-duration-fast)] hover:bg-[var(--ss-bg-sidebar-hover)] " +
	"focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-[var(--ds-focus-ring)] " +
	"disabled:pointer-events-none disabled:opacity-45 disabled:saturate-[.2]";
const RAIL_ROW_DANGER =
	"before:absolute before:inset-y-1.5 before:left-0 before:w-[3px] before:rounded-full " +
	"before:bg-[var(--ds-color-danger)] " +
	"data-[armed=true]:bg-[color-mix(in_srgb,var(--ds-color-danger)_12%,var(--ds-bg-canvas))]";

function RailBody({
	icon,
	title,
	state,
	switchOn,
	titleClassName,
}: {
	icon: React.ReactNode;
	title: React.ReactNode;
	state: React.ReactNode;
	switchOn?: boolean;
	titleClassName?: string;
}) {
	return (
		<>
			<span
				aria-hidden="true"
				className="flex size-5 shrink-0 items-center justify-center text-[var(--ds-text-secondary)]"
			>
				{icon}
			</span>
			<span className="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-2 leading-tight">
				<span
					className={`max-w-full truncate text-sm font-medium text-[var(--ds-text-primary)] ${titleClassName ?? ""}`}
				>
					{title}
				</span>
				<span className="max-w-full truncate text-xs text-[var(--ds-text-secondary)]">
					{state}
				</span>
			</span>
			{switchOn !== undefined && (
				<span
					aria-hidden="true"
					data-on={switchOn ? "true" : "false"}
					className="ss-switch"
				/>
			)}
		</>
	);
}

function ShieldGlyph({ on }: { on: boolean }) {
	return (
		<svg
			width="14"
			height="14"
			viewBox="0 0 24 24"
			fill={on ? "currentColor" : "none"}
			stroke="currentColor"
			strokeWidth="1.8"
			strokeLinecap="round"
			strokeLinejoin="round"
			style={{ color: on ? DECISION_COLOR.allow : "var(--ds-text-muted)" }}
			aria-hidden="true"
		>
			<path d="M12 2l8 3v6c0 5-3.5 9.5-8 11-4.5-1.5-8-6-8-11V5l8-3z" />
			{on ? (
				<path
					d="M8.5 12.2l2.5 2.5 4.5-5"
					stroke="var(--ss-brand-on)"
					fill="none"
				/>
			) : null}
		</svg>
	);
}

function PowerGlyph({ on }: { on: boolean }) {
	return (
		<svg
			width="14"
			height="14"
			viewBox="0 0 24 24"
			fill="none"
			stroke="currentColor"
			strokeWidth="1.8"
			strokeLinecap="round"
			strokeLinejoin="round"
			style={{ color: on ? DECISION_COLOR.allow : "var(--ds-text-muted)" }}
			aria-hidden="true"
		>
			<path d="M12 2v10" />
			<path d="M18.4 6.6a9 9 0 1 1-12.8 0" />
		</svg>
	);
}

function TrashGlyph() {
	return (
		<svg
			width="14"
			height="14"
			viewBox="0 0 24 24"
			fill="none"
			stroke={DECISION_COLOR.block}
			strokeWidth="1.8"
			strokeLinecap="round"
			strokeLinejoin="round"
			aria-hidden="true"
		>
			<polyline points="3 6 5 6 21 6" />
			<path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" />
			<line x1="10" y1="11" x2="10" y2="17" />
			<line x1="14" y1="11" x2="14" y2="17" />
		</svg>
	);
}

function SelfProtectToggle() {
	const { enabled, saving, setEnabled } = useSelfProtection();
	const locked = useRoleDisabled("config_admin", saving);
	const title = enabled
		? "Self-protection is ON — AI agents are blocked from uninstalling SigmaShake (ssg + Desktop). Click to turn off."
		: "Self-protection is OFF — an AI agent could uninstall SigmaShake. Click to turn on.";
	return (
		<button
			type="button"
			onClick={() => setEnabled(!enabled)}
			disabled={locked}
			className={CHIP_HIT}
			title={roleLimit("config_admin", title)}
			aria-pressed={enabled}
		>
			<StatusPill tone={enabled ? "ok" : "idle"}>
				<span className="hidden sm:inline">
					Self-protect · {enabled ? "On" : "Off"}
				</span>
				<span className="sr-only sm:hidden">
					Self-protect · {enabled ? "On" : "Off"}
				</span>
			</StatusPill>
		</button>
	);
}

function SelfProtectButton() {
	const { enabled, saving, setEnabled } = useSelfProtection();
	const locked = useRoleDisabled("config_admin", saving);
	const title = enabled
		? "AI agents are blocked from uninstalling SigmaShake. Click to turn protection off."
		: "AI agents can currently uninstall SigmaShake. Click to turn protection on.";
	return (
		<button
			type="button"
			className={RAIL_ROW}
			data-on={enabled ? "true" : "false"}
			disabled={locked}
			aria-pressed={enabled}
			onClick={() => setEnabled(!enabled)}
			title={roleLimit("config_admin", title)}
		>
			<RailBody
				icon={<ShieldGlyph on={enabled} />}
				title="Agent self-protection"
				state={enabled ? "On · uninstall blocked" : "Off · agent can uninstall"}
				switchOn={enabled}
			/>
		</button>
	);
}

async function postMode(body: Record<string, unknown>): Promise<void> {
	await fetchNoteWrite("/api/json/mode", {
		method: "POST",
		headers: { "Content-Type": "application/json", ...csrfHeaders() },
		body: JSON.stringify(body),
	});
}

function ModePill() {
	const { data, refetch } = useSsgMode();
	const [saving, setSaving] = useState(false);
	const locked = useRoleDisabled("config_admin", saving);
	const mode: SsgMode = data?.mode ?? "on";

	async function setMode(next: SsgMode, forMs?: number) {
		if (saving) return;
		setSaving(true);
		try {
			await postMode(modeRequestBody(next, forMs));
			refetch();
		} finally {
			setSaving(false);
		}
	}

	return (
		<button
			type="button"
			data-tutorial="app-mode"
			onClick={(e) => {
				void setMode(nextModeFor(mode, e.shiftKey));
			}}
			disabled={locked}
			className={CHIP_HIT}
			title={roleLimit("config_admin", modePillTitle(mode))}
		>
			<StatusPill tone={modePillTone(mode)}>
				{modePillLabel(mode, data?.rearmAt)}
			</StatusPill>
		</button>
	);
}

function ModeBanner() {
	const { data, refetch } = useSsgMode();
	const locked = useRoleDisabled("config_admin", false);
	const mode: SsgMode = data?.mode ?? "on";
	if (mode === "on") return null;

	const { heading, detail } = modeBannerText(mode, data?.rearmAt);
	async function resume() {
		await postMode({ mode: "on" });
		refetch();
	}

	return (
		<Alert
			tone={mode === "off" ? "critical" : "warn"}
			role="status"
			title={heading}
			action={
				<Button
					variant="outline"
					size="sm"
					onClick={resume}
					disabled={locked}
					title={roleLimit("config_admin", "Re-enable normal rule enforcement")}
				>
					Resume
				</Button>
			}
		>
			{detail}
		</Alert>
	);
}

function EnforcementToggle() {
	const { data, refetch } = useSsgMode();
	const [saving, setSaving] = useState(false);
	const locked = useRoleDisabled("config_admin", saving);
	const mode: SsgMode = data?.mode ?? "on";
	const on = mode === "on";

	async function setMode(next: SsgMode) {
		if (saving) return;
		setSaving(true);
		try {
			await fetchNoteWrite("/api/json/mode", {
				method: "POST",
				headers: { "Content-Type": "application/json", ...csrfHeaders() },
				body: JSON.stringify({ mode: next }),
			});
			refetch();
		} finally {
			setSaving(false);
		}
	}

	const stateText =
		mode === "on"
			? "On · rules enforced"
			: mode === "off"
				? "Off · all calls allowed"
				: mode === "soft"
					? "Soft · blocks downgraded"
					: "Audit · log-only";
	const title = on
		? "SSG is ON — rules enforce normally. Click to switch OFF (kill switch: every tool call is allowed without evaluation)."
		: "SSG is not fully enforcing. Click to switch it ON (normal rule enforcement).";
	return (
		<button
			type="button"
			className={RAIL_ROW}
			data-on={on ? "true" : "false"}
			disabled={locked}
			aria-pressed={on}
			onClick={() => setMode(on ? "off" : "on")}
			title={roleLimit("config_admin", title)}
		>
			<RailBody
				icon={<PowerGlyph on={on} />}
				title="SSG enforcement"
				state={stateText}
				switchOn={on}
			/>
		</button>
	);
}

const UNINSTALL_TITLE =
	"Remove SigmaShake everywhere — uninstalls hooks, MCP entries, and the daemon from every detected AI client. Your activity history is kept.";

export function SidebarUninstallButton() {
	const [armed, setArmed] = useState(false);
	const [busy, setBusy] = useState(false);
	const [done, setDone] = useState(false);
	const locked = useRoleDisabled("exec", busy || done);

	useEffect(() => {
		if (!armed) return;
		const cancel = after(4000, () => setArmed(false));
		return cancel;
	}, [armed]);

	async function run() {
		setBusy(true);
		try {
			await fetch("/api/json/uninstall-everything", {
				method: "POST",
				headers: { "Content-Type": "application/json", ...csrfHeaders() },
				body: JSON.stringify({ keepData: true }),
			});
			setDone(true);
		} finally {
			setBusy(false);
			setArmed(false);
		}
	}

	function onRowClick() {
		if (locked) return;
		if (!armed) {
			setArmed(true);
			return;
		}
		void run();
	}

	return (
		<button
			type="button"
			className={cn(RAIL_ROW, RAIL_ROW_DANGER)}
			data-armed={armed ? "true" : "false"}
			disabled={locked}
			aria-label="Uninstall SigmaShake from all AI clients"
			onClick={onRowClick}
			title={roleLimit("exec", UNINSTALL_TITLE)}
		>
			<RailBody
				icon={<TrashGlyph />}
				title={done ? "Uninstall started" : "Uninstall SigmaShake"}
				state={uninstallStateText(done, busy, armed)}
			/>
		</button>
	);
}

function RecoveryGlyph() {
	return (
		<svg
			width="14"
			height="14"
			viewBox="0 0 24 24"
			fill="none"
			stroke="currentColor"
			strokeWidth="1.8"
			strokeLinecap="round"
			strokeLinejoin="round"
			aria-hidden="true"
		>
			<path d="M3 12a9 9 0 1 0 3-6.7" />
			<path d="M3 4v6h6" />
			<path d="M12 8v5l3 2" />
		</svg>
	);
}

function SidebarRecoveryButton() {
	return (
		<a
			href="/backup"
			className={RAIL_ROW}
			aria-label="Open SSG recovery, rollback, and settings restore"
			title="Rollback SSG or restore a settings bundle"
		>
			<RailBody
				icon={<RecoveryGlyph />}
				title="Recovery"
				state="Rollback & restore"
			/>
		</a>
	);
}

function PersistenceGlyph({ tone }: { tone: string }) {
	return (
		<svg
			width="14"
			height="14"
			viewBox="0 0 24 24"
			fill="none"
			stroke="currentColor"
			strokeWidth="1.8"
			strokeLinecap="round"
			strokeLinejoin="round"
			style={{ color: tone }}
			aria-hidden="true"
		>
			<path d="M12 2v9" />
			<path d="M6.8 6.2a8 8 0 1 0 10.4 0" />
		</svg>
	);
}

function PersistenceNativeConfirm({
	prompt,
	saving,
	onConfirm,
	onCancel,
}: {
	prompt: string;
	saving: boolean;
	onConfirm: () => void;
	onCancel: () => void;
}) {
	return (
		<Card className="mt-1.5 border-[var(--ds-decision-ask)] px-2.5 py-2">
			<p className="mb-2 text-xs leading-snug text-[var(--ds-text-secondary)]">
				{prompt}
			</p>
			<div className="flex gap-2">
				<Button
					variant="primary"
					size="sm"
					onClick={onConfirm}
					disabled={saving}
					title="Confirm and apply the persistence change"
				>
					{saving ? "Applying…" : "Confirm"}
				</Button>
				<Button
					variant="outline"
					size="sm"
					onClick={onCancel}
					disabled={saving}
					title="Cancel — discard the pending persistence change"
				>
					Cancel
				</Button>
			</div>
		</Card>
	);
}

function PersistenceDashboardPending({
	saving,
	onApprove,
	onDeny,
}: {
	saving: boolean;
	onApprove: () => void;
	onDeny: () => void;
}) {
	return (
		<Card className="mt-1.5 border-[var(--ds-decision-log)] px-2.5 py-2">
			<p className="mb-2 text-xs leading-snug text-[var(--ds-text-secondary)]">
				Queued for approval — resolve here or on the{" "}
				<a href="/approvals" className={BANNER_LINK}>
					Approvals
				</a>{" "}
				page.
			</p>
			<div className="flex gap-2">
				<Button
					variant="primary"
					size="sm"
					onClick={onApprove}
					disabled={saving}
					title="Approve the queued persistence change"
				>
					{saving ? "Applying…" : "Approve"}
				</Button>
				<Button
					variant="outline"
					size="sm"
					onClick={onDeny}
					disabled={saving}
					title="Deny the queued persistence change"
				>
					Deny
				</Button>
			</div>
		</Card>
	);
}

function SidebarPersistenceToggle() {
	const {
		status,
		saving,
		flow,
		begin,
		confirmNative,
		approveDashboard,
		denyDashboard,
		cancel,
		locked,
	} = useAutostart();

	if (!status || status.mechanism === "unsupported") return null;

	const on = status.enabled;
	const view = persistenceView(on, status.health === "degraded");

	return (
		<>
			<button
				type="button"
				className={RAIL_ROW}
				data-on={on ? "true" : "false"}
				disabled={saving || flow.kind !== "idle" || locked}
				aria-pressed={on}
				onClick={() => begin(on ? "disable" : "enable")}
				title={roleLimit("config_admin", view.title)}
			>
				<RailBody
					icon={<PersistenceGlyph tone={view.tone} />}
					title="Persistence"
					state={view.stateText}
					switchOn={on}
				/>
			</button>

			{flow.kind === "native-confirm" && (
				<PersistenceNativeConfirm
					prompt={flow.env.prompt}
					saving={saving}
					onConfirm={confirmNative}
					onCancel={cancel}
				/>
			)}

			{flow.kind === "dashboard-pending" && (
				<PersistenceDashboardPending
					saving={saving}
					onApprove={approveDashboard}
					onDeny={denyDashboard}
				/>
			)}
		</>
	);
}

function SidebarSleepButton() {
	const { active, saving, locked, setEnabled } = useSleepMode();
	const title = active
		? "Sleep at Night is ON — SSG is autonomously guarding this machine. Click to stand down."
		: "One click: SSG autonomously secures your machine from your AI agents. No config needed.";
	return (
		<button
			type="button"
			className={RAIL_ROW}
			data-on={active ? "true" : "false"}
			aria-pressed={active}
			disabled={saving || locked}
			onClick={() => void setEnabled(!active)}
			title={roleLimit("config_admin", title)}
		>
			<RailBody
				icon="🌙"
				title="Sleep at Night"
				state={
					saving
						? "Working…"
						: active
							? "ON · guarding you"
							: "One-click protect"
				}
				switchOn={active}
			/>
		</button>
	);
}

function GuardRailToggle({
	label,
	watching,
	title,
	glyph,
	enabled,
	toggling,
	locked,
	status,
	setEnabled,
}: {
	label: string;
	watching: string;
	title: string;
	glyph: (tone: string) => React.ReactNode;
	enabled: boolean;
	toggling: boolean;
	locked: boolean;
	status: string;
	setEnabled: (next: boolean) => unknown;
}) {
	return (
		<button
			type="button"
			className={RAIL_ROW}
			data-on={enabled ? "true" : "false"}
			aria-pressed={enabled}
			disabled={locked}
			onClick={() => void setEnabled(!enabled)}
			title={roleLimit("config_admin", title)}
		>
			<RailBody
				icon={glyph(guardRailTone(enabled, status))}
				title={label}
				state={guardRailState(toggling, enabled, status, watching)}
				switchOn={enabled}
			/>
		</button>
	);
}

function configGuardGlyph(tone: string): React.ReactNode {
	return (
		<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke={tone} strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
			<path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" />
			<path d="m9 12 2 2 4-4" />
		</svg>
	);
}

function memoryGuardGlyph(tone: string): React.ReactNode {
	return (
		<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke={tone} strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
			<path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" />
			<path d="M12 8v4" />
			<path d="M12 16h.01" />
		</svg>
	);
}

function SidebarConfigGuardToggle() {
	const { enabled, toggling, setEnabled } = useConfigGuardToggle();
	const locked = useRoleDisabled("config_admin", toggling);
	const { status, supported } = useConfigGuardHealth();

	if (!supported) return null;

	const title = enabled
		? "Config Guard is ON — your AI-agent config files are baselined and watched for tampering. Click to turn off."
		: "Config Guard is OFF — turn on to baseline and watch your AI-agent config files for tampering.";

	return (
		<GuardRailToggle
			label="Config Guard"
			watching="config"
			title={title}
			glyph={configGuardGlyph}
			enabled={enabled}
			toggling={toggling}
			locked={locked}
			status={status}
			setEnabled={setEnabled}
		/>
	);
}

function SidebarMemoryGuardToggle() {
	const { enabled, toggling, setEnabled } = useMemoryGuardToggle();
	const { status, supported } = useMemoryGuardHealth();
	const locked = useRoleDisabled("config_admin", toggling);

	if (!supported) return null;

	const title = enabled
		? "Memory Guard is ON — your AI-agent memory files are baselined and watched for tampering. Click to turn off."
		: "Memory Guard is OFF — turn on to baseline and watch your AI-agent memory files for tampering.";

	return (
		<GuardRailToggle
			label="Memory Guard"
			watching="memory"
			title={title}
			glyph={memoryGuardGlyph}
			enabled={enabled}
			toggling={toggling}
			locked={locked}
			status={status}
			setEnabled={setEnabled}
		/>
	);
}

function RuleWriteGlyph({ tone, locked }: { tone: string; locked: boolean }) {
	return (
		<svg
			width="15"
			height="15"
			viewBox="0 0 24 24"
			fill="none"
			stroke={tone}
			strokeWidth="2"
			strokeLinecap="round"
			strokeLinejoin="round"
			aria-hidden="true"
		>
			<rect x="5" y="11" width="14" height="10" rx="2" />
			{locked ? (
				<path d="M8 11V7a4 4 0 0 1 8 0v4" />
			) : (
				<path d="M8 11V7a4 4 0 0 1 7-2.5" />
			)}
		</svg>
	);
}

function SidebarRuleWriteProtectionToggle() {
	const { enforced, loaded, saving, locked, setEnforced } = useRuleWriteProtection();

	const tone = !loaded
		? "var(--ds-text-muted)"
		: enforced
			? DECISION_COLOR.allow
			: DECISION_COLOR.ask;
	const stateText = saving
		? "Working…"
		: !loaded
			? "Checking…"
			: enforced
				? "On · .rules edits blocked"
				: "Off · agents can edit rules";
	const title = enforced
		? "Rule-write protection is ON — AI agents cannot Write/Edit/MultiEdit your .sigmashake/rules/**/*.rules files. Click to turn off while you curate rulesets."
		: "Rule-write protection is OFF — AI agents can currently edit your .rules governance files. Click to turn protection back on.";

	return (
		<button
			type="button"
			className={RAIL_ROW}
			data-on={enforced ? "true" : "false"}
			aria-pressed={enforced}
			disabled={saving || !loaded || locked}
			onClick={() => void setEnforced(!enforced)}
			title={roleLimit("config_admin", title)}
		>
			<RailBody
				icon={<RuleWriteGlyph tone={tone} locked={enforced} />}
				title="Rule-write protection"
				state={stateText}
				switchOn={enforced}
			/>
		</button>
	);
}

function AccountGlyph({ tone }: { tone: string }) {
	return (
		<svg
			width="15"
			height="15"
			viewBox="0 0 24 24"
			fill="none"
			stroke={tone}
			strokeWidth="2"
			strokeLinecap="round"
			strokeLinejoin="round"
			aria-hidden="true"
		>
			<circle cx="12" cy="8" r="4" />
			<path d="M4 21a8 8 0 0 1 16 0" />
		</svg>
	);
}

function AccountSignedInRow({
	pending,
	locked,
	email,
	error,
	onSignOut,
}: {
	pending: "out" | null;
	locked: boolean;
	email: string | null;
	error: string | null;
	onSignOut: () => void;
}) {
	const primary = email ?? "Signed in";
	const busy = pending !== null;
	const errorLine = error ? (
		<p role="alert" className="px-2 text-[12px] text-[var(--ds-text-primary)] border-l-2 border-l-[var(--ds-decision-block)]">
			{error}
		</p>
	) : null;

	return (
		<>
			<button
				type="button"
				className={RAIL_ROW}
				data-on="true"
				disabled={busy || locked}
				onClick={onSignOut}
				title={roleLimit(
					"config_admin",
					accountTitleText(primary),
				)}
			>
				<RailBody
					icon={<AccountGlyph tone={DECISION_COLOR.allow} />}
					title={primary}
					state={accountSecondaryText(pending === "out")}
				/>
			</button>
			{errorLine}
		</>
	);
}

export function SidebarAccountControl() {
	const { signedIn, email, status, signOut, loading, locked } =
		useAuth();
	const [pending, setPending] = useState<"out" | null>(null);
	const [signOutError, setSignOutError] = useState<string | null>(null);
	const firstLoadDone = useRef(false);
	if (!loading || status !== null) firstLoadDone.current = true;

	if (!firstLoadDone.current) return null;

	if (!signedIn) return null;

	return (
		<AccountSignedInRow
			pending={pending}
			locked={locked}
			email={email}
			error={signOutError}
			onSignOut={() => {
				setPending("out");
				setSignOutError(null);
				void signOut()
					.then((failure) => setSignOutError(failure))
					.finally(() => setPending(null));
			}}
		/>
	);
}

function SidebarControls() {
	return (
		<div className="hig-sidebar-cta-group">
			<SidebarSleepButton />
			<SelfProtectButton />
			<SidebarRuleWriteProtectionToggle />
			<SidebarConfigGuardToggle />
			<SidebarMemoryGuardToggle />
			<EnforcementToggle />
			<SidebarPersistenceToggle />
			<SidebarAccountControl />
			<SidebarRecoveryButton />
			<SidebarUninstallButton />
		</div>
	);
}

function RefreshButton() {
	return (
		<IconButton
			variant="secondary"
			size="sm"
			onClick={() => void hardReload()}
			title="Hard refresh — clears cached assets and reloads against the live daemon"
			aria-label="Hard refresh dashboard"
		>
			<svg
				viewBox="0 0 24 24"
				fill="none"
				stroke="currentColor"
				strokeWidth="2"
				strokeLinecap="round"
				strokeLinejoin="round"
				aria-hidden="true"
			>
				<path d="M21 12a9 9 0 1 1-3-6.7" />
				<polyline points="21 3 21 9 15 9" />
			</svg>
		</IconButton>
	);
}

function ActiveAgentChip() {
	const { data } = useFetch<AdaptersResponse>("/api/json/adapters");
	if (!data) return null;
	const active = data.adapters.find((a) => a.active);
	if (!active) return null;
	const isGeneric = active.id === "generic";
	const title = isGeneric
		? "No specific AI client detected — SSG is running in generic adapter mode. Click to wire one up."
		: `Connected agent: ${active.displayName} (${active.vendor}). Click to manage.`;
	return (
		<a
			href="/agents"
			className={CHIP_HIT}
			title={title}
			data-generic={isGeneric ? "true" : "false"}
		>
			<StatusPill tone="idle">{active.displayName}</StatusPill>
		</a>
	);
}

type DashboardRouteKind =
	| "home"
	| "advanced"
	| "unavailable"
	| "not-found";

const ADVANCED_DASHBOARD_PATHS = new Set([
	"/bridge",
	"/graph",
	"/sessions",
	"/terminal",
	"/debug",
	"/rules",
	"/changelog",
	"/spending-limits",
	"/tokenomics",
	"/resource-limits",
	"/audit",
	"/approvals",
	"/network",
	"/firewall",
	"/sandbox",
	"/allowlist",
	"/profile",
	"/backup",
	"/agents",
	"/notifications",
	"/setup",
	"/persistence",
	"/try",
	"/checklist",
	"/config-guard",
	"/memory-guard",
	"/guardrails",
	"/hub/connect",
	"/hub/publish",
	"/hub",
	"/monitor",
	"/observability",
	"/strike",
	"/anomalies",
	"/secrets",
	"/plugins",
	"/publish-plugin",
	"/support",
	"/mono",
]);

function decodedRouteTail(pathname: string, prefix: string): string | null {
	if (!pathname.startsWith(prefix)) return null;
	const encoded = pathname.slice(prefix.length);
	if (!encoded) return null;
	try {
		return decodeURIComponent(encoded) || null;
	} catch {
		return null;
	}
}

function isKnownHubPath(pathname: string): boolean {
	return (
		pathname === "/hub" ||
		(pathname.startsWith("/hub/") && pathname.slice("/hub/".length).length > 0)
	);
}

function dashboardRouteKind(pathname: string): DashboardRouteKind {
	if (pathname === "/") return "home";
	const isSessionDetail = decodedRouteTail(pathname, "/sessions/") !== null;
	const isHubPath = isKnownHubPath(pathname);
	if (
		isUgcGatedWebview() &&
		(isHubPath || pathname === "/publish-plugin" || pathname === "/guardrails")
	) {
		return "unavailable";
	}
	if (
		isSessionDetail ||
		ADVANCED_DASHBOARD_PATHS.has(pathname) ||
		isHubPath ||
		parseAppsPath(pathname) !== null
	) {
		return "advanced";
	}
	return "not-found";
}

function getPage(pathname: string): React.ReactNode {
	for (const resolve of PAGE_RESOLVERS) {
		const page = resolve(pathname);
		if (page !== undefined) return page;
	}
	return <PageNotFound />;
}

function PageNotFound() {
	return (
		<div className="flex flex-col items-center justify-center py-24 text-[var(--ds-text-secondary)]">
			<Eyebrow className="mb-2">Error · 404</Eyebrow>
			<p className="text-sm">Page not found</p>
			<a href="/" className={cn(BANNER_LINK, "mt-4 text-xs")}>
				← Back to dashboard
			</a>
		</div>
	);
}

function homePages(pathname: string): React.ReactNode {
	if (pathname === "/") return <TerminalHomePage />;
	if (pathname === "/bridge") return <CommandBridgePage />;
	if (pathname === "/terminal") return <HomeTerminalShell />;
	if (pathname === "/mono") return <MonoPage />;
	if (pathname === "/graph") return <GraphPage />;
	if (pathname === "/sessions") return <SessionsWorkspace />;
	if (pathname.startsWith("/sessions/")) {
		const key = decodedRouteTail(pathname, "/sessions/");
		if (key) return <SessionsWorkspace sessionKey={key} />;
	}
	return undefined;
}

function governancePages(pathname: string): React.ReactNode {
	if (pathname === "/debug") return <DebugPage />;
	if (pathname === "/rules") return <RulesPage />;
	if (pathname === "/changelog") return <ChangelogPage />;
	if (pathname === "/spending-limits") return <SpendingLimitsPage />;
	if (pathname === "/tokenomics") return <TokenomicsPage />;
	if (pathname === "/resource-limits") return <ResourceLimitsPage />;
	if (pathname === "/audit") return <AuditPage />;
	if (pathname === "/approvals") return <ApprovalsPage />;
	return undefined;
}

function accessPages(pathname: string): React.ReactNode {
	if (pathname === "/network") return <TrustedHostsPage />;
	if (pathname === "/firewall") return <FirewallPage />;
	if (pathname === "/sandbox") return <SandboxPage />;
	if (pathname === "/allowlist") return <AllowlistManager />;
	if (pathname === "/profile") return <ProfilePage />;
	if (pathname === "/backup") return <BackupPage />;
	if (pathname === "/agents") return <AgentsPage />;
	if (pathname === "/notifications") return <NotificationsPage />;
	if (pathname === "/setup") return <SetupStatusPage />;
	return undefined;
}

function protectionPages(pathname: string): React.ReactNode {
	if (pathname === "/persistence") return <PersistencePage />;
	if (pathname === "/try") return <SimulatorPage />;
	if (pathname === "/checklist") return <AgentChecklistPage />;
	if (pathname === "/config-guard") return <ConfigGuardPage />;
	if (pathname === "/memory-guard") return <MemoryGuardPage />;
	return undefined;
}

function hubPages(pathname: string): React.ReactNode {
	if (isUgcGatedWebview() && (isKnownHubPath(pathname) || pathname === "/guardrails")) return null;
	if (pathname === "/guardrails") return <HubPage />;
	if (pathname === "/hub/connect") return <HubConnectPage />;
	if (pathname === "/hub/publish") return <HubPublishPage />;
	if (pathname.startsWith("/hub/")) {
		const id = pathname.slice("/hub/".length);
		if (id) return <HubDetailPage id={id} />;
	}
	if (pathname === "/hub") return <HubPage />;
	return undefined;
}

function toolPages(pathname: string): React.ReactNode {
	if (pathname === "/monitor") return <MonitorPage />;
	if (pathname === "/observability") return <ObservabilityPage />;
	if (pathname === "/strike") return <StrikePage />;
	if (pathname === "/plugins") return <PluginsPage />;
	if (pathname === "/publish-plugin")
		return isUgcGatedWebview() ? null : <PluginPublishPage />;
	if (pathname === "/support") return <SupportPage />;
	return undefined;
}

const PAGE_RESOLVERS: readonly ((pathname: string) => React.ReactNode)[] = [
	homePages,
	governancePages,
	accessPages,
	protectionPages,
	hubPages,
	toolPages,
];

function anomaliesPage(pathname: string): React.ReactNode {
	return pathname === "/anomalies" ? <AnomaliesPage /> : null;
}

function anomaliesTitle(pathname: string): string | null {
	return pathname === "/anomalies" ? "Anomalies" : null;
}

function secretsPage(pathname: string): React.ReactNode {
	return pathname === "/secrets" ? <SecretsPage /> : null;
}

function secretsTitle(pathname: string): string | null {
	return pathname === "/secrets" ? "Secrets" : null;
}

function getPageTitle(pathname: string): string {
	for (const resolve of TITLE_RESOLVERS) {
		const title = resolve(pathname);
		if (title !== undefined) return title;
	}
	return "SigmaShake";
}

function insightsTitles(pathname: string): string | undefined {
	if (pathname === "/") return "Insights";
	if (pathname === "/bridge") return "Command Bridge";
	return undefined;
}

function homeTitles(pathname: string): string | undefined {
	if (pathname === "/terminal") return "Terminal";
	if (pathname === "/mono") return "Mono";
	if (pathname === "/graph") return "Graph";
	if (pathname === "/sessions") return "Sessions";
	if (pathname.startsWith("/sessions/")) return "Session Inspector";
	if (pathname === "/debug") return "Debug";
	if (pathname === "/rules") return "Rules";
	if (pathname === "/changelog") return "Changelog";
	return undefined;
}

function governanceTitles(pathname: string): string | undefined {
	if (pathname === "/spending-limits") return "Spending & Usage Limits";
	if (pathname === "/tokenomics") return "Tokenomics";
	if (pathname === "/resource-limits") return "Process Resource Limits";
	if (pathname === "/audit") return "Audit";
	if (pathname === "/approvals") return "Approvals";
	if (pathname === "/profile") return "Profile";
	if (pathname === "/backup") return "Export & Import";
	return undefined;
}

function protectionTitles(pathname: string): string | undefined {
	if (pathname === "/agents") return "Agents";
	if (pathname === "/notifications") return "Notifications";
	if (pathname === "/setup") return "Setup Status";
	if (pathname === "/persistence") return "Persistence";
	if (pathname === "/try") return "Try It";
	if (pathname === "/checklist") return "AI Agent Checklist";
	if (pathname === "/config-guard") return "Config Guard";
	if (pathname === "/memory-guard") return "Memory Guard";
	if (pathname === "/guardrails") return "Guardrails";
	return undefined;
}

function hubTitles(pathname: string): string | undefined {
	if (pathname === "/hub/connect") return "Connect Hub";
	if (pathname === "/hub/publish") return "Publish to Hub";
	if (pathname.startsWith("/hub/")) return "Hub";
	if (pathname === "/hub") return "Hub";
	if (pathname === "/monitor") return "Monitor";
	if (pathname === "/observability") return "Observability";
	if (pathname === "/strike") return "STRIKE";
	if (pathname === "/plugins") return "Plugins";
	return undefined;
}

function toolTitles(pathname: string): string | undefined {
	if (pathname === "/publish-plugin") return "Publish a Plugin";
	if (pathname === "/support") return "Support & Feedback";
	return undefined;
}

const TITLE_RESOLVERS: readonly ((
	pathname: string,
) => string | undefined)[] = [
	insightsTitles,
	homeTitles,
	governanceTitles,
	protectionTitles,
	hubTitles,
	toolTitles,
];

function renderRoute(pathname: string, chainPage: React.ReactNode): React.ReactNode {
	return anomaliesPage(pathname) ?? secretsPage(pathname) ?? chainPage;
}

function routeTitle(pathname: string): string {
	return anomaliesTitle(pathname) ?? secretsTitle(pathname) ?? getPageTitle(pathname);
}

function UnavailableRouteView({ onGoHome }: { onGoHome: () => void }) {
	return (
		<Card
			role="region"
			size="lg"
			className="mx-auto max-w-xl p-6 text-center"
			aria-labelledby="unavailable-route-title"
		>
			<h2
				id="unavailable-route-title"
				className="m-0 text-lg font-semibold text-[var(--ds-text-primary)]"
			>
				This page isn't available here
			</h2>
			<p className="mx-auto mt-2 max-w-md text-sm leading-relaxed text-[var(--ds-text-secondary)]">
				Home is still ready whenever you want to guide the AI.
			</p>
			<Button variant="primary" className="mt-5 min-h-11" onClick={onGoHome}>
				Back to Home
			</Button>
		</Card>
	);
}

const DOCS_BASE = "https://docs.sigmashake.com";

const DOCS_PAGE_PATHS: Record<string, string> = {
	"/graph": "dashboard",
	"/sessions": "dashboard",
	"/rules": "writing-rules",
	"/spending-limits": "getting-started",
	"/tokenomics": "getting-started",
	"/resource-limits": "getting-started",
	"/audit": "dashboard",
	"/approvals": "autopilot",
	"/profile": "getting-started",
	"/backup": "getting-started",
	"/agents": "adapters",
	"/notifications": "dashboard",
	"/setup": "getting-started",
	"/persistence": "getting-started",
	"/try": "evaluation",
	"/checklist": "writing-rules",
	"/config-guard": "writing-rules",
	"/memory-guard": "writing-rules",
	"/guardrails": "hub",
	"/publish-plugin": "plugins/publishing",
	"/plugins": "plugins/intro",
	"/monitor": "dashboard",
	"/observability": "dashboard",
	"/debug": "debug-page",
};

function docsPathFor(pathname: string): string {
	if (pathname === "/") return "dashboard";
	if (pathname === "/terminal") return "dashboard";
	if (pathname.startsWith("/sessions/")) return "dashboard";
	if (pathname.startsWith("/hub")) return "hub";
	return lookup<string>(DOCS_PAGE_PATHS, pathname, "getting-started");
}

function DocsLink({ pathname }: { pathname: string }) {
	const url = `${DOCS_BASE}/${docsPathFor(pathname)}`;
	const pageTitle = routeTitle(pathname);
	return (
		<a
			href={url}
			target="_blank"
			rel="noopener noreferrer"
			className={`ss-docs-link ${buttonClass({ variant: "outline", size: "sm" })}`}
			title={`Learn how to use ${pageTitle} — opens the SigmaShake docs in a new tab`}
			aria-label={`Open SigmaShake documentation for ${pageTitle}`}
		>
			<svg
				className="shrink-0"
				width="13"
				height="13"
				viewBox="0 0 24 24"
				fill="none"
				stroke="currentColor"
				strokeWidth="1.7"
				strokeLinecap="round"
				strokeLinejoin="round"
				aria-hidden="true"
			>
				<path d="M4 5.5A2.5 2.5 0 0 1 6.5 3H20v14H6.5A2.5 2.5 0 0 0 4 19.5z" />
				<path d="M9 7.5h7M9 11h7" />
			</svg>
			<span className="hidden sm:inline ss-hide-narrow">Docs</span>
		</a>
	);
}

function navigate(path: string) {
	history.pushState(null, "", path);
	window.dispatchEvent(new PopStateEvent("popstate"));
}

declare global {
	interface Window {
		__SSG_DASHBOARD_BASE_PATH__?: string;
	}
}

function readHostBasePathname(): string | null {
	if (typeof window === "undefined") return null;
	const raw = window.__SSG_DASHBOARD_BASE_PATH__;
	return typeof raw === "string" && raw.startsWith("/") ? raw : null;
}

function resolveLegacyPathname(pathname: string): string {
	return resolveHostBasePathname(readHostBasePathname(), pathname);
}

function MultiTabBanner({ count }: { count: number }) {
	const [dismissed, setDismissed] = useState(false);
	if (dismissed || count === 0) return null;
	return (
		<Alert
			tone="warn"
			role="status"
			title={`${count} other ${count === 1 ? "tab" : "tabs"} open.`}
			onDismiss={() => setDismissed(true)}
		>
			Each tab holds a live SSE connection. Browsers limit connections per
			origin — too many tabs will prevent this page from loading. Close other
			tabs to restore full live-update functionality.
		</Alert>
	);
}

function WizardSetupUnavailableView({
	error,
	onRetry,
}: {
	error: string | null;
	onRetry: () => void;
}) {
	const detail = error?.trim() ? error : "wizard-state unavailable";

	return (
		<main
			id={MAIN_CONTENT_ID}
			tabIndex={-1}
			className="wizard-shell"
			data-testid="wizard-setup-unavailable"
			role="alert"
			aria-live="assertive"
		>
			<div className="wizard-container">
				<div className="wizard-brand">
					<span className="wizard-brand-mark">Σ</span>
					<span className="wizard-brand-name">SigmaShake</span>
				</div>
				<section className="wizard-step">
					<div className="wizard-step-header">
						<h2 className="wizard-step-title">Setup state unavailable</h2>
						<p className="wizard-step-subtitle">
							SSG could not verify setup state, so the dashboard is locked
							until the setup check succeeds.
						</p>
					</div>
					<Alert tone="critical" role="group" className="wizard-error">
						Could not load <code className="wizard-code">/api/json/wizard-state</code>:{" "}
						{detail}
					</Alert>
					<Card className="p-4">
						<p className="wizard-field-hint">
							If this keeps failing, restart the local dashboard:
						</p>
						<code className="wizard-code">ssg serve</code>
					</Card>
					<div className="wizard-actions">
						<Button variant="primary" onClick={onRetry}>
							Retry
						</Button>
						<Button variant="outline" onClick={() => void hardReload()}>
							Reload
						</Button>
					</div>
				</section>
			</div>
		</main>
	);
}

export async function softSwapParentSpaAssets(
	spa: SpaUpdatedState,
): Promise<void> {
	if (!isTerminalIslandMounted()) {
		await hardReload();
		return;
	}
	markBundleChanged();
	try {
		const res = await fetch(`/?spaDigest=${encodeURIComponent(spa.digest)}`, {
			cache: "no-store",
			credentials: "same-origin",
		});
		if (!res.ok) return;
		const html = await res.text();
		const doc = new DOMParser().parseFromString(html, "text/html");
		const existingHrefs = new Set(
			Array.from(document.head.querySelectorAll('link[rel="stylesheet"]')).map(
				(el) => (el as HTMLLinkElement).getAttribute("href") ?? "",
			),
		);
		for (const link of Array.from(
			doc.querySelectorAll('link[rel="stylesheet"]'),
		)) {
			const href = link.getAttribute("href");
			if (!href || existingHrefs.has(href)) continue;
			const el = document.createElement("link");
			el.rel = "stylesheet";
			el.href = href;
			document.head.appendChild(el);
			existingHrefs.add(href);
		}
		for (const script of Array.from(
			doc.querySelectorAll('script[type="module"][src]'),
		)) {
			const src = script.getAttribute("src");
			if (!src) continue;
			void import(/* @vite-ignore */ src).catch(() => undefined);
		}
	} catch {
	}
}

export function applyRestartBundleSwap(): void {
	void hardReload();
}

function useSpaUpdatedSoftApply(): void {
	const spa = useSyncExternalStore(
		sseStoreSubscribe,
		() => sseStoreGetSnapshot().spaUpdated,
	);
	useEffect(() => sseStoreRegister(["spa-updated"]), []);
	const appliedDigest = useRef<string | null>(null);
	useEffect(() => {
		if (!spa || spa.digest === appliedDigest.current) return;
		appliedDigest.current = spa.digest;
		void softSwapParentSpaAssets(spa);
	}, [spa]);
}

function StatusExtras({ otherTabCount }: { otherTabCount: number }) {
	return (
		<>
			{otherTabCount > 0 && (
				<Badge
					variant="warning"
					title={`${otherTabCount} other tab${otherTabCount !== 1 ? "s" : ""} open — may cause connection issues`}
				>
					{otherTabCount + 1} tabs
				</Badge>
			)}
			<RoleChip />
		</>
	);
}

function usePluginsManifest(): {
	pluginsSnapshot: SsgPluginsSnapshot;
	manifestState: PluginManifestState;
} {
	const [pluginsSnapshot, setPluginsSnapshot] = useState<SsgPluginsSnapshot>(() =>
		getInitialPluginsSnapshot(),
	);
	const [manifestState, setManifestState] = useState<PluginManifestState>(() =>
		typeof window.__SSG_PLUGINS__ === "object" && window.__SSG_PLUGINS__ !== null
			? "ready"
			: "loading",
	);
	const pluginsRefreshGeneration = useRef(0);
	const pluginsRefreshAbort = useRef<AbortController | null>(null);
	const refreshPluginsManifest = useCallback(() => {
		pluginsRefreshAbort.current?.abort();
		const controller = new AbortController();
		pluginsRefreshAbort.current = controller;
		const generation = ++pluginsRefreshGeneration.current;
		void fetchPluginsManifest(controller.signal)
			.then((snapshot) => {
				if (
					!controller.signal.aborted &&
					generation === pluginsRefreshGeneration.current
				) {
					setPluginsSnapshot(snapshot);
					setManifestState("ready");
				}
			})
			.catch(() => {
				if (!controller.signal.aborted) {
					setManifestState((s) => (s === "ready" ? s : "error"));
				}
			});
	}, []);
	useEffect(() => {
		refreshPluginsManifest();
		window.addEventListener(
			"ssg:plugins-manifest-changed",
			refreshPluginsManifest,
		);
		return () => {
			window.removeEventListener(
				"ssg:plugins-manifest-changed",
				refreshPluginsManifest,
			);
			pluginsRefreshAbort.current?.abort();
		};
	}, [refreshPluginsManifest]);
	return { pluginsSnapshot, manifestState };
}

function useWizardGate() {
	const {
		data: wizardStateData,
		loading: wizardLoading,
		error: wizardError,
		refetch: refetchWizard,
	} = useWizardState();
	const [wizardDone, setWizardDone] = useState(false);
	const wizardSetupGate = resolveWizardSetupGate(
		wizardLoading,
		wizardError,
		wizardStateData,
		wizardDone,
	);
	return {
		wizardStateData,
		wizardError,
		refetchWizard,
		wizardDone,
		setWizardDone,
		wizardSetupGate,
	};
}

function useMainRegion(dashboardPathname: string) {
	const mainRef = useRef<HTMLElement | null>(null);

	useLayoutEffect(() => {
		if (dashboardPathname === "/terminal") return;
		return enterStaggerAfterPaint(mainRef.current);
	}, [dashboardPathname]);

	return { mainRef };
}

function useSleepPeek() {
	const { active: sleepActive } = useSleepMode();
	const [sleepPeek, setSleepPeek] = useState(false);
	useEffect(() => {
		if (!sleepActive) setSleepPeek(false);
	}, [sleepActive]);
	return { sleepActive, sleepPeek, setSleepPeek };
}

function usePopstateSync(wizardDone: boolean, refetchWizard: () => void): void {
	useEffect(() => {
		const handler = () => {
			if (!wizardDone) {
				refetchWizard();
			}
		};
		window.addEventListener("popstate", handler);
		return () => window.removeEventListener("popstate", handler);
	}, [wizardDone, refetchWizard]);
}

type PluginAppView = ReturnType<typeof appsView>;

function describeRoute(
	dashboardPathname: string,
	pluginsSnapshot: SsgPluginsSnapshot,
	manifestState: PluginManifestState,
	search: string,
): { appView: PluginAppView; title: string; routeKind: DashboardRouteKind } {
	const appView = appsView(
		dashboardPathname,
		pluginsSnapshot,
		manifestState,
		search,
	);
	const title =
		appView?.kind === "app"
			? `# ${appView.label}`
			: routeTitle(dashboardPathname);
	const routeKind =
		appView?.kind === "not-found"
			? "not-found"
			: dashboardRouteKind(dashboardPathname);
	return { appView, title, routeKind };
}

interface AppShellProps {
	dashboardPathname: string;
	navSections: ReturnType<typeof getNavSections>;
	isTerminal: boolean;
	sidebarOpen: boolean;
	setSidebarOpen: React.Dispatch<React.SetStateAction<boolean>>;
	title: string;
	otherTabCount: number;
	paletteItems: readonly PaletteItem[];
	sleepActive: boolean;
	sleepPeek: boolean;
	onSleepOpen: () => void;
	routeKind: DashboardRouteKind;
	appView: PluginAppView;
	mainRef: React.RefObject<HTMLElement | null>;
	search: string;
	routePending: boolean;
}

function AppShell({
	dashboardPathname,
	navSections,
	isTerminal,
	sidebarOpen,
	setSidebarOpen,
	title,
	otherTabCount,
	paletteItems,
	sleepActive,
	sleepPeek,
	onSleepOpen,
	routeKind,
	appView,
	mainRef,
	search,
	routePending,
}: AppShellProps) {
	return (
		<ShellFrame
			pathname={dashboardPathname}
			sections={navSections}
			terminal={isTerminal}
			navOpen={sidebarOpen}
			onNavOpenChange={setSidebarOpen}
			onNavigate={navigate}
			controls={<SidebarControls />}
			topbar={
				isTerminal ? null : (
					<Topbar
						title={title}
						topic={headerTopic(navSections, dashboardPathname)}
						navOpen={sidebarOpen}
						navToggleLabel="Toggle sidebar"
						onToggleNav={() => setSidebarOpen((open) => !open)}
						start={
							<>
								<TutorialLauncher pathname={dashboardPathname} />
								<DocsLink pathname={dashboardPathname} />
							</>
						}
						end={
							<div className="hig-toolbar-controls hidden md:flex">
								<SelfProtectToggle />
								<AskModeToggle />
								<RefreshButton />
							</div>
						}
					/>
				)
			}
			status={
				<>
					<StatusExtras otherTabCount={otherTabCount} />
					<SseStatusChip />
					<ModePill />
					<ActiveAgentChip />
					<DaemonIndicator />
					<ConfigGuardHealthChip />
					<MemoryGuardHealthChip />
				</>
			}
			settings={
				<>
					<BannerToggle />
					<McpIndicator />
					<ThemeControl />
					<DensityControl />
					<FontSizeControl />
				</>
			}
		>
			<ShellOverlays
				isTerminal={isTerminal}
				paletteItems={paletteItems}
				sleepActive={sleepActive}
				sleepPeek={sleepPeek}
				onSleepOpen={onSleepOpen}
			/>
			<BannerStack otherTabCount={otherTabCount} />
			<ShellMain
				dashboardPathname={dashboardPathname}
				routeKind={routeKind}
				appView={appView}
				isTerminal={isTerminal}
				mainRef={mainRef}
				sidebarOpen={sidebarOpen}
				setSidebarOpen={setSidebarOpen}
				urlSearch={search}
				routePending={routePending}
			/>
		</ShellFrame>
	);
}

function ShellOverlays({
	isTerminal,
	paletteItems,
	sleepActive,
	sleepPeek,
	onSleepOpen,
}: {
	isTerminal: boolean;
	paletteItems: readonly PaletteItem[];
	sleepActive: boolean;
	sleepPeek: boolean;
	onSleepOpen: () => void;
}) {
	return (
		<>
			<CommandPalette items={paletteItems} interactive />
			<RoleToastHost />
			{!isMASWebview() && !isTerminal && <VoiceNavigator />}
			{sleepActive && sleepPeek && (
				<SleepActiveBanner onOpen={onSleepOpen} />
			)}
		</>
	);
}

function BannerStack({ otherTabCount }: { otherTabCount: number }) {
	return (
		<div className="hig-banner-stack">
			<OssNoticeBanner />
			<DesktopUpdateBanner />
			<SsgUpdateBanner />
			<JudgeDownBanner />
			<ModeBanner />
			<MultiTabBanner count={otherTabCount} />
			<AuditDegradedBanner />
		</div>
	);
}

function mainClassName(isTerminal: boolean): string {
	const voiceDock = !isMASWebview() && !isTerminal;
	if (isTerminal) return "hig-content hig-content--home flex p-0";
	if (voiceDock) {
		return "hig-content hig-content--voice-dock py-6 pl-6 pr-6 md:pr-20";
	}
	return "hig-content px-6 py-6";
}

function ProjectTabSlot({ dashboardPathname }: { dashboardPathname: string }) {
	return (
		<>
			{(dashboardPathname === "/" ||
				dashboardPathname === "/bridge" ||
				dashboardPathname === "/graph" ||
				dashboardPathname === "/sessions" ||
				dashboardPathname.startsWith("/sessions/") ||
				dashboardPathname === "/audit") && <ProjectTabBar />}
		</>
	);
}

function pluginRouteView(
	appView: PluginAppView,
	dashboardPathname: string,
): React.ReactNode {
	return appView?.kind === "app" ? (
		<PluginAppPage
			pluginId={appView.id}
			label={appView.label}
			pathname={dashboardPathname}
		/>
	) : appView?.kind === "loading" || appView?.kind === "error" ? (
		<PluginAppStatus state={appView.kind} />
	) : null;
}

function TerminalOrPage({
	isTerminal,
	sidebarOpen,
	setSidebarOpen,
	renderPage,
}: {
	isTerminal: boolean;
	sidebarOpen: boolean;
	setSidebarOpen: React.Dispatch<React.SetStateAction<boolean>>;
	renderPage: () => React.ReactNode;
}) {
	if (!isTerminal) return <>{renderPage()}</>;
	return (
		<HomeTerminalShell
			sidebarOpen={sidebarOpen}
			onToggleSidebar={() => setSidebarOpen((open) => !open)}
		/>
	);
}

function RoutePendingBar({ routePending }: { routePending: boolean }) {
	return (
		<>
			{routePending && (
				<div
					aria-hidden="true"
					className="pointer-events-none fixed inset-x-0 top-0 z-50 h-0.5 opacity-100 transition-opacity delay-[120ms] duration-150 starting:opacity-0"
				>
					<div className="h-full animate-pulse bg-[var(--ss-brand)] motion-reduce:animate-none" />
				</div>
			)}
		</>
	);
}

function ShellMain({
	dashboardPathname,
	routeKind,
	appView,
	isTerminal,
	mainRef,
	sidebarOpen,
	setSidebarOpen,
	urlSearch: search,
	routePending,
}: {
	dashboardPathname: string;
	routeKind: DashboardRouteKind;
	appView: PluginAppView;
	isTerminal: boolean;
	mainRef: React.RefObject<HTMLElement | null>;
	sidebarOpen: boolean;
	setSidebarOpen: React.Dispatch<React.SetStateAction<boolean>>;
	urlSearch: string;
	routePending: boolean;
}) {
	useRevealKick();
	const pluginView = pluginRouteView(appView, dashboardPathname);
	return (
		<>
			<ProjectTabSlot dashboardPathname={dashboardPathname} />
			<RoutePendingBar routePending={routePending} />
			<main
				id={MAIN_CONTENT_ID}
				ref={mainRef}
				aria-busy={routePending}
				tabIndex={-1}
				className={mainClassName(isTerminal)}
			>
				<RouteBoundary resetKey={dashboardPathname}>
					<Suspense fallback={<RouteFallback />}>
						{routeKind === "unavailable" ? (
							<UnavailableRouteView onGoHome={() => navigate("/")} />
						) : pluginView !== null ? (
							pluginView
						) : (
							<TerminalOrPage
								isTerminal={isTerminal}
								sidebarOpen={sidebarOpen}
								setSidebarOpen={setSidebarOpen}
								renderPage={() => (
									<StableRoute
										pathname={dashboardPathname}
										search={search}
										render={() =>
											renderRoute(dashboardPathname, getPage(dashboardPathname))
										}
									/>
								)}
							/>
						)}
					</Suspense>
				</RouteBoundary>
			</main>
		</>
	);
}

export function App() {
	const {
		pathname,
		search,
		pending: routePending,
	} = useRouteTransition(resolveLegacyPathname);
	const [sidebarOpen, setSidebarOpen] = useState(false);
	const { otherTabCount } = useTabGuard();
	useDaemonRestartReload(applyRestartBundleSwap);
	useSpaUpdatedSoftApply();
	usePendingAskNotify();
	usePerfMonitor();
	const { pluginsSnapshot, manifestState } = usePluginsManifest();
	const navSections = getNavSections(pluginsSnapshot);
	const paletteItems = visiblePaletteItems(NAV_ITEMS);

	const {
		wizardStateData,
		wizardError,
		refetchWizard,
		wizardDone,
		setWizardDone,
		wizardSetupGate,
	} = useWizardGate();
	const gateActive = wizardSetupGate === "active";
	const dashboardPathname = resolveDashboardPathname(pathname, gateActive);
	const { appView, title, routeKind } = describeRoute(
		dashboardPathname,
		pluginsSnapshot,
		manifestState,
		search,
	);
	const isGraphEmbed = isGraphEmbedRequest(dashboardPathname, search);
	const isTerminal = dashboardPathname === "/terminal";
	const { mainRef } = useMainRegion(dashboardPathname);

	function handleWizardDone() {
		setWizardDone(true);
		refetchWizard();
	}

	const { sleepActive, sleepPeek, setSleepPeek } = useSleepPeek();
	usePopstateSync(wizardDone, refetchWizard);

	useEffect(() => installLinkRouting(navigate), []);
	useEffect(() => installIntentPrefetch(chunkForPath), []);
	useEffect(() => setRequestChunkLoader(chunkForRequest), []);
	useEffect(() => installHistoryKeys(), []);

	if (isGraphEmbed) {
		return (
			<RouteBoundary>
				<Suspense fallback={null}>
					<GraphPage />
				</Suspense>
			</RouteBoundary>
		);
	}

	if (wizardSetupGate === "unavailable") {
		return (
			<WizardSetupUnavailableView
				error={wizardError}
				onRetry={refetchWizard}
			/>
		);
	}

	if (sleepActive && !sleepPeek) {
		return <SleepAtNightView onMinimize={() => setSleepPeek(true)} />;
	}

	if (gateActive && wizardStateData !== null) {
		return <WizardPage wizardState={wizardStateData} onDone={handleWizardDone} />;
	}

	return (
		<AppShell
			dashboardPathname={dashboardPathname}
			navSections={navSections}
			isTerminal={isTerminal}
			sidebarOpen={sidebarOpen}
			setSidebarOpen={setSidebarOpen}
			title={title}
			otherTabCount={otherTabCount}
			paletteItems={paletteItems}
			sleepActive={sleepActive}
			sleepPeek={sleepPeek}
			onSleepOpen={() => setSleepPeek(false)}
			routeKind={routeKind}
			appView={appView}
			mainRef={mainRef}
			search={search}
			routePending={routePending}
		/>
	);
}
