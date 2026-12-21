import {
	memo,
	type ReactNode,
	startTransition as startKickTransition,
	useCallback,
	useEffect,
	useLayoutEffect,
	useRef,
	useState,
	useTransition,
} from "react";
import { spaRouteForHref } from "./app-links";
import { useScrollRestore } from "./scroll-restore";
import { after } from "./timers";

export interface RouteLocation {
	pathname: string;
	search: string;
}

function readLocation(
	resolvePathname: (pathname: string) => string,
): RouteLocation {
	return {
		pathname: resolvePathname(window.location.pathname),
		search: window.location.search,
	};
}

let routeSwitching = false;

export function isRouteSwitching(): boolean {
	return routeSwitching;
}

const visited = new Set<string>();

const KEEP_TRANSITION: ReadonlySet<string> = new Set<string>(["/audit"]);

let fallbacksShown = 0;

export function useRouteFallbackMarker(): void {
	useLayoutEffect(() => {
		fallbacksShown += 1;
		return () => {
			fallbacksShown -= 1;
		};
	}, []);
}

export type RouteRequestListener = (pathname: string) => void;

const requestListeners = new Set<RouteRequestListener>();

export function onRouteRequest(listener: RouteRequestListener): () => void {
	requestListeners.add(listener);
	return () => {
		requestListeners.delete(listener);
	};
}

function notifyRouteRequest(pathname: string): void {
	for (const listener of [...requestListeners]) {
		try {
			listener(pathname);
		} catch {
		}
	}
}

export type RequestChunkLoader = (pathname: string) => ChunkLoader | undefined;

let requestChunkLoader: RequestChunkLoader | undefined;

export function setRequestChunkLoader(loader: RequestChunkLoader): () => void {
	requestChunkLoader = loader;
	return () => {
		if (requestChunkLoader === loader) requestChunkLoader = undefined;
	};
}

const kickListeners = new Set<() => void>();

export function useRevealKick(): void {
	const [, setKick] = useState(0);
	useEffect(() => {
		const listener = () => setKick((n) => n + 1);
		kickListeners.add(listener);
		return () => {
			kickListeners.delete(listener);
		};
	}, []);
}

function kickReveal(
	requested: { current: RouteLocation },
	next: RouteLocation,
): void {
	if (requested.current !== next || fallbacksShown === 0) return;
	startKickTransition(() => {
		for (const listener of [...kickListeners]) listener();
	});
}

function kickWhenChunkIsIn(
	requested: { current: RouteLocation },
	next: RouteLocation,
): void {
	if (fallbacksShown === 0) return;
	const kick = () => kickReveal(requested, next);
	try {
		requestChunkLoader?.(next.pathname)?.().then(kick, kick);
	} catch {
	}
}

export function useRouteTransition(
	resolvePathname: (pathname: string) => string,
): RouteLocation & { pending: boolean } {
	const [route, setRoute] = useState(() => readLocation(resolvePathname));
	const [pending, startTransition] = useTransition();
	const requested = useRef(route);
	useEffect(() => {
		const onPopState = () => {
			const next = readLocation(resolvePathname);
			const prev = requested.current;
			if (prev.pathname === next.pathname && prev.search === next.search) {
				return;
			}
			requested.current = next;
			routeSwitching = true;
			notifyRouteRequest(next.pathname);
			if (
				fallbacksShown > 0 ||
				(visited.has(next.pathname) && !KEEP_TRANSITION.has(next.pathname))
			) {
				setRoute(next);
				kickWhenChunkIsIn(requested, next);
			} else {
				startTransition(() => setRoute(next));
			}
		};
		window.addEventListener("popstate", onPopState);
		return () => window.removeEventListener("popstate", onPopState);
	}, [resolvePathname, startTransition]);
	useEffect(() => {
		routeSwitching = pending;
	});
	useEffect(
		() => () => {
			routeSwitching = false;
			visited.clear();
		},
		[],
	);
	useScrollRestore(route.pathname, route.search);
	return { ...route, pending };
}

export const StableRoute = memo(
	function StableRoute(props: {
		pathname: string;
		search: string;
		render: () => ReactNode;
	}): ReactNode {
		const { pathname } = props;
		useLayoutEffect(() => {
			visited.add(pathname);
		}, [pathname]);
		return props.render();
	},
	(prev, next) =>
		prev.pathname === next.pathname && prev.search === next.search,
);

export type ChunkLoader = () => Promise<unknown>;

export function installIntentPrefetch(
	chunkFor: (pathname: string) => ChunkLoader | undefined,
): () => void {
	const started = new Set<ChunkLoader>();
	const onIntent = (e: Event) => {
		const origin = e.target;
		if (!(origin instanceof Element)) return;
		const route = spaRouteForHref(
			origin.closest("a")?.getAttribute("href") ?? "",
		);
		if (route === null) return;
		const load = chunkFor(route.split(/[?#]/u)[0] ?? "");
		if (load === undefined || started.has(load)) return;
		started.add(load);
		load().catch(() => undefined);
	};
	const types = ["pointerover", "focusin", "pointerdown"] as const;
	for (const type of types) document.addEventListener(type, onIntent);
	return () => {
		for (const type of types) document.removeEventListener(type, onIntent);
	};
}

export type HoldCommit = (key: string, apply: () => void) => void;

const HOLD_RECHECK_MS = 50;

export function useHeldCommits(switching: () => boolean): HoldCommit {
	const switchingRef = useRef(switching);
	switchingRef.current = switching;
	const held = useRef(new Map<string, () => void>());
	const timer = useRef<(() => void) | null>(null);
	useEffect(
		() => () => {
			if (timer.current !== null) timer.current();
			timer.current = null;
			held.current.clear();
		},
		[],
	);
	return useCallback<HoldCommit>((key, apply) => {
		const flush = () => {
			timer.current = null;
			if (switchingRef.current()) {
				timer.current = after(HOLD_RECHECK_MS, flush);
				return;
			}
			const runs = [...held.current.values()];
			held.current.clear();
			for (const run of runs) run();
		};
		if (!switchingRef.current()) {
			held.current.delete(key);
			apply();
			return;
		}
		held.current.set(key, apply);
		if (timer.current === null) timer.current = after(HOLD_RECHECK_MS, flush);
	}, []);
}
