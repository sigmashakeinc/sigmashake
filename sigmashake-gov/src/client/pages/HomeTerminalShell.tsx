import {
	memo,
	useCallback,
	useEffect,
	useLayoutEffect,
	useMemo,
	useRef,
	useState,
	type Dispatch,
	type DragEvent,
	type KeyboardEvent,
	type PointerEvent,
	type ReactNode,
	type RefObject,
	type SetStateAction,
} from "react";
import { createPortal } from "react-dom";
import { ElectricBorder, Noise } from "../components/bits";
import {navigate} from "../lib/commands";
import {csrfHeaders} from "../lib/csrf";
import {after} from "../lib/timers";
import {openFirstPaneGate, useFirstPaneUsable} from "../lib/bootGate";
import {BACKGROUND_HEADER} from "../lib/whoami";
import {setNeedsInputCount} from "../lib/needs-input-store";
import {useTabGuard} from "../hooks/useTabGuard";
import {
	TERMINAL_ISLAND_ID,
} from "../hooks/useDaemonRestartReload";
import { SESSION_DEEP_LINK_ID_PATTERN } from "../terminal/sessionChooser";
import { startVisiblePoll } from "../terminal/visiblePoll";
import { parseNeedsInput } from "../terminal/needsInputBridge";
import {
	parseTerminalIdle,
	recordTerminalIdle,
	resetTerminalIdle,
} from "../terminal/terminalIdleBridge";
import { ClaudeUsageBar, ClaudeUsageBarView } from "../terminal/ClaudeUsageBar";
import { useHostStatusPills } from "../terminal/HostStatusBar";
import {
	acceptPaneTitle,
	clearPaneTitles,
	noteFrameLoad,
	parsePaneTitle,
	type PaneTitleMessage,
} from "../terminal/paneTitles";
import { WatchdogChip } from "../terminal/WatchdogChip";
import {
	OverflowMenu,
	parseOverflowWireItems,
	type OverflowMenuItem,
	type OverflowWireItem,
} from "../terminal/OverflowMenu";
import type { AnchorRect } from "../terminal/contextMenuPosition";
import { attachPathMessage, focusHoldMessage, focusedSessionMessage, focusSessionMessage } from "../terminal/shellCapture";
import { layoutJsonWithPersona, parseLayoutJson } from "../terminal/chrome/sidePaneLayout";
import { TERMINAL_PERSONA_FEATURE_ID, useBuiltinFeatures } from "../hooks/useBuiltinFeatures";
import {
	loadUiPrefs,
	parentUiPrefsStorage,
	parseUiPrefsChanged,
	saveUiPrefChange,
	uiPrefsMessage,
	type UiPrefChange,
} from "../terminal/uiPrefsBridge";
import { BAR_BTN, useShellBarTools } from "./ShellBarTools";
import { useBarMotion } from "./barMotion";
import {
	BAR_LABELS,
	BAR_LAYOUT_PREF_KEY,
	BAR_METRIC_IDS,
	acrossTarget,
	barHoldsPlace,
	barName,
	decideClick,
	decideKey,
	defaultBarLayout,
	hasModifier,
	dropSide,
	editOffWords,
	handleKey,
	moveBarItemTo,
	moveWords,
	placeBar,
	readStoredLayout,
	refusalWords,
	rowOf,
	stepTarget,
	type BarHold,
	type BarKind,
	type BarLayout,
	type BarRowId,
	type BarSide,
	type BarStored,
} from "./barLayout";
import { loadPrefs, putPrefs } from "../terminal/prefsClient";
import { usePersonaVoiceHost } from "./usePersonaVoiceHost";
import { Button } from "../components/ui/button";
import { RuleInboxPopup } from "../components/RuleInboxPopup";
import { InboxButton } from "../components/rule-inbox/InboxButton";
import {
	visibleMetricChips,
	type MetricChipAction,
} from "../terminal/TerminalHeader";
import {
	useFactoryMetrics,
	type FactoryMetricInputs,
} from "../terminal/useFactoryMetrics";
import { LivingGraphCanvas } from "../components/graph/living/LivingGraphCanvas";
import {
	GRAPH_DOCKS,
	dockFromDropPoint,
	dropZoneStyle,
	graphDockAxis,
	graphDockFromArrow,
	graphDockLabel,
	graphDockSpan,
	graphMainFlexDirection,
	graphPanelDockStyle,
	graphPanelNudgeDirection,
	graphPanelSizeFromPointer,
	graphSplitterGrabOffset,
	graphSplitterOrientation,
	graphSplitterStyle,
	loadGraphDock,
	saveGraphDock,
	type GraphDock,
	type GraphDockRect,
} from "./terminal-graph-dock";
import type { LivingNode } from "../components/graph/living/living-graph-model";
import { livingFeedSettled } from "../components/graph/living/living-render";
import {
	type LivingFeedState,
	useLivingFeed,
} from "../components/graph/living/useLivingFeed";
import { useSseEvents } from "../hooks/useSseEvents";
import { ae86ControlButtons } from "../components/Ae86PushRun";
import { useStarshipLaunch } from "../components/StarshipLaunch";
import {
	parseAe86Play,
	parseAe86PrefSet,
	parseAe86PrefsRequest,
	type Ae86PrefChange,
} from "../terminal/ae86PrefsBridge";
import {useAe86ShellBridge, type Ae86ShellHandlers} from "../terminal/ae86ShellBridge";
import {
	detectDesktopHost,
	isDesktopHostTranslucent,
	notifyDesktopWindowOpacity,
	syncGlassMarker,
	type DesktopHostKind,
	type EngineMarkerRoot,
} from "../terminal/desktopHost";

export const RuleInboxPopupMemo = memo(RuleInboxPopup);

const DAEMON_HEALTH_TIMEOUT_MS = 8000;
const LEGACY_MIGRATION_TIMEOUT_MS = 4000;
const TERMINAL_PAINT_NUDGE_DELAYS_MS = [250, 1000, 2500, 5000, 10000] as const;
export const HEALTH_RETRY_INTERVAL_MS = 4000;
export const HEALTH_RETRY_MAX_INTERVAL_MS = 30000;
const GOVERNANCE_BADGE_REPROBE_INTERVAL_MS = 60000;

export function healthRetryDelayMs(failures: number): number {
	const count = Number.isFinite(failures) ? Math.max(0, Math.floor(failures)) : 0;
	return Math.min(HEALTH_RETRY_INTERVAL_MS * 2 ** Math.min(count, 16), HEALTH_RETRY_MAX_INTERVAL_MS);
}

type DaemonHealth = "checking" | "reachable" | "unreachable";

export function formatLocalClock(date: Date): string {
	const hours = date.getHours();
	const pad = (n: number) => String(n).padStart(2, "0");
	const day = `${pad(date.getMonth() + 1)}-${pad(date.getDate())}-${date.getFullYear()}`;
	return `${day} ${hours % 12 === 0 ? 12 : hours % 12}:${pad(date.getMinutes())} ${hours < 12 ? "AM" : "PM"}`;
}

export function parseTerminalSessionParam(search: string): string | null {
	const raw = new URLSearchParams(search).get("session");
	return raw !== null && SESSION_DEEP_LINK_ID_PATTERN.test(raw) ? raw : null;
}

export const TERMINAL_FOCUS_ID_PATTERN = /^[0-9a-f]{16}$/;

export function parseTerminalFocusParam(search: string): string | null {
	const raw = new URLSearchParams(search).get("focus");
	return raw !== null && TERMINAL_FOCUS_ID_PATTERN.test(raw) ? raw : null;
}

export function searchWithoutFocusParam(search: string): string {
	const params = new URLSearchParams(search);
	params.delete("focus");
	const rest = params.toString();
	return rest === "" ? "" : `?${rest}`;
}

export function buildTerminalIframeSrc(search: string): string {
	const sessionId = parseTerminalSessionParam(search) ?? parseTerminalFocusParam(search);
	return sessionId
		? `/plugins/terminal/?session=${encodeURIComponent(sessionId)}`
		: "/plugins/terminal/";
}

export type ShellUiAction =
	| "help"
	| "command-palette"
	| "overflow"
	| "leader"
	| "sessions"
	| "workspaces";


export function resolveMetricChipAction(
	action: MetricChipAction,
): {kind: "nav"; path: string} | {kind: "shell-ui"; action: ShellUiAction} {
	if (action.kind === "nav") {
		return {kind: "nav", path: action.path};
	}
	return {kind: "shell-ui", action: action.itemId};
}


const GRAPH_SIGNAL_EVENTS = [
	"counters-updated",
	"activity-updated",
	"eval-burst",
];

export type TerminalGraphMode = "off" | "panel" | "bg";
const TERMINAL_GRAPH_MODE_KEY = "ssg.terminal.graphMode.v1";
export const TERMINAL_GRAPH_PANEL_WIDTH_KEY =
	"ssg.terminal.graphPanelWidthPx.v1";
export const GRAPH_PANEL_MIN_WIDTH_PX = 160;
export const GRAPH_PANEL_MAX_FRACTION = 0.7;
export const GRAPH_PANEL_DEFAULT_FRACTION = 0.38;
export const GRAPH_PANEL_NUDGE_PX = 16;

export interface StorageStringReader {
	getItem(key: string): string | null;
}

export interface StorageStringWriter extends StorageStringReader {
	setItem(key: string, value: string): void;
}

export function clampGraphPanelWidthPx(
	widthPx: number,
	mainWidthPx: number,
): number {
	if (!Number.isFinite(widthPx) || !Number.isFinite(mainWidthPx) || mainWidthPx <= 0) {
		return GRAPH_PANEL_MIN_WIDTH_PX;
	}
	const maxPx = Math.floor(mainWidthPx * GRAPH_PANEL_MAX_FRACTION);
	if (maxPx < GRAPH_PANEL_MIN_WIDTH_PX) {
		return Math.max(0, maxPx);
	}
	return Math.min(maxPx, Math.max(GRAPH_PANEL_MIN_WIDTH_PX, Math.round(widthPx)));
}

export function loadGraphPanelWidthPx(
	storage: StorageStringReader | null,
): number | null {
	if (storage === null) return null;
	try {
		const raw = storage.getItem(TERMINAL_GRAPH_PANEL_WIDTH_KEY);
		if (raw === null || raw === "") return null;
		const n = Number(raw);
		if (!Number.isFinite(n) || n <= 0) return null;
		return Math.round(n);
	} catch {
		return null;
	}
}

export function clearGraphPanelWidthPx(
	storage: {removeItem(key: string): void} | null,
): void {
	if (storage === null) return;
	try {
		storage.removeItem(TERMINAL_GRAPH_PANEL_WIDTH_KEY);
	} catch {
	}
}

export function saveGraphPanelWidthPx(
	storage: StorageStringWriter | null,
	widthPx: number,
): void {
	if (storage === null) return;
	try {
		storage.setItem(TERMINAL_GRAPH_PANEL_WIDTH_KEY, String(Math.round(widthPx)));
	} catch {
	}
}

export function graphPanelWidthStyle(
	widthPx: number | null,
): {flex: string; width: string; maxWidth: string; minWidth: string} | undefined {
	if (widthPx === null) return undefined;
	const px = `${Math.round(widthPx)}px`;
	return {flex: `0 0 ${px}`, width: px, maxWidth: px, minWidth: px};
}

export function nudgeGraphPanelWidthPx(
	currentPx: number | null,
	mainWidthPx: number,
	direction: -1 | 1,
	stepPx: number = GRAPH_PANEL_NUDGE_PX,
): number {
	const base =
		currentPx ?? Math.round(mainWidthPx * GRAPH_PANEL_DEFAULT_FRACTION);
	return clampGraphPanelWidthPx(base + direction * stepPx, mainWidthPx);
}

export const TERMINAL_IFRAME_COMPOSITING = {
	colorScheme: "dark",
	opacity: "0.999",
} as const;

export function applyTerminalIframeCompositingPin(
	style:
		| {opacity: string; colorScheme?: string}
		| Pick<CSSStyleDeclaration, "opacity" | "colorScheme">,
): void {
	style.opacity = TERMINAL_IFRAME_COMPOSITING.opacity;
	if ("colorScheme" in style) {
		style.colorScheme = TERMINAL_IFRAME_COMPOSITING.colorScheme;
	}
}

export function isGraphPanelActive(mode: TerminalGraphMode): boolean {
	return mode === "panel";
}

export function nextTerminalGraphModeOnPanelToggle(
	mode: TerminalGraphMode,
): TerminalGraphMode {
	return mode === "panel" ? "off" : "panel";
}

export function iframeColorSchemeForGraphMode(
	_mode: TerminalGraphMode,
): "dark" {
	return TERMINAL_IFRAME_COMPOSITING.colorScheme;
}

export function shouldRearmPaintNudgeOnGraphModeChange(
	iframeMounted: boolean,
): boolean {
	return iframeMounted;
}

export function shouldKeepTerminalIframeMounted(
	migrationSettled: boolean,
): boolean {
	return migrationSettled;
}

export const TERMINAL_ISLAND_MOUNTED_ATTR = "mounted";

export function setTerminalIslandMountedFlag(
	island: HTMLElement | null,
	mounted: boolean,
): void {
	if (island === null) return;
	if (mounted) {
		island.setAttribute("data-ssg-terminal-island", TERMINAL_ISLAND_MOUNTED_ATTR);
	} else {
		island.removeAttribute("data-ssg-terminal-island");
	}
}

export function terminalIslandLayoutStyle(rect: DOMRectReadOnly): {
	position: "fixed";
	top: string;
	left: string;
	width: string;
	height: string;
	zIndex: string;
	display: string;
	margin: string;
	padding: string;
	overflow: string;
	pointerEvents: string;
	colorScheme: string;
} {
	return {
		position: "fixed",
		top: `${rect.top}px`,
		left: `${rect.left}px`,
		width: `${rect.width}px`,
		height: `${rect.height}px`,
		zIndex: "1",
		display: "block",
		margin: "0",
		padding: "0",
		overflow: "hidden",
		pointerEvents: "auto",
		colorScheme: TERMINAL_IFRAME_COMPOSITING.colorScheme,
	};
}

function loadTerminalGraphMode(): TerminalGraphMode {
	if (typeof window === "undefined") return "off";
	try {
		const v = window.localStorage.getItem(TERMINAL_GRAPH_MODE_KEY);
		if (v === "panel" || v === "bg") return v;
	} catch {
	}
	return "off";
}

