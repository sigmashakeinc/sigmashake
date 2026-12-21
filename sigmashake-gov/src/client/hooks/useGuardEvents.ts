import { useEffect, useRef, useState } from "react";
import { after } from "../lib/timers";
import { createSseResume } from "./sseResume";
import {
	type GuardWiring,
	type IntegrityEvent,
	notifyGuardChanged,
} from "./useGuard";

const MAX_FEED = 50;
const EVENTS_URL = "/api/events";
const RECREATE_DELAY_MS = 3_000;

export const guardEventsTiming = { recreateDelayMs: RECREATE_DELAY_MS };
export { RECREATE_DELAY_MS };

export interface GuardFeedItem extends IntegrityEvent {
	seq: number;
}

function optString(value: unknown): string | undefined {
	return typeof value === "string" ? value : undefined;
}

function parseIntegrityEvent(data: string): IntegrityEvent | null {
	try {
		const parsed = JSON.parse(data) as Partial<IntegrityEvent> | null;
		if (!parsed || typeof parsed.path !== "string") return null;
		return {
			path: parsed.path,
			harness: optString(parsed.harness),
			kind: optString(parsed.kind),
			driftKind: optString(parsed.driftKind),
			severity: optString(parsed.severity),
			oldHash: optString(parsed.oldHash),
			newHash: optString(parsed.newHash),
			action: optString(parsed.action),
			quarantinePath: optString(parsed.quarantinePath),
			at:
				typeof parsed.at === "number" && Number.isFinite(parsed.at)
					? parsed.at
					: Date.now(),
			autoAdvance:
				typeof parsed.autoAdvance === "boolean" ? parsed.autoAdvance : undefined,
		};
	} catch {
		return null;
	}
}

interface GuardEventsSinks {
	onEvent: (payload: IntegrityEvent) => void;
	setConnected: (connected: boolean) => void;
}

function subscribeGuardEvents(
	w: GuardWiring,
	sinks: GuardEventsSinks,
): () => void {
	const resume = createSseResume(EVENTS_URL);
	let es: EventSource | null = null;
	let cancelTimer: (() => void) | null = null;
	let disposed = false;

	const onIntegrity = (ev: MessageEvent) => {
		resume.note(ev);
		const payload = parseIntegrityEvent(ev.data);
		if (!payload) return;
		sinks.onEvent(payload);
	};

	const onResync = (ev: Event) => {
		resume.note(ev);
		notifyGuardChanged(w);
	};

	const open = () => {
		const source = new EventSource(resume.url());
		es = source;
		source.addEventListener(w.sseEvent, onIntegrity as EventListener);
		source.addEventListener("resync", onResync);
		source.onopen = () => sinks.setConnected(true);
		source.onerror = () => {
			sinks.setConnected(false);
			if (source.readyState !== 2 || disposed) return;
			cancelTimer = after(guardEventsTiming.recreateDelayMs, () => {
				cancelTimer = null;
				open();
			});
		};
	};
	open();

	return () => {
		disposed = true;
		if (cancelTimer !== null) cancelTimer();
		if (es) {
			es.removeEventListener(w.sseEvent, onIntegrity as EventListener);
			es.removeEventListener("resync", onResync);
			es.close();
		}
	};
}

export function createGuardEventsHook(
	w: GuardWiring,
): () => { events: GuardFeedItem[]; connected: boolean } {
	return function useGuardEvents(): {
		events: GuardFeedItem[];
		connected: boolean;
	} {
		const [events, setEvents] = useState<GuardFeedItem[]>([]);
		const [connected, setConnected] = useState(false);
		const seqRef = useRef(0);

		useEffect(
			() =>
				subscribeGuardEvents(w, {
					onEvent: (payload) => {
						const item: GuardFeedItem = { ...payload, seq: ++seqRef.current };
						setEvents((prev) => [item, ...prev].slice(0, MAX_FEED));
						notifyGuardChanged(w);
					},
					setConnected,
				}),
			[],
		);

		return { events, connected };
	};
}
