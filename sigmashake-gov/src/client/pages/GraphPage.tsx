import {
	type Dispatch,
	type RefObject,
	type SetStateAction,
	useCallback,
	useDeferredValue,
	useEffect,
	useMemo,
	useRef,
	useState,
} from "react";
import type { EvalBurst } from "../core/eval-burst";
import { Badge, StatusPill } from "../components/ui/badge";
import { Button, buttonClass, IconButton } from "../components/ui/button";
import { CountUp } from "../components/bits";
import { Card } from "../components/ui/card";
import { Eyebrow } from "../components/ui/section-header";
import { DECISION_TEXT_CLASS } from "../components/ui/tone";
import { ActivityFeed } from "../components/graph/ActivityFeed";
import {
	type AuditLogEntry,
	AuditLogPanel,
} from "../components/graph/AuditLogPanel";
import { DopamineHUD } from "../components/graph/DopamineHUD";
import { planFullGridRailLayout } from "../components/graph/graph-panel-layout";
import { Legend } from "../components/graph/Legend";
import { NetworkGraph } from "../components/graph/NetworkGraph";
import { NodeInspector } from "../components/graph/NodeInspector";
import { ChartTypeMenu } from "../components/graph/charts/ChartTypeMenu";
import {
	type ChartType,
	loadDefaultChartType,
	loadSessionChartTypes,
	nextChartType,
	saveDefaultChartType,
	saveSessionChartTypes,
} from "../components/graph/charts/chart-types";
import {
	type GraphViewMode,
	SessionGraphPanel,
} from "../components/graph/SessionGraphPanel";
import {
	LivingGraphCanvas,
	type LivingGraphCanvasProps,
} from "../components/graph/living/LivingGraphCanvas";
import { LivingHostsPopover } from "../components/graph/living/LivingHostsPopover";
import { LivingHud } from "../components/graph/living/LivingHud";
import type {
	LivingNode,
	LivingStats,
} from "../components/graph/living/living-graph-model";
import { mergeStreamIntoFeed } from "../components/graph/living/living-peers";
import { livingFeedSettled } from "../components/graph/living/living-render";
import {
	LIVING_FEED_ERROR_THRESHOLD,
	mergeLivingBursts,
	useLivingFeed,
} from "../components/graph/living/useLivingFeed";
import {
	burstSelectionId,
	isSelectionAuditFresh,
	resolveSelectedBurst,
} from "../components/graph/selection";
import { Timeline } from "../components/graph/Timeline";
import { sessionKeyOf } from "../components/graph/types";
import { ALL_PROJECTS, useActiveProject } from "../hooks/useActiveProject";
import { useEvalBurst, useEvalBurstSeq } from "../hooks/useEvalBurst";
import { useFetch } from "../hooks/useFetch";
import { useSseEvents } from "../hooks/useSseEvents";
import {
	selectActiveSessions,
	useGraphStream,
} from "../hooks/useGraphStream";
import { useStreamSfx } from "../hooks/useStreamSfx";
import { roleLimit, useRoleDisabled } from "../lib/whoami";
import { after } from "../lib/timers";
import {
	type AuditPlaybackEntry,
	type AuditPlaybackHandle,
	startAuditPlayback,
} from "../lib/audit-playback";
import {
	isGraphEmbedFrameAllRequest,
	isGraphEmbedRequest,
} from "../lib/nav-state";
import {
	computeLiveCounters,
	countersHydrated,
	type Stats,
} from "./command-bridge-counters";

const PANEL_FADE_MS = 1200;
const LIVE_THRESHOLD_MS = 30_000;
const HERO_STICKY_MS = 3000;
const FULL_GRID_LIMIT = 6;
const SPOTLIGHT_THUMB_LIMIT = 3;
const RAIL_DEFAULT_LIMIT = 4;
const HISTORICAL_DEFAULT_LIMIT = 6;
const PANEL_STATE_KEY = "graph.panelState.v1";
const PANEL_STATE_MAX_AGE_MS = 4 * 60 * 60 * 1000;
const LIVING_SIGNAL_EVENTS = [
	"eval-burst",
	"counters-updated",
	"activity-updated",
];
const COUNTERS_REFETCH_GAP_MS = 3_000;

export function throttleWaitMs(
	lastAtMs: number,
	nowMs: number,
	gapMs: number,
): number {
	return Math.max(0, lastAtMs + gapMs - nowMs);
}

export function useThrottledTick(signal: number, gapMs: number): number {
	const [tick, setTick] = useState(0);
	const seenRef = useRef(signal);
	const lastAtRef = useRef(Number.NEGATIVE_INFINITY);
	const timerRef = useRef<(() => void) | null>(null);
	useEffect(() => {
		if (seenRef.current === signal) return;
		seenRef.current = signal;
		if (timerRef.current !== null) return;
		const wait = throttleWaitMs(lastAtRef.current, performance.now(), gapMs);
		timerRef.current = after(wait, () => {
			timerRef.current = null;
			lastAtRef.current = performance.now();
			setTick((t) => t + 1);
		});
	}, [signal, gapMs]);
	useEffect(
		() => () => {
			if (timerRef.current !== null) timerRef.current();
			timerRef.current = null;
		},
		[],
	);
	return tick;
}

const LIVING_MAX_ROWS = 1200;

interface PanelState {
	pinned: boolean;
	pinnedAt: number;
	minimized: boolean;
	firstSeenAt: number;
}

interface PanelEntry {
	key: string;
	bursts: readonly EvalBurst[];
	newestTs: number;
	fadingOutAt: number | null;
	state: PanelState;
}

function partitionBySession(
	bursts: readonly EvalBurst[],
	prev: Map<string, EvalBurst[]>,
): Map<string, EvalBurst[]> {
	const m = new Map<string, EvalBurst[]>();
	for (const b of bursts) {
		const key = sessionKeyOf(b);
		const list = m.get(key);
		if (list) list.push(b);
		else m.set(key, [b]);
	}
	for (const [key, next] of m) {
		const old = prev.get(key);
		if (
			old &&
			old.length === next.length &&
			old[old.length - 1] === next[next.length - 1]
		) {
			m.set(key, old);
		}
	}
	return m;
}

function loadPanelStates(): Map<string, PanelState> {
	if (typeof window === "undefined") return new Map();
	try {
		const raw = window.localStorage.getItem(PANEL_STATE_KEY);
		if (!raw) return new Map();
		const obj = JSON.parse(raw) as Record<string, PanelState>;
		return new Map(Object.entries(obj));
	} catch {
		return new Map();
	}
}

function savePanelStates(states: Map<string, PanelState>): void {
	if (typeof window === "undefined") return;
	try {
		const obj: Record<string, PanelState> = {};
		for (const [k, v] of states) obj[k] = v;
		window.localStorage.setItem(PANEL_STATE_KEY, JSON.stringify(obj));
	} catch {
	}
}

type GraphStream = ReturnType<typeof useGraphStream>;
type StreamSfx = ReturnType<typeof useStreamSfx>;
type LivingFeed = ReturnType<typeof useLivingFeed>;
type Playback = GraphStream["snapshot"]["playback"];
type PageViewMode = "panels" | "network" | "living";
type SelectAnchor = { x: number; y: number };
type SelectHandler = (id: string | null, anchor?: SelectAnchor) => void;

interface AuditLogState {
	sessionKey: string;
	entries: AuditLogEntry[];
	loading: boolean;
	error: string | null;
}

interface FpsReadout {
	fps: number;
	active: number;
	hitches: number;
}

interface TickerStats {
	evals: number;
	blocks: number;
	avgMs: number;
	hydrated: boolean;
	agents: number;
}

interface LingerEntry {
	bursts: EvalBurst[];
	diedAt: number;
	newestTs: number;
}

interface PanelLayoutPlan {
	hero: PanelEntry | null;
	grid: PanelEntry[];
	rail: PanelEntry[];
	overflow: PanelEntry[];
}

interface StableCallbacks {
	onTogglePin: Map<string, () => void>;
	onToggleMinimize: Map<string, () => void>;
	onToggleFullscreen: Map<string, () => void>;
	onClose: Map<string, () => void>;
	onFrameTime: Map<string, (ms: number) => void>;
	onPromote: Map<string, () => void>;
	onChartType: Map<string, (t: ChartType) => void>;
}

interface PanelActions {
	togglePin: (key: string) => void;
	toggleMinimize: (key: string) => void;
	toggleFullscreen: (key: string) => void;
	clearActiveSessions: (keys: string[]) => Promise<void>;
	handleFrameTime: (key: string, ms: number) => void;
	promoteToHero: (key: string) => void;
	setChartTypeForSession: (key: string, t: ChartType) => void;
}

const VIEW_MODES = ["full", "feed", "stream", "broadcast"] as const;
const PAGE_VIEW_MODES = ["living", "panels", "network"] as const;
const VIEW_MODE_KEY = "graph.viewMode.v1";
const PAGE_VIEW_MODE_KEY = "graph.pageViewMode.v2";
const VIEW_MODE_NEXT: Record<GraphViewMode, GraphViewMode> = {
	full: "feed",
	feed: "stream",
	stream: "broadcast",
	broadcast: "full",
};
const EMPTY_FPS: FpsReadout = { fps: 0, active: 0, hitches: 0 };

function readStoredChoice<T extends string>(
	key: string,
	allowed: readonly T[],
	fallback: T,
): T {
	if (typeof window === "undefined") return fallback;
	try {
		const v = window.localStorage.getItem(key);
		return allowed.find((a) => a === v) ?? fallback;
	} catch {
	}
	return fallback;
}

function writeStoredChoice(key: string, value: string): void {
	if (typeof window === "undefined") return;
	try {
		window.localStorage.setItem(key, value);
	} catch {
	}
}

function isTextInputTarget(target: EventTarget | null): boolean {
	const tag = (target as HTMLElement | null)?.tagName;
	return tag === "INPUT" || tag === "TEXTAREA";
}

function isLetterKey(e: KeyboardEvent, letter: string): boolean {
	const isLetter = e.key === letter || e.key === letter.toUpperCase();
	return isLetter && !isTextInputTarget(e.target);
}

function nextViewMode(m: GraphViewMode): GraphViewMode {
	return VIEW_MODE_NEXT[m];
}

function newPanelState(firstSeenAt: number): PanelState {
	return { pinned: false, pinnedAt: 0, minimized: false, firstSeenAt };
}

function comparePinned(a: PanelEntry, b: PanelEntry): number | null {
	if (a.state.pinned !== b.state.pinned) return a.state.pinned ? -1 : 1;
	if (a.state.pinned && b.state.pinned) return a.state.pinnedAt - b.state.pinnedAt;
	return null;
}

function compareLivePanels(a: PanelEntry, b: PanelEntry): number {
	return comparePinned(a, b) ?? a.state.firstSeenAt - b.state.firstSeenAt;
}

function compareHistoricalPanels(a: PanelEntry, b: PanelEntry): number {
	return comparePinned(a, b) ?? b.newestTs - a.newestTs;
}

function readSfxHint(): boolean {
	if (typeof window === "undefined") return false;
	try {
		return window.localStorage.getItem("ssg.sfx.enabled") === null;
	} catch {
		return false;
	}
}

async function postCloseSessions(sessionKeys: string[]): Promise<void> {
	try {
		await fetch("/api/json/graph/close-sessions", {
			method: "POST",
			headers: { "Content-Type": "application/json" },
			credentials: "same-origin",
			body: JSON.stringify(
				sessionKeys.length > 0 ? { session_keys: sessionKeys } : {},
			),
		});
	} catch {
	}
}