export function normalizeColorScheme(raw: string): "light" | "dark" {
	return raw === "light" ? "light" : "dark";
}

function resolveParentColorScheme(): "light" | "dark" {
	try {
		return normalizeColorScheme(getComputedStyle(document.documentElement).colorScheme);
	} catch {
		return "dark";
	}
}

function graphFeedNote(feed: LivingFeedState): string | null {
	if (feed.status === "locked") {
		return feed.message ?? "The live graph feed is not available. Check that you are signed in.";
	}
	if (feed.status === "error" && feed.message) return `feed: ${feed.message}`;
	return null;
}

export const TERMINAL_NAV_PATHS = {
	"audit-block": "/audit?decision=block",
	"audit-ask": "/audit?decision=ask",
	agents: "/agents",
} as const;

export const LIVING_QUALITY_ATTR = "data-living-quality";

interface QualityRoot {
	querySelector(selector: string): {getAttribute(name: string): string | null} | null;
}
interface QualityObserver {
	observe(target: never, options: object): void;
	disconnect(): void;
}

const LIVING_HOST_SELECTOR =
	".home-terminal-shell-graph-panel, .home-terminal-shell-graph-bg";

export function readLivingQualityLevel(root: QualityRoot): number | null {
	const raw = root.querySelector(`[${LIVING_QUALITY_ATTR}]`)?.getAttribute(LIVING_QUALITY_ATTR);
	if (raw === null || raw === undefined || !/^[0-4]$/.test(raw)) return null;
	return Number(raw);
}

export function observeLivingQuality(
	root: QualityRoot & object,
	onLevel: (level: number | null) => void,
	makeObserver: (callback: () => void) => QualityObserver,
): () => void {
	let last: number | null = null;
	const check = () => {
		const level = readLivingQualityLevel(root);
		if (level === last) return;
		last = level;
		onLevel(level);
	};
	const observer = makeObserver(check);
	observer.observe(root as never, {
		subtree: true,
		childList: true,
		attributes: true,
		attributeFilter: [LIVING_QUALITY_ATTR],
	});
	check();
	return () => observer.disconnect();
}

export type ParsedTerminalMessage =
	| {source: "ssg-terminal"; type: "exit-focus"}
	| {source: "ssg-terminal"; type: "ui-prefs-request"}
	| ({source: "ssg-terminal"; type: "ui-prefs-changed"} & UiPrefChange)
	| ({source: "ssg-terminal"; type: "ae86-pref-set"} & Ae86PrefChange)
	| {source: "ssg-terminal"; type: "ae86-prefs-request"}
	| {source: "ssg-terminal"; type: "ae86-play"}
	| {source: "ssg-terminal"; type: "desktop-host-request"}
	| {source: "ssg-terminal"; type: "living-quality-request"}
	| {source: "ssg-terminal"; type: "focus-hold-request"}
	| {source: "ssg-terminal"; type: "first-pane-usable"}
	| {source: "ssg-terminal"; type: "focused-session"; id: string | null}
	| {source: "ssg-terminal"; type: "needs-input"; count: number}
	| {source: "ssg-terminal"; type: "idle-state"; busy: boolean; inputQuietMs: number}
	| {source: "ssg-terminal"; type: "overflow-items"; items: OverflowWireItem[]}
	| PaneTitleMessage
	| {
			source: "ssg-terminal";
			type: "nav";
			dest: keyof typeof TERMINAL_NAV_PATHS;
	  }
	| {
			source: "ssg-terminal";
			type: "glass";
			active: boolean;
	  }
	| {
			source: "ssg-terminal";
			type: "glass-opacity";
			opacity: number;
	  };

function parseOverflowItemsMessage(
	message: Record<string, unknown>,
): ParsedTerminalMessage | null {
	if (Object.keys(message).length !== 3) return null;
	const items = parseOverflowWireItems(message.items);
	return items === null
		? null
		: {source: "ssg-terminal", type: "overflow-items", items};
}

const BRIDGE_PARSERS: Readonly<
	Record<string, (message: Record<string, unknown>) => ParsedTerminalMessage | null>
> = {
	"ui-prefs-changed": parseUiPrefsChanged,
	"ae86-pref-set": parseAe86PrefSet,
	"ae86-prefs-request": parseAe86PrefsRequest,
	"ae86-play": parseAe86Play,
	"needs-input": parseNeedsInput,
	"idle-state": parseTerminalIdle,
	"overflow-items": parseOverflowItemsMessage,
	"pane-title": parsePaneTitle,
};

function parseBridgeMessage(
	message: Record<string, unknown>,
): ParsedTerminalMessage | null {
	const type = message.type;
	if (message.source !== "ssg-terminal" || typeof type !== "string") return null;
	if (!Object.hasOwn(BRIDGE_PARSERS, type)) return null;
	return BRIDGE_PARSERS[type]?.(message) ?? null;
}

function trustedPayload(
	data: unknown,
	origin: string,
	source: MessageEventSource | null,
	iframeWindow: Window | null,
): Record<string, unknown> | null {
	if (iframeWindow === null || source !== iframeWindow) return null;
	if (origin !== "null") return null;
	if (!data || typeof data !== "object" || Array.isArray(data)) return null;
	return data as Record<string, unknown>;
}

function parseExitFocus(
	message: Record<string, unknown>,
	keys: string[],
): ParsedTerminalMessage | null {
	if (
		keys.length === 2 &&
		message.source === "ssg-terminal" &&
		message.type === "exit-focus"
	) {
		return {source: "ssg-terminal", type: "exit-focus"};
	}
	return null;
}

const BARE_REQUEST_TYPES: ReadonlySet<unknown> = new Set([
	"ui-prefs-request",
	"desktop-host-request",
	"living-quality-request",
	"focus-hold-request",
	"first-pane-usable",
]);

function parseBareRequest(
	message: Record<string, unknown>,
	keys: string[],
): ParsedTerminalMessage | null {
	if (keys.length !== 2 || message.source !== "ssg-terminal") return null;
	if (!BARE_REQUEST_TYPES.has(message.type)) return null;
	return {source: "ssg-terminal", type: message.type} as ParsedTerminalMessage;
}

function parseFlatMessage(
	message: Record<string, unknown>,
	keys: string[],
): ParsedTerminalMessage | null {
	return (
		parseExitFocus(message, keys) ??
		parseBareRequest(message, keys) ??
		parseBridgeMessage(message)
	);
}

function isFocusedSessionId(value: unknown): value is string {
	return typeof value === "string" && focusedSessionMessage(value) !== null;
}

function parseFocusedSession(message: Record<string, unknown>): ParsedTerminalMessage | null {
	if (message.type !== "focused-session") return null;
	if (message.id === null || isFocusedSessionId(message.id)) {
		return {source: "ssg-terminal", type: "focused-session", id: message.id};
	}
	return null;
}

function isUnitInterval(value: unknown): value is number {
	return (
		typeof value === "number" && isFinite(value) && value >= 0 && value <= 1
	);
}

function parseValueMessage(
	message: Record<string, unknown>,
	keys: string[],
): ParsedTerminalMessage | null {
	if (keys.length !== 3 || message.source !== "ssg-terminal") return null;
	const focused = parseFocusedSession(message);
	if (focused !== null) return focused;
	if (message.type === "glass" && typeof message.active === "boolean") {
		return {source: "ssg-terminal", type: "glass", active: message.active};
	}
	if (message.type === "glass-opacity" && isUnitInterval(message.opacity)) {
		return {source: "ssg-terminal", type: "glass-opacity", opacity: message.opacity};
	}
	return null;
}

export function parseTerminalMessage(
	data: unknown,
	origin: string,
	source: MessageEventSource | null,
	iframeWindow: Window | null,
): ParsedTerminalMessage | null {
	const message = trustedPayload(data, origin, source, iframeWindow);
	if (message === null) return null;
	const keys = Object.keys(message);
	const known = parseFlatMessage(message, keys) ?? parseValueMessage(message, keys);
	if (known !== null) return known;
	if (
		keys.length === 3 &&
		message.source === "ssg-terminal" &&
		message.type === "nav" &&
		typeof message.dest === "string" &&
		Object.hasOwn(TERMINAL_NAV_PATHS, message.dest)
	) {
		return {
			source: "ssg-terminal",
			type: "nav",
			dest: message.dest as keyof typeof TERMINAL_NAV_PATHS,
		};
	}
	return null;
}

const LEGACY_WIZARD_DONE_FLAG = "ssg-terminal-kb-wizard-done";

export interface LegacyWizardFlagReader {
	getItem(key: string): string | null;
}

export async function migrateLegacyWizardPrefs(
	storage: LegacyWizardFlagReader | null,
	fetchImpl: typeof fetch = fetch,
): Promise<void> {
	try {
		if (storage === null) return;
		if (storage.getItem(LEGACY_WIZARD_DONE_FLAG) === null) return;
		await fetchImpl("/api/terminal/prefs", {
			method: "PUT",
			headers: {
				"Content-Type": "application/json",
				[BACKGROUND_HEADER]: "1",
				...csrfHeaders(),
			},
			body: JSON.stringify({
				wizard_done: true,
				legacy_wizard_migrated: true,
			}),
			signal: AbortSignal.timeout(LEGACY_MIGRATION_TIMEOUT_MS),
		});
	} catch {
	}
}

export interface HomeTerminalShellProps {
	sidebarOpen?: boolean;
	onToggleSidebar?: () => void;
}

type ShellOverflowFrame = {readonly current: HTMLIFrameElement | null};

function useShellOverflowMenu(
	iframeRef: ShellOverflowFrame,
	sendOverflowAction: (trigger: HTMLElement) => void,
) {
	const buttonRef = useRef<HTMLButtonElement | null>(null);
	const [items, setItems] = useState<OverflowWireItem[]>([]);
	const [menuOpen, setMenuOpen] = useState(false);
	const [anchor, setAnchor] = useState<AnchorRect | null>(null);

	const requestItems = useCallback(() => {
		iframeRef.current?.contentWindow?.postMessage(
			{source: "ssg-shell", type: "overflow-items-request"},
			"*",
		);
	}, [iframeRef]);

	const reset = useCallback(() => {
		setItems([]);
		setMenuOpen(false);
	}, []);

	const handleOverflowButtonClick = useCallback(
		(event: {currentTarget: HTMLElement}) => {
			const trigger = event.currentTarget;
			if (menuOpen) {
				setMenuOpen(false);
				return;
			}
			if (items.length === 0) {
				sendOverflowAction(trigger);
				return;
			}
			requestItems();
			const box = trigger.getBoundingClientRect();
			setAnchor({
				top: box.top,
				bottom: box.bottom,
				left: box.left,
				right: box.right,
			});
			setMenuOpen(true);
		},
		[menuOpen, items, sendOverflowAction, requestItems],
	);

	const onButtonPointerDown = useCallback(
		(event: {stopPropagation: () => void}) => {
			if (menuOpen) event.stopPropagation();
		},
		[menuOpen],
	);

	const closeMenu = useCallback(() => {
		setMenuOpen(false);
		if (document.activeElement === iframeRef.current) return;
		buttonRef.current?.focus();
	}, [iframeRef]);

	const menuItems = useMemo<OverflowMenuItem[]>(
		() =>
			items.map((item) => ({
				...item,
				onSelect: () => {
					iframeRef.current?.contentWindow?.postMessage(
						{source: "ssg-shell", type: "overflow-select", id: item.id},
						"*",
					);
					iframeRef.current?.focus();
				},
			})),
		[items, iframeRef],
	);

	useEffect(() => {
		if (!menuOpen) return;
		const onBlur = () => setMenuOpen(false);
		window.addEventListener("blur", onBlur);
		return () => window.removeEventListener("blur", onBlur);
	}, [menuOpen]);

	return {
		buttonRef,
		menuOpen,
		anchor,
		menuItems,
		setItems,
		requestItems,
		reset,
		closeMenu,
		onButtonClick: handleOverflowButtonClick,
		onButtonPointerDown,
	};
}

type ShellOverflowState = ReturnType<typeof useShellOverflowMenu>;

function ShellOverflowMenu({overflow}: {overflow: ShellOverflowState}) {
	return overflow.menuOpen
		? createPortal(
				<OverflowMenu
					items={overflow.menuItems}
					open={overflow.menuOpen}
					onClose={overflow.closeMenu}
					anchorRect={overflow.anchor}
				/>,
				document.body,
			)
		: null;
}

type MessageOf<T extends ParsedTerminalMessage["type"]> = Extract<
	ParsedTerminalMessage,
	{type: T}
>;
type MessageReply = (message: ParsedTerminalMessage) => void;

function replyTo<T extends ParsedTerminalMessage["type"]>(
	handle: (message: MessageOf<T>) => void,
): MessageReply {
	return (message) => handle(message as MessageOf<T>);
}

export function useGlassMarker(active: boolean, root?: EngineMarkerRoot): void {
	useLayoutEffect(() => {
		syncGlassMarker(active, root);
		return () => syncGlassMarker(false, root);
	}, [active, root]);
}

const SHELL_MARK_PREFIX = "ssg-shell:";

function markShell(name: string): void {
	try {
		if (typeof performance !== "undefined") performance.mark(SHELL_MARK_PREFIX + name);
	} catch {
	}
}

function readLegacyWizardStorage(): LegacyWizardFlagReader | null {
	try {
		if (typeof localStorage !== "undefined") return localStorage;
	} catch {
	}
	return null;
}

function hasLegacyWizardFlag(storage: LegacyWizardFlagReader | null): boolean {
	try {
		return storage !== null && storage.getItem(LEGACY_WIZARD_DONE_FLAG) !== null;
	} catch {
		return false;
	}
}

function readTerminalIsland(): HTMLElement | null {
	return typeof document === "undefined"
		? null
		: document.getElementById(TERMINAL_ISLAND_ID);
}

export function useLegacyWizardMigration(): boolean {
	const [migrationSettled, setMigrationSettled] = useState(
		() => !hasLegacyWizardFlag(readLegacyWizardStorage()),
	);
	useEffect(() => {
		let cancelled = false;
		void migrateLegacyWizardPrefs(readLegacyWizardStorage()).finally(() => {
			if (cancelled) return;
			markShell("migration-settled");
			setMigrationSettled(true);
		});
		return () => {
			cancelled = true;
		};
	}, []);
	return migrationSettled;
}

