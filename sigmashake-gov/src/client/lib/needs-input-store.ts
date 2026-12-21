import { useSyncExternalStore } from "react";

let count = 0;
const listeners = new Set<() => void>();

export function getNeedsInputCount(): number {
	return count;
}

export function setNeedsInputCount(next: number): void {
	const safe = Number.isInteger(next) && next > 0 ? next : 0;
	if (safe === count) return;
	count = safe;
	for (const listener of [...listeners]) listener();
}

export function subscribeNeedsInput(listener: () => void): () => void {
	listeners.add(listener);
	return () => {
		listeners.delete(listener);
	};
}

export function useNeedsInputCount(): number {
	return useSyncExternalStore(subscribeNeedsInput, getNeedsInputCount, () => 0);
}
