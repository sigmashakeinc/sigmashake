import {
	useCallback,
	useEffect,
	useMemo,
	useRef,
	useSyncExternalStore,
	type CSSProperties,
	type ReactNode,
} from "react";
import { subscribeTheme } from "../../hooks/useTheme";
import { trapTabKey, visibleFocusables } from "../../lib/focus-trap";
import type { NavSection } from "../../lib/nav-sections";
import { ChannelSidebar } from "./ChannelSidebar";
import { Rail } from "./Rail";
import { buildAreas, visibleAreaIndex, type RailArea } from "./rail-model";
import { SearchRow } from "./SearchRow";
import {
	adjacentChannelPath,
	channelKeyDelta,
	createDrawerCloseTracker,
	DRAWER_MEDIA_QUERY,
	drawerIsModal,
	escapeTarget,
	resolveShellTheme,
	type DrawerCloseTracker,
} from "./shell-model";
import {
	type PanelRegistration,
	ShellPanelContext,
	ThreadPanel,
	useShellPanel,
} from "./ThreadPanel";
import { useDaemonPresence, useShellBadges } from "./useShellSignals";
import { UserPanel } from "./UserPanel";
import "./shell-host.css";

const CONTRAST_QUERY = "(prefers-contrast: more)";

function subscribeShellTheme(onChange: () => void): () => void {
	const stopTheme = subscribeTheme(onChange);
	const contrast = window.matchMedia(CONTRAST_QUERY);
	contrast.addEventListener("change", onChange);
	return () => {
		stopTheme();
		contrast.removeEventListener("change", onChange);
	};
}

function themeSnapshot(): string {
	return resolveShellTheme(
		document.documentElement.getAttribute("data-theme"),
		window.matchMedia(CONTRAST_QUERY).matches,
	);
}

function useShellTheme(): string {
	return useSyncExternalStore(subscribeShellTheme, themeSnapshot, () => "dark");
}

function subscribeNarrow(onChange: () => void): () => void {
	const media = window.matchMedia(DRAWER_MEDIA_QUERY);
	media.addEventListener("change", onChange);
	return () => media.removeEventListener("change", onChange);
}

function useNarrowViewport(): boolean {
	return useSyncExternalStore(
		subscribeNarrow,
		() => window.matchMedia(DRAWER_MEDIA_QUERY).matches,
		() => false,
	);
}

function isTyping(target: EventTarget | null): boolean {
	if (!(target instanceof HTMLElement)) return false;
	return (
		target.isContentEditable ||
		target.closest("input, textarea, select") !== null
	);
}

function isBoardField(target: EventTarget | null): boolean {
	return (
		isTyping(target) &&
		target instanceof HTMLElement &&
		target.closest(".nb-board") !== null
	);
}

function modalIsOpen(): boolean {
	return document.querySelector('[role="dialog"][aria-modal="true"]') !== null;
}

export const MAIN_CONTENT_ID = "ssg-main-content";

export function SkipLink() {
	return (
		<a
			className="ssg-skip-link"
			href={`#${MAIN_CONTENT_ID}`}
			onClick={(e) => {
				e.preventDefault();
				document.getElementById(MAIN_CONTENT_ID)?.focus();
			}}
		>
			Skip to main content
		</a>
	);
}

export interface ShellFrameProps {
	pathname: string;
	sections: readonly NavSection[];
	terminal: boolean;
	navOpen: boolean;
	onNavOpenChange: (open: boolean) => void;
	onNavigate: (path: string) => void;
	topbar: ReactNode;
	status?: ReactNode;
	settings?: ReactNode;
	controls: ReactNode;
	children: ReactNode;
}

interface LiveShellState {
	pathname: string;
	areas: readonly RailArea[];
	navOpen: boolean;
	modalDrawer: boolean;
	panel: PanelRegistration | null;
}

function handleEscape(
	e: KeyboardEvent,
	state: LiveShellState,
	closeDrawer: () => void,
): boolean {
	const layer = escapeTarget(e, {
		panelOpen: state.panel !== null,
		drawerOpen: state.navOpen,
		drawerIsModal: state.modalDrawer,
		modalOpen: modalIsOpen(),
	});
	if (layer === "panel") {
		state.panel?.close();
	} else if (layer === "drawer") {
		closeDrawer();
	}
	return layer !== null;
}

function handleChannelKey(
	e: KeyboardEvent,
	state: LiveShellState,
	onNavigate: (path: string) => void,
): void {
	const delta = channelKeyDelta(e);
	if (delta === null || e.defaultPrevented || isTyping(e.target)) return;
	if (modalIsOpen()) return;
	const next = adjacentChannelPath(
		state.areas,
		state.pathname,
		delta,
		visibleAreaIndex(state.areas, state.pathname),
	);
	if (next === null) return;
	e.preventDefault();
	onNavigate(next);
}

function useShellKeys(
	live: { current: LiveShellState },
	closeDrawer: () => void,
	onNavigate: (path: string) => void,
): void {
	useEffect(() => {
		function onKeyDown(e: KeyboardEvent) {
			const state = live.current;
			if (isBoardField(e.target)) return;
			if (handleEscape(e, state, closeDrawer)) return;
			handleChannelKey(e, state, onNavigate);
		}
		document.addEventListener("keydown", onKeyDown);
		return () => document.removeEventListener("keydown", onKeyDown);
	}, [live, closeDrawer, onNavigate]);
}