function useHealthProbe(setHealth: Dispatch<SetStateAction<DaemonHealth>>): void {
	useEffect(() => {
		let settled = false;
		const cancelTimeout = after(DAEMON_HEALTH_TIMEOUT_MS, () => {
			if (settled) return;
			settled = true;
			markShell("health-settled");
			setHealth("unreachable");
		});

		fetch("/healthz", {
			cache: "no-store",
			headers: {...csrfHeaders()},
		})
			.then(res => {
				if (settled) return;
				settled = true;
				cancelTimeout();
				markShell("health-settled");
				setHealth(res.ok ? "reachable" : "unreachable");
			})
			.catch(() => {
				if (settled) return;
				settled = true;
				cancelTimeout();
				markShell("health-settled");
				setHealth("unreachable");
			});

		return () => {
			settled = true;
			cancelTimeout();
		};
	}, []);
}

export function useDaemonHealth(migrationSettled: boolean) {
	const [health, setHealth] = useState<DaemonHealth>("reachable");
	useHealthProbe(setHealth);

	const healthRetryAttemptRef = useRef(0);
	const retryHealthProbe = useCallback(() => {
		const myAttempt = ++healthRetryAttemptRef.current;
		fetch("/healthz", {
			cache: "no-store",
			headers: {...csrfHeaders()},
		})
			.then(res => {
				if (myAttempt !== healthRetryAttemptRef.current) return;
				setHealth(res.ok ? "reachable" : "unreachable");
			})
			.catch(() => {
				if (myAttempt !== healthRetryAttemptRef.current) return;
				setHealth("unreachable");
			});
	}, []);

	useEffect(() => {
		if (health !== "unreachable") return;
		let failures = 0;
		let cancelNext = () => {};
		const arm = () => {
			cancelNext = after(healthRetryDelayMs(failures), () => {
				failures += 1;
				retryHealthProbe();
				arm();
			});
		};
		arm();
		return () => cancelNext();
	}, [health, retryHealthProbe]);

	useEffect(() => {
		if (health === "checking" || !migrationSettled) return;
		const intervalId = window.setInterval(
			retryHealthProbe,
			GOVERNANCE_BADGE_REPROBE_INTERVAL_MS,
		);
		return () => window.clearInterval(intervalId);
	}, [health, migrationSettled, retryHealthProbe]);

	return {health, retryHealthProbe};
}

export function useIframeIsland(migrationSettled: boolean) {
	const iframeParked = shouldKeepTerminalIframeMounted(migrationSettled);
	const [islandEl, setIslandEl] = useState<HTMLElement | null>(readTerminalIsland);
	useEffect(() => {
		if (!iframeParked) return;
		const el = islandEl ?? readTerminalIsland();
		if (el !== islandEl) setIslandEl(el);
		setTerminalIslandMountedFlag(el, true);
		if (el !== null) markShell("iframe-mounted");
		return () => {
			setTerminalIslandMountedFlag(el, false);
			if (el) {
				el.style.display = "none";
			}
		};
	}, [iframeParked, islandEl]);
	return {iframeParked, islandEl};
}

function useTerminalIframeSrc(): string {
	return useMemo(() => {
		if (typeof window === "undefined") return "/plugins/terminal/";
		return buildTerminalIframeSrc(window.location.search);
	}, []);
}

function useIframeChannel() {
	const iframeRef = useRef<HTMLIFrameElement | null>(null);

	const [desktopHost] = useState<DesktopHostKind | null>(() => detectDesktopHost());
	const desktopHostTranslucentRef = useRef(false);
	const postDesktopHostToIframe = useCallback(() => {
		iframeRef.current?.contentWindow?.postMessage(
			{
				source: "ssg-shell",
				type: "desktop-host",
				host: desktopHost,
				translucent: desktopHostTranslucentRef.current,
				colorScheme: resolveParentColorScheme(),
			},
			"*",
		);
	}, [desktopHost]);

	const { features, setFeature } = useBuiltinFeatures();
	const personaOn = features[TERMINAL_PERSONA_FEATURE_ID] === true;
	const personaOnRef = useRef(personaOn);
	personaOnRef.current = personaOn;
	const setFeatureRef = useRef(setFeature);
	setFeatureRef.current = setFeature;
	const postUiPrefsToIframe = useCallback(() => {
		const prefs = loadUiPrefs(parentUiPrefsStorage());
		iframeRef.current?.contentWindow?.postMessage(
			uiPrefsMessage({
				...prefs,
				sidePanes: layoutJsonWithPersona(prefs.sidePanes, personaOnRef.current),
			}),
			"*",
		);
	}, []);
	const saveUiPrefFromIframe = useCallback((change: UiPrefChange) => {
		saveUiPrefChange(parentUiPrefsStorage(), change);
		if (change.pref !== "sidePanes") return;
		const wanted = parseLayoutJson(change.value)?.personaOn;
		if (wanted !== undefined && wanted !== personaOnRef.current) {
			setFeatureRef.current(TERMINAL_PERSONA_FEATURE_ID, wanted);
		}
	}, []);
	useEffect(() => {
		postUiPrefsToIframe();
	}, [personaOn, postUiPrefsToIframe]);

	const livingLevelRef = useRef<number | null>(null);
	const postLivingQualityToIframe = useCallback(() => {
		iframeRef.current?.contentWindow?.postMessage(
			{
				source: "ssg-shell",
				type: "living-quality",
				level: livingLevelRef.current,
			},
			"*",
		);
	}, []);
	const focusHeldRef = useRef(false);
	const postFocusHoldToIframe = useCallback(() => {
		iframeRef.current?.contentWindow?.postMessage(
			focusHoldMessage(focusHeldRef.current),
			"*",
		);
	}, []);

	useEffect(() => {
		let cancelled = false;
		void isDesktopHostTranslucent().then((translucent) => {
			if (cancelled) return;
			desktopHostTranslucentRef.current = translucent;
			postDesktopHostToIframe();
		});
		return () => {
			cancelled = true;
		};
	}, [postDesktopHostToIframe]);

	const sendShellUiAction = useCallback((action: ShellUiAction) => {
		iframeRef.current?.contentWindow?.postMessage(
			{source: "ssg-shell", type: "ui", action},
			"*",
		);
	}, []);

	const sendOverflowAction = useCallback((trigger: HTMLElement) => {
		const frame = iframeRef.current;
		if (!frame?.contentWindow) return;
		const button = trigger.getBoundingClientRect();
		const origin = frame.getBoundingClientRect();
		frame.contentWindow.postMessage(
			{
				source: "ssg-shell",
				type: "ui",
				action: "overflow",
				anchorRect: {
					top: button.top - origin.top,
					bottom: button.bottom - origin.top,
					left: button.left - origin.left,
					right: button.right - origin.left,
				},
			},
			"*",
		);
	}, []);

	const focusedSessionIdRef = useRef<string | null>(null);
	const [attachBlocked, setAttachBlocked] = useState(false);
	const getFocusedSessionId = useCallback(() => focusedSessionIdRef.current, []);

	const focusSessionInIframe = useCallback((sessionId: string): void => {
		const message = focusSessionMessage(sessionId);
		if (message === null) return;
		iframeRef.current?.contentWindow?.postMessage(message, "*");
	}, []);

	const postAttachPathToIframe = useCallback((path: string): boolean => {
		const target = iframeRef.current?.contentWindow;
		if (!target) return false;
		target.postMessage(attachPathMessage(path), "*");
		return true;
	}, []);

	return {
		iframeRef,
		postDesktopHostToIframe,
		postUiPrefsToIframe,
		saveUiPrefFromIframe,
		livingLevelRef,
		postLivingQualityToIframe,
		focusHeldRef,
		postFocusHoldToIframe,
		sendShellUiAction,
		sendOverflowAction,
		focusedSessionIdRef,
		getFocusedSessionId,
		attachBlocked,
		setAttachBlocked,
		focusSessionInIframe,
		postAttachPathToIframe,
	};
}

type IframeChannel = ReturnType<typeof useIframeChannel>;

export function useTerminalFocusLinks(
	iframeParked: boolean,
	focusSessionInIframe: (sessionId: string) => void,
): void {
	useEffect(() => {
		if (!iframeParked) return;
		const run = (): void => {
			const id = parseTerminalFocusParam(window.location.search);
			if (id === null) return;
			const search = searchWithoutFocusParam(window.location.search);
			history.replaceState(history.state, "", `${window.location.pathname}${search}${window.location.hash}`);
			focusSessionInIframe(id);
		};
		run();
		window.addEventListener("popstate", run);
		return () => window.removeEventListener("popstate", run);
	}, [iframeParked, focusSessionInIframe]);
}

function useThemeRelay(iframeParked: boolean, postDesktopHostToIframe: () => void): void {
	useEffect(() => {
		if (!iframeParked || typeof MutationObserver === "undefined") return;
		const observer = new MutationObserver(() => postDesktopHostToIframe());
		observer.observe(document.documentElement, {
			attributes: true,
			attributeFilter: ["data-theme"],
		});
		return () => observer.disconnect();
	}, [iframeParked, postDesktopHostToIframe]);
}

const PAINT_NUDGE_POLL_MS = 4000;

function usePaintNudges(iframeRef: RefObject<HTMLIFrameElement | null>) {
	const paintNudgeTimerCancelsRef = useRef<Array<() => void>>([]);
	const paintNudgeAnimationFrameIdsRef = useRef<number[]>([]);
	const paintNudgeStopPollRef = useRef<(() => void) | null>(null);

	const clearPaintNudges = useCallback(() => {
		if (paintNudgeStopPollRef.current !== null) {
			paintNudgeStopPollRef.current();
			paintNudgeStopPollRef.current = null;
		}
		for (const cancelTimer of paintNudgeTimerCancelsRef.current) {
			cancelTimer();
		}
		for (const animationFrameId of paintNudgeAnimationFrameIdsRef.current) {
			window.cancelAnimationFrame(animationFrameId);
		}
		paintNudgeTimerCancelsRef.current = [];
		paintNudgeAnimationFrameIdsRef.current = [];
	}, []);

	const armPaintNudges = useCallback(() => {
		clearPaintNudges();
		const iframe = iframeRef.current;
		if (iframe === null) return;

		const nudge = () => {
			iframe.style.opacity = "1";
			void iframe.offsetHeight;
			const frameId = window.requestAnimationFrame(() => {
				applyTerminalIframeCompositingPin(iframe.style);
				const ids = paintNudgeAnimationFrameIdsRef.current;
				const at = ids.indexOf(frameId);
				if (at !== -1) ids.splice(at, 1);
			});
			paintNudgeAnimationFrameIdsRef.current.push(frameId);
		};

		nudge();
		for (const delayMs of TERMINAL_PAINT_NUDGE_DELAYS_MS) {
			paintNudgeTimerCancelsRef.current.push(after(delayMs, nudge));
		}
		paintNudgeStopPollRef.current = startVisiblePoll(nudge, PAINT_NUDGE_POLL_MS, {
			every: (fn, ms) => {
				const id = window.setInterval(fn, ms);
				return () => window.clearInterval(id);
			},
		});
	}, [clearPaintNudges]);

	useEffect(() => clearPaintNudges, [clearPaintNudges]);

	return {armPaintNudges};
}

function useBarClock(): Date {
	const [now, setNow] = useState(() => new Date());
	useEffect(() => {
		const intervalId = window.setInterval(() => setNow(new Date()), 10000);
		return () => window.clearInterval(intervalId);
	}, []);
	return now;
}

function useShellMetricChips(sendShellUiAction: (action: ShellUiAction) => void) {
	const factoryMetricInputs = useMemo<FactoryMetricInputs>(
		() => ({
			liveSessions: null,
			dormantSessions: null,
			agents: null,
			workspaces: null,
		}),
		[],
	);
	const factoryMetrics = useFactoryMetrics(factoryMetricInputs);
	const metricChips = visibleMetricChips(factoryMetrics);
	const handleMetricChipAction = useCallback(
		(action: MetricChipAction) => {
			if (action.kind === "nav") {
				navigate(action.path);
			} else {
				sendShellUiAction(action.itemId);
			}
		},
		[sendShellUiAction],
	);
	return {metricChips, handleMetricChipAction};
}

function useShellMessageBridge(
	channel: IframeChannel,
	iframeParked: boolean,
	overflow: ShellOverflowState,
	exitFocusBtnRef: RefObject<HTMLButtonElement | null>,
	ae86Handlers: Ae86ShellHandlers,
	onGlass: (active: boolean) => void,
): void {
	const {
		iframeRef,
		postUiPrefsToIframe,
		postLivingQualityToIframe,
		postFocusHoldToIframe,
		postDesktopHostToIframe,
		saveUiPrefFromIframe,
		setAttachBlocked,
		focusedSessionIdRef,
	} = channel;
	useEffect(() => {
		if (!iframeParked) return;
		const replies: Partial<Record<ParsedTerminalMessage["type"], MessageReply>> = {
			...ae86Handlers,
			"ui-prefs-request": postUiPrefsToIframe,
			"living-quality-request": postLivingQualityToIframe,
			"focus-hold-request": postFocusHoldToIframe,
			"first-pane-usable": replyTo<"first-pane-usable">(() => openFirstPaneGate()),
			"desktop-host-request": postDesktopHostToIframe,
			"focused-session": replyTo<"focused-session">((message) => {
				focusedSessionIdRef.current = message.id;
				setAttachBlocked(message.id === null);
			}),
			"needs-input": replyTo<"needs-input">((message) => {
				setNeedsInputCount(message.count);
			}),
			"idle-state": replyTo<"idle-state">((message) => {
				recordTerminalIdle(message, Date.now());
			}),
			"overflow-items": replyTo<"overflow-items">((message) => {
				overflow.setItems(message.items);
			}),
			"pane-title": replyTo<"pane-title">(acceptPaneTitle),
			"ui-prefs-changed": replyTo<"ui-prefs-changed">((message) => {
				saveUiPrefFromIframe(message);
			}),
			glass: replyTo<"glass">((message) => onGlass(message.active)),
			"glass-opacity": replyTo<"glass-opacity">((message) =>
				notifyDesktopWindowOpacity(message.opacity),
			),
		};
		function handleMessage(event: MessageEvent) {
			const message = parseTerminalMessage(
				event.data,
				event.origin,
				event.source,
				iframeRef.current?.contentWindow ?? null,
			);
			if (message === null) return;
			if (message.type === "nav") {
				navigate(TERMINAL_NAV_PATHS[message.dest]);
				return;
			}
			const reply = replies[message.type];
			if (reply) {
				reply(message);
				return;
			}
			const target =
				exitFocusBtnRef.current ??
				document.getElementById("hig-sidebar-toggle-btn");
			target?.focus({ preventScroll: true });
		}
		window.addEventListener("message", handleMessage);
		overflow.requestItems();
		return () => {
			window.removeEventListener("message", handleMessage);
			setNeedsInputCount(0);
			resetTerminalIdle();
			overflow.reset();
			clearPaneTitles();
			onGlass(false);
		};
	}, [iframeParked]);
}

