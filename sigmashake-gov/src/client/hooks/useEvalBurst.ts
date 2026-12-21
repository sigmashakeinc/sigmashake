import { useEffect, useSyncExternalStore } from "react";
import type { EvalBurst } from "../core/eval-burst";
import {
	sseStoreGetSnapshot,
	sseStoreRegister,
	sseStoreSubscribe,
} from "./sseStore";

const BURST_EVENTS = Object.freeze([
	"eval-burst",
	"eval-burst-complete",
	"counters-updated",
]);

function useRegisterBurstEvents(): void {
	useEffect(() => sseStoreRegister(BURST_EVENTS), []);
}

export function useEvalBurst(): EvalBurst | null {
	useRegisterBurstEvents();
	const snap = useSyncExternalStore(sseStoreSubscribe, sseStoreGetSnapshot);
	return snap.latestBurst;
}

export function useEvalBurstBuffer(): ReadonlyArray<EvalBurst> {
	useRegisterBurstEvents();
	const snap = useSyncExternalStore(sseStoreSubscribe, sseStoreGetSnapshot);
	return snap.burstRing;
}

export function useEvalBurstSeq(): number {
	useRegisterBurstEvents();
	const snap = useSyncExternalStore(sseStoreSubscribe, sseStoreGetSnapshot);
	return snap.burstSeq;
}