function averageFps(times: ReadonlyMap<string, number>): number {
	let sum = 0;
	for (const v of times.values()) sum += v;
	const avg = sum / times.size;
	return avg > 0 ? Math.max(1, Math.round(1000 / avg)) : 0;
}

function nextFpsReadout(
	prev: FpsReadout,
	times: ReadonlyMap<string, number>,
	hitches: number,
): FpsReadout {
	if (times.size === 0) return prev.active === 0 ? prev : EMPTY_FPS;
	const fps = averageFps(times);
	return prev.fps === fps && prev.active === times.size && prev.hitches === hitches
		? prev
		: { fps, active: times.size, hitches };
}

function filterByProject<T>(
	map: Map<string, T>,
	activeProject: string,
	sessionProjectMap: ReadonlyMap<string, string>,
): Map<string, T> {
	if (activeProject === ALL_PROJECTS) return map;
	const filtered = new Map<string, T>();
	for (const [key, list] of map) {
		const proj = sessionProjectMap.get(key);
		if (proj === undefined || proj === activeProject) {
			filtered.set(key, list);
		}
	}
	return filtered;
}

function groupHistorical(
	allBursts: readonly EvalBurst[],
	partition: ReadonlyMap<string, EvalBurst[]>,
): Map<string, EvalBurst[]> {
	const m = new Map<string, EvalBurst[]>();
	for (const b of allBursts) {
		const key = sessionKeyOf(b);
		if (partition.has(key)) continue;
		const list = m.get(key);
		if (list) list.push(b);
		else m.set(key, [b]);
	}
	return m;
}

function patchPanelState(
	prev: Map<string, PanelState>,
	key: string,
	patch: (cur: PanelState) => PanelState,
): Map<string, PanelState> {
	const next = new Map(prev);
	next.set(key, patch(next.get(key) ?? newPanelState(Date.now())));
	return next;
}

function isPanelStateExpired(
	state: PanelState,
	visible: boolean,
	now: number,
): boolean {
	if (visible || state.pinned) return false;
	return !(now - state.firstSeenAt < PANEL_STATE_MAX_AGE_MS);
}

function reconcilePanelStates(
	current: Map<string, PanelState>,
	visible: Map<string, number>,
	now: number,
): Map<string, PanelState> | null {
	let mutated = false;
	const next = new Map(current);
	for (const [key, newestTs] of visible) {
		if (next.has(key)) continue;
		next.set(key, newPanelState(newestTs === 0 ? now : newestTs));
		mutated = true;
	}
	for (const [key, state] of next) {
		if (!isPanelStateExpired(state, visible.has(key), now)) continue;
		next.delete(key);
		mutated = true;
	}
	return mutated ? next : null;
}

function pruneChartTypes(
	prev: Map<string, ChartType>,
	partition: Map<string, EvalBurst[]>,
	panelStates: Map<string, PanelState>,
): Map<string, ChartType> {
	let mutated = false;
	const next = new Map(prev);
	for (const key of prev.keys()) {
		if (partition.has(key) || panelStates.has(key)) continue;
		next.delete(key);
		mutated = true;
	}
	return mutated ? next : prev;
}

function trackCurrentSessions(
	partition: Map<string, EvalBurst[]>,
	linger: Map<string, LingerEntry>,
	lastBursts: Map<string, EvalBurst[]>,
): Set<string> {
	const currentKeys = new Set<string>();
	for (const [key, list] of partition) {
		currentKeys.add(key);
		lastBursts.set(key, list.slice());
		linger.delete(key);
	}
	return currentKeys;
}

function startLingering(
	prevKeys: Set<string>,
	currentKeys: Set<string>,
	linger: Map<string, LingerEntry>,
	lastBursts: Map<string, EvalBurst[]>,
	now: number,
): void {
	for (const key of prevKeys) {
		if (currentKeys.has(key) || linger.has(key)) continue;
		const last = lastBursts.get(key) ?? [];
		const newestTs = last[last.length - 1]?.ts_ms ?? 0;
		linger.set(key, { bursts: last, diedAt: now, newestTs });
	}
}

function expireLingering(
	linger: Map<string, LingerEntry>,
	lastBursts: Map<string, EvalBurst[]>,
	now: number,
): void {
	for (const [key, e] of linger) {
		if (now - e.diedAt >= PANEL_FADE_MS) {
			linger.delete(key);
			lastBursts.delete(key);
		}
	}
}

function lingerDelayMs(
	linger: Map<string, LingerEntry>,
	now: number,
): number | null {
	if (linger.size === 0) return null;
	let earliest = Infinity;
	for (const e of linger.values()) {
		earliest = Math.min(earliest, e.diedAt + PANEL_FADE_MS);
	}
	return Math.max(16, earliest - now + 16);
}

function auditLoading(sessionKey: string): AuditLogState {
	return { sessionKey, entries: [], loading: true, error: null };
}

function auditLoaded(sessionKey: string, entries: AuditLogEntry[]): AuditLogState {
	return { sessionKey, entries, loading: false, error: null };
}

function auditFailed(sessionKey: string, e: unknown): AuditLogState {
	return {
		sessionKey,
		entries: [],
		loading: false,
		error: e instanceof Error ? e.message : "failed to load audit log",
	};
}

function settleAudit(
	prev: AuditLogState | null,
	next: AuditLogState,
): AuditLogState | null {
	return prev?.sessionKey === next.sessionKey ? next : prev;
}

function auditRows(body: { rows?: AuditLogEntry[] }): AuditLogEntry[] {
	return Array.isArray(body.rows) ? body.rows : [];
}

function fetchFullscreenAuditRows(sessionKey: string): Promise<AuditLogEntry[]> {
	const url = `/api/json/graph/session-audit?session_key=${encodeURIComponent(sessionKey)}`;
	return fetch(url, { credentials: "same-origin" })
		.then((r) =>
			r.ok ? r.json() : Promise.reject(new Error(`HTTP ${r.status}`)),
		)
		.then(auditRows);
}

async function fetchSelectionAuditRows(
	sessionKey: string,
	signal: AbortSignal,
): Promise<AuditLogEntry[]> {
	const url = `/api/json/graph/session-audit?session_key=${encodeURIComponent(sessionKey)}&limit=200`;
	const r = await fetch(url, { credentials: "same-origin", signal });
	if (!r.ok) throw new Error(`HTTP ${r.status}`);
	return auditRows((await r.json()) as { rows?: AuditLogEntry[] });
}

function buildLivePanelEntries(
	partition: Map<string, EvalBurst[]>,
	linger: Map<string, LingerEntry>,
	panelStates: Map<string, PanelState>,
): PanelEntry[] {
	const defaultState = newPanelState(Date.now());
	const entries: PanelEntry[] = [];
	for (const [key, list] of partition) {
		entries.push({
			key,
			bursts: list,
			newestTs: list[list.length - 1]?.ts_ms ?? 0,
			fadingOutAt: null,
			state: panelStates.get(key) ?? defaultState,
		});
	}
	for (const [key, e] of linger) {
		if (partition.has(key)) continue;
		entries.push({
			key,
			bursts: e.bursts,
			newestTs: e.newestTs,
			fadingOutAt: e.diedAt,
			state: panelStates.get(key) ?? defaultState,
		});
	}
	return entries.sort(compareLivePanels);
}

function buildHistoricalPanelEntries(
	historicalPartition: Map<string, EvalBurst[]>,
	panelStates: Map<string, PanelState>,
): PanelEntry[] {
	const entries: PanelEntry[] = [];
	for (const [key, list] of historicalPartition) {
		const newestTs = list[list.length - 1]?.ts_ms ?? 0;
		entries.push({
			key,
			bursts: list,
			newestTs,
			fadingOutAt: null,
			state: panelStates.get(key) ?? newPanelState(newestTs),
		});
	}
	return entries.sort(compareHistoricalPanels);
}

function mostRecentlyPinnedKey(entries: PanelEntry[]): string | null {
	const pinned = entries.filter((e) => e.state.pinned);
	if (pinned.length === 0) return null;
	pinned.sort((a, b) => b.state.pinnedAt - a.state.pinnedAt);
	return pinned[0].key;
}

function mostActiveEntry(entries: PanelEntry[]): PanelEntry {
	let mostActive = entries[0];
	for (const e of entries) {
		if (e.newestTs > mostActive.newestTs) mostActive = e;
	}
	return mostActive;
}

function stickyHeroKey(
	entries: PanelEntry[],
	prev: string | null,
	mostActiveKey: string,
): string | null {
	if (prev == null || prev === mostActiveKey) return null;
	const prevEntry = entries.find((e) => e.key === prev);
	return prevEntry && Date.now() - prevEntry.newestTs < HERO_STICKY_MS ? prev : null;
}

function pickHeroKey(
	entries: PanelEntry[],
	manualHeroKey: string | null,
	lastHeroKeyRef: { current: string | null },
): string | null {
	if (entries.length === 0) {
		lastHeroKeyRef.current = null;
		return null;
	}
	if (manualHeroKey != null && entries.some((e) => e.key === manualHeroKey)) {
		lastHeroKeyRef.current = manualHeroKey;
		return manualHeroKey;
	}
	const pinnedKey = mostRecentlyPinnedKey(entries);
	if (pinnedKey !== null) {
		lastHeroKeyRef.current = pinnedKey;
		return pinnedKey;
	}
	const mostActive = mostActiveEntry(entries);
	const sticky = stickyHeroKey(entries, lastHeroKeyRef.current, mostActive.key);
	if (sticky !== null) return sticky;
	lastHeroKeyRef.current = mostActive.key;
	return mostActive.key;
}

function planPanelLayout(
	panelEntries: PanelEntry[],
	viewMode: GraphViewMode,
	heroKey: string | null,
	showAllRail: boolean,
): PanelLayoutPlan {
	if (panelEntries.length === 0) {
		return { hero: null, grid: [], rail: [], overflow: [] };
	}
	if (viewMode === "full" || viewMode === "feed") {
		const plan = planFullGridRailLayout(
			panelEntries,
			showAllRail,
			FULL_GRID_LIMIT,
			RAIL_DEFAULT_LIMIT,
		);
		return {
			hero: null,
			grid: plan.grid,
			rail: plan.rail,
			overflow: plan.overflow,
		};
	}
	const hero =
		panelEntries.find((e) => e.key === heroKey) ??
		panelEntries[panelEntries.length - 1];
	const rest = panelEntries.filter((e) => e.key !== hero.key);
	if (viewMode === "broadcast") {
		return { hero, grid: [], rail: [], overflow: rest };
	}
	return {
		hero,
		grid: [],
		rail: rest.slice(0, SPOTLIGHT_THUMB_LIMIT),
		overflow: rest.slice(SPOTLIGHT_THUMB_LIMIT),
	};
}

function buildStableCallbacks(
	allPanelEntries: PanelEntry[],
	a: PanelActions,
): StableCallbacks {
	const maps: StableCallbacks = {
		onTogglePin: new Map(),
		onToggleMinimize: new Map(),
		onToggleFullscreen: new Map(),
		onClose: new Map(),
		onFrameTime: new Map(),
		onPromote: new Map(),
		onChartType: new Map(),
	};
	for (const e of allPanelEntries) {
		const key = e.key;
		maps.onTogglePin.set(key, () => a.togglePin(key));
		maps.onToggleMinimize.set(key, () => a.toggleMinimize(key));
		maps.onToggleFullscreen.set(key, () => a.toggleFullscreen(key));
		maps.onClose.set(key, () => void a.clearActiveSessions([key]));
		maps.onFrameTime.set(key, (ms: number) => a.handleFrameTime(key, ms));
		maps.onPromote.set(key, () => a.promoteToHero(key));
		maps.onChartType.set(key, (t: ChartType) => a.setChartTypeForSession(key, t));
	}
	return maps;
}

