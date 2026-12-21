import { useEffect, useRef, useSyncExternalStore } from "react";
import { hardReload } from "../lib/hard-reload";
import { sharedGetResponse } from "../lib/shared-get";
import { delay } from "../lib/timers";
import { pendingDropUploads } from "../terminal/terminalDrop";
import {
	getTerminalIdleReport,
	isTerminalIdle,
} from "../terminal/terminalIdleBridge";
import {
	sseStoreGetSnapshot,
	sseStoreRegister,
	sseStoreSetReexecLineage,
	sseStoreSubscribe,
} from "./sseStore";

export const TERMINAL_ISLAND_ID = "ssg-terminal-island";

interface HealthLite {
	startedAt?: unknown;
	serveBootId?: unknown;
}

export interface BootIdAction {
	next: number | null;
	reload: boolean;
}

export interface RestartDecision {
	nextStartedAt: number | null;
	nextServeBootId: string | null;
	reload: boolean;
}

export function reconcileBootId(
	baseline: number | null,
	latest: unknown,
): BootIdAction {
	if (typeof latest !== "number" || !Number.isFinite(latest)) {
		return { next: baseline, reload: false };
	}
	if (baseline === null) return { next: latest, reload: false };
	if (latest === baseline) return { next: baseline, reload: false };
	return { next: latest, reload: true };
}

export function isTerminalIslandMounted(
	doc: Pick<Document, "getElementById"> | null | undefined = typeof document !==
	"undefined"
		? document
		: null,
): boolean {
	if (doc == null) return false;
	const el = doc.getElementById(TERMINAL_ISLAND_ID);
	return el?.getAttribute("data-ssg-terminal-island") === "mounted";
}

function parseServeBootId(value: unknown): string | null {
	return typeof value === "string" && value.length > 0 ? value : null;
}

export function reconcileDaemonRestart(
	baselineStartedAt: number | null,
	baselineServeBootId: string | null,
	health: HealthLite,
	islandMounted: boolean,
): RestartDecision {
	const serveBootId = parseServeBootId(health.serveBootId);
	const boot = reconcileBootId(baselineStartedAt, health.startedAt);

	const nextServeBootId = serveBootId ?? baselineServeBootId;

	if (serveBootId !== null && serveBootId === baselineServeBootId) {
		return {
			nextStartedAt: boot.next,
			nextServeBootId,
			reload: false,
		};
	}

	const serveBootChanged = serveBootId !== null && baselineServeBootId !== null;
	const reload = (boot.reload || serveBootChanged) && !islandMounted;
	return {
		nextStartedAt: boot.next,
		nextServeBootId,
		reload,
	};
}

export function mayStartIdleSwap(
	islandMounted: boolean,
	baselineServeBootId: string | null,
	health: HealthLite,
): boolean {
	if (!islandMounted) return true;
	const current = parseServeBootId(health.serveBootId);
	return (
		current !== null &&
		baselineServeBootId !== null &&
		current === baselineServeBootId
	);
}

export function nextHiddenSince(
	visibilityState: string,
	prev: number | null,
	now: number,
): number | null {
	return visibilityState === "hidden" ? (prev ?? now) : null;
}

let bundleChangeSeen = false;

export function markBundleChanged(): void {
	bundleChangeSeen = true;
}

export function isBundleChangePending(): boolean {
	return bundleChangeSeen;
}

export function resetBundleChanged(): void {
	bundleChangeSeen = false;
}

export const SWAP_IDLE_MS = 2_000;
export const SWAP_HIDDEN_MIN_MS = 45_000;
export const SWAP_MAX_WAIT_MS = 10 * 60_000;
const SWAP_POLL_MS = 1_000;
const SWAP_LATE_POLL_MS = 10_000;

export interface IdleDoc {
	visibilityState: string;
	activeElement: {
		tagName?: string;
		isContentEditable?: boolean;
		getAttribute?: (name: string) => string | null;
	} | null;
}

const TEXT_FIELD_TAGS: ReadonlySet<string> = new Set([
	"INPUT",
	"TEXTAREA",
	"SELECT",
]);

function visibilityAllowsSwap(
	doc: IdleDoc,
	now: number,
	terminalIdle: boolean | undefined,
	hiddenSince: number | null | undefined,
): boolean {
	if (terminalIdle === undefined) return doc.visibilityState === "visible";
	if (doc.visibilityState !== "hidden") return false;
	return hiddenSince != null && now - hiddenSince >= SWAP_HIDDEN_MIN_MS;
}