function loadStoredGraphPanelWidth(): number | null {
	return typeof window === "undefined"
		? null
		: loadGraphPanelWidthPx(window.localStorage);
}

function loadStoredGraphDock(): GraphDock {
	return typeof window === "undefined" ? "right" : loadGraphDock(window.localStorage);
}

function mainSpanPx(main: HTMLElement | null, dock: GraphDock): number {
	return main
		? graphDockSpan(dock, {width: main.clientWidth, height: main.clientHeight})
		: 0;
}

function mainAxisSizePx(main: HTMLElement | null, dock: GraphDock): number {
	return (graphDockAxis(dock) === "y" ? main?.clientHeight : main?.clientWidth) ?? 0;
}

function rectOf(main: HTMLElement | null): DOMRect | null {
	return main ? main.getBoundingClientRect() : null;
}

function dropDockOf(
	main: HTMLElement | null,
	e: {clientX: number; clientY: number},
): GraphDock | null {
	return main === null
		? null
		: dockFromDropPoint(main.getBoundingClientRect(), e.clientX, e.clientY);
}

function capturePointer(target: HTMLElement, pointerId: number): boolean {
	try {
		target.setPointerCapture(pointerId);
		return true;
	} catch {
		return false;
	}
}

function releaseDragPointer(
	target: HTMLElement,
	drag: {pointerId: number; capturing: boolean},
): void {
	if (!drag.capturing) return;
	try {
		target.releasePointerCapture(drag.pointerId);
	} catch {
	}
}

function ownsDrag<T extends {pointerId: number}>(
	drag: T | null,
	e: {pointerId: number},
): drag is T {
	return drag !== null && drag.pointerId === e.pointerId;
}

function useGraphMode() {
	const [graphMode, setGraphMode] = useState<TerminalGraphMode>(() =>
		loadTerminalGraphMode(),
	);
	useEffect(() => {
		if (typeof window === "undefined") return;
		try {
			window.localStorage.setItem(TERMINAL_GRAPH_MODE_KEY, graphMode);
		} catch {
		}
	}, [graphMode]);
	const toggleGraphPanel = useCallback(() => {
		setGraphMode((m) => nextTerminalGraphModeOnPanelToggle(m));
	}, []);
	const toggleGraphBg = useCallback(() => {
		setGraphMode((m) => (m === "bg" ? "off" : "bg"));
	}, []);
	return {graphMode, toggleGraphPanel, toggleGraphBg, graphActive: graphMode !== "off"};
}

function useGraphDock(mainRef: RefObject<HTMLDivElement | null>) {
	const [graphPanelWidthPx, setGraphPanelWidthPx] = useState<number | null>(
		loadStoredGraphPanelWidth,
	);
	const [graphDock, setGraphDock] = useState<GraphDock>(loadStoredGraphDock);
	const graphDockRef = useRef(graphDock);
	graphDockRef.current = graphDock;

	const applyGraphPanelSpan = useCallback(
		(nextPx: number) => {
			const clamped = clampGraphPanelWidthPx(
				nextPx,
				mainSpanPx(mainRef.current, graphDockRef.current),
			);
			setGraphPanelWidthPx(clamped);
			if (typeof window !== "undefined") {
				saveGraphPanelWidthPx(window.localStorage, clamped);
			}
			return clamped;
		},
		[mainRef],
	);

	const commitGraphDock = useCallback((next: GraphDock) => {
		const prev = graphDockRef.current;
		if (prev === next) return;
		graphDockRef.current = next;
		setGraphDock(next);
		if (typeof window === "undefined") return;
		saveGraphDock(window.localStorage, next);
		if (graphDockAxis(prev) !== graphDockAxis(next)) {
			setGraphPanelWidthPx(null);
			clearGraphPanelWidthPx(window.localStorage);
		}
	}, []);

	return {graphPanelWidthPx, graphDock, graphDockRef, applyGraphPanelSpan, commitGraphDock};
}

type GraphDockState = ReturnType<typeof useGraphDock>;

function useGraphSplitter(mainRef: RefObject<HTMLDivElement | null>, dock: GraphDockState) {
	const {graphDockRef, graphPanelWidthPx, applyGraphPanelSpan} = dock;
	const graphPanelDragRef = useRef<{
		pointerId: number;
		capturing: boolean;
		grabOffset: number;
	} | null>(null);

	const onGraphPanelSplitterPointerDown = useCallback(
		(e: PointerEvent<HTMLButtonElement>) => {
			if (e.button !== 0) return;
			e.preventDefault();
			const target = e.currentTarget;
			const capturing = capturePointer(target, e.pointerId);
			const main = mainRef.current;
			const panel = target.parentElement;
			const grabOffset =
				main !== null && panel !== null
					? graphSplitterGrabOffset(
							graphDockRef.current,
							main.getBoundingClientRect(),
							graphDockSpan(graphDockRef.current, panel.getBoundingClientRect()),
							e.clientX,
							e.clientY,
						)
					: 0;
			graphPanelDragRef.current = {pointerId: e.pointerId, capturing, grabOffset};
		},
		[mainRef, graphDockRef],
	);

	const onGraphPanelSplitterPointerMove = useCallback(
		(e: PointerEvent<HTMLButtonElement>) => {
			const drag = graphPanelDragRef.current;
			if (!ownsDrag(drag, e)) return;
			const main = mainRef.current;
			if (main === null) return;
			const rect = main.getBoundingClientRect();
			applyGraphPanelSpan(
				graphPanelSizeFromPointer(
					graphDockRef.current,
					rect,
					e.clientX,
					e.clientY,
					drag.grabOffset,
				),
			);
		},
		[mainRef, graphDockRef, applyGraphPanelSpan],
	);

	const endGraphPanelSplitterDrag = useCallback(
		(e: PointerEvent<HTMLButtonElement>) => {
			const drag = graphPanelDragRef.current;
			if (!ownsDrag(drag, e)) return;
			graphPanelDragRef.current = null;
			releaseDragPointer(e.currentTarget, drag);
		},
		[],
	);

	const onGraphPanelSplitterKeyDown = useCallback(
		(e: KeyboardEvent<HTMLButtonElement>) => {
			const direction = graphPanelNudgeDirection(graphDockRef.current, e.key);
			if (direction === null) return;
			e.preventDefault();
			const span = mainSpanPx(mainRef.current, graphDockRef.current);
			applyGraphPanelSpan(
				nudgeGraphPanelWidthPx(graphPanelWidthPx, span, direction),
			);
		},
		[mainRef, graphDockRef, applyGraphPanelSpan, graphPanelWidthPx],
	);

	return {
		onGraphPanelSplitterPointerDown,
		onGraphPanelSplitterPointerMove,
		endGraphPanelSplitterDrag,
		onGraphPanelSplitterKeyDown,
	};
}

type GraphSplitterHandlers = ReturnType<typeof useGraphSplitter>;

function useGraphPlacement(mainRef: RefObject<HTMLDivElement | null>, dock: GraphDockState) {
	const {graphDockRef, commitGraphDock} = dock;
	const [graphPlacing, setGraphPlacing] = useState(false);
	const [graphPlaceHover, setGraphPlaceHover] = useState<GraphDock | null>(null);
	const [graphPlaceRect, setGraphPlaceRect] = useState<GraphDockRect | null>(null);
	const graphPlaceRef = useRef<{pointerId: number; capturing: boolean} | null>(
		null,
	);

	const onGraphPlacePointerDown = useCallback(
		(e: PointerEvent<HTMLButtonElement>) => {
			if (e.button !== 0) return;
			e.preventDefault();
			const capturing = capturePointer(e.currentTarget, e.pointerId);
			graphPlaceRef.current = {pointerId: e.pointerId, capturing};
			setGraphPlaceRect(rectOf(mainRef.current));
			setGraphPlaceHover(graphDockRef.current);
			setGraphPlacing(true);
		},
		[mainRef, graphDockRef],
	);

	const onGraphPlacePointerMove = useCallback(
		(e: PointerEvent<HTMLButtonElement>) => {
			const drag = graphPlaceRef.current;
			if (!ownsDrag(drag, e)) return;
			const main = mainRef.current;
			if (main === null) return;
			const rect = main.getBoundingClientRect();
			setGraphPlaceRect(rect);
			setGraphPlaceHover(dockFromDropPoint(rect, e.clientX, e.clientY));
		},
		[mainRef],
	);

	const endGraphPlaceDrag = useCallback(
		(e: PointerEvent<HTMLButtonElement>) => {
			const drag = graphPlaceRef.current;
			if (!ownsDrag(drag, e)) return;
			graphPlaceRef.current = null;
			releaseDragPointer(e.currentTarget, drag);
			const next = dropDockOf(mainRef.current, e);
			setGraphPlacing(false);
			setGraphPlaceHover(null);
			setGraphPlaceRect(null);
			if (next !== null) commitGraphDock(next);
		},
		[mainRef, commitGraphDock],
	);

	const onGraphPlaceKeyDown = useCallback(
		(e: KeyboardEvent<HTMLButtonElement>) => {
			const next = graphDockFromArrow(e.key);
			if (next === null) return;
			e.preventDefault();
			commitGraphDock(next);
		},
		[commitGraphDock],
	);

	return {
		graphPlacing,
		graphPlaceHover,
		graphPlaceRect,
		onGraphPlacePointerDown,
		onGraphPlacePointerMove,
		endGraphPlaceDrag,
		onGraphPlaceKeyDown,
	};
}

type GraphPlacementState = ReturnType<typeof useGraphPlacement>;

function useIslandLayoutSync(
	iframeRef: RefObject<HTMLIFrameElement | null>,
	iframeSlotRef: RefObject<HTMLDivElement | null>,
	island: {iframeParked: boolean; islandEl: HTMLElement | null},
	graphMode: TerminalGraphMode,
	graphDock: GraphDock,
): void {
	const {iframeParked, islandEl} = island;
	useEffect(() => {
		if (!iframeParked || islandEl === null) return;
		const slot = iframeSlotRef.current;
		if (slot === null) return;

		const sync = () => {
			const rect = slot.getBoundingClientRect();
			Object.assign(islandEl.style, terminalIslandLayoutStyle(rect));
			setTerminalIslandMountedFlag(islandEl, true);
			const iframe = iframeRef.current;
			if (iframe !== null) {
				applyTerminalIframeCompositingPin(iframe.style);
			}
		};
		sync();
		const ro =
			typeof ResizeObserver !== "undefined"
				? new ResizeObserver(sync)
				: null;
		ro?.observe(slot);
		window.addEventListener("resize", sync);
		window.addEventListener("scroll", sync, true);
		return () => {
			ro?.disconnect();
			window.removeEventListener("resize", sync);
			window.removeEventListener("scroll", sync, true);
		};
	}, [iframeParked, islandEl, graphMode, graphDock]);
}

function useStackedLayout(): boolean {
	const [stackedLayout, setStackedLayout] = useState(false);
	useEffect(() => {
		if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
			return;
		}
		const mq = window.matchMedia("(max-width: 767px)");
		const sync = () => setStackedLayout(mq.matches);
		sync();
		mq.addEventListener("change", sync);
		return () => mq.removeEventListener("change", sync);
	}, []);
	return stackedLayout;
}

function useBarSheet(stackedLayout: boolean) {
	const [barSheetOpen, setBarSheetOpen] = useState(false);
	const moreButtonRef = useRef<HTMLButtonElement | null>(null);
	const barSheetRef = useRef<HTMLDivElement | null>(null);

	useEffect(() => {
		if (!stackedLayout) setBarSheetOpen(false);
	}, [stackedLayout]);
	useEffect(() => {
		if (!barSheetOpen) return;
		barSheetRef.current?.focus({preventScroll: true});
		const onKey = (event: globalThis.KeyboardEvent) => {
			if (event.defaultPrevented) return;
			if (event.key === "Escape") {
				setBarSheetOpen(false);
				moreButtonRef.current?.focus();
			}
		};
		window.addEventListener("keydown", onKey);
		return () => window.removeEventListener("keydown", onKey);
	}, [barSheetOpen]);

	return {barSheetOpen, setBarSheetOpen, moreButtonRef, barSheetRef};
}

function useIframeRelays(
	channel: IframeChannel,
	island: {iframeParked: boolean; islandEl: HTMLElement | null},
	drawerOpen: {sidebarOpen: boolean; barSheetOpen: boolean},
): void {
	const {iframeRef, postLivingQualityToIframe, postFocusHoldToIframe, focusHeldRef} =
		channel;
	const {iframeParked, islandEl} = island;
	useEffect(() => {
		const iframe = iframeRef.current;
		if (!iframeParked || iframe === null) return;
		iframe.addEventListener("load", postLivingQualityToIframe);
		return () => iframe.removeEventListener("load", postLivingQualityToIframe);
	}, [iframeParked, islandEl, postLivingQualityToIframe]);

	const {sidebarOpen, barSheetOpen} = drawerOpen;
	const focusHeld = sidebarOpen || barSheetOpen;
	focusHeldRef.current = focusHeld;
	useEffect(() => {
		postFocusHoldToIframe();
	}, [focusHeld, iframeParked, postFocusHoldToIframe]);
	useEffect(() => {
		const iframe = iframeRef.current;
		if (!iframeParked || iframe === null) return;
		const onFirstLoad = () => markShell("iframe-load");
		iframe.addEventListener("load", onFirstLoad, {once: true});
		return () => iframe.removeEventListener("load", onFirstLoad);
	}, [iframeParked, islandEl]);
	useEffect(() => {
		const iframe = iframeRef.current;
		if (!iframeParked || iframe === null) return;
		iframe.addEventListener("load", postFocusHoldToIframe);
		return () => iframe.removeEventListener("load", postFocusHoldToIframe);
	}, [iframeParked, islandEl, postFocusHoldToIframe]);
	useEffect(() => {
		const iframe = iframeRef.current;
		if (!iframeParked || iframe === null) return;
		iframe.addEventListener("load", noteFrameLoad);
		return () => iframe.removeEventListener("load", noteFrameLoad);
	}, [iframeParked, islandEl]);
}