function meanDurationMs(bursts: readonly EvalBurst[]): number {
	if (bursts.length === 0) return 0;
	let sum = 0;
	const sample = bursts.slice(-100);
	for (const b of sample) sum += b.duration_ns;
	return sum / sample.length / 1_000_000;
}

function computeTickerStats(
	counterStats: Parameters<typeof computeLiveCounters>[0],
	burst: Parameters<typeof computeLiveCounters>[1],
	bursts: readonly EvalBurst[],
	agents: number,
): TickerStats {
	const counters = computeLiveCounters(counterStats, burst);
	const hydrated = countersHydrated(counterStats, burst);
	return {
		evals: counters.total,
		blocks: counters.block + counters.force,
		avgMs: meanDurationMs(bursts),
		hydrated,
		agents,
	};
}

function readEmbedFlags(): { isEmbed: boolean; frameAll: boolean } {
	if (typeof window === "undefined") return { isEmbed: false, frameAll: false };
	const { pathname, search } = window.location;
	return {
		isEmbed: isGraphEmbedRequest(pathname, search),
		frameAll: isGraphEmbedFrameAllRequest(pathname, search),
	};
}

function gridMetrics(gridCount: number, isNarrow: boolean) {
	let gridCols = 3;
	if (isNarrow || gridCount <= 1) gridCols = 1;
	else if (gridCount <= 4) gridCols = 2;
	const gridRows = Math.max(1, Math.ceil(Math.max(1, gridCount) / gridCols));
	const panelMinHeight = gridCount <= 1 || isNarrow ? 360 : 180;
	return { gridCols, gridRows, panelMinHeight };
}

function findFullscreenEntry(
	fullscreenKey: string | null,
	panelEntries: PanelEntry[],
	historicalPanelEntries: PanelEntry[],
): PanelEntry | null {
	if (!fullscreenKey) return null;
	return (
		panelEntries.find((e) => e.key === fullscreenKey) ??
		historicalPanelEntries.find((e) => e.key === fullscreenKey) ??
		null
	);
}

function viewFlags(viewMode: GraphViewMode) {
	const isBroadcast = viewMode === "broadcast";
	const isStream = viewMode === "stream";
	return {
		isBroadcast,
		isStream,
		isFeed: viewMode === "feed",
		hideTimeline: isStream || isBroadcast,
		hideSidebar: isBroadcast,
		compactSidebar: isStream,
	};
}

function canExitNativeFullscreen(native: boolean): boolean {
	return (
		native &&
		typeof document !== "undefined" &&
		typeof document.exitFullscreen === "function"
	);
}

function leaveLivingFullscreen(native: boolean, collapse: () => void): void {
	if (canExitNativeFullscreen(native)) {
		document.exitFullscreen().catch(() => {});
	} else {
		collapse();
	}
}

function canRequestNativeFullscreen(el: HTMLElement): boolean {
	return (
		typeof document !== "undefined" &&
		document.fullscreenEnabled === true &&
		typeof el.requestFullscreen === "function"
	);
}

function enterLivingFullscreen(el: HTMLElement, fallback: () => void): void {
	if (canRequestNativeFullscreen(el)) {
		el.requestFullscreen().catch(fallback);
	} else {
		fallback();
	}
}

function useGraphSelection() {
	const [selectedId, setSelectedId] = useState<string | null>(null);
	const [selectedAnchor, setSelectedAnchor] = useState<SelectAnchor | null>(null);

	const handleSelect = useCallback<SelectHandler>((id, anchor) => {
		setSelectedId(id);
		setSelectedAnchor(anchor ?? null);
	}, []);

	return { selectedId, selectedAnchor, setSelectedId, setSelectedAnchor, handleSelect };
}

type GraphSelection = ReturnType<typeof useGraphSelection>;

function useSfxCues(sfx: StreamSfx, burst: EvalBurst | null) {
	useEffect(() => {
		if (!burst) return;
		if (burst.decision === "block") sfx.play("block");
		else if (burst.decision === "force") sfx.play("force");
	}, [sfx.play, burst]);

	const handleMilestone = useCallback(() => sfx.play("milestone"), [sfx]);
	const handleRecord = useCallback(() => sfx.play("record"), [sfx]);

	const [showSfxHint, setShowSfxHint] = useState(readSfxHint);
	const handleSfxClick = useCallback(() => {
		sfx.toggle();
		setShowSfxHint(false);
	}, [sfx]);
	return { handleMilestone, handleRecord, showSfxHint, handleSfxClick };
}

function useViewMode(): [GraphViewMode, Dispatch<SetStateAction<GraphViewMode>>] {
	const [viewMode, setViewMode] = useState<GraphViewMode>(() =>
		readStoredChoice<GraphViewMode>(VIEW_MODE_KEY, VIEW_MODES, "full"),
	);
	useEffect(() => {
		writeStoredChoice(VIEW_MODE_KEY, viewMode);
	}, [viewMode]);
	useEffect(() => {
		const onKey = (e: KeyboardEvent): void => {
			if (e.key === "Escape" && viewMode !== "full") {
				setViewMode("full");
				return;
			}
			if (isLetterKey(e, "b")) setViewMode(nextViewMode);
		};
		window.addEventListener("keydown", onKey);
		return () => window.removeEventListener("keydown", onKey);
	}, [viewMode]);
	return [viewMode, setViewMode];
}

function usePageViewMode(): [PageViewMode, Dispatch<SetStateAction<PageViewMode>>] {
	const [pageViewMode, setPageViewMode] = useState<PageViewMode>(() =>
		readStoredChoice<PageViewMode>(PAGE_VIEW_MODE_KEY, PAGE_VIEW_MODES, "living"),
	);
	useEffect(() => {
		writeStoredChoice(PAGE_VIEW_MODE_KEY, pageViewMode);
	}, [pageViewMode]);
	return [pageViewMode, setPageViewMode];
}

function useIsNarrow(): boolean {
	const [isNarrow, setIsNarrow] = useState(
		() =>
			typeof window !== "undefined" &&
			window.matchMedia("(max-width: 767px)").matches,
	);
	useEffect(() => {
		const mql = window.matchMedia("(max-width: 767px)");
		const handler = (e: MediaQueryListEvent): void => setIsNarrow(e.matches);
		mql.addEventListener("change", handler);
		return () => mql.removeEventListener("change", handler);
	}, []);
	return isNarrow;
}

function useClearSessions() {
	const [clearArmed, setClearArmed] = useState(false);
	const clearArmTimerRef = useRef<(() => void) | null>(null);

	const clearActiveSessions = useCallback(async (sessionKeys: string[]) => {
		await postCloseSessions(sessionKeys);
		setClearArmed(false);
		if (clearArmTimerRef.current) clearArmTimerRef.current();
	}, []);

	const handleClearClick = useCallback(
		(activeKeys: string[]) => {
			if (!clearArmed) {
				setClearArmed(true);
				if (clearArmTimerRef.current) clearArmTimerRef.current();
				clearArmTimerRef.current = after(3000, () => setClearArmed(false));
				return;
			}
			void clearActiveSessions(activeKeys);
		},
		[clearArmed, clearActiveSessions],
	);

	useEffect(() => {
		return () => {
			if (clearArmTimerRef.current) clearArmTimerRef.current();
		};
	}, []);

	return { clearArmed, clearActiveSessions, handleClearClick };
}

function useFpsReadout() {
	const frameTimesRef = useRef<Map<string, number>>(new Map());
	const hitchCountRef = useRef(0);
	const [fpsReadout, setFpsReadout] = useState<FpsReadout>(EMPTY_FPS);
	const handleFrameTime = useCallback((key: string, ms: number) => {
		frameTimesRef.current.set(key, ms);
		if (ms > 33) hitchCountRef.current += 1;
	}, []);
	useEffect(() => {
		const tid = setInterval(() => {
			const times = frameTimesRef.current;
			const hitches = hitchCountRef.current;
			hitchCountRef.current = 0;
			setFpsReadout((prev) => nextFpsReadout(prev, times, hitches));
		}, 1000);
		return () => clearInterval(tid);
	}, []);
	return { fpsReadout, handleFrameTime, frameTimesRef };
}

function useFrameTimePrune(
	frameTimesRef: RefObject<Map<string, number>>,
	allPanelEntries: PanelEntry[],
): void {
	useEffect(() => {
		const liveKeys = new Set(allPanelEntries.map((e) => e.key));
		const ft = frameTimesRef.current;
		for (const k of Array.from(ft.keys())) {
			if (!liveKeys.has(k)) ft.delete(k);
		}
	}, [allPanelEntries]);
}

function useProjectScope() {
	const { activeProject } = useActiveProject();
	const [projTick, setProjTick] = useState(0);
	useEffect(() => {
		if (activeProject === ALL_PROJECTS) return;
		const id = setInterval(() => setProjTick((t) => t + 1), 15000);
		return () => clearInterval(id);
	}, [activeProject]);
	const { data: projSessions } = useFetch<{
		sessions: { session_key: string; project_id: string }[];
	}>("/api/json/sessions/list?limit=1000", [activeProject, projTick]);
	const sessionProjectMap = useMemo(() => {
		const map = new Map<string, string>();
		for (const s of projSessions?.sessions ?? []) {
			map.set(s.session_key, s.project_id);
		}
		return map;
	}, [projSessions]);
	return { activeProject, sessionProjectMap };
}

type ProjectScope = ReturnType<typeof useProjectScope>;

function usePartitions(
	bursts: GraphStream["snapshot"]["bursts"],
	allBursts: GraphStream["allBursts"],
	scope: ProjectScope,
) {
	const { activeProject, sessionProjectMap } = scope;
	const prevPartitionRef = useRef<Map<string, EvalBurst[]>>(new Map());
	const partition = useMemo(() => {
		const next = partitionBySession(bursts, prevPartitionRef.current);
		prevPartitionRef.current = next;
		return filterByProject(next, activeProject, sessionProjectMap);
	}, [bursts, sessionProjectMap, activeProject]);

	const historicalPartition = useMemo(
		() =>
			filterByProject(
				groupHistorical(allBursts, partition),
				activeProject,
				sessionProjectMap,
			),
		[allBursts, partition, activeProject, sessionProjectMap],
	);

	const allPartitionEntries = useMemo(() => {
		const m = new Map<string, number>();
		for (const key of partition.keys()) m.set(key, 0);
		for (const [key, list] of historicalPartition) {
			m.set(key, list[list.length - 1]?.ts_ms ?? 0);
		}
		return m;
	}, [partition, historicalPartition]);

	return { partition, historicalPartition, allPartitionEntries };
}

function usePanelStates(allPartitionEntries: Map<string, number>) {
	const [panelStates, setPanelStates] = useState<Map<string, PanelState>>(() =>
		loadPanelStates(),
	);

	useEffect(() => {
		savePanelStates(panelStates);
	}, [panelStates]);

	useEffect(() => {
		const next = reconcilePanelStates(panelStates, allPartitionEntries, Date.now());
		if (next !== null) setPanelStates(next);
	}, [allPartitionEntries, panelStates]);

	const togglePin = useCallback((key: string) => {
		setPanelStates((prev) =>
			patchPanelState(prev, key, (cur) => ({
				...cur,
				pinned: !cur.pinned,
				pinnedAt: cur.pinned ? 0 : Date.now(),
			})),
		);
	}, []);

	const toggleMinimize = useCallback((key: string) => {
		setPanelStates((prev) =>
			patchPanelState(prev, key, (cur) => ({ ...cur, minimized: !cur.minimized })),
		);
	}, []);

	return { panelStates, togglePin, toggleMinimize };
}