function useDrawerFocus(
	navOpen: boolean,
	closeTracker: { current: DrawerCloseTracker },
): void {
	useEffect(() => {
		if (!navOpen) return;
		const opener = document.activeElement;
		const target =
			document.querySelector<HTMLElement>(".ss-sidebar .ss-channel[aria-current]") ??
			document.querySelector<HTMLElement>('.ss-rail .ss-rail-item[tabindex="0"]');
		target?.focus({ preventScroll: true });
		return () => {
			if (!closeTracker.current.takeFocusReturn()) return;
			const back =
				opener instanceof HTMLElement &&
				opener.isConnected &&
				opener !== document.body
					? opener
					: document.getElementById("hig-sidebar-toggle-btn");
			back?.focus({ preventScroll: true });
		};
	}, [navOpen, closeTracker]);
}

function restoreFocusToDrawer(
	panels: Array<Element | null>,
	openSelector: string,
	lastIndex: number,
): void {
	const active = document.activeElement;
	if (active !== null && active !== document.body) return;
	if (document.querySelector(openSelector) === null) return;
	const items = visibleFocusables(panels);
	items[Math.min(lastIndex, items.length - 1)]?.focus({ preventScroll: true });
}

function observePanels(observer: MutationObserver, panels: Array<Element | null>): void {
	for (const panel of panels) {
		if (panel === null) continue;
		observer.observe(panel, {
			childList: true,
			subtree: true,
			attributes: true,
			attributeFilter: ["disabled", "hidden", "inert"],
		});
	}
}

function useDrawerTrap(navOpen: boolean, modalDrawer: boolean): void {
	useEffect(() => {
		if (!navOpen || !modalDrawer) return;
		const panels = () => [
			document.querySelector(".ss-rail"),
			document.querySelector(".ss-sidebar"),
		];
		const openDrawer = '.ss-app[data-drawer="open"]';
		function onTab(e: KeyboardEvent) {
			trapTabKey(e, [...panels()]);
		}
		let lastIndex = 0;
		function onFocusIn(e: FocusEvent) {
			const at = visibleFocusables(panels()).indexOf(e.target as HTMLElement);
			if (at !== -1) lastIndex = at;
		}
		const restoreLostFocus = () =>
			restoreFocusToDrawer(panels(), openDrawer, lastIndex);
		const observer = new MutationObserver(restoreLostFocus);
		observePanels(observer, panels());
		document.addEventListener("keydown", onTab);
		document.addEventListener("focusin", onFocusIn);
		return () => {
			observer.disconnect();
			document.removeEventListener("keydown", onTab);
			document.removeEventListener("focusin", onFocusIn);
		};
	}, [navOpen, modalDrawer]);
}

function appAttributes(
	terminal: boolean,
	navOpen: boolean,
	detailOpen: boolean,
): Record<string, string> {
	const attrs: Record<string, string> = {};
	if (terminal) attrs["data-route"] = "terminal";
	if (navOpen) attrs["data-drawer"] = "open";
	if (detailOpen) attrs["data-detail"] = "open";
	return attrs;
}

function detailStyle(panel: PanelRegistration | null): CSSProperties | undefined {
	if (!panel?.wide) return undefined;
	return { "--ss-shell-detail-w": "min(600px, 46vw)" } as CSSProperties;
}

export function ShellFrame({
	pathname,
	sections,
	terminal,
	navOpen,
	onNavOpenChange,
	onNavigate,
	topbar,
	status,
	settings,
	controls,
	children,
}: ShellFrameProps) {
	const theme = useShellTheme();
	const unread = useShellBadges(pathname);
	const presence = useDaemonPresence();
	const panel = useShellPanel();
	const areas = useMemo(() => buildAreas(sections), [sections]);
	const showSearch = !terminal;

	const modalDrawer = drawerIsModal(terminal, useNarrowViewport());
	const live = useRef<LiveShellState>({
		pathname,
		areas,
		navOpen,
		modalDrawer,
		panel: panel.registration,
	});
	live.current = {
		pathname,
		areas,
		navOpen,
		modalDrawer,
		panel: panel.registration,
	};

	const closeTracker = useRef(createDrawerCloseTracker());
	useEffect(() => {
		closeTracker.current.markNavigation(live.current.navOpen);
		onNavOpenChange(false);
	}, [pathname, onNavOpenChange]);

	const closeDrawerAndFocusToggle = useCallback(() => {
		onNavOpenChange(false);
		document
			.getElementById("hig-sidebar-toggle-btn")
			?.focus({ preventScroll: true });
	}, [onNavOpenChange]);

	useShellKeys(live, closeDrawerAndFocusToggle, onNavigate);
	useDrawerFocus(navOpen, closeTracker);
	useDrawerTrap(navOpen, modalDrawer);

	return (
		<ShellPanelContext.Provider value={panel.api}>
			<div className="ssg-shell-frame hig-app">
				<div
					className="ss-app"
					data-theme={theme}
					{...appAttributes(terminal, navOpen, panel.registration !== null)}
					style={detailStyle(panel.registration)}
					onClick={(e) => {
						if (navOpen && e.target === e.currentTarget) {
							closeDrawerAndFocusToggle();
						}
					}}
				>
					<SkipLink />
					{showSearch && <SearchRow>{status}</SearchRow>}
					<Rail areas={areas} pathname={pathname} unread={unread} />
					<ChannelSidebar
						areas={areas}
						pathname={pathname}
						unread={unread}
						controls={controls}
						inertWhenClosed={terminal && !navOpen}
						onClose={modalDrawer ? closeDrawerAndFocusToggle : undefined}
					>
						<UserPanel
							presence={presence}
							showTools
							menu={settings}
						/>
					</ChannelSidebar>
					<div className="ss-main">{topbar}{children}</div>
					<ThreadPanel
						registration={panel.registration}
						bodyRef={panel.bodyRef}
					/>
				</div>
			</div>
		</ShellPanelContext.Provider>
	);
}
