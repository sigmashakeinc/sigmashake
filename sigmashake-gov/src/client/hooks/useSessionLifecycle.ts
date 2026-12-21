import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import type { SessionLifecyclePayload } from "../core/session-lifecycle";
import { LIFECYCLE_CLOSE_EVENTS } from "../core/session-lifecycle";
import {
	sseStoreGetSnapshot,
	sseStoreRegister,
	sseStoreSubscribe,
} from "./sseStore";

const LIFECYCLE_EVENTS = Object.freeze(["session-lifecycle"]);

export function useSessionLifecycle(
	seedLifecycle?: readonly SessionLifecyclePayload[],
): {
	closedAt: ReadonlyMap<string, number>;
	isBurstActive: (sessionKey: string, tsBurstMs: number) => boolean;
} {
	useEffect(() => sseStoreRegister(LIFECYCLE_EVENTS), []);

	const snap = useSyncExternalStore(sseStoreSubscribe, sseStoreGetSnapshot);

	const [closedAt, setClosedAt] = useState<Map<string, number>>(new Map());

	const prevRingLen = useRef(0);
	useEffect(() => {
		const ring = snap.lifecycleRing;
		if (ring.length <= prevRingLen.current) return;
		const newEvents = ring.slice(prevRingLen.current);
		prevRingLen.current = ring.length;
		applyLifecycleEvents(newEvents, setClosedAt);
	}, [snap.lifecycleRing]);

	const prevSeedRef = useRef<readonly SessionLifecyclePayload[] | undefined>(
		undefined,
	);
	useEffect(() => {
		if (!seedLifecycle || seedLifecycle === prevSeedRef.current) return;
		prevSeedRef.current = seedLifecycle;
		applyLifecycleEvents(seedLifecycle, setClosedAt);
	}, [seedLifecycle]);

	return {
		closedAt,
		isBurstActive(sessionKey: string, tsBurstMs: number): boolean {
			const closeTs = closedAt.get(sessionKey);
			return closeTs === undefined || tsBurstMs > closeTs;
		},
	};
}

function applyLifecycleEvents(
	events: readonly SessionLifecyclePayload[],
	setClosedAt: React.Dispatch<React.SetStateAction<Map<string, number>>>,
): void {
	const closeEvents = events.filter((ev) =>
		LIFECYCLE_CLOSE_EVENTS.has(ev.event),
	);
	if (closeEvents.length === 0) return;
	setClosedAt((prev) => {
		let changed = false;
		const next = new Map(prev);
		for (const ev of closeEvents) {
			const cur = next.get(ev.session_key);
			if (cur === undefined || ev.ts_ms > cur) {
				next.set(ev.session_key, ev.ts_ms);
				changed = true;
			}
		}
		return changed ? next : prev;
	});
}