function useChartTypes(
	partition: Map<string, EvalBurst[]>,
	panelStates: Map<string, PanelState>,
) {
	const [defaultChartType, setDefaultChartType] = useState<ChartType>(() =>
		loadDefaultChartType(),
	);
	const [sessionChartTypes, setSessionChartTypes] = useState<
		Map<string, ChartType>
	>(() => loadSessionChartTypes());
	useEffect(() => {
		saveDefaultChartType(defaultChartType);
	}, [defaultChartType]);
	useEffect(() => {
		saveSessionChartTypes(sessionChartTypes);
	}, [sessionChartTypes]);

	const setChartTypeForSession = useCallback((key: string, t: ChartType) => {
		setSessionChartTypes((prev) => {
			const next = new Map(prev);
			next.set(key, t);
			return next;
		});
	}, []);

	useEffect(() => {
		setSessionChartTypes((prev) => pruneChartTypes(prev, partition, panelStates));
	}, [partition, panelStates]);

	useEffect(() => {
		const onKey = (e: KeyboardEvent): void => {
			if (isLetterKey(e, "g")) setDefaultChartType((t) => nextChartType(t));
		};
		window.addEventListener("keydown", onKey);
		return () => window.removeEventListener("keydown", onKey);
	}, []);

	return { defaultChartType, setDefaultChartType, sessionChartTypes, setChartTypeForSession };
}

function useLingerPanels(partition: Map<string, EvalBurst[]>) {
	const lingerRef = useRef<Map<string, LingerEntry>>(new Map());
	const prevKeysRef = useRef<Set<string>>(new Set());
	const lastBurstsRef = useRef<Map<string, EvalBurst[]>>(new Map());
	const [, forceTick] = useState(0);

	useEffect(() => {
		const now = performance.now();
		const linger = lingerRef.current;
		const lastBursts = lastBurstsRef.current;
		const currentKeys = trackCurrentSessions(partition, linger, lastBursts);
		startLingering(prevKeysRef.current, currentKeys, linger, lastBursts, now);
		expireLingering(linger, lastBursts, now);
		prevKeysRef.current = currentKeys;
		const delay = lingerDelayMs(linger, now);
		if (delay === null) return undefined;
		return after(delay, () => forceTick((x) => x + 1));
	}, [partition]);

	return lingerRef;
}

function useFullscreenKey() {
	const [fullscreenKey, setFullscreenKey] = useState<string | null>(null);

	const toggleFullscreen = useCallback((key: string) => {
		setFullscreenKey((cur) => (cur === key ? null : key));
	}, []);

	useEffect(() => {
		if (!fullscreenKey) return undefined;
		const onKey = (e: KeyboardEvent) => {
			if (e.key === "Escape") setFullscreenKey(null);
		};
		window.addEventListener("keydown", onKey);
		return () => window.removeEventListener("keydown", onKey);
	}, [fullscreenKey]);

	return { fullscreenKey, toggleFullscreen };
}

function useNativeFullscreenSync(
	containerRef: RefObject<HTMLDivElement | null>,
	nativeRef: { current: boolean },
	setLivingFullscreen: Dispatch<SetStateAction<boolean>>,
): void {
	useEffect(() => {
		if (
			typeof document === "undefined" ||
			typeof document.addEventListener !== "function"
		) {
			return undefined;
		}
		const onFullscreenChange = (): void => {
			const el = containerRef.current;
			if (el != null && document.fullscreenElement === el) {
				nativeRef.current = true;
				setLivingFullscreen(true);
			} else if (nativeRef.current) {
				nativeRef.current = false;
				setLivingFullscreen(false);
			}
		};
		document.addEventListener("fullscreenchange", onFullscreenChange);
		return () =>
			document.removeEventListener("fullscreenchange", onFullscreenChange);
	}, []);
}

function useFallbackFullscreenEscape(
	livingFullscreen: boolean,
	nativeRef: { current: boolean },
	setLivingFullscreen: Dispatch<SetStateAction<boolean>>,
): void {
	useEffect(() => {
		if (!livingFullscreen || nativeRef.current) {
			return undefined;
		}
		if (
			typeof window === "undefined" ||
			typeof window.addEventListener !== "function"
		) {
			return undefined;
		}
		const onKey = (e: KeyboardEvent) => {
			if (e.key === "Escape") setLivingFullscreen(false);
		};
		window.addEventListener("keydown", onKey);
		return () => window.removeEventListener("keydown", onKey);
	}, [livingFullscreen]);
}

function useLivingFullscreen() {
	const livingGraphContainerRef = useRef<HTMLDivElement | null>(null);
	const [livingFullscreen, setLivingFullscreen] = useState(false);
	const livingNativeFullscreenRef = useRef(false);

	const toggleLivingFullscreen = useCallback(() => {
		const el = livingGraphContainerRef.current;
		if (!el) return;
		if (livingFullscreen) {
			leaveLivingFullscreen(livingNativeFullscreenRef.current, () =>
				setLivingFullscreen(false),
			);
			return;
		}
		enterLivingFullscreen(el, () => setLivingFullscreen(true));
	}, [livingFullscreen]);

	useNativeFullscreenSync(
		livingGraphContainerRef,
		livingNativeFullscreenRef,
		setLivingFullscreen,
	);
	useFallbackFullscreenEscape(
		livingFullscreen,
		livingNativeFullscreenRef,
		setLivingFullscreen,
	);

	return { livingGraphContainerRef, livingFullscreen, toggleLivingFullscreen };
}

type LivingFullscreen = ReturnType<typeof useLivingFullscreen>;

function useFullscreenAudit(fullscreenKey: string | null): AuditLogState | null {
	const playbackHandleRef = useRef<AuditPlaybackHandle | null>(null);
	const [auditLog, setAuditLog] = useState<AuditLogState | null>(null);
	useEffect(() => {
		if (!fullscreenKey) {
			playbackHandleRef.current?.stop();
			playbackHandleRef.current = null;
			setAuditLog(null);
			return undefined;
		}
		let cancelled = false;
		setAuditLog(auditLoading(fullscreenKey));
		void fetchFullscreenAuditRows(fullscreenKey)
			.then((rows) => {
				if (cancelled) return;
				setAuditLog(auditLoaded(fullscreenKey, rows));
				const playbackEntries: AuditPlaybackEntry[] = rows.map((r) => ({
					ts_ms: r.ts_ms,
					decision: r.decision,
					tool: r.tool,
				}));
				playbackHandleRef.current?.stop();
				playbackHandleRef.current = startAuditPlayback(playbackEntries);
			})
			.catch((e: unknown) => {
				if (cancelled) return;
				setAuditLog(auditFailed(fullscreenKey, e));
			});
		return () => {
			cancelled = true;
			playbackHandleRef.current?.stop();
			playbackHandleRef.current = null;
		};
	}, [fullscreenKey]);
	return auditLog;
}

function usePanelEntries(
	partition: Map<string, EvalBurst[]>,
	historicalPartition: Map<string, EvalBurst[]>,
	panelStates: Map<string, PanelState>,
	lingerRef: RefObject<Map<string, LingerEntry>>,
) {
	const panelEntries: PanelEntry[] = useMemo(
		() => buildLivePanelEntries(partition, lingerRef.current, panelStates),
		[partition, panelStates],
	);

	const historicalPanelEntries: PanelEntry[] = useMemo(
		() => buildHistoricalPanelEntries(historicalPartition, panelStates),
		[historicalPartition, panelStates],
	);

	const allPanelEntries = useMemo(
		() => [...panelEntries, ...historicalPanelEntries],
		[panelEntries, historicalPanelEntries],
	);
	return { panelEntries, historicalPanelEntries, allPanelEntries };
}

function useSelectedBurst(
	selectedId: string | null,
	bursts: GraphStream["snapshot"]["bursts"],
	allBursts: GraphStream["allBursts"],
) {
	const selectedBurst = useMemo(
		() => resolveSelectedBurst(selectedId, bursts, allBursts),
		[bursts, allBursts, selectedId],
	);
	const selectedSessionKey = selectedBurst ? sessionKeyOf(selectedBurst) : null;
	return { selectedBurst, selectedSessionKey };
}

function useLivingView(
	stream: GraphStream,
	bursts: GraphStream["snapshot"]["bursts"],
	playback: Playback,
	selection: GraphSelection,
	pageViewMode: PageViewMode,
) {
	const livingSignals = useSseEvents(LIVING_SIGNAL_EVENTS);
	const livingSignal =
		(livingSignals["counters-updated"] ?? 0) +
		(livingSignals["activity-updated"] ?? 0);
	const { isEmbed, frameAll } = readEmbedFlags();
	const isLiving = isEmbed || pageViewMode === "living";
	const livingFeed = useLivingFeed({ enabled: isLiving, signal: livingSignal });
	const livingUntilMs = Math.ceil(playback.playhead_ms / 1000) * 1000;
	const livingBursts = useMemo(() => {
		const merged = mergeStreamIntoFeed(
			bursts,
			livingFeed.bursts,
			{
				host: livingFeed.host,
				os: livingFeed.os ?? undefined,
				arch: livingFeed.arch ?? undefined,
			},
			mergeLivingBursts,
			{ untilMs: livingUntilMs, maxRows: LIVING_MAX_ROWS },
		);
		return selectActiveSessions(
			merged,
			stream.isBurstActive,
			playback.playhead_ms,
		);
	}, [
		bursts,
		livingFeed.bursts,
		livingFeed.host,
		livingFeed.os,
		livingFeed.arch,
		livingUntilMs,
		stream.isBurstActive,
		playback.playhead_ms,
	]);
	const [livingNode, setLivingNode] = useState<LivingNode | null>(null);
	const { handleSelect, setSelectedId, setSelectedAnchor } = selection;
	const handleLivingSelect = useCallback(
		(
			node: LivingNode | null,
			latestBurst: EvalBurst | null,
			anchor?: SelectAnchor,
		) => {
			setLivingNode(node);
			handleSelect(latestBurst ? burstSelectionId(latestBurst) : null, anchor);
		},
		[handleSelect],
	);
	const clearSelection = useCallback(() => {
		setLivingNode(null);
		setSelectedId(null);
		setSelectedAnchor(null);
	}, []);
	const [livingStats, setLivingStats] = useState<LivingStats | null>(null);
	const livingCanvasProps: LivingGraphCanvasProps = {
		bursts: livingBursts,
		selectedNodeId: livingNode?.id ?? null,
		onSelect: handleLivingSelect,
		paused: playback.mode === "paused",
		replaying: playback.mode !== "live",
		trees: livingFeed.trees,
		feedSettled: livingFeedSettled(livingFeed.status),
		onStats: setLivingStats,
	};
	return {
		livingSignal,
		isEmbed,
		frameAll,
		isLiving,
		livingFeed,
		livingNode,
		clearSelection,
		livingStats,
		livingCanvasProps,
	};
}

