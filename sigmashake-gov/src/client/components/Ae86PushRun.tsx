import {
	useCallback,
	useEffect,
	useRef,
	useState,
	type ReactElement,
	type RefObject,
} from "react";
import {createPortal} from "react-dom";
import {sseStoreOnOriginMainPushed, sseStoreRegister} from "../hooks/sseStore";
import {Button} from "./ui/button";
import {logOnce, unlockAudio} from "./ae86Audio";
import {
	DEFAULT_PREFS,
	ENABLED_KEY,
	MUTE_KEY,
	notifyAudioPrefChange,
	VOLUME_KEY,
	clampVolume,
	initialState,
	onManualTrigger,
	onPushEvent,
	onRunEnd,
	onVisibilityChange,
	ORIGIN_MAIN_PUSHED_EVENT,
	parseEnabled,
	parseSeen,
	parseVolume,
	SEEN_SHAS_KEY,
	serializeEnabled,
	serializeSeen,
	serializeVolume,
	viewportFits,
	withoutAutoRuns,
	type Ae86Prefs,
	type Env,
	type SchedulerState,
	type Step,
} from "./ae86PushRunModel";
import type {Ae86AssetUrls, Ae86RunOptions} from "./ae86Scene";

export interface Ae86SceneBundle {
	readonly playAe86Run: (opts: Ae86RunOptions) => Promise<void>;
	readonly urls: Ae86AssetUrls;
}

export interface ViewSize {
	readonly width: number;
	readonly height: number;
}

export interface Measured {
	readonly env: Env;
	readonly size: ViewSize;
}

export interface Ae86PushRunOptions {
	readonly loadScene?: () => Promise<Ae86SceneBundle>;
	readonly measure?: () => Measured;
	readonly onExternalPrefs?: (prefs: Ae86Prefs) => void;
	readonly playOnMount?: boolean;
}

export interface Ae86PushRunApi {
	readonly play: () => void;
	readonly muted: boolean;
	readonly toggleMute: () => void;
	readonly prefs: Ae86Prefs;
	readonly setEnabled: (enabled: boolean) => void;
	readonly setVolume: (volume: number) => void;
	readonly overlay: ReactElement;
}

interface Latest<T> {
	readonly current: T;
}

type Decide = (state: SchedulerState, env: Env) => Step;
type Dispatch = (decide: Decide) => void;

interface ActiveRun {
	readonly id: number;
	readonly size: ViewSize;
}

interface Announcement {
	readonly n: number;
	readonly text: string;
}

export async function defaultLoadScene(): Promise<Ae86SceneBundle> {
	const [scene, assets] = await Promise.all([
		import("./ae86Scene"),
		import("./ae86AssetUrls"),
	]);
	return {playAe86Run: scene.playAe86Run, urls: assets.AE86_ASSET_URLS};
}

export function measurePage(): Measured {
	const width = window.innerWidth;
	const height = window.innerHeight;
	let reduced = false;
	try {
		reduced = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
	} catch {
	}
	return {
		env: {
			nowMs: Date.now(),
			hidden: document.visibilityState === "hidden",
			reducedMotion: reduced,
			viewportFits: viewportFits(width, height),
		},
		size: {width, height},
	};
}

function readSeen(): string[] {
	try {
		return parseSeen(sessionStorage.getItem(SEEN_SHAS_KEY));
	} catch {
		return [];
	}
}

function writeSeen(list: readonly string[]): void {
	try {
		sessionStorage.setItem(SEEN_SHAS_KEY, serializeSeen(list));
	} catch {
	}
}

function readMuted(): boolean {
	try {
		return localStorage.getItem(MUTE_KEY) === "1";
	} catch {
		return false;
	}
}

function writeMuted(muted: boolean): void {
	try {
		localStorage.setItem(MUTE_KEY, muted ? "1" : "0");
	} catch {
	}
	notifyAudioPrefChange(window);
}

function useLatest<T>(value: T): Latest<T> {
	const ref = useRef(value);
	ref.current = value;
	return ref;
}

interface MutePreference {
	readonly muted: boolean;
	readonly mutedRef: Latest<boolean>;
	readonly subscribeMuted: (fn: (m: boolean) => void) => () => void;
	readonly toggleMute: () => void;
}

