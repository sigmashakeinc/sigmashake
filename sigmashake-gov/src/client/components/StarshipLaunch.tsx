import {
	type Dispatch,
	type ReactNode,
	type SetStateAction,
	useCallback,
	useEffect,
	useMemo,
	useRef,
	useState,
} from "react";
import {createPortal} from "react-dom";
import {sseStoreOnReleasePublished, sseStoreRegister} from "../hooks/sseStore";
import {getAudioContext, unlockAudio} from "./ae86Audio";
import {AUDIO_PREF_EVENT, MUTE_KEY, VOLUME_KEY} from "./ae86PushRunModel";
import {
	admitRelease,
	launchAudioVolume,
	loadSeen,
	RELEASE_PUBLISHED_EVENT,
	rememberRelease,
	saveSeen,
	STARSHIP_LAUNCH_MS,
	type ReleaseEvent,
} from "./starshipLaunchModel";
import {
	startStarshipLaunchAudio,
	type StarshipAudioHandle,
	type StarshipAudioOptions,
} from "./starshipAudio";
import type {StarshipSceneOptions} from "./starshipScene";

export interface StarshipLaunchOptions {
	readonly enabled: boolean;
}

export interface StarshipLaunchApi {
	readonly overlay: ReactNode;
	readonly play: () => void;
}

export interface StarshipSceneBundle {
	readonly playStarshipLaunch: (opts: StarshipSceneOptions) => Promise<void>;
	readonly glbUrl: string;
}

export interface StarshipLaunchSeams {
	readonly loadScene?: () => Promise<StarshipSceneBundle>;
	readonly subscribe?: (fn: (event: ReleaseEvent) => void) => () => void;
	readonly startAudio?: (opts: StarshipAudioOptions) => StarshipAudioHandle | null;
	readonly audioContext?: () => AudioContext | null;
}

interface LaunchAudioDeps {
	readonly start: (opts: StarshipAudioOptions) => StarshipAudioHandle | null;
	readonly context: () => AudioContext | null;
}

interface Announcement {
	readonly n: number;
	readonly text: string;
}

interface Mutable<T> {
	current: T;
}

interface LaunchRefs {
	readonly enabled: Mutable<boolean>;
	readonly busy: Mutable<boolean>;
	readonly abort: Mutable<AbortController | null>;
	readonly host: Mutable<HTMLDivElement | null>;
}

const LAUNCH_TEXT = "Starship launch";
const NO_MOTION_TEXT = "Starship launch (reduced motion: no animation)";

async function defaultLoadScene(): Promise<StarshipSceneBundle> {
	const [scene, assets] = await Promise.all([
		import("./starshipScene"),
		import("./starshipAssetUrls"),
	]);
	return {playStarshipLaunch: scene.playStarshipLaunch, glbUrl: assets.STARSHIP_MODEL_URL};
}

function prefersReducedMotion(): boolean {
	try {
		return window.matchMedia("(prefers-reduced-motion: reduce)").matches;
	} catch {
		return false;
	}
}

function runScene(
	loadScene: () => Promise<StarshipSceneBundle>,
	host: HTMLDivElement,
	ctl: AbortController,
	onStart: () => void,
): Promise<void> {
	return loadScene()
		.then((scene) =>
			ctl.signal.aborted
				? undefined
				: scene.playStarshipLaunch({
						container: host,
						glbUrl: scene.glbUrl,
						signal: ctl.signal,
						durationMs: STARSHIP_LAUNCH_MS,
						onStart,
					}),
		)
		.catch((err: unknown) => console.warn("The Starship launch did not start.", err));
}

function followVolume(handle: StarshipAudioHandle, signal: AbortSignal): () => void {
	if (typeof window === "undefined") return () => undefined;
	let applied = launchAudioVolume(localStorage);
	const sync = (): void => {
		if (signal.aborted) return;
		const next = launchAudioVolume(localStorage) ?? 0;
		if (next === applied) return;
		applied = next;
		handle.setVolume(next);
	};
	const onStorage = (e: StorageEvent): void => {
		if (e.key !== null && e.key !== MUTE_KEY && e.key !== VOLUME_KEY) return;
		sync();
	};
	window.addEventListener(AUDIO_PREF_EVENT, sync);
	window.addEventListener("storage", onStorage);
	return () => {
		window.removeEventListener(AUDIO_PREF_EVENT, sync);
		window.removeEventListener("storage", onStorage);
	};
}

function startLaunchAudio(deps: LaunchAudioDeps, signal: AbortSignal): (() => void) | null {
	const volume = launchAudioVolume(localStorage);
	if (volume === null || signal.aborted) return null;
	const ctx = deps.context();
	if (ctx !== null && ctx.state !== "running") return null;
	const handle = deps.start({
		volume,
		signal,
		durationMs: STARSHIP_LAUNCH_MS,
		ctx: ctx ?? undefined,
	});
	if (handle === null) return null;
	const unfollow = followVolume(handle, signal);
	return () => {
		unfollow();
		handle.stop();
	};
}