function useSelectionAudit(selectedSessionKey: string | null): AuditLogState | null {
	const [selectionAuditLog, setSelectionAuditLog] = useState<AuditLogState | null>(
		null,
	);
	useEffect(() => {
		if (!selectedSessionKey) {
			setSelectionAuditLog(null);
			return undefined;
		}
		const sessionKey = selectedSessionKey;
		const controller = new AbortController();
		setSelectionAuditLog(auditLoading(sessionKey));
		void fetchSelectionAuditRows(sessionKey, controller.signal)
			.then((rows) =>
				setSelectionAuditLog((prev) =>
					settleAudit(prev, auditLoaded(sessionKey, rows)),
				),
			)
			.catch((e: unknown) => {
				if (controller.signal.aborted) return;
				setSelectionAuditLog((prev) =>
					settleAudit(prev, auditFailed(sessionKey, e)),
				);
			});
		return () => controller.abort();
	}, [selectedSessionKey]);
	return selectionAuditLog;
}

function useHero(panelEntries: PanelEntry[]) {
	const [manualHeroKey, setManualHeroKey] = useState<string | null>(null);
	const lastHeroKeyRef = useRef<string | null>(null);
	const heroKey: string | null = useMemo(
		() => pickHeroKey(panelEntries, manualHeroKey, lastHeroKeyRef),
		[panelEntries, manualHeroKey],
	);

	useEffect(() => {
		if (manualHeroKey == null) return;
		if (!panelEntries.some((e) => e.key === manualHeroKey)) {
			setManualHeroKey(null);
		}
	}, [manualHeroKey, panelEntries]);

	useEffect(() => {
		setManualHeroKey(null);
	}, []);

	const promoteToHero = useCallback((key: string) => {
		setManualHeroKey(key);
	}, []);

	const releaseHeroLock = useCallback(() => {
		setManualHeroKey(null);
	}, []);

	return { manualHeroKey, heroKey, promoteToHero, releaseHeroLock };
}

function useStableCallbacks(
	allPanelEntries: PanelEntry[],
	actions: PanelActions,
): StableCallbacks {
	const {
		togglePin,
		toggleMinimize,
		toggleFullscreen,
		clearActiveSessions,
		handleFrameTime,
		promoteToHero,
		setChartTypeForSession,
	} = actions;
	return useMemo(
		() =>
			buildStableCallbacks(allPanelEntries, {
				togglePin,
				toggleMinimize,
				toggleFullscreen,
				clearActiveSessions,
				handleFrameTime,
				promoteToHero,
				setChartTypeForSession,
			}),
		[
			togglePin,
			toggleMinimize,
			toggleFullscreen,
			clearActiveSessions,
			handleFrameTime,
			promoteToHero,
			setChartTypeForSession,
			allPanelEntries,
		],
	);
}

function useTickerStats(
	livingSignal: number,
	burst: EvalBurst | null,
	bursts: GraphStream["snapshot"]["bursts"],
	agents: number,
): TickerStats {
	const countersTick = useThrottledTick(livingSignal, COUNTERS_REFETCH_GAP_MS);
	const { data: counterStats } = useFetch<Stats>("/api/state/counters", [
		countersTick,
	]);
	return useMemo(
		() => computeTickerStats(counterStats, burst, bursts, agents),
		[burst, bursts, counterStats, agents],
	);
}

const PAGE_VIEW_TIPS: Record<PageViewMode, string> = {
	living:
		"Living — every governed agent, tool, file, host and rule in one real-time graph",
	panels: "Panels — one tree per active session",
	network: "Network — all sessions in one combined graph",
};

const VIEW_MODE_TIPS: Record<GraphViewMode, string> = {
	full: "Full dashboard — sidebar, timeline, all controls",
	feed: "Feed mode — vertical timeline of tool calls for non-technical users",
	stream: "Stream mode — spotlight layout for Twitch/YouTube viewers",
	broadcast: "Broadcast mode — pure canvas for OBS scenes (Esc to exit)",
};

function formatNum(n: number): string {
	return n >= 10_000 ? `${Math.round(n / 1000)}k` : n.toLocaleString();
}

function fpsTitle(r: FpsReadout): string {
	const plural = r.active === 1 ? "" : "es";
	const hitchNote =
		r.hitches > 0
			? ` · ${r.hitches} hitch${r.hitches === 1 ? "" : "es"} (>33ms frames)`
			: "";
	return `Average RAF interval across ${r.active} canvas${plural}${hitchNote}`;
}

function fpsText(r: FpsReadout): string {
	if (r.active === 0) return "—";
	return `${r.fps}fps${r.hitches > 0 ? ` (${r.hitches}h)` : ""}`;
}

function sfxLabel(enabled: boolean, showHint: boolean): string {
	if (enabled) return "SFX ON";
	return showHint ? "🔊 enable cues" : "SFX OFF";
}

function TimelinePlaceholder() {
	return (
		<div
			aria-hidden="true"
			data-graph-timeline-placeholder
			className="rounded-sm border border-[var(--color-line-1)] bg-[var(--color-surface-1)] p-3"
		>
			<div className="flex flex-col gap-2">
				<div className="flex flex-wrap items-center gap-2 whitespace-nowrap text-[11px] font-mono uppercase tracking-wider">
					<div className="shrink-0">
						<div className="relative w-full h-full">
							<span className={buttonClass({ variant: "outline", size: "sm" })} />
						</div>
					</div>
				</div>
				<div className="relative h-10 w-full rounded-sm border border-[var(--color-line-1)] bg-[var(--color-surface-1)] cursor-pointer overflow-hidden select-none" />
				<div className="flex items-center justify-between text-[10px] font-mono text-[var(--color-fg-4)]">
					<span className="h-[1lh]" />
				</div>
			</div>
		</div>
	);
}

function pageClassName(hideTimeline: boolean, isBroadcast: boolean): string {
	const rows = hideTimeline
		? "grid-rows-[auto_minmax(0,1fr)]"
		: "grid-rows-[auto_minmax(0,1fr)_auto]";
	const bg = isBroadcast ? "bg-[var(--ds-bg-canvas)]" : "";
	return `grid gap-3 md:h-[calc(100dvh_-_var(--ss-shell-topbar-h)_-_var(--ss-shell-header-h)_-_3rem)] md:min-h-[560px] ${rows} ${bg}`;
}

function sidebarColumns(hideSidebar: boolean, compactSidebar: boolean): string {
	if (hideSidebar) return "";
	return compactSidebar ? "lg:grid-cols-[1fr_240px]" : "lg:grid-cols-[1fr_300px]";
}

function isEntryStale(entry: PanelEntry, playheadMs: number): boolean {
	return entry.fadingOutAt != null || playheadMs - entry.newestTs > LIVE_THRESHOLD_MS;
}

function HeaderTicker({
	isBroadcast,
	playbackMode,
	tickerStats,
}: {
	isBroadcast: boolean;
	playbackMode: Playback["mode"];
	tickerStats: TickerStats;
}) {
	const formatTicker = (n: number): string =>
		tickerStats.hydrated ? formatNum(n) : "—";
	return (
		<div className="flex items-center gap-3 flex-wrap">
			<h1 className="text-sm font-mono uppercase tracking-wider text-[var(--color-fg-1)]">
				graph intelligence
			</h1>
			{!isBroadcast && (
				<Badge variant="info">real-time tool-use</Badge>
			)}
			{playbackMode === "live" ? (
				<StatusPill tone="ok" pulse className="font-mono uppercase tracking-wider">
					streaming
				</StatusPill>
			) : (
				<StatusPill tone="warn" className="font-mono uppercase tracking-wider">
					{playbackMode}
				</StatusPill>
			)}
			<span className="flex items-center gap-x-3 gap-y-1 flex-wrap text-[11px] font-mono text-[var(--color-fg-3)] pl-3 border-l border-[var(--color-line-1)]">
				<span title="Total evaluations since daemon start">
					<span className="text-[var(--color-fg-4)]">↑</span>{" "}
					<span className="text-[var(--color-fg-1)]">
						{formatTicker(tickerStats.evals)}
					</span>{" "}
					<span className="hidden sm:inline">evals</span>
				</span>
				<span title="Block + force decisions — dangerous tool calls intercepted by SSG rules">
					<span className={DECISION_TEXT_CLASS.block}>⛔</span>{" "}
					<span className="text-[var(--color-fg-1)]">
						{formatTicker(tickerStats.blocks)}
					</span>{" "}
					<span className="hidden sm:inline">blocks</span>
				</span>
				<span
					className="hidden md:inline"
					title="Mean eval latency over the last 100 bursts"
				>
					<span className="text-[var(--color-fg-4)]">⏱</span>{" "}
					<span className="text-[var(--color-fg-1)]">
						{tickerStats.avgMs < 1
							? `${(tickerStats.avgMs * 1000).toFixed(0)}µs`
							: `${tickerStats.avgMs.toFixed(1)}ms`}
					</span>
				</span>
				<span title="Concurrent agent sessions in this window">
					<span className="text-[var(--color-fg-4)]">⌥</span>{" "}
					<span className="text-[var(--color-fg-1)]">
						<CountUp to={tickerStats.agents} duration={0.4} />
					</span>{" "}
					<span className="hidden sm:inline">
						agent{tickerStats.agents === 1 ? "" : "s"}
					</span>
				</span>
			</span>
		</div>
	);
}

function FpsChip({ fpsReadout, panelCount }: { fpsReadout: FpsReadout; panelCount: number }) {
	return (
		<span
			className="hidden lg:inline text-[10px] font-mono text-[var(--color-fg-4)] tabular-nums"
			title={fpsTitle(fpsReadout)}
		>
			{fpsText(fpsReadout)}
			{" · "}
			{fpsReadout.active}/{panelCount}
		</span>
	);
}

function PageViewButton({
	mode,
	active,
	onSelect,
}: {
	mode: PageViewMode;
	active: boolean;
	onSelect: (mode: PageViewMode) => void;
}) {
	return (
		<button
			type="button"
			className="ss-segmented-item"
			aria-pressed={active}
			title={PAGE_VIEW_TIPS[mode]}
			onClick={() => onSelect(mode)}
		>
			{mode}
		</button>
	);
}

function PageViewToggle({
	pageViewMode,
	onSelect,
}: {
	pageViewMode: PageViewMode;
	onSelect: (mode: PageViewMode) => void;
}) {
	return (
		<div
			role="group"
			aria-label="Graph page view"
			className="ss-segmented"
			title="Living: one real-time graph of everything · Panels: per-session grid · Network: combined all-sessions graph"
		>
			{PAGE_VIEW_MODES.map((mode) => (
				<PageViewButton
					key={mode}
					mode={mode}
					active={pageViewMode === mode}
					onSelect={onSelect}
				/>
			))}
		</div>
	);
}

function ViewModeToggle({
	viewMode,
	onSelect,
}: {
	viewMode: GraphViewMode;
	onSelect: (mode: GraphViewMode) => void;
}) {
	return (
		<div
			role="group"
			aria-label="Graph view mode"
			data-tutorial="graph-views"
			className="ss-segmented"
			title="View mode — B cycles, Esc returns to full"
		>
			{VIEW_MODES.map((mode) => (
				<button
					key={mode}
					type="button"
					className="ss-segmented-item"
					aria-pressed={viewMode === mode}
					title={VIEW_MODE_TIPS[mode]}
					onClick={() => onSelect(mode)}
				>
					{mode === "broadcast" ? "cast" : mode}
				</button>
			))}
		</div>
	);
}