function useGraphQualityRelay(
	mainRef: RefObject<HTMLDivElement | null>,
	iframeParked: boolean,
	graphMode: TerminalGraphMode,
	channel: IframeChannel,
): void {
	const {livingLevelRef, postLivingQualityToIframe} = channel;
	useEffect(() => {
		const main = mainRef.current;
		if (!iframeParked || main === null || typeof MutationObserver === "undefined") return;
		const host = main.querySelector(LIVING_HOST_SELECTOR);
		if (host === null) {
			if (livingLevelRef.current !== null) {
				livingLevelRef.current = null;
				postLivingQualityToIframe();
			}
			return;
		}
		return observeLivingQuality(
			host,
			(level) => {
				livingLevelRef.current = level;
				postLivingQualityToIframe();
			},
			(callback) => new MutationObserver(callback),
		);
	}, [iframeParked, graphMode, postLivingQualityToIframe]);
}

function useGraphPaintRearm(
	iframeRef: RefObject<HTMLIFrameElement | null>,
	graphMode: TerminalGraphMode,
	armPaintNudges: () => void,
): void {
	useEffect(() => {
		if (!shouldRearmPaintNudgeOnGraphModeChange(iframeRef.current !== null)) {
			return;
		}
		armPaintNudges();
	}, [graphMode, armPaintNudges]);
}

function useGraphFeed(graphActive: boolean) {
	const graphSignals = useSseEvents(GRAPH_SIGNAL_EVENTS);
	const graphSignal =
		(graphSignals["counters-updated"] ?? 0) +
		(graphSignals["activity-updated"] ?? 0);
	const graphFeed = useLivingFeed({
		enabled: graphActive,
		signal: graphSignal,
		fetchTrees: false,
	});
	const [graphSelectedId, setGraphSelectedId] = useState<string | null>(null);
	const handleGraphSelect = useCallback((node: LivingNode | null) => {
		setGraphSelectedId(node ? node.id : null);
	}, []);
	return {graphFeed, graphSelectedId, handleGraphSelect};
}

function useFullscreen() {
	const fullscreenSupported =
		typeof document !== "undefined" && Boolean(document.fullscreenEnabled);
	const [isFullscreen, setIsFullscreen] = useState(
		() => typeof document !== "undefined" && document.fullscreenElement !== null,
	);
	useEffect(() => {
		if (typeof document === "undefined") return;
		function handleFullscreenChange() {
			setIsFullscreen(document.fullscreenElement !== null);
		}
		document.addEventListener("fullscreenchange", handleFullscreenChange);
		return () =>
			document.removeEventListener("fullscreenchange", handleFullscreenChange);
	}, []);
	const toggleFullscreen = useCallback(() => {
		if (document.fullscreenElement) {
			void document.exitFullscreen();
		} else {
			void document.documentElement.requestFullscreen();
		}
	}, []);
	return {fullscreenSupported, isFullscreen, toggleFullscreen};
}

function barSheetAttr(open: boolean): "open" | undefined {
	return open ? "open" : undefined;
}

function healthOverlayClass(checking: boolean): string {
	return checking
		? "home-terminal-shell home-terminal-shell--loading"
		: "home-terminal-shell home-terminal-shell--upsell";
}

function isHealthOverlayVisible(
	iframeParked: boolean,
	checking: boolean,
	reachable: boolean,
): boolean {
	return iframeParked && (checking || !reachable);
}

function tabPressureNote(otherTabCount: number): string | null {
	if (otherTabCount > 0) {
		return `${otherTabCount} other dashboard ${otherTabCount === 1 ? "tab" : "tabs"} hold live connections — close extras; retrying…`;
	}
	return null;
}

function mainRowStyle(
	stackedLayout: boolean,
	graphDock: GraphDock,
): {flexDirection: ReturnType<typeof graphMainFlexDirection>} | undefined {
	return stackedLayout ? undefined : {flexDirection: graphMainFlexDirection(graphDock)};
}

export function HomeTerminalShell({
	sidebarOpen = false,
	onToggleSidebar,
}: HomeTerminalShellProps = {}) {
	useEffect(() => {
		markShell("commit");
	}, []);
	const migrationSettled = useLegacyWizardMigration();
	const {health, retryHealthProbe} = useDaemonHealth(migrationSettled);
	const island = useIframeIsland(migrationSettled);
	const {iframeParked} = island;
	const iframeSrc = useTerminalIframeSrc();
	const exitFocusBtnRef = useRef<HTMLButtonElement | null>(null);
	const iframeSlotRef = useRef<HTMLDivElement | null>(null);
	const mainRef = useRef<HTMLDivElement | null>(null);
	const channel = useIframeChannel();
	const {
		iframeRef,
		postDesktopHostToIframe,
		postUiPrefsToIframe,
		sendShellUiAction,
		sendOverflowAction,
		getFocusedSessionId,
		attachBlocked,
		focusSessionInIframe,
		postAttachPathToIframe,
	} = channel;
	const {ae86, handlers: ae86Handlers} = useAe86ShellBridge(iframeRef);
	const starship = useStarshipLaunch({enabled: ae86.prefs.enabled});
	usePersonaVoiceHost(iframeRef);
	useTerminalFocusLinks(iframeParked, focusSessionInIframe);
	const {armPaintNudges} = usePaintNudges(iframeRef);
	useThemeRelay(iframeParked, postDesktopHostToIframe);
	const now = useBarClock();

	const overflow = useShellOverflowMenu(iframeRef, sendOverflowAction);
	const {metricChips, handleMetricChipAction} = useShellMetricChips(sendShellUiAction);

	const { otherTabCount } = useTabGuard();

	const migrationPending = !migrationSettled;
	const checking = health === "checking" || migrationPending;
	const reachable = health === "reachable";
	const showHealthOverlay = isHealthOverlayVisible(iframeParked, checking, reachable);

	const [iframeGlass, setIframeGlass] = useState(false);
	useGlassMarker(iframeGlass);
	useShellMessageBridge(channel, iframeParked, overflow, exitFocusBtnRef, ae86Handlers, setIframeGlass);

	const {graphMode, toggleGraphPanel, toggleGraphBg, graphActive} = useGraphMode();
	const dock = useGraphDock(mainRef);
	const {graphDock, graphPanelWidthPx} = dock;
	const splitter = useGraphSplitter(mainRef, dock);
	const placement = useGraphPlacement(mainRef, dock);
	useIslandLayoutSync(iframeRef, iframeSlotRef, island, graphMode, graphDock);
	const stackedLayout = useStackedLayout();
	const {barSheetOpen, setBarSheetOpen, moreButtonRef, barSheetRef} =
		useBarSheet(stackedLayout);
	useIframeRelays(channel, island, {sidebarOpen, barSheetOpen});
	useGraphQualityRelay(mainRef, iframeParked, graphMode, channel);
	useGraphPaintRearm(iframeRef, graphMode, armPaintNudges);
	const {graphFeed, graphSelectedId, handleGraphSelect} = useGraphFeed(graphActive);
	const {fullscreenSupported, isFullscreen, toggleFullscreen} = useFullscreen();

	if (migrationPending && !iframeParked) {
		return (
			<div
				className="home-terminal-shell home-terminal-shell--loading"
				role="status"
				aria-busy="true"
			>
				<span className="relative inline-block px-6 py-3">
					<span className="absolute inset-0 opacity-10">
						<Noise patternAlpha={8} />
					</span>
					<span className="relative">Loading terminal…</span>
				</span>
			</div>
		);
	}

	const healthOverlay = showHealthOverlay ? (
		<div
			className={healthOverlayClass(checking)}
			role="status"
			aria-live="polite"
			aria-busy={checking ? "true" : undefined}
			style={{
				position: "absolute",
				inset: 0,
				zIndex: 5,
				pointerEvents: "auto",
				display: "flex",
				alignItems: "center",
				justifyContent: "center",
			}}
		>
			{checking ? (
				<span className="relative inline-block px-6 py-3">
					<span className="absolute inset-0 opacity-10">
						<Noise patternAlpha={8} />
					</span>
					<span className="relative">Loading terminal…</span>
				</span>
			) : (
				<ElectricBorder color="var(--ds-decision-ask)" borderRadius={8}>
					<div className="flex flex-col items-center gap-3 px-4 py-3">
						<span>
							{tabPressureNote(otherTabCount) ??
								"Terminal daemon unreachable — is `ssg serve` running?"}
						</span>
						<Button variant="outline" onClick={retryHealthProbe}>
							Retry now
						</Button>
					</div>
				</ElectricBorder>
			)}
		</div>
	) : null;

	return (
		<div
			className="home-terminal-shell-frame-wrap"
			data-bar-sheet={barSheetAttr(barSheetOpen)}
		>
			<button
				ref={exitFocusBtnRef}
				type="button"
				className="home-terminal-shell-exit-focus"
				onClick={() => {
					document
						.getElementById("hig-sidebar-toggle-btn")
						?.focus({ preventScroll: true });
				}}
			>
				Exit terminal keyboard focus (or press Ctrl+Shift+Up from inside the
				terminal)
			</button>
			<div
				className="home-terminal-shell-main"
				ref={mainRef}
				style={mainRowStyle(stackedLayout, graphDock)}
			>
				<div
					ref={iframeSlotRef}
					className="home-terminal-shell-iframe-area"
					style={{pointerEvents: "none"}}
				>
					<TerminalIframe
						iframeRef={iframeRef}
						iframeSrc={iframeSrc}
						island={island}
						graphMode={graphMode}
						armPaintNudges={armPaintNudges}
						postUiPrefsToIframe={postUiPrefsToIframe}
					/>
					{healthOverlay}
					<GraphBgLayer
						active={graphMode === "bg"}
						graphFeed={graphFeed}
						handleGraphSelect={handleGraphSelect}
					/>
				</div>
				<RuleInboxPopupMemo />
				<GraphPanel
					active={isGraphPanelActive(graphMode)}
					mainRef={mainRef}
					stackedLayout={stackedLayout}
					graphDock={graphDock}
					graphPanelWidthPx={graphPanelWidthPx}
					splitter={splitter}
					placement={placement}
					graphFeed={graphFeed}
					graphSelectedId={graphSelectedId}
					handleGraphSelect={handleGraphSelect}
				/>
			</div>
			<BottomBar
				sidebarOpen={sidebarOpen}
				onToggleSidebar={onToggleSidebar}
				stackedLayout={stackedLayout}
				barSheetOpen={barSheetOpen}
				setBarSheetOpen={setBarSheetOpen}
				moreButtonRef={moreButtonRef}
				barSheetRef={barSheetRef}
				metricChips={metricChips}
				handleMetricChipAction={handleMetricChipAction}
				postAttachPathToIframe={postAttachPathToIframe}
				getFocusedSessionId={getFocusedSessionId}
				attachBlocked={attachBlocked}
				now={now}
				graphMode={graphMode}
				toggleGraphPanel={toggleGraphPanel}
				toggleGraphBg={toggleGraphBg}
				ae86={ae86}
				starshipPlay={starship.play}
				fullscreenSupported={fullscreenSupported}
				isFullscreen={isFullscreen}
				toggleFullscreen={toggleFullscreen}
				sendShellUiAction={sendShellUiAction}
				overflow={overflow}
			/>
			<UsageSlot
				getFocusedSessionId={getFocusedSessionId}
				focusSessionInIframe={focusSessionInIframe}
			/>
			<ShellOverflowMenu overflow={overflow} />
			{ae86.overlay}
			{starship.overlay}
			<GraphDropZones
				placing={placement.graphPlacing}
				rect={placement.graphPlaceRect}
				hover={placement.graphPlaceHover}
			/>
		</div>
	);
}

interface TerminalIframeProps {
	iframeRef: RefObject<HTMLIFrameElement | null>;
	iframeSrc: string;
	island: {iframeParked: boolean; islandEl: HTMLElement | null};
	graphMode: TerminalGraphMode;
	armPaintNudges: () => void;
	postUiPrefsToIframe: () => void;
}

function TerminalIframe({
	iframeRef,
	iframeSrc,
	island,
	graphMode,
	armPaintNudges,
	postUiPrefsToIframe,
}: TerminalIframeProps) {
	const {iframeParked, islandEl} = island;
	if (!iframeParked || islandEl === null) return null;
	return createPortal(
		<iframe
			ref={iframeRef}
			className="home-terminal-shell-frame"
			title="SigmaShake Terminal"
			src={iframeSrc}
			style={{
				colorScheme: iframeColorSchemeForGraphMode(graphMode),
				opacity: TERMINAL_IFRAME_COMPOSITING.opacity,
				width: "100%",
				height: "100%",
				border: 0,
				display: "block",
			}}
			onLoad={() => {
				armPaintNudges();
				postUiPrefsToIframe();
			}}
		/>,
		islandEl,
	);
}

interface GraphBgLayerProps {
	active: boolean;
	graphFeed: LivingFeedState;
	handleGraphSelect: (node: LivingNode | null) => void;
}

function GraphBgLayer({active, graphFeed, handleGraphSelect}: GraphBgLayerProps) {
	if (!active) return null;
	return (
		<div
			className="home-terminal-shell-graph-bg"
			aria-hidden="true"
			inert
		>
			{graphFeed.status === "locked" || graphFeed.status === "error" ? (
				<p className="home-terminal-shell-graph-bg-note">
					{graphFeedNote(graphFeed)}
				</p>
			) : (
				<div className="home-terminal-shell-graph-bg-canvas">
					<LivingGraphCanvas
						bursts={graphFeed.bursts}
						feedSettled={livingFeedSettled(graphFeed.status)}
						defaultAttract
						onSelect={handleGraphSelect}
						className="h-full w-full"
					/>
				</div>
			)}
		</div>
	);
}

interface GraphPanelProps {
	active: boolean;
	mainRef: RefObject<HTMLDivElement | null>;
	stackedLayout: boolean;
	graphDock: GraphDock;
	graphPanelWidthPx: number | null;
	splitter: GraphSplitterHandlers;
	placement: GraphPlacementState;
	graphFeed: LivingFeedState;
	graphSelectedId: string | null;
	handleGraphSelect: (node: LivingNode | null) => void;
}