function applyRelease(
	event: ReleaseEvent,
	refs: LaunchRefs,
	announce: (text: string) => void,
	startRun: () => void,
): void {
	const seen = loadSeen(localStorage);
	const decision = admitRelease(event, {
		enabled: refs.enabled.current,
		reducedMotion: prefersReducedMotion(),
		hidden: document.visibilityState === "hidden",
		busy: refs.busy.current,
		nowMs: Date.now(),
		seen,
	});
	if (decision.kind === "drop") return;
	saveSeen(localStorage, rememberRelease(seen, decision.key));
	announce(decision.text);
	if (decision.kind === "play") startRun();
}

function useLaunchRefs(initialEnabled: boolean): LaunchRefs {
	const enabled = useRef(initialEnabled);
	const busy = useRef(false);
	const abort = useRef<AbortController | null>(null);
	const host = useRef<HTMLDivElement | null>(null);
	return useMemo(() => ({enabled, busy, abort, host}), [enabled, busy, abort, host]);
}

function useEnabledSync(enabled: Mutable<boolean>, value: boolean): void {
	useEffect(() => {
		enabled.current = value;
	}, [enabled, value]);
}

function useLaunchState(): {
	readonly running: boolean;
	readonly setRunning: Dispatch<SetStateAction<boolean>>;
	readonly announcement: Announcement;
	readonly announce: (text: string) => void;
} {
	const [running, setRunning] = useState(false);
	const [announcement, setAnnouncement] = useState<Announcement>({n: 0, text: ""});
	const announce = useCallback((text: string): void => {
		setAnnouncement((prev) => ({n: prev.n + 1, text}));
	}, []);
	return {running, setRunning, announcement, announce};
}

function useReleaseSubscription(
	refs: LaunchRefs,
	subscribe: (fn: (event: ReleaseEvent) => void) => () => void,
	announce: (text: string) => void,
	startRun: () => void,
): void {
	useEffect(() => {
		const release = sseStoreRegister([RELEASE_PUBLISHED_EVENT]);
		const off = subscribe((event) => applyRelease(event, refs, announce, startRun));
		return () => {
			off();
			release();
		};
	}, [refs, subscribe, announce, startRun]);
}

function useLaunchRun(
	running: boolean,
	loadScene: () => Promise<StarshipSceneBundle>,
	audio: LaunchAudioDeps,
	refs: LaunchRefs,
	setRunning: Dispatch<SetStateAction<boolean>>,
): void {
	useEffect(() => {
		if (!running) return undefined;
		const ctl = new AbortController();
		refs.abort.current = ctl;
		const end = (): void => {
			if (refs.abort.current === ctl) refs.abort.current = null;
			refs.busy.current = false;
			setRunning(false);
		};
		const host = refs.host.current;
		if (host === null) {
			end();
			return undefined;
		}
		let stopAudio: (() => void) | null = null;
		const onStart = (): void => {
			stopAudio = startLaunchAudio(audio, ctl.signal);
		};
		void runScene(loadScene, host, ctl, onStart).finally(() => {
			stopAudio?.();
			end();
		});
		return () => ctl.abort();
	}, [running, loadScene, audio, refs, setRunning]);
}

function useAbortOnHidden(abort: Mutable<AbortController | null>): void {
	useEffect(() => {
		const onVis = (): void => {
			if (document.visibilityState === "hidden") abort.current?.abort();
		};
		document.addEventListener("visibilitychange", onVis);
		return () => document.removeEventListener("visibilitychange", onVis);
	}, [abort]);
}

function renderOverlay(
	announcement: Announcement,
	running: boolean,
	host: Mutable<HTMLDivElement | null>,
): ReactNode {
	return (
		<>
			<div className="sr-only" role="status" aria-live="polite" data-testid="starship-launch-live">
				<span key={announcement.n}>{announcement.text}</span>
			</div>
			{running
				? createPortal(
						<div
							ref={host}
							className="starship-launch-overlay"
							data-testid="starship-launch-overlay"
							aria-hidden="true"
						/>,
						document.body,
					)
				: null}
		</>
	);
}

export function useStarshipLaunch(
	options: StarshipLaunchOptions,
	seams: StarshipLaunchSeams = {},
): StarshipLaunchApi {
	const loadScene = seams.loadScene ?? defaultLoadScene;
	const subscribe = seams.subscribe ?? sseStoreOnReleasePublished;
	const start = seams.startAudio ?? startStarshipLaunchAudio;
	const context = seams.audioContext ?? getAudioContext;
	const audio = useMemo<LaunchAudioDeps>(() => ({start, context}), [start, context]);
	const refs = useLaunchRefs(options.enabled);
	const {running, setRunning, announcement, announce} = useLaunchState();
	const startRun = useCallback((): void => {
		refs.busy.current = true;
		unlockAudio();
		setRunning(true);
	}, [refs, setRunning]);
	const play = useCallback((): void => {
		if (refs.busy.current) return;
		if (prefersReducedMotion()) {
			announce(NO_MOTION_TEXT);
			return;
		}
		announce(LAUNCH_TEXT);
		startRun();
	}, [refs, announce, startRun]);

	useEnabledSync(refs.enabled, options.enabled);
	useReleaseSubscription(refs, subscribe, announce, startRun);
	useLaunchRun(running, loadScene, audio, refs, setRunning);
	useAbortOnHidden(refs.abort);

	return {overlay: renderOverlay(announcement, running, refs.host), play};
}