function SfxButton({
	sfx,
	showSfxHint,
	onClick,
}: {
	sfx: StreamSfx;
	showSfxHint: boolean;
	onClick: () => void;
}) {
	return (
		<Button
			type="button"
			variant="outline"
			size="sm"
			onClick={onClick}
			className={`min-h-0 px-2 py-0.5 text-[11px] font-mono ${
				showSfxHint && !sfx.enabled
					? "text-[var(--ds-text-secondary)]"
					: ""
			}`}
			title={sfx.enabled ? "Mute stream sounds" : "Enable stream sounds"}
		>
			{sfxLabel(sfx.enabled, showSfxHint)}
		</Button>
	);
}

function ClearButton({
	panelEntries,
	clearArmed,
	onClear,
}: {
	panelEntries: PanelEntry[];
	clearArmed: boolean;
	onClear: (activeKeys: string[]) => void;
}) {
	const activeKeys = panelEntries.filter((e) => !e.fadingOutAt).map((e) => e.key);
	const locked = useRoleDisabled("config_admin", false);
	return (
		<div aria-live="polite">
			<Button
				type="button"
				variant="outline"
				size="sm"
				aria-label="Clear all visible graph sessions"
				data-tutorial="graph-clear"
				disabled={locked}
				onClick={() => onClear(activeKeys)}
				className={`min-h-0 px-2 py-0.5 text-[11px] font-mono ${
					clearArmed ? DECISION_TEXT_CLASS.block : ""
				}`}
				title={roleLimit("config_admin", "Close all active sessions on the graph — equivalent to /clear but reflects on the graph")}
			>
				{clearArmed ? `confirm clear ${activeKeys.length}` : "clear"}
			</Button>
		</div>
	);
}

interface HeaderControlsProps {
	isBroadcast: boolean;
	bursts: GraphStream["snapshot"]["bursts"];
	playback: Playback;
	fpsReadout: FpsReadout;
	panelEntries: PanelEntry[];
	pageViewMode: PageViewMode;
	setPageViewMode: (mode: PageViewMode) => void;
	livingFeed: LivingFeed;
	defaultChartType: ChartType;
	setDefaultChartType: (t: ChartType) => void;
	viewMode: GraphViewMode;
	setViewMode: (mode: GraphViewMode) => void;
	sfx: StreamSfx;
	showSfxHint: boolean;
	onSfxClick: () => void;
	clearArmed: boolean;
	onClear: (activeKeys: string[]) => void;
}

function HeaderControls(p: HeaderControlsProps) {
	const { isBroadcast, livingFeed } = p;
	return (
		<div className="flex flex-wrap items-center justify-end gap-x-2 gap-y-1.5">
			{!isBroadcast && (
				<p className="hidden lg:block text-[11px] font-mono text-[var(--color-fg-4)]">
					{p.bursts.length}n · window {Math.round(p.playback.window_ms / 1000)}s
				</p>
			)}
			<FpsChip fpsReadout={p.fpsReadout} panelCount={p.panelEntries.length} />
			{!isBroadcast && (
				<PageViewToggle pageViewMode={p.pageViewMode} onSelect={p.setPageViewMode} />
			)}
			{!isBroadcast && (
				<LivingHostsPopover
					sources={livingFeed.sources}
					addPeer={livingFeed.addPeer}
					removePeer={livingFeed.removePeer}
				/>
			)}
			{!isBroadcast && p.pageViewMode === "panels" && (
				<ChartTypeMenu
					value={p.defaultChartType}
					onChange={p.setDefaultChartType}
					prefix="chart"
					className="hidden sm:block"
				/>
			)}
			<ViewModeToggle viewMode={p.viewMode} onSelect={p.setViewMode} />
			<SfxButton sfx={p.sfx} showSfxHint={p.showSfxHint} onClick={p.onSfxClick} />
			{!isBroadcast && p.panelEntries.length > 0 && (
				<ClearButton
					panelEntries={p.panelEntries}
					clearArmed={p.clearArmed}
					onClear={p.onClear}
				/>
			)}
		</div>
	);
}

function GraphHeader(p: HeaderControlsProps & { tickerStats: TickerStats }) {
	return (
		<header className="flex items-center justify-between flex-wrap gap-y-2">
			<HeaderTicker
				isBroadcast={p.isBroadcast}
				playbackMode={p.playback.mode}
				tickerStats={p.tickerStats}
			/>
			<HeaderControls {...p} />
		</header>
	);
}

function LivingLockedCard({ livingFeed }: { livingFeed: LivingFeed }) {
	return (
		<Card
			role="status"
			className="flex-1 items-center justify-center border-[var(--ds-decision-ask)] text-center px-4"
			style={{ minHeight: 320 }}
		>
			<Eyebrow className="mb-2">
				living graph · locked
			</Eyebrow>
			<p className="text-[11px] font-mono text-[var(--color-fg-3)] max-w-[360px]">
				{livingFeed.message ?? "The live graph feed is not available. Check that you are signed in."}
			</p>
		</Card>
	);
}

function LivingFeedStatus({ livingFeed }: { livingFeed: LivingFeed }) {
	return (
		<div className="flex items-center justify-between gap-2 text-[10px] font-mono uppercase tracking-wider text-[var(--color-fg-4)]">
			<span>
				living · agents · tools · files · hosts · rules
			</span>
			{livingFeed.status === "error" && livingFeed.message && (
				<span
					className={`${DECISION_TEXT_CLASS.ask} normal-case tracking-normal`}
					title={`${livingFeed.host ?? "local"} — failed ${LIVING_FEED_ERROR_THRESHOLD}+ polls in a row`}
				>
					{livingFeed.host ?? "local"}: {livingFeed.message}
				</span>
			)}
			{livingFeed.status === "reconnecting" && (
				<span
					className="text-[var(--color-fg-4)] normal-case tracking-normal"
					title={
						livingFeed.message
							? `${livingFeed.host ?? "local"}: ${livingFeed.message} (retrying)`
							: "retrying the local feed"
					}
				>
					{livingFeed.host ?? "local"} · reconnecting…
				</span>
			)}
		</div>
	);
}

interface LivingPaneProps {
	livingFeed: LivingFeed;
	livingCanvasProps: LivingGraphCanvasProps;
	livingStats: LivingStats | null;
	fullscreen: LivingFullscreen;
}

function LivingPane({
	livingFeed,
	livingCanvasProps,
	livingStats,
	fullscreen,
}: LivingPaneProps) {
	const { livingGraphContainerRef, livingFullscreen, toggleLivingFullscreen } = fullscreen;
	if (livingFeed.status === "locked") {
		return <LivingLockedCard livingFeed={livingFeed} />;
	}
	return (
		<div className="flex-1 flex flex-col min-h-0 gap-1.5">
			<LivingFeedStatus livingFeed={livingFeed} />
			<div
				ref={livingGraphContainerRef}
				className={`relative flex-1 min-h-0 ${
					livingFullscreen
						? "fixed inset-0 z-50 bg-[var(--color-surface-0)]"
						: ""
				}`}
			>
				<LivingGraphCanvas
					{...livingCanvasProps}
					runPanel
					hudSlot={
						<LivingHud
							stats={livingStats}
							className="min-h-0 overflow-y-auto overscroll-contain"
						/>
					}
				/>
				<IconButton
					type="button"
					variant="secondary"
					size="sm"
					onClick={toggleLivingFullscreen}
					aria-label="Toggle graph fullscreen"
					aria-pressed={livingFullscreen}
					title={livingFullscreen ? "Exit fullscreen" : "Fullscreen"}
					className="absolute bottom-10 right-2 z-20 text-[10px]"
				>
					{livingFullscreen ? "×" : "⛶"}
				</IconButton>
			</div>
		</div>
	);
}

function EmbedView({
	livingFeed,
	livingCanvasProps,
	frameAll,
}: {
	livingFeed: LivingFeed;
	livingCanvasProps: LivingGraphCanvasProps;
	frameAll: boolean;
}) {
	return (
		<div
			data-testid="living-graph-embed"
			role="region"
			aria-label="Living graph — governed AI agent activity (embed)"
			className="fixed inset-0 w-screen h-screen overflow-hidden bg-transparent"
		>
			{livingFeed.status === "locked" ? (
				<div
					role="status"
					className="w-full h-full flex flex-col items-center justify-center bg-[var(--color-surface-0)] text-center px-4"
				>
					<Eyebrow className="mb-2">
						living graph · locked
					</Eyebrow>
					<p className="text-[11px] font-mono text-[var(--color-fg-3)] max-w-[360px]">
						{livingFeed.message ??
							"The live graph feed is not available. Check that you are signed in."}
					</p>
				</div>
			) : (
				<LivingGraphCanvas
					{...livingCanvasProps}
					className="rounded-none border-0"
					minHeightPx={0}
					hideHud
					frameAll={frameAll}
				/>
			)}
		</div>
	);
}

interface PanelCtx {
	playbackMode: Playback["mode"];
	playheadMs: number;
	selectedId: string | null;
	onSelect: SelectHandler;
	burstSeq: number;
	viewMode: GraphViewMode;
	stableCallbacks: StableCallbacks;
	sessionChartTypes: Map<string, ChartType>;
	defaultChartType: ChartType;
	fullscreenKey: string | null;
}

function livePanelProps(entry: PanelEntry, ctx: PanelCtx) {
	const cb = ctx.stableCallbacks;
	return {
		sessionKey: entry.key,
		bursts: entry.bursts,
		paused: ctx.playbackMode !== "live" || entry.fadingOutAt != null,
		selectedId: ctx.selectedId,
		onSelect: ctx.onSelect,
		burstSeq: ctx.burstSeq,
		isStale: isEntryStale(entry, ctx.playheadMs),
		isFadingOut: entry.fadingOutAt != null,
		pinned: entry.state.pinned,
		minimized: entry.state.minimized,
		isFullscreen: false,
		viewMode: ctx.viewMode,
		onTogglePin: cb.onTogglePin.get(entry.key)!,
		onToggleMinimize: cb.onToggleMinimize.get(entry.key)!,
		onToggleFullscreen: cb.onToggleFullscreen.get(entry.key)!,
		onClose: cb.onClose.get(entry.key),
		onFrameTime: cb.onFrameTime.get(entry.key),
		chartType: ctx.sessionChartTypes.get(entry.key) ?? ctx.defaultChartType,
	};
}

function SpotlightHero({
	hero,
	ctx,
	manualHeroKey,
	releaseHeroLock,
}: {
	hero: PanelEntry | null;
	ctx: PanelCtx;
	manualHeroKey: string | null;
	releaseHeroLock: () => void;
}) {
	if (!hero || (ctx.fullscreenKey != null && ctx.fullscreenKey !== hero.key)) {
		return null;
	}
	return (
		<div className="flex-1 min-h-0 flex flex-col gap-2">
			{manualHeroKey != null && (
				<Button
					type="button"
					variant="outline"
					size="sm"
					onClick={releaseHeroLock}
					className={`self-end min-h-0 px-2 py-0.5 text-[10px] font-mono text-[var(--ds-text-secondary)]`}
					title="Release manual spotlight — return to auto-follow"
				>
					spotlight: locked · release ↺
				</Button>
			)}
			<div className="flex-1 min-h-0">
				<SessionGraphPanel
					key={hero.key}
					{...livePanelProps(hero, ctx)}
					minHeight={0}
					activePanelCount={1}
					onChartTypeChange={ctx.stableCallbacks.onChartType.get(hero.key)}
				/>
			</div>
		</div>
	);
}

