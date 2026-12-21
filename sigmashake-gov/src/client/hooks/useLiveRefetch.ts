import {
	startTransition,
	useCallback,
	useEffect,
	useRef,
	useState,
} from "react";
import { after } from "../lib/timers";
import { useSseEvents } from "./useSseEvents";

export const MIN_DEBOUNCE_MS = 500;

export function clampDebounceMs(debounceMs: number): number {
	return Math.max(MIN_DEBOUNCE_MS, debounceMs);
}

export const SLOW_REFETCH_GAP_MS = 5_000;

export function refetchDelayMs(
	nowMs: number,
	debounceMs: number,
	gapMs = 0,
): number {
	const wait = clampDebounceMs(debounceMs);
	if (gapMs <= 0) return wait;
	return Math.ceil((nowMs + wait) / gapMs) * gapMs - nowMs;
}

function isPageHidden(): boolean {
	return (
		typeof document !== "undefined" && document.visibilityState === "hidden"
	);
}

export function sumEventCounters(
	eventNames: string[],
	counters: Record<string, number>,
): number {
	return eventNames.reduce((sum, name) => sum + (counters[name] ?? 0), 0);
}

export const LIVE_REFETCH_WITH_SPA: readonly string[] = [
	"activity-updated",
	"counters-updated",
	"rules-changed",
	"spa-updated",
];

interface RefetchSlot {
	timer: (() => void) | null;
	owed: boolean;
}

interface RefetchTiming {
	debounceMs: number;
	gapMs: number;
	whileHidden: boolean;
}

function armRefetch(slot: RefetchSlot, t: RefetchTiming, bump: () => void): void {
	if (slot.timer !== null) {
		if (t.gapMs > 0) return;
		slot.timer();
	}
	slot.timer = after(refetchDelayMs(Date.now(), t.debounceMs, t.gapMs), () => {
		slot.timer = null;
		if (!t.whileHidden && isPageHidden()) {
			slot.owed = true;
			return;
		}
		bump();
	});
}

function disarmRefetch(slot: RefetchSlot): void {
	if (slot.timer === null) return;
	slot.timer();
	slot.timer = null;
}

function bumpOwed(slot: RefetchSlot, bump: () => void): void {
	if (!slot.owed || isPageHidden()) return;
	slot.owed = false;
	bump();
}

export interface LiveRefetchOptions {
	whileHidden?: boolean;
}

export function useLiveRefetch(
	eventNames: string[],
	debounceMs = MIN_DEBOUNCE_MS,
	gapMs = 0,
	options: LiveRefetchOptions = {},
): number {
	const counters = useSseEvents(eventNames);
	const total = sumEventCounters(eventNames, counters);
	const whileHidden = options.whileHidden === true;

	const [tick, setTick] = useState(0);
	const mountedRef = useRef(false);
	const slotRef = useRef<RefetchSlot>({ timer: null, owed: false });
	const bump = useCallback(
		() => startTransition(() => setTick((t) => t + 1)),
		[],
	);

	useEffect(() => {
		if (!mountedRef.current) {
			mountedRef.current = true;
			return;
		}
		armRefetch(slotRef.current, { debounceMs, gapMs, whileHidden }, bump);
		// eslint-disable-next-line react-hooks/exhaustive-deps
	}, [total]);

	useEffect(() => {
		const slot = slotRef.current;
		return () => disarmRefetch(slot);
	}, [debounceMs, gapMs, whileHidden]);

	useEffect(() => {
		if (typeof document === "undefined") return;
		const slot = slotRef.current;
		const onShow = () => bumpOwed(slot, bump);
		document.addEventListener("visibilitychange", onShow);
		return () => document.removeEventListener("visibilitychange", onShow);
	}, [bump]);

	return tick;
}