function useMutePreference(): MutePreference {
	const [muted, setMuted] = useState(readMuted);
	const mutedRef = useRef(muted);
	mutedRef.current = muted;
	const muteListeners = useRef(new Set<(m: boolean) => void>());
	const subscribeMuted = useCallback((fn: (m: boolean) => void): (() => void) => {
		muteListeners.current.add(fn);
		return () => {
			muteListeners.current.delete(fn);
		};
	}, []);
	const toggleMute = useCallback((): void => {
		const next = !mutedRef.current;
		mutedRef.current = next;
		setMuted(next);
		writeMuted(next);
		for (const fn of muteListeners.current) fn(next);
	}, []);
	return {muted, mutedRef, subscribeMuted, toggleMute};
}

function readPrefs(): Ae86Prefs {
	try {
		return {
			enabled: parseEnabled(localStorage.getItem(ENABLED_KEY)),
			volume: parseVolume(localStorage.getItem(VOLUME_KEY)),
		};
	} catch {
		return DEFAULT_PREFS;
	}
}

function writePref(key: string, value: string): void {
	try {
		localStorage.setItem(key, value);
	} catch {
	}
}

interface RunPrefs {
	readonly prefs: Ae86Prefs;
	readonly prefsRef: Latest<Ae86Prefs>;
	readonly subscribeVolume: (fn: (volume: number) => void) => () => void;
	readonly setEnabled: (enabled: boolean) => void;
	readonly setVolume: (volume: number) => void;
}

function useRunPrefs(onExternalRef: Latest<((prefs: Ae86Prefs) => void) | undefined>): RunPrefs {
	const [prefs, setPrefs] = useState(readPrefs);
	const prefsRef = useRef(prefs);
	const volumeListeners = useRef(new Set<(volume: number) => void>());
	const subscribeVolume = useCallback((fn: (volume: number) => void): (() => void) => {
		volumeListeners.current.add(fn);
		return () => {
			volumeListeners.current.delete(fn);
		};
	}, []);
	const apply = useCallback((next: Ae86Prefs): boolean => {
		const prev = prefsRef.current;
		if (next.enabled === prev.enabled && next.volume === prev.volume) return false;
		prefsRef.current = next;
		setPrefs(next);
		if (next.volume !== prev.volume) {
			for (const fn of volumeListeners.current) fn(next.volume);
		}
		return true;
	}, []);
	const setEnabled = useCallback(
		(enabled: boolean): void => {
			writePref(ENABLED_KEY, serializeEnabled(enabled));
			apply({...prefsRef.current, enabled});
		},
		[apply],
	);
	const setVolume = useCallback(
		(volume: number): void => {
			const clamped = clampVolume(volume);
			writePref(VOLUME_KEY, serializeVolume(clamped));
			notifyAudioPrefChange(window);
			apply({...prefsRef.current, volume: clamped});
		},
		[apply],
	);
	useEffect(() => {
		const onStorage = (e: StorageEvent): void => {
			if (e.key !== null && e.key !== ENABLED_KEY && e.key !== VOLUME_KEY) return;
			const next = readPrefs();
			if (apply(next)) onExternalRef.current?.(next);
		};
		window.addEventListener("storage", onStorage);
		return () => window.removeEventListener("storage", onStorage);
	}, [apply, onExternalRef]);
	return {prefs, prefsRef, subscribeVolume, setEnabled, setVolume};
}

interface RunSlot {
	readonly run: ActiveRun | null;
	readonly announcement: Announcement;
	readonly abortRef: {current: AbortController | null};
	readonly dispatch: Dispatch;
	readonly finishRun: (id: number) => void;
}

function useRunSlot(measureRef: Latest<() => Measured>): RunSlot {
	const stateRef = useRef<SchedulerState | null>(null);
	if (stateRef.current === null) stateRef.current = initialState(readSeen());
	const abortRef = useRef<AbortController | null>(null);
	const idRef = useRef(0);
	const [run, setRun] = useState<ActiveRun | null>(null);
	const [announcement, setAnnouncement] = useState<Announcement>({n: 0, text: ""});

	const apply = useCallback((step: Step, measured: Measured): void => {
		const prev = stateRef.current as SchedulerState;
		stateRef.current = step.state;
		if (step.state.seen !== prev.seen) writeSeen(step.state.seen);
		const d = step.decision;
		if (d.kind === "announce") {
			setAnnouncement((a) => ({n: a.n + 1, text: d.text}));
		} else if (d.kind === "play") {
			idRef.current += 1;
			setRun({id: idRef.current, size: measured.size});
		}
	}, []);

	const dispatch = useCallback(
		(decide: Decide): void => {
			const m = measureRef.current();
			apply(decide(stateRef.current as SchedulerState, m.env), m);
		},
		[apply, measureRef],
	);

	const finishRun = useCallback(
		(id: number): void => {
			if (idRef.current !== id) return;
			abortRef.current = null;
			setRun(null);
			dispatch(onRunEnd);
		},
		[dispatch],
	);

	return {run, announcement, abortRef, dispatch, finishRun};
}