function PanelGrid({
	layoutPlan,
	ctx,
	isNarrow,
}: {
	layoutPlan: PanelLayoutPlan;
	ctx: PanelCtx;
	isNarrow: boolean;
}) {
	if (layoutPlan.grid.length === 0) return null;
	const { gridCols, gridRows, panelMinHeight } = gridMetrics(
		layoutPlan.grid.length,
		isNarrow,
	);
	return (
		<div
			data-graph-section="grid"
			className="flex-1 grid gap-3 min-w-0"
			style={{
				gridTemplateColumns: `repeat(${gridCols}, minmax(0, 1fr))`,
				gridTemplateRows: `repeat(${gridRows}, minmax(180px, 1fr))`,
			}}
		>
			{layoutPlan.grid.map((entry) => {
				const isHiddenByFullscreen =
					ctx.fullscreenKey != null && ctx.fullscreenKey !== entry.key;
				if (isHiddenByFullscreen) return null;
				return (
					<SessionGraphPanel
						key={entry.key}
						{...livePanelProps(entry, ctx)}
						minHeight={panelMinHeight}
						activePanelCount={layoutPlan.grid.length}
						onChartTypeChange={ctx.stableCallbacks.onChartType.get(entry.key)}
					/>
				);
			})}
		</div>
	);
}

function RailToggle({
	layoutPlan,
	showAllRail,
	setShowAllRail,
}: {
	layoutPlan: PanelLayoutPlan;
	showAllRail: boolean;
	setShowAllRail: Dispatch<SetStateAction<boolean>>;
}) {
	const total = layoutPlan.rail.length + layoutPlan.overflow.length;
	if (total <= RAIL_DEFAULT_LIMIT) return null;
	return (
		<Button
			type="button"
			variant="outline"
			size="sm"
			data-graph-rail-toggle
			onClick={() => setShowAllRail((s) => !s)}
			className="min-h-0 px-2 py-0.5 text-[10px] font-mono"
			aria-expanded={showAllRail}
		>
			{showAllRail
				? `show recent ${RAIL_DEFAULT_LIMIT}`
				: `+${total - RAIL_DEFAULT_LIMIT} more`}
		</Button>
	);
}

function RailHeader({
	layoutPlan,
	viewMode,
	showAllRail,
	setShowAllRail,
}: {
	layoutPlan: PanelLayoutPlan;
	viewMode: GraphViewMode;
	showAllRail: boolean;
	setShowAllRail: Dispatch<SetStateAction<boolean>>;
}) {
	return (
		<div className="flex items-baseline justify-between text-[10px] font-mono text-[var(--color-fg-4)] uppercase tracking-wider">
			<span>
				{viewMode === "full" ? "overflow rail" : "spotlight rail"}
				{" · "}
				{layoutPlan.rail.length} session
				{layoutPlan.rail.length === 1 ? "" : "s"}
			</span>
			{viewMode === "full" ? (
				<RailToggle
					layoutPlan={layoutPlan}
					showAllRail={showAllRail}
					setShowAllRail={setShowAllRail}
				/>
			) : (
				layoutPlan.overflow.length > 0 && (
					<span
						title={layoutPlan.overflow
							.map((e) => e.key)
							.join("\n")}
					>
						+{layoutPlan.overflow.length} more
					</span>
				)
			)}
		</div>
	);
}

function PanelRail({
	layoutPlan,
	ctx,
	showAllRail,
	setShowAllRail,
}: {
	layoutPlan: PanelLayoutPlan;
	ctx: PanelCtx;
	showAllRail: boolean;
	setShowAllRail: Dispatch<SetStateAction<boolean>>;
}) {
	if (layoutPlan.rail.length === 0) return null;
	return (
		<div className="shrink-0 flex flex-col gap-1">
			<RailHeader
				layoutPlan={layoutPlan}
				viewMode={ctx.viewMode}
				showAllRail={showAllRail}
				setShowAllRail={setShowAllRail}
			/>
			<div
				data-graph-section="rail"
				className="grid gap-2"
				style={{
					gridTemplateColumns: `repeat(${Math.min(layoutPlan.rail.length, 4)}, minmax(0, 1fr))`,
					gridAutoRows: "110px",
				}}
			>
				{layoutPlan.rail.map((entry) => {
					const isHiddenByFullscreen =
						ctx.fullscreenKey != null && ctx.fullscreenKey !== entry.key;
					if (isHiddenByFullscreen) return null;
					return (
						<SessionGraphPanel
							key={entry.key}
							{...livePanelProps(entry, ctx)}
							minHeight={110}
							thumbnail={true}
							onPromote={ctx.stableCallbacks.onPromote.get(entry.key)}
							activePanelCount={layoutPlan.rail.length + 1}
						/>
					);
				})}
			</div>
		</div>
	);
}

function HistoricalSection({
	entries,
	ctx,
	isNarrow,
	showAll,
	setShowAll,
}: {
	entries: PanelEntry[];
	ctx: PanelCtx;
	isNarrow: boolean;
	showAll: boolean;
	setShowAll: Dispatch<SetStateAction<boolean>>;
}) {
	const shown = showAll ? entries : entries.slice(0, HISTORICAL_DEFAULT_LIMIT);
	return (
		<div className="shrink-0 flex flex-col gap-2">
			<div className="flex items-baseline justify-between text-[10px] font-mono text-[var(--color-fg-4)] uppercase tracking-wider">
				<span>
					historical ·{" "}
					{entries.length} session
					{entries.length === 1 ? "" : "s"}
				</span>
				{entries.length > HISTORICAL_DEFAULT_LIMIT && (
					<Button
						type="button"
						variant="outline"
						size="sm"
						onClick={() => setShowAll((s) => !s)}
						className="min-h-0 px-2 py-0.5 text-[10px] font-mono"
					>
						{showAll
							? `show recent ${HISTORICAL_DEFAULT_LIMIT}`
							: `show all ${entries.length}`}
					</Button>
				)}
			</div>
			<div
				data-graph-section="historical"
				className="grid gap-2"
				style={{
					gridTemplateColumns: `repeat(${Math.min(
						shown.length,
						isNarrow ? 1 : 3,
					)}, minmax(0, 1fr))`,
					gridAutoRows: "150px",
				}}
			>
				{shown.map((entry) => (
					<SessionGraphPanel
						key={`hist-${entry.key}`}
						{...livePanelProps(entry, ctx)}
						paused={true}
						isStale={true}
						isFadingOut={false}
						minHeight={150}
						activePanelCount={shown.length}
						onChartTypeChange={ctx.stableCallbacks.onChartType.get(entry.key)}
					/>
				))}
			</div>
		</div>
	);
}

interface PanelsPaneProps {
	layoutPlan: PanelLayoutPlan;
	ctx: PanelCtx;
	isNarrow: boolean;
	isHistoricalVisible: boolean;
	historicalPanelEntries: PanelEntry[];
	manualHeroKey: string | null;
	releaseHeroLock: () => void;
	showAllRail: boolean;
	setShowAllRail: Dispatch<SetStateAction<boolean>>;
	showAllHistorical: boolean;
	setShowAllHistorical: Dispatch<SetStateAction<boolean>>;
}

function PanelsPane(p: PanelsPaneProps) {
	const { layoutPlan, ctx } = p;
	return (
		<>
			<SpotlightHero
				hero={layoutPlan.hero}
				ctx={ctx}
				manualHeroKey={p.manualHeroKey}
				releaseHeroLock={p.releaseHeroLock}
			/>
			<PanelGrid layoutPlan={layoutPlan} ctx={ctx} isNarrow={p.isNarrow} />
			<PanelRail
				layoutPlan={layoutPlan}
				ctx={ctx}
				showAllRail={p.showAllRail}
				setShowAllRail={p.setShowAllRail}
			/>
			{ctx.viewMode === "broadcast" && layoutPlan.overflow.length > 0 && (
				<Badge variant="outline" className="shrink-0 self-end pointer-events-none">
					+{layoutPlan.overflow.length} more session
					{layoutPlan.overflow.length === 1 ? "" : "s"} off-screen
				</Badge>
			)}
			{p.isHistoricalVisible && p.historicalPanelEntries.length > 0 && (
				<HistoricalSection
					entries={p.historicalPanelEntries}
					ctx={ctx}
					isNarrow={p.isNarrow}
					showAll={p.showAllHistorical}
					setShowAll={p.setShowAllHistorical}
				/>
			)}
		</>
	);
}

interface GraphContentProps {
	isLiving: boolean;
	isFeed: boolean;
	pageViewMode: PageViewMode;
	living: LivingPaneProps;
	stream: GraphStream;
	selection: GraphSelection;
	panelEntries: PanelEntry[];
	historicalPanelEntries: PanelEntry[];
	panels: PanelsPaneProps;
}

function GraphIdleCard() {
	return (
		<div
			className="flex-1 flex flex-col items-center justify-center rounded-sm border border-[var(--color-line-1)] bg-[var(--color-surface-1)] text-center px-4"
			style={{ minHeight: 240 }}
		>
			<Eyebrow className="mb-2">graph · idle</Eyebrow>
			<p className="text-[11px] font-mono text-[var(--color-fg-4)] max-w-[280px]">
				No active sessions in the current window. Each session will
				render as its own tree as bursts arrive.
			</p>
		</div>
	);
}

function GraphContent(p: GraphContentProps) {
	const { selectedId, handleSelect } = p.selection;
	if (p.isLiving) return <LivingPane {...p.living} />;
	if (p.pageViewMode === "network") {
		return (
			<NetworkGraph
				allBursts={p.stream.allBursts}
				selectedId={selectedId}
				onSelect={handleSelect}
			/>
		);
	}
	if (p.isFeed) {
		return (
			<div className="flex-1 flex flex-col min-h-0 rounded-sm border border-[var(--color-line-1)] bg-[var(--color-surface-1)] overflow-hidden">
				<ActivityFeed
					bursts={p.stream.snapshot.bursts}
					selectedId={selectedId}
					onSelect={handleSelect}
				/>
			</div>
		);
	}
	if (p.panelEntries.length === 0 && p.historicalPanelEntries.length === 0) {
		return <GraphIdleCard />;
	}
	return <PanelsPane {...p.panels} />;
}

function SelectionAuditSection({
	selectedSessionKey,
	selectionAuditLog,
}: {
	selectedSessionKey: string | null;
	selectionAuditLog: AuditLogState | null;
}) {
	if (!selectedSessionKey) return null;
	const fresh = isSelectionAuditFresh(
		selectionAuditLog?.sessionKey,
		selectedSessionKey,
	);
	const audit = fresh && selectionAuditLog ? selectionAuditLog : AUDIT_PENDING;
	return (
		<section className="shrink-0 min-h-0" style={{ height: 420 }}>
			<AuditLogPanel
				sessionKey={selectedSessionKey}
				entries={audit.entries}
				loading={audit.loading}
				error={audit.error}
				playingIndex={-1}
			/>
		</section>
	);
}

interface GraphSidebarProps {
	hidden: boolean;
	compact: boolean;
	onMilestone: () => void;
	onRecord: () => void;
	bursts: GraphStream["snapshot"]["bursts"];
	allBursts: GraphStream["allBursts"];
	isLiving: boolean;
	selectedBurst: ReturnType<typeof useSelectedBurst>["selectedBurst"];
	livingNode: LivingNode | null;
	anchor: SelectAnchor | null;
	onClose: () => void;
	selectedSessionKey: string | null;
	selectionAuditLog: AuditLogState | null;
}

