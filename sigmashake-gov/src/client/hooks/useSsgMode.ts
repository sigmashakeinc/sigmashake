import { useCallback, useEffect, useState } from "react";
import { sharedGetResponse } from "../lib/shared-get";
import { useLiveRefetch } from "./useLiveRefetch";

export type SsgMode = "on" | "soft" | "audit" | "off";

export interface ModeStateData {
	mode: SsgMode;
	setAt?: number;
	rearmAt?: number;
	reason?: string;
}

let modeState: ModeStateData | null = null;
const modeListeners = new Set<() => void>();
let modeInflight: Promise<void> | null = null;
let modeRefetchAfterInflight = false;

function setModeState(next: ModeStateData | null): void {
	modeState = next;
	for (const fn of modeListeners) fn();
}

function subscribeMode(fn: () => void): () => void {
	modeListeners.add(fn);
	return () => {
		modeListeners.delete(fn);
	};
}

async function fetchModeRequest(share: boolean): Promise<void> {
	try {
		const res = share
			? await sharedGetResponse("/api/json/mode", "mount")
			: await fetch("/api/json/mode");
		if (res.ok) {
			const data = (await res.json()) as ModeStateData;
			setModeState(data);
		}
	} catch {
	}
}

async function fetchModeOnce(force = false): Promise<void> {
	if (modeInflight) {
		if (force) modeRefetchAfterInflight = true;
		await modeInflight;
		return;
	}
	modeInflight = (async () => {
		try {
			let share = !force;
			do {
				modeRefetchAfterInflight = false;
				await fetchModeRequest(share);
				share = false;
			} while (modeRefetchAfterInflight);
		} finally {
			modeInflight = null;
			modeRefetchAfterInflight = false;
		}
	})();
	await modeInflight;
}

export function useSsgMode(): {
	data: ModeStateData | null;
	refetch: () => void;
} {
	const tick = useLiveRefetch(["mode-changed"]);
	const [, setRenderTick] = useState(0);

	useEffect(() => {
		const release = subscribeMode(() => setRenderTick((n) => n + 1));
		return release;
	}, []);

	useEffect(() => {
		void fetchModeOnce();
		// eslint-disable-next-line react-hooks/exhaustive-deps
	}, [tick]);

	const refetch = useCallback(() => {
		void fetchModeOnce(true);
	}, []);

	return { data: modeState, refetch };
}

export function __testResetSsgMode(): void {
	modeState = null;
	modeInflight = null;
	modeRefetchAfterInflight = false;
}

export function __testGetSsgModeState(): ModeStateData | null {
	return modeState;
}

export const __testFetchModeOnce = fetchModeOnce;