interface SceneRefs {
	readonly loadSceneRef: Latest<() => Promise<Ae86SceneBundle>>;
	readonly mutedRef: Latest<boolean>;
	readonly subscribeMuted: (fn: (m: boolean) => void) => () => void;
	readonly prefsRef: Latest<Ae86Prefs>;
	readonly subscribeVolume: (fn: (volume: number) => void) => () => void;
}

interface ScenePlay extends SceneRefs {
	readonly host: HTMLDivElement;
	readonly size: ViewSize;
	readonly signal: AbortSignal;
	readonly onEnd: () => void;
}

async function playScene(p: ScenePlay): Promise<void> {
	try {
		const scene = await p.loadSceneRef.current();
		if (p.signal.aborted) return;
		await scene.playAe86Run({
			host: p.host,
			cssWidth: p.size.width,
			cssHeight: p.size.height,
			urls: scene.urls,
			muted: p.mutedRef.current,
			subscribeMuted: p.subscribeMuted,
			volume: p.prefsRef.current.volume,
			subscribeVolume: p.subscribeVolume,
			signal: p.signal,
		});
	} catch (err) {
		logOnce("host", "The AE86 push run did not start.", err);
	} finally {
		p.onEnd();
	}
}

function useRunEffect(
	run: ActiveRun | null,
	hostRef: RefObject<HTMLDivElement | null>,
	slot: RunSlot,
	scene: SceneRefs,
): void {
	const {abortRef, finishRun} = slot;
	const {loadSceneRef, mutedRef, subscribeMuted, prefsRef, subscribeVolume} = scene;
	useEffect(() => {
		if (run === null) return undefined;
		const host = hostRef.current;
		if (host === null) {
			finishRun(run.id);
			return undefined;
		}
		const ctl = new AbortController();
		abortRef.current = ctl;
		let cancelled = false;
		void playScene({
			host,
			size: run.size,
			signal: ctl.signal,
			loadSceneRef,
			mutedRef,
			subscribeMuted,
			prefsRef,
			subscribeVolume,
			onEnd: () => {
				if (!cancelled) finishRun(run.id);
			},
		});
		return () => {
			cancelled = true;
			ctl.abort();
		};
	}, [
		run,
		hostRef,
		abortRef,
		finishRun,
		loadSceneRef,
		mutedRef,
		subscribeMuted,
		prefsRef,
		subscribeVolume,
	]);
}

function useSseTrigger(dispatch: Dispatch, prefsRef: Latest<Ae86Prefs>): void {
	useEffect(() => {
		const release = sseStoreRegister([ORIGIN_MAIN_PUSHED_EVENT]);
		const off = sseStoreOnOriginMainPushed((event) => {
			if (!prefsRef.current.enabled) return;
			dispatch((state, env) => onPushEvent(state, event, env));
		});
		return () => {
			off();
			release();
		};
	}, [dispatch, prefsRef]);
}

function useMountTrigger(playOnMount: boolean, dispatch: Dispatch): void {
	const startedRef = useRef(false);
	useEffect(() => {
		if (!playOnMount || startedRef.current) return;
		startedRef.current = true;
		dispatch(onManualTrigger);
	}, [playOnMount, dispatch]);
}

const dropAutoRuns: Decide = (state) => ({
	state: withoutAutoRuns(state),
	decision: {kind: "none"},
});

function useSwitchOff(enabled: boolean, dispatch: Dispatch): void {
	useEffect(() => {
		if (!enabled) dispatch(dropAutoRuns);
	}, [enabled, dispatch]);
}

function useVisibilityTrigger(slot: RunSlot, measureRef: Latest<() => Measured>): void {
	const {abortRef, dispatch} = slot;
	useEffect(() => {
		const onVis = (): void => {
			if (measureRef.current().env.hidden) {
				abortRef.current?.abort();
				return;
			}
			dispatch(onVisibilityChange);
		};
		document.addEventListener("visibilitychange", onVis);
		return () => document.removeEventListener("visibilitychange", onVis);
	}, [abortRef, dispatch, measureRef]);
}

function useGestureUnlock(prefsRef: Latest<Ae86Prefs>): void {
	useEffect(() => {
		const off = (): void => {
			document.removeEventListener("pointerdown", onGesture);
			document.removeEventListener("keydown", onGesture);
		};
		const onGesture = (): void => {
			if (!prefsRef.current.enabled) return;
			off();
			unlockAudio();
		};
		document.addEventListener("pointerdown", onGesture);
		document.addEventListener("keydown", onGesture);
		return off;
	}, [prefsRef]);
}