function GraphSidebar(p: GraphSidebarProps) {
	if (p.hidden) return null;
	return (
		<aside
			data-tutorial="graph-inspector"
			className="flex flex-col gap-2 min-w-0 lg:min-h-0 lg:overflow-y-auto"
		>
			<DopamineHUD onMilestone={p.onMilestone} onRecord={p.onRecord} />
			{!p.compact && (
				<section className="rounded-sm border border-[var(--color-line-1)] bg-[var(--color-surface-1)] p-3">
					<Legend
						bursts={p.bursts}
						allBursts={p.allBursts}
						showLivingKey={p.isLiving}
					/>
				</section>
			)}
			<NodeInspector
				burst={p.selectedBurst}
				livingNode={p.isLiving ? p.livingNode : null}
				anchor={p.anchor}
				onClose={p.onClose}
			/>
			<SelectionAuditSection
				selectedSessionKey={p.selectedSessionKey}
				selectionAuditLog={p.selectionAuditLog}
			/>
		</aside>
	);
}

function TimelineSection({
	hidden,
	stream,
}: {
	hidden: boolean;
	stream: GraphStream;
}) {
	if (hidden) return null;
	const { playback, oldest_known_ms, newest_known_ms, loading_backfill } =
		stream.snapshot;
	const rangeStart = Math.min(
		oldest_known_ms,
		playback.playhead_ms - playback.window_ms,
	);
	const rangeEnd = Math.max(newest_known_ms, playback.playhead_ms);
	return (
		<section
			data-tutorial="graph-timeline"
			className="rounded-sm border border-[var(--color-line-1)] bg-[var(--color-surface-1)] p-3"
		>
			<Timeline
				playback={playback}
				bursts={stream.allBursts}
				rangeStart={rangeStart}
				rangeEnd={rangeEnd}
				loading={loading_backfill}
				onPlayhead={(ts) => stream.setPlayhead(ts)}
				onLive={() => stream.jumpToLive()}
				onPause={() => stream.setMode("paused")}
				onResume={() => stream.setMode("scrubbing")}
				on24h={() => stream.jumpTo24h()}
			/>
		</section>
	);
}

function BroadcastNote({ active }: { active: boolean }) {
	if (!active) return null;
	return (
		<div className="pointer-events-none fixed bottom-3 right-4 flex flex-col items-end gap-1 z-30">
			<span className="text-[11px] font-mono uppercase tracking-[0.18em] text-[var(--color-fg-3)]">
				sigmashake gov
			</span>
			<span className="text-[10px] font-mono text-[var(--color-fg-4)]">
				broadcast mode · press B or Esc to exit
			</span>
		</div>
	);
}

const AUDIT_PENDING: Pick<AuditLogState, "entries" | "loading" | "error"> = {
	entries: [],
	loading: true,
	error: null,
};

function auditFor(
	auditLog: AuditLogState | null,
	sessionKey: string,
): Pick<AuditLogState, "entries" | "loading" | "error"> {
	if (auditLog?.sessionKey === sessionKey) return auditLog;
	return AUDIT_PENDING;
}

interface FullscreenOverlayProps {
	entry: PanelEntry | null;
	ctx: PanelCtx;
	auditLog: AuditLogState | null;
	actions: Pick<
		PanelActions,
		"togglePin" | "toggleMinimize" | "toggleFullscreen" | "setChartTypeForSession"
	>;
}

function FullscreenOverlay({ entry, ctx, auditLog, actions }: FullscreenOverlayProps) {
	if (!entry) return null;
	const audit = auditFor(auditLog, entry.key);
	return (
		<div className="fixed inset-0 z-50 bg-[var(--ds-bg-canvas)] flex p-6 gap-4">
			<div className="flex-1 flex flex-col min-w-0 min-h-0">
				<SessionGraphPanel
					key={`fs-${entry.key}`}
					sessionKey={entry.key}
					bursts={entry.bursts}
					paused={ctx.playbackMode !== "live" || entry.fadingOutAt != null}
					selectedId={ctx.selectedId}
					onSelect={ctx.onSelect}
					burstSeq={ctx.burstSeq}
					isStale={isEntryStale(entry, ctx.playheadMs)}
					isFadingOut={false}
					minHeight={0}
					pinned={entry.state.pinned}
					minimized={false}
					isFullscreen={true}
					viewMode={ctx.viewMode}
					onTogglePin={() => actions.togglePin(entry.key)}
					onToggleMinimize={() => actions.toggleMinimize(entry.key)}
					onToggleFullscreen={() => actions.toggleFullscreen(entry.key)}
					chartType={ctx.sessionChartTypes.get(entry.key) ?? ctx.defaultChartType}
					onChartTypeChange={(t) => actions.setChartTypeForSession(entry.key, t)}
				/>
			</div>
			<aside className="hidden md:flex shrink-0 w-[380px] lg:w-[420px] flex-col min-h-0">
				<AuditLogPanel
					sessionKey={entry.key}
					entries={audit.entries}
					loading={audit.loading}
					error={audit.error}
					playingIndex={-1}
				/>
			</aside>
		</div>
	);
}

export function GraphPage(): React.ReactElement {
	const stream = useGraphStream();
	const burstSeq = useEvalBurstSeq();
	const burst = useEvalBurst();
	const selection = useGraphSelection();
	const sfx = useStreamSfx();
	const { handleMilestone, handleRecord, showSfxHint, handleSfxClick } = useSfxCues(
		sfx,
		burst,
	);
	const [viewMode, setViewMode] = useViewMode();
	const [pageViewMode, setPageViewMode] = usePageViewMode();
	const isNarrow = useIsNarrow();
	const { clearArmed, clearActiveSessions, handleClearClick } = useClearSessions();
	const { fpsReadout, handleFrameTime, frameTimesRef } = useFpsReadout();
	const { bursts, playback } = stream.snapshot;
	const scope = useProjectScope();
	const { partition, historicalPartition, allPartitionEntries } = usePartitions(
		bursts,
		stream.allBursts,
		scope,
	);
	const { panelStates, togglePin, toggleMinimize } = usePanelStates(allPartitionEntries);
	const [showAllHistorical, setShowAllHistorical] = useState(false);
	const [showAllRail, setShowAllRail] = useState(false);
	const chart = useChartTypes(partition, panelStates);
	const lingerRef = useLingerPanels(partition);
	const { fullscreenKey, toggleFullscreen } = useFullscreenKey();
	const livingFullscreen = useLivingFullscreen();
	const auditLog = useFullscreenAudit(fullscreenKey);
	const { panelEntries, historicalPanelEntries, allPanelEntries } = usePanelEntries(
		partition,
		historicalPartition,
		panelStates,
		lingerRef,
	);
	const { selectedBurst, selectedSessionKey } = useSelectedBurst(
		selection.selectedId,
		bursts,
		stream.allBursts,
	);
	const living = useLivingView(stream, bursts, playback, selection, pageViewMode);
	const selectionAuditLog = useSelectionAudit(selectedSessionKey);
	const { manualHeroKey, heroKey, promoteToHero, releaseHeroLock } = useHero(panelEntries);
	const layoutPlan = useMemo(
		() => planPanelLayout(panelEntries, viewMode, heroKey, showAllRail),
		[panelEntries, viewMode, heroKey, showAllRail],
	);
	const { setChartTypeForSession } = chart;
	const stableCallbacks = useStableCallbacks(allPanelEntries, {
		togglePin,
		toggleMinimize,
		toggleFullscreen,
		clearActiveSessions,
		handleFrameTime,
		promoteToHero,
		setChartTypeForSession,
	});
	useFrameTimePrune(frameTimesRef, allPanelEntries);
	const tickerStats = useTickerStats(
		living.livingSignal,
		burst,
		bursts,
		panelEntries.length,
	);
	const flags = viewFlags(viewMode);
	const showSecondary = useDeferredValue(true, false);

	if (living.isEmbed) {
		return (
			<EmbedView
				livingFeed={living.livingFeed}
				livingCanvasProps={living.livingCanvasProps}
				frameAll={living.frameAll}
			/>
		);
	}

	const ctx: PanelCtx = {
		playbackMode: playback.mode,
		playheadMs: playback.playhead_ms,
		selectedId: selection.selectedId,
		onSelect: selection.handleSelect,
		burstSeq,
		viewMode,
		stableCallbacks,
		sessionChartTypes: chart.sessionChartTypes,
		defaultChartType: chart.defaultChartType,
		fullscreenKey,
	};

	return (
		<div className={pageClassName(flags.hideTimeline, flags.isBroadcast)}>
			<GraphHeader
				isBroadcast={flags.isBroadcast}
				bursts={bursts}
				playback={playback}
				fpsReadout={fpsReadout}
				panelEntries={panelEntries}
				pageViewMode={pageViewMode}
				setPageViewMode={setPageViewMode}
				livingFeed={living.livingFeed}
				defaultChartType={chart.defaultChartType}
				setDefaultChartType={chart.setDefaultChartType}
				viewMode={viewMode}
				setViewMode={setViewMode}
				sfx={sfx}
				showSfxHint={showSfxHint}
				onSfxClick={handleSfxClick}
				clearArmed={clearArmed}
				onClear={handleClearClick}
				tickerStats={tickerStats}
			/>

			<div
				data-tutorial="graph-panels"
				className={`grid grid-cols-1 ${sidebarColumns(
					flags.hideSidebar,
					flags.compactSidebar,
				)} gap-3 min-h-0 md:overflow-auto lg:overflow-hidden`}
			>
				<div className="flex flex-col gap-3 min-h-0 min-w-0 overflow-y-auto md:min-h-[360px] lg:min-h-0">
					<GraphContent
						isLiving={living.isLiving}
						isFeed={flags.isFeed}
						pageViewMode={pageViewMode}
						living={{
							livingFeed: living.livingFeed,
							livingCanvasProps: living.livingCanvasProps,
							livingStats: living.livingStats,
							fullscreen: livingFullscreen,
						}}
						stream={stream}
						selection={selection}
						panelEntries={panelEntries}
						historicalPanelEntries={historicalPanelEntries}
						panels={{
							layoutPlan,
							ctx,
							isNarrow,
							isHistoricalVisible: !flags.isStream && !flags.isBroadcast,
							historicalPanelEntries,
							manualHeroKey,
							releaseHeroLock,
							showAllRail,
							setShowAllRail,
							showAllHistorical,
							setShowAllHistorical,
						}}
					/>
				</div>
				<GraphSidebar
					hidden={flags.hideSidebar || !showSecondary}
					compact={flags.compactSidebar}
					onMilestone={handleMilestone}
					onRecord={handleRecord}
					bursts={bursts}
					allBursts={stream.allBursts}
					isLiving={living.isLiving}
					selectedBurst={selectedBurst}
					livingNode={living.livingNode}
					anchor={selection.selectedAnchor}
					onClose={living.clearSelection}
					selectedSessionKey={selectedSessionKey}
					selectionAuditLog={selectionAuditLog}
				/>
			</div>

			{!flags.hideTimeline && !showSecondary && <TimelinePlaceholder />}
			<TimelineSection hidden={flags.hideTimeline || !showSecondary} stream={stream} />

			<BroadcastNote active={flags.isBroadcast} />

			<FullscreenOverlay
				entry={
					showSecondary
						? findFullscreenEntry(fullscreenKey, panelEntries, historicalPanelEntries)
						: null
				}
				ctx={ctx}
				auditLog={auditLog}
				actions={{ togglePin, toggleMinimize, toggleFullscreen, setChartTypeForSession }}
			/>
		</div>
	);
}
