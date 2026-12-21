import {
	dropSessionData,
	readSessionData,
	sessionStamp,
	writeSessionData,
} from "./session-data";

export const KEPT_ANSWER_MS = 5 * 60 * 1000;

export interface KeptAnswer<T> {
	stamp(): string;
	keep(key: string, data: T, stamp?: string, now?: number): boolean;
	get(key: string, now?: number): T | null;
	forget(): void;
}

interface Slot<T> {
	key: string;
	data: T;
}

let storeCount = 0;

export function createKeptAnswer<T>(keepMs: number = KEPT_ANSWER_MS): KeptAnswer<T> {
	const slot = `kept-answer:${storeCount++}`;
	return {
		stamp: () => String(sessionStamp()),
		keep(key, data, stampAtStart, now = Date.now()) {
			const stamp = stampAtStart === undefined ? undefined : Number(stampAtStart);
			return writeSessionData(slot, { key, data } satisfies Slot<T>, 0, stamp, now);
		},
		get(key, now = Date.now()) {
			const kept = readSessionData<Slot<T>>(slot, { now, maxAgeMs: keepMs });
			return kept !== undefined && kept.key === key ? kept.data : null;
		},
		forget() {
			dropSessionData(slot);
		},
	};
}