function renderOverlay(
	announcement: Announcement,
	run: ActiveRun | null,
	hostRef: RefObject<HTMLDivElement | null>,
): ReactElement {
	return (
		<>
			<div
				className="sr-only"
				role="status"
				aria-live="polite"
				data-testid="ae86-push-run-live"
			>
				<span key={announcement.n}>{announcement.text}</span>
			</div>
			{run !== null
				? createPortal(
						<div
							key={run.id}
							ref={hostRef}
							className="ae86-push-run-overlay"
							data-testid="ae86-push-run-overlay"
							aria-hidden="true"
						/>,
						document.body,
					)
				: null}
		</>
	);
}

export function useAe86PushRun(options: Ae86PushRunOptions = {}): Ae86PushRunApi {
	const loadSceneRef = useLatest(options.loadScene ?? defaultLoadScene);
	const measureRef = useLatest(options.measure ?? measurePage);
	const hostRef = useRef<HTMLDivElement | null>(null);
	const mute = useMutePreference();
	const onExternalRef = useLatest(options.onExternalPrefs);
	const runPrefs = useRunPrefs(onExternalRef);
	const slot = useRunSlot(measureRef);
	const {dispatch} = slot;
	useRunEffect(slot.run, hostRef, slot, {
		loadSceneRef,
		mutedRef: mute.mutedRef,
		subscribeMuted: mute.subscribeMuted,
		prefsRef: runPrefs.prefsRef,
		subscribeVolume: runPrefs.subscribeVolume,
	});
	useSseTrigger(dispatch, runPrefs.prefsRef);
	useSwitchOff(runPrefs.prefs.enabled, dispatch);
	useVisibilityTrigger(slot, measureRef);
	useGestureUnlock(runPrefs.prefsRef);
	useMountTrigger(options.playOnMount === true, dispatch);

	const play = useCallback((): void => {
		unlockAudio();
		dispatch(onManualTrigger);
	}, [dispatch]);

	return {
		play,
		muted: mute.muted,
		toggleMute: mute.toggleMute,
		prefs: runPrefs.prefs,
		setEnabled: runPrefs.setEnabled,
		setVolume: runPrefs.setVolume,
		overlay: renderOverlay(slot.announcement, slot.run, hostRef),
	};
}

export function Ae86RunOnMount(
	props: Pick<Ae86PushRunOptions, "loadScene" | "measure"> = {},
): ReactElement {
	const api = useAe86PushRun({
		loadScene: props.loadScene,
		measure: props.measure,
		playOnMount: true,
	});
	return api.overlay;
}

export interface Ae86ControlProps {
	readonly play: () => void;
	readonly muted: boolean;
	readonly toggleMute: () => void;
	readonly className?: string;
}

export interface Ae86ControlButtons {
	readonly play: ReactElement;
	readonly mute: ReactElement;
}

export function ae86ControlButtons({play, muted, toggleMute, className}: Ae86ControlProps): Ae86ControlButtons {
	return {
		play: (
			<Button
				variant="outline"
				size="sm"
				type="button"
				aria-label="Play the AE86 push run"
				title="Play the AE86 push run"
				className={className}
				onClick={play}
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
					<path d="M2 11V8.5l1.4-3C3.7 4.8 4.3 4.5 5 4.5h6c.7 0 1.3.3 1.6 1l1.4 3V11" />
					<path d="M2 11h12" />
					<circle cx="4.5" cy="11.5" r="1.3" />
					<circle cx="11.5" cy="11.5" r="1.3" />
				</svg>
			</Button>
		),
		mute: (
			<Button
				variant="outline"
				size="sm"
				type="button"
				aria-label="Mute the AE86 push run sound"
				aria-pressed={muted}
				title={muted ? "Unmute the AE86 push run sound" : "Mute the AE86 push run sound"}
				className={className}
				onClick={toggleMute}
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
					<path d="M2 6h2.5L8 3v10L4.5 10H2z" />
					{muted ? (
						<path d="M10.5 6l3 4M13.5 6l-3 4" />
					) : (
						<path d="M10.5 5.5a3.5 3.5 0 0 1 0 5M12.5 3.5a6 6 0 0 1 0 9" />
					)}
				</svg>
			</Button>
		),
	};
}

export function Ae86PushRunControls(props: Ae86ControlProps): ReactElement {
	const {play, mute} = ae86ControlButtons(props);
	return (
		<>
			{play}
			{mute}
		</>
	);
}