function GraphSplitter({
	mainRef,
	graphDock,
	graphPanelWidthPx,
	splitter,
}: Pick<GraphPanelProps, "mainRef" | "graphDock" | "graphPanelWidthPx" | "splitter">) {
	const axisSize = mainAxisSizePx(mainRef.current, graphDock);
	return (
		<button
			type="button"
			className="home-terminal-shell-graph-splitter"
			aria-label="Resize living graph panel"
			aria-orientation={graphSplitterOrientation(graphDock)}
			role="separator"
			aria-valuemin={GRAPH_PANEL_MIN_WIDTH_PX}
			aria-valuemax={Math.max(
				GRAPH_PANEL_MIN_WIDTH_PX,
				Math.floor(axisSize * GRAPH_PANEL_MAX_FRACTION),
			)}
			aria-valuenow={
				graphPanelWidthPx ?? Math.round(axisSize * GRAPH_PANEL_DEFAULT_FRACTION)
			}
			tabIndex={0}
			style={graphSplitterStyle(graphDock)}
			onPointerDown={splitter.onGraphPanelSplitterPointerDown}
			onPointerMove={splitter.onGraphPanelSplitterPointerMove}
			onPointerUp={splitter.endGraphPanelSplitterDrag}
			onPointerCancel={splitter.endGraphPanelSplitterDrag}
			onKeyDown={splitter.onGraphPanelSplitterKeyDown}
		/>
	);
}

function GraphPanelBody({
	graphFeed,
	graphSelectedId,
	handleGraphSelect,
}: Pick<GraphPanelProps, "graphFeed" | "graphSelectedId" | "handleGraphSelect">) {
	if (graphFeed.status === "locked") {
		return (
			<p className="home-terminal-shell-graph-note" role="status">
				{graphFeedNote(graphFeed)}
			</p>
		);
	}
	return (
		<>
			<LivingGraphCanvas
				bursts={graphFeed.bursts}
				feedSettled={livingFeedSettled(graphFeed.status)}
				defaultAttract
				runPanel
				selectedNodeId={graphSelectedId}
				onSelect={handleGraphSelect}
				className="flex-1"
			/>
			{graphFeedNote(graphFeed) && (
				<p className="home-terminal-shell-graph-note" role="status">
					{graphFeedNote(graphFeed)}
				</p>
			)}
		</>
	);
}

function GraphPanel({
	active,
	mainRef,
	stackedLayout,
	graphDock,
	graphPanelWidthPx,
	splitter,
	placement,
	graphFeed,
	graphSelectedId,
	handleGraphSelect,
}: GraphPanelProps) {
	if (!active) return null;
	return (
		<div
			className="home-terminal-shell-graph-panel"
			aria-label="Living graph of governed agent activity"
			style={
				stackedLayout
					? undefined
					: graphPanelDockStyle(graphDock, graphPanelWidthPx)
			}
		>
			<GraphSplitter
				mainRef={mainRef}
				graphDock={graphDock}
				graphPanelWidthPx={graphPanelWidthPx}
				splitter={splitter}
			/>
			<button
				type="button"
				aria-label="Drag living graph to another side or its own pane"
				title="Drag to the left or right of the terminal, or to the top or bottom to give it its own pane"
				onPointerDown={placement.onGraphPlacePointerDown}
				onPointerMove={placement.onGraphPlacePointerMove}
				onPointerUp={placement.endGraphPlaceDrag}
				onPointerCancel={placement.endGraphPlaceDrag}
				onKeyDown={placement.onGraphPlaceKeyDown}
				className="mx-2 mt-2 inline-flex min-h-[22px] flex-none cursor-grab touch-none items-center gap-1.5 self-start rounded-[var(--ss-radius-sm)] border border-[var(--ds-border-strong)] bg-[var(--ds-bg-subtle)] px-1.5 text-[10px] font-semibold text-[var(--ds-text-primary)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)]"
			>
				<span aria-hidden="true">⠿</span>
				Living Graph
			</button>
			<GraphPanelBody
				graphFeed={graphFeed}
				graphSelectedId={graphSelectedId}
				handleGraphSelect={handleGraphSelect}
			/>
		</div>
	);
}

function GraphDropZones({
	placing,
	rect,
	hover,
}: {
	placing: boolean;
	rect: GraphDockRect | null;
	hover: GraphDock | null;
}) {
	if (!placing || rect === null) return null;
	return createPortal(
		<div
			aria-hidden="true"
			style={{
				position: "fixed",
				top: rect.top,
				left: rect.left,
				width: rect.width,
				height: rect.height,
				zIndex: 40,
				pointerEvents: "none",
			}}
		>
			{GRAPH_DOCKS.map((dock) => (
				<div key={dock} style={dropZoneStyle(dock, hover === dock)}>
					{graphDockLabel(dock)}
				</div>
			))}
		</div>,
		document.body,
	);
}

function SidebarToggle({
	sidebarOpen,
	onToggleSidebar,
}: {
	sidebarOpen: boolean;
	onToggleSidebar: (() => void) | undefined;
}) {
	return (
		<Button variant="outline" size="sm"
			type="button"
			id="hig-sidebar-toggle-btn"
			aria-label="Toggle sidebar"
			aria-expanded={sidebarOpen}
			aria-controls="hig-primary-sidebar"
			title="Toggle sidebar"
			className={BAR_BTN}
			onClick={() => onToggleSidebar?.()}
		>
			<svg
				width="16"
				height="16"
				viewBox="0 0 16 16"
				fill="none"
				stroke="currentColor"
				strokeWidth="1.5"
				strokeLinecap="round"
				aria-hidden="true"
			>
				<line x1="1.5" y1="3.5" x2="14.5" y2="3.5" />
				<line x1="1.5" y1="8" x2="14.5" y2="8" />
				<line x1="1.5" y1="12.5" x2="14.5" y2="12.5" />
			</svg>
		</Button>
	);
}

type BarMetricChip = ReturnType<typeof visibleMetricChips>[number];

interface BottomBarProps {
	sidebarOpen: boolean;
	onToggleSidebar: (() => void) | undefined;
	stackedLayout: boolean;
	barSheetOpen: boolean;
	setBarSheetOpen: Dispatch<SetStateAction<boolean>>;
	moreButtonRef: RefObject<HTMLButtonElement | null>;
	barSheetRef: RefObject<HTMLDivElement | null>;
	metricChips: BarMetricChip[];
	handleMetricChipAction: (action: MetricChipAction) => void;
	postAttachPathToIframe: (path: string) => boolean;
	getFocusedSessionId: () => string | null;
	attachBlocked: boolean;
	now: Date;
	graphMode: TerminalGraphMode;
	toggleGraphPanel: () => void;
	toggleGraphBg: () => void;
	ae86: ReturnType<typeof useAe86ShellBridge>["ae86"];
	starshipPlay: () => void;
	fullscreenSupported: boolean;
	isFullscreen: boolean;
	toggleFullscreen: () => void;
	sendShellUiAction: (action: ShellUiAction) => void;
	overflow: ShellOverflowState;
}

function BottomBar(props: BottomBarProps) {
	const {sidebarOpen, onToggleSidebar, stackedLayout, barSheetOpen} = props;
	const {setBarSheetOpen, moreButtonRef} = props;
	const bar = useBarEdit(stackedLayout && !barSheetOpen);
	return (
		<>
			{stackedLayout && barSheetOpen ? (
				<button
					type="button"
					className="home-terminal-shell-bar-scrim"
					tabIndex={-1}
					aria-hidden="true"
					onClick={() => setBarSheetOpen(false)}
				/>
			) : null}
			<div
				role="toolbar"
				aria-label="Terminal shell controls"
				className="home-terminal-shell-bottom-bar"
			>
				{stackedLayout && !barSheetOpen ? (
					<>
						<SidebarToggle sidebarOpen={sidebarOpen} onToggleSidebar={onToggleSidebar} />
					</>
				) : null}
				<InboxButton className={BAR_BTN} />
				<Button variant="outline" size="sm"
					ref={moreButtonRef}
					type="button"
					aria-haspopup="dialog"
					aria-expanded={barSheetOpen}
					aria-controls="home-terminal-shell-bar-sheet"
					title="Terminal tools and status"
					className={`${BAR_BTN} home-terminal-shell-bar-more`}
					onClick={() => setBarSheetOpen((open) => !open)}
				>
					<svg
						width="16"
						height="16"
						viewBox="0 0 16 16"
						fill="currentColor"
						aria-hidden="true"
					>
						<circle cx="3" cy="8" r="1.4" />
						<circle cx="8" cy="8" r="1.4" />
						<circle cx="13" cy="8" r="1.4" />
					</svg>
					More
				</Button>
				<BarSheet {...props} bar={bar} />
				<span className="sr-only" role="status" aria-live="polite" data-bar-live>
					{bar.announcement}
				</span>
			</div>
		</>
	);
}

function MetricChipView({
	chip,
	onAction,
	tour,
}: {
	chip: BarMetricChip;
	onAction: (action: MetricChipAction) => void;
	tour: boolean;
}) {
	const content = (
		<>
			<span>{chip.label}</span>
			<strong>{chip.value}</strong>
		</>
	);
	const action = chip.action;
	if (!action) {
		return (
			<span
				className="ghostmux-header-chip"
				data-metric={chip.key}
				data-terminal-tour={tour ? "metrics" : undefined}
				aria-label={`${chip.label}: ${chip.value}`}
				title={chip.title}
			>
				{content}
			</span>
		);
	}
	return (
		<button
			type="button"
			className="ghostmux-header-chip ghostmux-header-chip--interactive"
			data-metric={chip.key}
			data-terminal-tour={tour ? "metrics" : undefined}
			aria-label={`${chip.label}: ${chip.value} — ${action.hint}`}
			title={chip.title}
			onClick={() => onAction(action)}
		>
			{content}
		</button>
	);
}

interface BarDropAt {
	kind: BarKind;
	row: BarRowId;
	id: string | null;
	side: BarSide | "end";
}

export interface BarLanding {
	id: string;
	toRow: BarRowId;
	beforeId: string | null;
}

export function landedLayout(layout: BarLayout, landing: BarLanding | null): BarLayout {
	if (landing === null) return layout;
	return moveBarItemTo(layout, landing.id, landing.toRow, landing.beforeId);
}

export function endLanding(held: BarHold, row: BarRowId): BarLanding {
	return {id: held.id, toRow: row, beforeId: null};
}

export function pointerBefore(mid: number | undefined, clientX: number): boolean {
	return mid === undefined || clientX < mid;
}

export function landingOn(
	layout: BarLayout,
	visible: readonly string[],
	held: BarHold,
	row: BarRowId,
	id: string,
	before: boolean,
): BarLanding {
	if (before) return {id: held.id, toRow: row, beforeId: id};
	const list = layout.items[row];
	const next = list.slice(list.indexOf(id) + 1).find((x) => x !== held.id && visible.includes(x)) ?? null;
	return {id: held.id, toRow: row, beforeId: next};
}

function sameLanding(a: BarLanding | null, b: BarLanding | null): boolean {
	if (a === null || b === null) return a === b;
	return a.id === b.id && a.toRow === b.toRow && a.beforeId === b.beforeId;
}

interface BarEdit {
	layout: BarLayout;
	shown: BarLayout;
	landing: BarLanding | null;
	editing: boolean;
	loading: boolean;
	held: BarHold | null;
	dragging: BarHold | null;
	dropAt: BarDropAt | null;
	announcement: string;
	toggleEditing: () => void;
	move: (
		kind: BarKind,
		row: BarRowId,
		id: string,
		targetId: string | null,
		refocus: boolean,
		visible: readonly string[],
		targetRow?: BarRowId,
	) => void;
	click: (kind: BarKind, row: BarRowId, id: string, visible: readonly string[]) => void;
	clickEnd: (row: BarRowId, visible: readonly string[]) => void;
	release: () => void;
	drag: RefObject<BarHold | null>;
	startDrag: (hold: BarHold) => void;
	endDrag: () => void;
	hover: (at: BarDropAt | null) => void;
	land: (at: BarLanding | null) => void;
	commitLanding: (fallback: BarLanding | null, visible: readonly string[]) => void;
	midOf: (row: BarRowId, id: string) => number | undefined;
}

type BarRead = "loading" | "ready" | "failed";

interface BarSheetProps extends BottomBarProps {
	bar: BarEdit;
}

function useBarSay() {
	const [said, setSaid] = useState({text: "", again: false});
	const say = useCallback((text: string) => {
		setSaid((prev) => ({text, again: prev.text === text && !prev.again}));
	}, []);
	return {say, announcement: said.again ? `${said.text} ` : said.text};
}

function useBarStore() {
	const [layout, setLayout] = useState<BarLayout>(defaultBarLayout);
	const [read, setRead] = useState<BarRead>("loading");
	const layoutRef = useRef(layout);
	const known = useRef(false);
	const live = useRef(true);
	const saving = useRef<Promise<unknown>>(Promise.resolve());

	const readStored = useCallback(async (): Promise<BarStored["state"]> => {
		const doc = await loadPrefs();
		if (!live.current) return "failed";
		const got = readStoredLayout(doc === null ? null : doc.prefs);
		if (got.state !== "failed") known.current = true;
		setRead(got.state === "failed" ? "failed" : "ready");
		if (got.state === "stored") {
			layoutRef.current = got.layout;
			setLayout(got.layout);
		}
		return got.state;
	}, []);

	useEffect(() => {
		live.current = true;
		void readStored();
		return () => {
			live.current = false;
		};
	}, [readStored]);

	const commit = useCallback(
		(next: BarLayout) => {
			layoutRef.current = next;
			setLayout(next);
			saving.current = saving.current.then(async () => {
				if (!known.current && (await readStored()) !== "none") return;
				await putPrefs({[BAR_LAYOUT_PREF_KEY]: layoutRef.current});
			});
		},
		[readStored],
	);

	return {layout, layoutRef, read, setRead, live, readStored, commit};
}

type BarStore = ReturnType<typeof useBarStore>;

function useBarRefocus(layout: BarLayout) {
	const focusKey = useRef<string | null>(null);
	useLayoutEffect(() => {
		const key = focusKey.current;
		focusKey.current = null;
		if (key !== null) document.querySelector<HTMLElement>(`[data-bar-handle="${key}"]`)?.focus();
	}, [layout]);
	return focusKey;
}