function focusBlocksSwap(
	el: IdleDoc["activeElement"],
	terminalIdle: boolean | undefined,
): boolean {
	if (!el) return false;
	const tag = (el.tagName ?? "").toUpperCase();
	if (TEXT_FIELD_TAGS.has(tag)) return true;
	if (tag === "IFRAME" && terminalIdle !== true) return true;
	if (el.isContentEditable === true) return true;
	const ce = el.getAttribute?.("contenteditable");
	return ce != null && ce !== "false";
}

export function isSafeIdlePoint(
	doc: IdleDoc,
	lastKeydownAt: number,
	now: number,
	terminalIdle?: boolean,
	uploadsPending: number = pendingDropUploads(),
	hiddenSince?: number | null,
): boolean {
	if (!visibilityAllowsSwap(doc, now, terminalIdle, hiddenSince)) return false;
	if (uploadsPending > 0) return false;
	if (terminalIdle === false) return false;
	if (focusBlocksSwap(doc.activeElement, terminalIdle)) return false;
	return now - lastKeydownAt >= SWAP_IDLE_MS;
}

export function bundleAssetUrls(html: string): string[] {
	const urls: string[] = [];
	const tag = /<(script|link)\b[^>]*>/gi;
	for (const m of html.matchAll(tag)) {
		const t = m[0];
		const isScript = (m[1] ?? "").toLowerCase() === "script";
		if (isScript && !/\btype\s*=\s*["']module["']/i.test(t)) continue;
		if (!isScript && !/\brel\s*=\s*["']stylesheet["']/i.test(t)) continue;
		const u = (isScript ? /\bsrc\s*=\s*["']([^"']+)["']/i : /\bhref\s*=\s*["']([^"']+)["']/i).exec(t);
		const url = u?.[1];
		if (url) urls.push(url);
	}
	return urls.sort();
}

type FetchLite = (
	url: string,
	init: { method?: string; cache: "no-store"; credentials: "same-origin" },
) => Promise<{
	ok: boolean;
	text: () => Promise<string>;
	headers: { get: (name: string) => string | null };
}>;

export async function fetchBundleFingerprint(
	fetchLite: FetchLite,
): Promise<string | null> {
	try {
		const init = { cache: "no-store", credentials: "same-origin" } as const;
		const page = await fetchLite("/", init);
		if (!page.ok) return null;
		const urls = bundleAssetUrls(await page.text());
		const script = urls.find((u) => /\.m?js(\?|$)/.test(u)) ?? urls[0];
		if (script === undefined) return null;
		const head = await fetchLite(script, { ...init, method: "HEAD" });
		if (!head.ok) return null;
		return `${urls.join("|")}#${head.headers.get("etag") ?? ""}`;
	} catch {
		return null;
	}
}

export function bundleChanged(
	baseline: string | null,
	latest: string | null,
): boolean {
	return baseline !== null && latest !== null && baseline !== latest;
}

export function swapWaitCancelled(deps: {
	unmounted: () => boolean;
	islandMounted: () => boolean;
	startServeBootId: string | null;
	currentServeBootId: () => string | null;
}): () => boolean {
	return () =>
		deps.unmounted() ||
		(deps.islandMounted() &&
			deps.currentServeBootId() !== deps.startServeBootId);
}

export interface BundleRefs {
	baseline: { current: string | null };
	running: { current: string | null };
}

export function recordBundleBaseline(refs: BundleRefs, fp: string): void {
	refs.baseline.current = fp;
	if (refs.running.current === null) refs.running.current = fp;
}

export function bundleRolledBack(refs: BundleRefs): boolean {
	return (
		refs.running.current !== null &&
		refs.baseline.current === refs.running.current
	);
}

export function bundleSwapWaitCancelled(
	boot: Parameters<typeof swapWaitCancelled>[0],
	refs: BundleRefs,
): () => boolean {
	const byBoot = swapWaitCancelled(boot);
	return () => byBoot() || bundleRolledBack(refs);
}

export function swapPausedForServe(state: {
	connected: boolean;
	healthConfirmed: boolean;
}): boolean {
	return !state.connected || !state.healthConfirmed;
}

export interface DeferredSwapDeps {
	isSafe: () => boolean;
	apply: () => void;
	sleep: (ms: number) => Promise<void>;
	now: () => number;
	cancelled: () => boolean;
	maxWaitMs?: number;
}

export async function runDeferredSwap(deps: DeferredSwapDeps): Promise<boolean> {
	const deadline = deps.now() + (deps.maxWaitMs ?? SWAP_MAX_WAIT_MS);
	for (;;) {
		if (deps.cancelled()) return false;
		if (deps.isSafe()) {
			deps.apply();
			return true;
		}
		await deps.sleep(deps.now() >= deadline ? SWAP_LATE_POLL_MS : SWAP_POLL_MS);
	}
}

export interface DeferBundleSwapDeps {
	getBaseline: () => string | null;
	setBaseline: (fp: string) => void;
	getRunning?: () => string | null;
	readBundle: () => Promise<string | null>;
	isPending: () => boolean;
	setPending: (pending: boolean) => void;
	unmounted: () => boolean;
	runSwap: () => Promise<boolean>;
}

function syncBundleChangedFlag(
	running: string | null,
	latest: string | null,
): void {
	if (bundleChanged(running, latest)) markBundleChanged();
	else if (latest !== null && running !== null) resetBundleChanged();
}

function restoreBaselineAfterCancel(
	deps: DeferBundleSwapDeps,
	applied: boolean,
	before: string | null,
): void {
	if (applied === false && before !== null && !deps.unmounted()) {
		deps.setBaseline(before);
	}
}

export async function deferBundleSwapCore(
	deps: DeferBundleSwapDeps,
): Promise<boolean> {
	const before = deps.getBaseline();
	const latest = await deps.readBundle();
	const running = deps.getRunning ? deps.getRunning() : before;
	const changed = bundleChanged(before, latest);
	if (latest !== null) deps.setBaseline(latest);
	syncBundleChangedFlag(running, latest);
	if (!changed || deps.isPending() || deps.unmounted()) return false;
	deps.setPending(true);
	try {
		const applied = await deps.runSwap();
		restoreBaselineAfterCancel(deps, applied, before);
		return true;
	} finally {
		deps.setPending(false);
	}
}

const HEALTH_PROBE_ATTEMPTS = 5;
const HEALTH_PROBE_BASE_WAIT_MS = 500;

export async function probeHealth(
	fetchHealth: () => Promise<{ ok: boolean; json: () => Promise<unknown> }>,
	sleep: (ms: number) => Promise<void>,
	cancelled: () => boolean = () => false,
): Promise<HealthLite | null> {
	for (let attempt = 0; attempt < HEALTH_PROBE_ATTEMPTS; attempt++) {
		if (attempt > 0) {
			await sleep(HEALTH_PROBE_BASE_WAIT_MS * 2 ** (attempt - 1));
		}
		if (cancelled()) return null;
		try {
			const r = await fetchHealth();
			if (r.ok) return (await r.json()) as HealthLite;
		} catch {
		}
	}
	return null;
}

const getConnected = (): boolean => sseStoreGetSnapshot().connected;

interface Cell<T> {
	current: T;
}

interface RestartRefs {
	baselineStartedAt: Cell<number | null>;
	baselineServeBootId: Cell<string | null>;
	reloading: Cell<boolean>;
	healthConfirmed: Cell<boolean>;
	probedOnce: Cell<boolean>;
	bundleRefs: BundleRefs;
	swapPending: Cell<boolean>;
	unmounted: Cell<boolean>;
	lastKeydown: Cell<number>;
	hiddenSince: Cell<number | null>;
	applySwap: Cell<(() => void) | undefined>;
}

const readBundle = () =>
	fetchBundleFingerprint((url, init) => fetch(url, init));

function watchSwapSignals(refs: RestartRefs): () => void {
	refs.unmounted.current = false;
	const onKey = () => {
		refs.lastKeydown.current = Date.now();
	};
	document.addEventListener("keydown", onKey, true);
	const onVisibility = () => {
		refs.hiddenSince.current = nextHiddenSince(
			document.visibilityState,
			refs.hiddenSince.current,
			Date.now(),
		);
	};
	onVisibility();
	document.addEventListener("visibilitychange", onVisibility);
	const { baseline, running } = refs.bundleRefs;
	void readBundle().then((fp) => {
		if (baseline.current === null) {
			baseline.current = fp;
			running.current = fp;
		}
	});
	return () => {
		refs.unmounted.current = true;
		document.removeEventListener("keydown", onKey, true);
		document.removeEventListener("visibilitychange", onVisibility);
	};
}

function isSwapSafeNow(refs: RestartRefs): boolean {
	if (
		swapPausedForServe({
			connected: sseStoreGetSnapshot().connected,
			healthConfirmed: refs.healthConfirmed.current,
		})
	) {
		return false;
	}
	const now = Date.now();
	return isSafeIdlePoint(
		document,
		refs.lastKeydown.current,
		now,
		isTerminalIslandMounted()
			? isTerminalIdle(getTerminalIdleReport(), now, SWAP_IDLE_MS)
			: undefined,
		undefined,
		refs.hiddenSince.current,
	);
}

function deferBundleSwap(refs: RestartRefs): Promise<boolean> {
	const waitCancelled = bundleSwapWaitCancelled(
		{
			unmounted: () => refs.unmounted.current,
			islandMounted: isTerminalIslandMounted,
			startServeBootId: refs.baselineServeBootId.current,
			currentServeBootId: () => refs.baselineServeBootId.current,
		},
		refs.bundleRefs,
	);
	return deferBundleSwapCore({
		getBaseline: () => refs.bundleRefs.baseline.current,
		setBaseline: (fp) => recordBundleBaseline(refs.bundleRefs, fp),
		getRunning: () => refs.bundleRefs.running.current,
		readBundle,
		isPending: () => refs.swapPending.current,
		setPending: (v) => {
			refs.swapPending.current = v;
		},
		unmounted: () => refs.unmounted.current,
		runSwap: () =>
			runDeferredSwap({
				isSafe: () => isSwapSafeNow(refs),
				apply: () => refs.applySwap.current?.(),
				sleep: (ms) => delay(ms),
				now: () => Date.now(),
				cancelled: waitCancelled,
			}),
	});
}

function applyHealthReading(refs: RestartRefs, h: HealthLite): void {
	const prevStartedAt = refs.baselineStartedAt.current;
	const prevServeBootId = refs.baselineServeBootId.current;
	const decision = reconcileDaemonRestart(
		refs.baselineStartedAt.current,
		refs.baselineServeBootId.current,
		h,
		isTerminalIslandMounted(),
	);
	refs.baselineStartedAt.current = decision.nextStartedAt;
	refs.baselineServeBootId.current = decision.nextServeBootId;
	refs.healthConfirmed.current = true;
	sseStoreSetReexecLineage(decision.nextServeBootId !== null);
	if (decision.reload) {
		if (refs.reloading.current) return;
		refs.reloading.current = true;
		void hardReload();
		return;
	}
	if (
		prevStartedAt !== null &&
		decision.nextStartedAt !== prevStartedAt &&
		mayStartIdleSwap(isTerminalIslandMounted(), prevServeBootId, h)
	) {
		void deferBundleSwap(refs);
	}
}

function probeAndReconcile(refs: RestartRefs): () => void {
	let cancelled = false;
	let shareNext = !refs.probedOnce.current;
	refs.probedOnce.current = true;
	void probeHealth(
		() => {
			const share = shareNext;
			shareNext = false;
			return share
				? sharedGetResponse("/api/health", "mount", { credentials: "same-origin" })
				: fetch("/api/health", { credentials: "same-origin" });
		},
		(ms) => delay(ms),
		() => cancelled,
	)
		.then((h) => {
			if (cancelled || h == null) return;
			applyHealthReading(refs, h);
		})
		.catch(() => {
		});
	return () => {
		cancelled = true;
	};
}

export function useDaemonRestartReload(applySwap?: () => void): void {
	useEffect(() => sseStoreRegister(["counters-updated"]), []);

	const connected = useSyncExternalStore(sseStoreSubscribe, getConnected);
	const baselineStartedAtRef = useRef<number | null>(null);
	const baselineServeBootIdRef = useRef<string | null>(null);
	const reloadingRef = useRef(false);
	const healthConfirmedRef = useRef(false);
	const probedOnceRef = useRef(false);
	const bundleBaselineRef = useRef<string | null>(null);
	const bundleRunningRef = useRef<string | null>(null);
	const swapPendingRef = useRef(false);
	const unmountedRef = useRef(false);
	const lastKeydownRef = useRef(0);
	const hiddenSinceRef = useRef<number | null>(null);
	const applySwapRef = useRef(applySwap);
	applySwapRef.current = applySwap;

	const refs: RestartRefs = {
		baselineStartedAt: baselineStartedAtRef,
		baselineServeBootId: baselineServeBootIdRef,
		reloading: reloadingRef,
		healthConfirmed: healthConfirmedRef,
		probedOnce: probedOnceRef,
		bundleRefs: { baseline: bundleBaselineRef, running: bundleRunningRef },
		swapPending: swapPendingRef,
		unmounted: unmountedRef,
		lastKeydown: lastKeydownRef,
		hiddenSince: hiddenSinceRef,
		applySwap: applySwapRef,
	};

	useEffect(() => watchSwapSignals(refs), []);

	useEffect(() => {
		healthConfirmedRef.current = false;
		if (!connected || reloadingRef.current) return;
		return probeAndReconcile(refs);
	}, [connected]);
}
