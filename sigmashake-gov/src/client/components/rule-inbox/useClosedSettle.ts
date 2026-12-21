import { type Dispatch, type SetStateAction, useEffect, useRef, useState } from "react";
import { after } from "../../lib/timers";

type Timer = () => void;
type SetSettled = Dispatch<SetStateAction<ReadonlySet<string>>>;

const NONE: ReadonlySet<string> = new Set<string>();

interface Held {
	timing: Map<string, Timer>;
	timers: Set<Timer>;
}

function onlyLive(prev: ReadonlySet<string>, live: ReadonlySet<string>): ReadonlySet<string> {
	const kept = [...prev].filter((k) => live.has(k));
	return kept.length === prev.size ? prev : new Set(kept);
}

function forgetGone(timing: Map<string, Timer>, live: ReadonlySet<string>): void {
	for (const k of [...timing.keys()]) if (!live.has(k)) timing.delete(k);
}

function settleDone(h: Held, timer: Timer, fresh: readonly string[], setSettled: SetSettled): void {
	h.timers.delete(timer);
	const ready = fresh.filter((k) => h.timing.get(k) === timer);
	for (const k of ready) h.timing.delete(k);
	if (ready.length > 0) setSettled((prev) => new Set([...prev, ...ready]));
}

function startSettle(h: Held, keys: readonly string[], settled: ReadonlySet<string>, settleMs: number, setSettled: SetSettled): void {
	const fresh = settleMs > 0 ? keys.filter((k) => !settled.has(k) && !h.timing.has(k)) : [];
	if (fresh.length === 0) return;
	const timer: Timer = after(settleMs, () => settleDone(h, timer, fresh, setSettled));
	for (const k of fresh) h.timing.set(k, timer);
	h.timers.add(timer);
}

function stopAll(h: Held): void {
	for (const cancel of h.timers) cancel();
	h.timers.clear();
	h.timing.clear();
}

export function useClosedSettle(keys: readonly string[], settleMs: number): ReadonlySet<string> {
	const [settled, setSettled] = useState<ReadonlySet<string>>(NONE);
	const held = useRef<Held>({ timing: new Map(), timers: new Set() });

	useEffect(() => {
		const live = new Set(keys);
		setSettled((prev) => onlyLive(prev, live));
		forgetGone(held.current.timing, live);
		startSettle(held.current, keys, settled, settleMs, setSettled);
		// eslint-disable-next-line react-hooks/exhaustive-deps
	}, [keys, settleMs]);

	useEffect(() => {
		const h = held.current;
		return () => stopAll(h);
	}, []);

	return settled;
}