function useBarHold(say: (text: string) => void, hidden: boolean) {
	const [held, setHeld] = useState<BarHold | null>(null);
	const release = useCallback(() => {
		if (held === null) return;
		setHeld(null);
		say(`${barName(held.id)} put down.`);
	}, [held, say]);
	useEffect(() => {
		if (hidden) release();
	}, [hidden, release]);
	return {held, setHeld, release};
}

function useBarMove(store: BarStore, setHeld: (hold: BarHold | null) => void, say: (text: string) => void) {
	const focusKey = useBarRefocus(store.layout);
	return useCallback<BarEdit["move"]>(
		(kind, row, id, targetId, refocus, visible, targetRow = row) => {
			const before = store.layoutRef.current;
			const next = placeBar(before, kind, row, id, targetId, targetRow);
			say(moveWords(before, next, kind, row, id, visible));
			setHeld(null);
			if (next === before) return;
			const landed = kind === "item" ? (rowOf(next, id) ?? row) : row;
			focusKey.current = refocus ? handleKey(kind, landed, id) : null;
			store.commit(next);
		},
		[focusKey, say, setHeld, store],
	);
}

function useBarClick(hold: ReturnType<typeof useBarHold>, move: BarEdit["move"], say: (text: string) => void) {
	const {held, setHeld} = hold;
	return useCallback<BarEdit["click"]>(
		(kind, row, id, visible) => {
			const at: BarHold = {kind, row, id};
			const decision = decideClick(held, at);
			switch (decision.act) {
				case "pickup":
					setHeld(at);
					say(`${barName(id)} picked up. Choose a new place.`);
					return;
				case "putdown":
					setHeld(null);
					say(`${barName(id)} put down.`);
					return;
				case "move":
					move(kind, decision.from.row, decision.from.id, id, true, visible, row);
					return;
				case "refuse":
					say(refusalWords(decision.from));
			}
		},
		[held, move, say, setHeld],
	);
}

function useBarClickEnd(held: BarHold | null, move: BarEdit["move"]) {
	return useCallback<BarEdit["clickEnd"]>(
		(row, visible) => {
			if (held !== null && held.kind === "item") move("item", held.row, held.id, null, true, visible, row);
		},
		[held, move],
	);
}

function barItemMids(): Map<string, number> {
	const mids = new Map<string, number>();
	for (const el of Array.from(document.querySelectorAll<HTMLElement>("[data-bar-item]"))) {
		const key = el.getAttribute("data-bar-item");
		const box = el.getBoundingClientRect?.();
		if (key !== null && box !== undefined) mids.set(key, (box.left + box.right) / 2);
	}
	return mids;
}

function useBarDrag() {
	const drag = useRef<BarHold | null>(null);
	const mids = useRef<Map<string, number>>(new Map());
	const landingRef = useRef<BarLanding | null>(null);
	const [dragging, setDragging] = useState<BarHold | null>(null);
	const [dropAt, setDropAt] = useState<BarDropAt | null>(null);
	const [landing, setLanding] = useState<BarLanding | null>(null);
	const startDrag = useCallback((hold: BarHold) => {
		drag.current = hold;
		mids.current = barItemMids();
		window.requestAnimationFrame(() => {
			if (drag.current !== null) setDragging(hold);
		});
	}, []);
	const endDrag = useCallback(() => {
		drag.current = null;
		landingRef.current = null;
		setDragging(null);
		setDropAt(null);
		setLanding(null);
	}, []);
	const hover = useCallback((at: BarDropAt | null) => {
		setDropAt((prev) => (sameDrop(prev, at) ? prev : at));
	}, []);
	const land = useCallback((next: BarLanding | null) => {
		if (sameLanding(landingRef.current, next)) return;
		landingRef.current = next;
		setLanding(next);
	}, []);
	const midOf = useCallback((row: BarRowId, id: string) => mids.current.get(`${row}:${id}`), []);
	return {drag, dragging, dropAt, landing, landingRef, startDrag, endDrag, hover, land, midOf};
}

function useBarMode(store: BarStore, held: BarHold | null, setHeld: (hold: BarHold | null) => void, say: (text: string) => void) {
	const [editing, setEditing] = useState(false);
	const {read, setRead, live, readStored} = store;
	const toggleEditing = useCallback(() => {
		if (editing) {
			setHeld(null);
			say(editOffWords(held));
			setEditing(false);
			return;
		}
		if (read === "loading") {
			say("The saved bar order is still loading.");
			return;
		}
		const enter = () => {
			say("Bar edit mode on. Use the arrow keys on a handle to move it.");
			setEditing(true);
		};
		if (read === "ready") {
			enter();
			return;
		}
		setRead("loading");
		void readStored().then(() => {
			if (live.current) enter();
		});
	}, [editing, held, live, read, readStored, say, setHeld, setRead]);
	return {editing, toggleEditing};
}

function useBarEdit(sheetHidden: boolean): BarEdit {
	const {say, announcement} = useBarSay();
	const store = useBarStore();
	const hold = useBarHold(say, sheetHidden);
	const mode = useBarMode(store, hold.held, hold.setHeld, say);
	const move = useBarMove(store, hold.setHeld, say);
	const click = useBarClick(hold, move, say);
	const clickEnd = useBarClickEnd(hold.held, move);
	const dragState = useBarDrag();
	const {landingRef, endDrag, land, midOf} = dragState;
	const {setHeld} = hold;
	const commitLanding = useCallback<BarEdit["commitLanding"]>(
		(fallback, visible) => {
			const pick = landingRef.current ?? fallback;
			endDrag();
			setHeld(null);
			if (pick === null) return;
			const before = store.layoutRef.current;
			const next = landedLayout(before, pick);
			say(moveWords(before, next, "item", rowOf(before, pick.id) ?? pick.toRow, pick.id, visible));
			if (next !== before) store.commit(next);
		},
		[endDrag, landingRef, say, setHeld, store],
	);
	const shown = useMemo(() => landedLayout(store.layout, dragState.landing), [dragState.landing, store.layout]);
	return {
		layout: store.layout,
		shown,
		landing: dragState.landing,
		editing: mode.editing,
		loading: store.read === "loading",
		held: hold.held,
		dragging: dragState.dragging,
		dropAt: dragState.dropAt,
		announcement,
		toggleEditing: mode.toggleEditing,
		move,
		click,
		clickEnd,
		release: hold.release,
		drag: dragState.drag,
		startDrag: dragState.startDrag,
		endDrag,
		hover: dragState.hover,
		land,
		commitLanding,
		midOf,
	};
}

function sameDrop(a: BarDropAt | null, b: BarDropAt | null): boolean {
	if (a === null || b === null) return a === b;
	return a.kind === b.kind && a.row === b.row && a.id === b.id && a.side === b.side;
}

function isHolding(hold: BarHold | null, row: BarRowId, id: string): boolean {
	return hold !== null && hold.kind === "item" && hold.row === row && hold.id === id;
}

function dropMark(at: BarDropAt | null, kind: BarKind, row: BarRowId, id: string | null): BarDropAt["side"] | undefined {
	return at !== null && at.kind === kind && at.row === row && at.id === id ? at.side : undefined;
}

function heldItem(held: BarHold | null): held is BarHold {
	return held !== null && held.kind === "item";
}

function hoverItem(bar: BarEdit, row: BarRowId, id: string, e: DragEvent<HTMLElement>, visible: readonly string[]) {
	const held = bar.drag.current;
	if (!heldItem(held)) return;
	e.preventDefault();
	e.stopPropagation();
	if (held.id === id) return;
	bar.land(landingOn(bar.layout, visible, held, row, id, pointerBefore(bar.midOf(row, id), e.clientX)));
}

function dropItem(bar: BarEdit, e: DragEvent<HTMLElement>, visible: readonly string[]) {
	if (!heldItem(bar.drag.current)) return;
	e.preventDefault();
	e.stopPropagation();
	bar.commitLanding(null, visible);
}

function itemDropProps(bar: BarEdit, row: BarRowId, id: string, visible: readonly string[]) {
	return {
		onDragOver: (e: DragEvent<HTMLElement>) => hoverItem(bar, row, id, e, visible),
		onDrop: (e: DragEvent<HTMLElement>) => dropItem(bar, e, visible),
	};
}

function endDropProps(bar: BarEdit, row: BarRowId, visible: readonly string[]) {
	return {
		onDragOver: (e: DragEvent<HTMLElement>) => {
			const held = bar.drag.current;
			if (!heldItem(held)) return;
			e.preventDefault();
			e.stopPropagation();
			bar.land(endLanding(held, row));
		},
		onDrop: (e: DragEvent<HTMLElement>) => {
			const held = bar.drag.current;
			if (!heldItem(held)) return;
			e.preventDefault();
			e.stopPropagation();
			bar.commitLanding(endLanding(held, row), visible);
		},
	};
}

function rowMoveProps(bar: BarEdit, row: BarRowId) {
	return {
		onDragOver: (e: DragEvent<HTMLElement>) => {
			const held = bar.drag.current;
			if (held === null || held.kind !== "row") return;
			e.preventDefault();
			bar.hover({kind: "row", row, id: row, side: dropSide(bar.layout, held, row, row)});
		},
		onDrop: (e: DragEvent<HTMLElement>) => {
			const held = bar.drag.current;
			if (held === null || held.kind !== "row") return;
			e.preventDefault();
			e.stopPropagation();
			bar.endDrag();
			bar.move("row", held.row, held.id, row, false, bar.layout.rows);
		},
	};
}

function rowDropProps(bar: BarEdit, row: BarRowId, visible: readonly string[]) {
	const rowMove = rowMoveProps(bar, row);
	return {
		onDragOver: (e: DragEvent<HTMLElement>) => {
			const held = bar.drag.current;
			if (!heldItem(held)) {
				rowMove.onDragOver(e);
				return;
			}
			e.preventDefault();
			if (held.row !== row) bar.land(endLanding(held, row));
			else if (e.target === e.currentTarget && bar.landing === null) bar.land(endLanding(held, row));
		},
		onDrop: (e: DragEvent<HTMLElement>) => {
			const held = bar.drag.current;
			if (!heldItem(held)) {
				rowMove.onDrop(e);
				return;
			}
			e.preventDefault();
			bar.commitLanding(endLanding(held, row), visible);
		},
	};
}

function onBarHandleKey(
	e: KeyboardEvent<HTMLElement>,
	bar: BarEdit,
	kind: BarKind,
	row: BarRowId,
	id: string,
	visible: readonly string[],
) {
	if ((e.key === "Enter" || e.key === " ") && !hasModifier(e)) {
		e.preventDefault();
		bar.click(kind, row, id, visible);
		return;
	}
	const action = decideKey(e, kind, bar.held !== null);
	if (action.act === "release") {
		e.preventDefault();
		e.stopPropagation();
		bar.release();
	} else if (action.act === "step") {
		e.preventDefault();
		if ("across" in action) {
			const to = acrossTarget(bar.layout, visible, row, id, action.step);
			if (to === null) bar.move("item", row, id, id, true, visible);
			else bar.move("item", row, id, to.target, true, visible, to.row);
			return;
		}
		const list: readonly string[] = kind === "row" ? bar.layout.rows : bar.layout.items[row];
		bar.move(kind, row, id, stepTarget(list, visible, id, action.step), true, visible);
	}
}

function barDragProps(bar: BarEdit, kind: BarKind, row: BarRowId, id: string) {
	return {
		draggable: true,
		onDragStart: (e: DragEvent<HTMLElement>) => {
			e.stopPropagation();
			bar.startDrag({kind, row, id});
			e.dataTransfer.setData("text/plain", id);
			e.dataTransfer.effectAllowed = "move";
			const box = e.currentTarget.closest<HTMLElement>(kind === "row" ? "[data-bar-row]" : "[data-bar-item]");
			if (box !== null) e.dataTransfer.setDragImage?.(box, 8, 8);
		},
		onDragEnd: bar.endDrag,
	};
}

function barHandleProps(bar: BarEdit, kind: BarKind, row: BarRowId, id: string, visible: readonly string[]) {
	const hint =
		kind === "row"
			? "Press the Up or Down arrow key to move it, or click it and then click the new place."
			: "Press an arrow key to move it, or click it and then click the new place. The Up and Down keys move it to the next row.";
	return {
		...barDragProps(bar, kind, row, id),
		role: "button",
		tabIndex: 0,
		"data-bar-handle": handleKey(kind, row, id),
		"aria-label": `Move ${barName(id)}. ${hint}`,
		"aria-pressed": bar.held !== null && bar.held.kind === kind && bar.held.row === row && bar.held.id === id,
		onKeyDown: (e: KeyboardEvent<HTMLElement>) => onBarHandleKey(e, bar, kind, row, id, visible),
		onClick: () => bar.click(kind, row, id, visible),
	};
}

function BarRowFrame({
	rowId,
	bar,
	visible,
	boxed,
	children,
}: {
	rowId: BarRowId;
	bar: BarEdit;
	visible: readonly string[];
	boxed: boolean;
	children: ReactNode;
}) {
	const named = bar.editing || boxed;
	const lifted = bar.editing && [bar.held, bar.dragging].some((hold) => hold !== null && hold.kind === "row" && hold.row === rowId);
	return (
		<div
			className="home-terminal-shell-bar-row"
			role={named ? "group" : undefined}
			aria-label={named ? BAR_LABELS[rowId] : undefined}
			data-bar-row={rowId}
			data-editing={bar.editing ? "" : undefined}
			data-lifted={lifted ? "" : undefined}
			data-drop={dropMark(bar.dropAt, "row", rowId, rowId)}
			{...(bar.editing ? rowDropProps(bar, rowId, visible) : {})}
			{...(bar.editing ? barDragProps(bar, "row", rowId, rowId) : {})}
			onClick={
				bar.editing
					? (e) => {
							if (e.target === e.currentTarget) bar.click("row", rowId, rowId, bar.layout.rows);
						}
					: undefined
			}
		>
			{bar.editing ? (
				<span className="home-terminal-shell-bar-edit-label" {...barHandleProps(bar, "row", rowId, rowId, bar.layout.rows)}>
					{BAR_LABELS[rowId]}
				</span>
			) : null}
			{children}
		</div>
	);
}

function BarPlaceholderIcon({id}: {id: string}) {
	return (
		<svg
			width="16"
			height="16"
			viewBox="0 0 16 16"
			fill={id === "sidebar-toggle" ? "none" : "currentColor"}
			stroke={id === "sidebar-toggle" ? "currentColor" : "none"}
			strokeWidth="1.5"
			strokeLinecap="round"
			aria-hidden="true"
		>
			{id === "sidebar-toggle" ? (
				<>
					<line x1="1.5" y1="3.5" x2="14.5" y2="3.5" />
					<line x1="1.5" y1="8" x2="14.5" y2="8" />
					<line x1="1.5" y1="12.5" x2="14.5" y2="12.5" />
				</>
			) : (
				<>
					<circle cx="3" cy="8" r="1.4" />
					<circle cx="8" cy="8" r="1.4" />
					<circle cx="13" cy="8" r="1.4" />
				</>
			)}
		</svg>
	);
}

function BarPlaceholder({id}: {id: string}) {
	return (
		<span className="ghostmux-header-chip" data-bar-placeholder={id} aria-hidden="true">
			<BarPlaceholderIcon id={id} />
			{barName(id)}
		</span>
	);
}

function BarItem({
	bar,
	row,
	id,
	visible,
	end,
	children,
}: {
	bar: BarEdit;
	row: BarRowId;
	id: string;
	visible: readonly string[];
	end: ReactNode;
	children: ReactNode;
}) {
	const drop = bar.editing ? itemDropProps(bar, row, id, visible) : undefined;
	const lifted = isHolding(bar.held, row, id) || isHolding(bar.dragging, row, id);
	return (
		<span
			className="home-terminal-shell-bar-item"
			data-bar-item={`${row}:${id}`}
			data-flip={`item:${id}`}
			data-editing={bar.editing ? "" : undefined}
			data-lifted={lifted ? "" : undefined}
			{...drop}
			{...(bar.editing ? barHandleProps(bar, "item", row, id, visible) : {})}
		>
			<span className="home-terminal-shell-bar-body" data-bar-body inert={bar.editing}>
				{children}
			</span>
			{end}
		</span>
	);
}

function BarEndSlot({bar, row, visible, floating}: {bar: BarEdit; row: BarRowId; visible: readonly string[]; floating: boolean}) {
	const carrying = bar.held?.kind === "item" || bar.dragging?.kind === "item";
	if (!bar.editing || !carrying) return null;
	const drop = endDropProps(bar, row, visible);
	return (
		<button
			type="button"
			className="home-terminal-shell-bar-end-slot"
			data-float={floating ? "" : undefined}
			tabIndex={floating ? -1 : undefined}
			aria-hidden={floating ? true : undefined}
			data-flip={`end:${row}`}
			aria-label={`Place at the end of ${BAR_LABELS[row]}`}
			onClick={(e) => {
				e.stopPropagation();
				bar.clickEnd(row, visible);
			}}
			onKeyDown={(e) => e.stopPropagation()}
			onDragOver={drop.onDragOver}
			onDrop={drop.onDrop}
		>
			<svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" aria-hidden="true">
				<path d="M8 3v10" />
				<path d="M3 8h10" />
			</svg>
		</button>
	);
}

function BarGhost({bar, id, visible}: {bar: BarEdit; id: string; visible: readonly string[]}) {
	return (
		<span
			className="home-terminal-shell-bar-ghost"
			data-bar-ghost={id}
			aria-hidden="true"
			onDragOver={(e) => {
				if (!heldItem(bar.drag.current)) return;
				e.preventDefault();
				e.stopPropagation();
			}}
			onDrop={(e) => {
				if (!heldItem(bar.drag.current)) return;
				e.preventDefault();
				e.stopPropagation();
				bar.commitLanding(null, visible);
			}}
		>
			{barName(id)}
		</span>
	);
}

function BarItems({bar, row, items, visible}: {bar: BarEdit; row: BarRowId; items: Record<string, ReactNode>; visible: readonly string[]}) {
	const landing = bar.landing;
	const source = landing === null ? row : rowOf(bar.layout, landing.id);
	const list = landing !== null && landing.toRow === row ? bar.shown.items[row] : bar.layout.items[row];
	const ids = list.filter((id) => visible.includes(id));
	return (
		<>
			{ids.map((id, at) =>
				landing !== null && id === landing.id && source !== row ? (
					<BarGhost key={id} bar={bar} id={id} visible={visible} />
				) : (
					<BarItem
						key={id}
						bar={bar}
						row={row}
						id={id}
						visible={visible}
						end={at === ids.length - 1 ? <BarEndSlot bar={bar} row={row} visible={visible} floating /> : null}
					>
						{items[id] ?? <BarPlaceholder id={id} />}
					</BarItem>
				),
			)}
			{ids.length === 0 ? <BarEndSlot bar={bar} row={row} visible={visible} floating={false} /> : null}
		</>
	);
}

function BarSheet(props: BarSheetProps) {
	const {stackedLayout, barSheetRef, bar} = props;
	const items = useBarItems(props);
	const visible = bar.layout.rows
		.flatMap((row) => bar.layout.items[row])
		.filter((id) => (items[id] ?? null) !== null || (bar.editing && barHoldsPlace(id)));
	useBarMotion(barSheetRef, bar.editing);
	return (
		<div
			id="home-terminal-shell-bar-sheet"
			ref={barSheetRef}
			className="home-terminal-shell-bar-sheet"
			role={stackedLayout ? "dialog" : undefined}
			aria-label={stackedLayout ? "Terminal tools and status" : undefined}
			tabIndex={stackedLayout ? -1 : undefined}
		>
			{bar.layout.rows.map((rowId) => (
				<BarRowFrame key={rowId} rowId={rowId} bar={bar} visible={visible} boxed={stackedLayout}>
					<BarItems bar={bar} row={rowId} items={items} visible={visible} />
					{rowId === "home" ? <EditBarButton bar={bar} /> : null}
				</BarRowFrame>
			))}
		</div>
	);
}

function metricItems(
	chips: readonly BarMetricChip[],
	onAction: (action: MetricChipAction) => void,
	layout: BarLayout,
): Record<string, ReactNode> {
	const byId = new Map(chips.map((chip) => [`metric-${chip.key}`, chip]));
	const anchor = layout.rows.flatMap((row) => layout.items[row]).find((id) => byId.has(id));
	return Object.fromEntries(
		BAR_METRIC_IDS.map((id) => {
			const chip = byId.get(id);
			return [id, chip === undefined ? null : <MetricChipView chip={chip} onAction={onAction} tour={id === anchor} />];
		}),
	);
}

function headItems({
	sidebarOpen,
	onToggleSidebar,
	stackedLayout,
	barSheetOpen,
}: BarSheetProps): Record<string, ReactNode> {
	return {
		"sidebar-toggle":
			stackedLayout && barSheetOpen ? <SidebarToggle sidebarOpen={sidebarOpen} onToggleSidebar={onToggleSidebar} /> : null,
	};
}

function useBarItems(props: BarSheetProps): Record<string, ReactNode> {
	const {
		bar,
		metricChips,
		handleMetricChipAction,
		postAttachPathToIframe,
		getFocusedSessionId,
		attachBlocked,
		now,
		graphMode,
		toggleGraphPanel,
		toggleGraphBg,
		ae86,
		starshipPlay,
		fullscreenSupported,
		isFullscreen,
		toggleFullscreen,
		setBarSheetOpen,
		sendShellUiAction,
		overflow,
	} = props;
	const tools = useShellBarTools({
		onAttachPath: postAttachPathToIframe,
		getFocusedSessionId,
		attachBlocked,
	});
	const host = useHostStatusPills();
	const run = ae86ControlButtons({
		play: ae86.play,
		muted: ae86.muted,
		toggleMute: ae86.toggleMute,
		className: BAR_BTN,
	});
	return {
		...metricItems(metricChips, handleMetricChipAction, bar.layout),
		...host,
		...headItems(props),
		clock: (
			<span
				className="ghostmux-header-chip home-terminal-shell-clock"
				data-metric="clock"
				aria-hidden="true"
			>
				<strong>{formatLocalClock(now)}</strong>
			</span>
		),
		"graph-panel": (
			<Button variant="outline" size="sm"
				type="button"
				aria-pressed={isGraphPanelActive(graphMode)}
				onClick={toggleGraphPanel}
				className={BAR_BTN}
				title="Show the Living Graph beside the terminal. Drag its grip to the other side, or to the top or bottom for its own pane"
			>
				Graph panel
			</Button>
		),
		"graph-bg": (
			<Button variant="outline" size="sm"
				type="button"
				aria-pressed={graphMode === "bg"}
				onClick={toggleGraphBg}
				className={BAR_BTN}
				title="Show the Living Graph as a dim ambient background behind the terminal"
			>
				Graph bg
			</Button>
		),
		"run-play": (
			<>
				{run.play}
				<Button variant="outline" size="sm"
					type="button"
					aria-label="Play the Starship launch"
					title="Starship launch"
					className={BAR_BTN}
					onClick={starshipPlay}
				>
					Launch
				</Button>
			</>
		),
		"run-mute": run.mute,
		fullscreen: fullscreenSupported ? (
			<Button variant="outline" size="sm"
				type="button"
				aria-pressed={isFullscreen}
				onClick={toggleFullscreen}
				className={BAR_BTN}
				aria-label={isFullscreen ? "Exit fullscreen" : "Enter fullscreen"}
				title={isFullscreen ? "Exit fullscreen" : "Enter fullscreen"}
			>
				<svg
					width="16"
					height="16"
					viewBox="0 0 16 16"
					fill="none"
					stroke="currentColor"
					strokeWidth="1.5"
					strokeLinecap="round"
					strokeLinejoin="round"
					aria-hidden="true"
				>
					<path d="M2 6V2h4" />
					<path d="M14 6V2h-4" />
					<path d="M2 10v4h4" />
					<path d="M14 10v4h-4" />
				</svg>
			</Button>
		) : null,
		leader: (
			<Button variant="outline" size="sm"
				type="button"
				aria-label="Leader key"
				title="Leader key"
				className={BAR_BTN}
				onClick={() => {
					setBarSheetOpen(false);
					sendShellUiAction("leader");
				}}
			>
				<svg
					width="16"
					height="16"
					viewBox="0 0 16 16"
					fill="none"
					stroke="currentColor"
					strokeWidth="1.5"
					strokeLinecap="round"
					strokeLinejoin="round"
					aria-hidden="true"
				>
					<circle cx="8" cy="8" r="2" />
					<path d="M8 1v3" />
					<path d="M8 12v3" />
					<path d="M1 8h3" />
					<path d="M12 8h3" />
				</svg>
			</Button>
		),
		help: (
			<Button variant="outline" size="sm"
				type="button"
				aria-label="Help"
				title="Help"
				className={BAR_BTN}
				onClick={() => {
					setBarSheetOpen(false);
					sendShellUiAction("help");
				}}
			>
				<svg
					width="16"
					height="16"
					viewBox="0 0 16 16"
					fill="none"
					stroke="currentColor"
					strokeWidth="1.5"
					strokeLinecap="round"
					strokeLinejoin="round"
					aria-hidden="true"
				>
					<circle cx="8" cy="8" r="6.5" />
					<path d="M6.2 6.2a1.8 1.8 0 1 1 2.6 1.6c-.6.4-.8.7-.8 1.4" />
					<circle cx="8" cy="11.2" r="0.1" fill="currentColor" />
				</svg>
			</Button>
		),
		palette: (
			<Button variant="outline" size="sm"
				type="button"
				aria-label="Command palette"
				title="Command palette (Ctrl+Shift+P)"
				className={BAR_BTN}
				onClick={() => {
					setBarSheetOpen(false);
					sendShellUiAction("command-palette");
				}}
			>
				<svg
					width="16"
					height="16"
					viewBox="0 0 16 16"
					fill="none"
					stroke="currentColor"
					strokeWidth="1.5"
					strokeLinecap="round"
					strokeLinejoin="round"
					aria-hidden="true"
				>
					<path d="M4 2 2 8l2 6" />
					<path d="M12 2l2 6-2 6" />
					<path d="M9 2l-2 12" />
				</svg>
			</Button>
		),
		overflow: (
			<Button variant="outline" size="sm"
				ref={overflow.buttonRef}
				type="button"
				aria-label="More terminal actions"
				aria-haspopup="menu"
				aria-expanded={overflow.menuOpen}
				title="More terminal actions"
				className={BAR_BTN}
				onPointerDown={overflow.onButtonPointerDown}
				onClick={overflow.onButtonClick}
			>
				<svg
					width="16"
					height="16"
					viewBox="0 0 16 16"
					fill="currentColor"
					aria-hidden="true"
				>
					<circle cx="3" cy="8" r="1.4" />
					<circle cx="8" cy="8" r="1.4" />
					<circle cx="13" cy="8" r="1.4" />
				</svg>
			</Button>
		),
		...tools,
	};
}

function EditBarButton({bar}: {bar: BarEdit}) {
	return (
		<Button variant="outline" size="sm"
			type="button"
			data-flip="edit-toggle"
			aria-pressed={bar.editing}
			aria-disabled={bar.loading ? true : undefined}
			title={
				bar.editing
					? "Done editing"
					: bar.loading
						? "The saved bar order is still loading."
						: "Change the order of the bar buttons and rows. Drag a button to move it. To move a row, press Tab to its name, then press the Up or Down arrow key."
			}
			className={`${BAR_BTN} aria-disabled:cursor-not-allowed aria-disabled:opacity-60`}
			onClick={bar.toggleEditing}
		>
			<span className="home-terminal-shell-edit-label">{bar.editing ? "Done editing" : "Edit bar"}</span>
		</Button>
	);
}

function UsageRow({
	getFocusedSessionId,
	focusSessionInIframe,
}: {
	getFocusedSessionId: () => string | null;
	focusSessionInIframe: (sessionId: string) => void;
}) {
	return (
		<div className="home-terminal-shell-usage-row">
			<ClaudeUsageBar getFocusedSessionId={getFocusedSessionId} />
			<WatchdogChip onFocusSession={focusSessionInIframe} />
		</div>
	);
}

function UsageSlot(props: {
	getFocusedSessionId: () => string | null;
	focusSessionInIframe: (sessionId: string) => void;
}) {
	const ready = useFirstPaneUsable();
	if (ready) return <UsageRow {...props} />;
	return (
		<div className="home-terminal-shell-usage-row home-terminal-shell-usage-row--pending">
			<ClaudeUsageBarView accounts={null} loading error={null} now={0} />
		</div>
	);
}
