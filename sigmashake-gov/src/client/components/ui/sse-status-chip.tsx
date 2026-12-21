import { useEffect, useState, useSyncExternalStore } from "react";
import { QUIET_RECONNECT_MS } from "../../lib/reconnectPolicy";
import {
	FALLBACK_POLL_MS,
	isQuietReconnect,
	sseStoreGetSnapshot,
	sseStoreRegister,
	sseStoreSubscribe,
} from "../../hooks/sseStore";
import { StatusPill } from "./badge";
import { after } from "../../lib/timers";

const SSE_FALLBACK_POLL_MS = FALLBACK_POLL_MS;

type ChipState = "connected" | "reconnecting" | "disconnected";

function reconnectCountdown(
	state: ChipState,
	snap: { lastErrorAt: number | null; reconnectDelayMs: number },
): number | null {
	if (state !== "reconnecting" || snap.lastErrorAt === null) return null;
	return Math.max(
		0,
		Math.ceil((snap.lastErrorAt + snap.reconnectDelayMs - Date.now()) / 1000),
	);
}

function chipShortLabel(state: ChipState, countdown: number | null): string {
	if (state !== "reconnecting") return "Offline";
	return countdown !== null ? `Reconnect ${countdown}s` : "Reconnecting";
}

function chipTitle(
	state: ChipState,
	countdown: number | null,
	attempts: number,
	pollSeconds: number,
): string {
	if (state === "reconnecting") {
		return `Live stream down — reconnect in ${countdown ?? "…"}s (attempt ${attempts}). Dashboard is polling every ${pollSeconds}s until SSE recovers.`;
	}
	return `Live stream disconnected. Dashboard is polling every ${pollSeconds}s — data still updates, just at a coarser cadence.`;
}

export function SseStatusChip() {
	useEffect(() => sseStoreRegister([]), []);
	const snap = useSyncExternalStore(sseStoreSubscribe, sseStoreGetSnapshot);
	const [, setTick] = useState(0);

	useEffect(() => {
		if (snap.connected) return;
		if (snap.lastErrorAt === null) return;
		const id = setInterval(() => setTick((t) => t + 1), 1000);
		return () => clearInterval(id);
	}, [snap.connected, snap.lastErrorAt]);

	useEffect(() => {
		const startAt = snap.outageStartAt;
		if (startAt === null || !isQuietReconnect(snap, Date.now())) return;
		const cancel = after(
			Math.max(0, startAt + QUIET_RECONNECT_MS - Date.now()) + 1,
			() => setTick((t) => t + 1),
		);
		return cancel;
	}, [snap]);

	const state = resolveState(snap, Date.now());
	const countdown = reconnectCountdown(state, snap);
	const pollSeconds = Math.round(SSE_FALLBACK_POLL_MS / 1000);

	if (state === "connected") {
		return (
			<StatusPill
				tone="ok"
				title="Telemetry Live — SSE connected"
				data-testid="sse-status-chip"
				data-state="connected"
			>
				Live
			</StatusPill>
		);
	}

	const isReconnecting = state === "reconnecting";
	const fullLabel = `Live paused · ${pollSeconds}s poll`;

	return (
		<StatusPill
			tone={isReconnecting ? "warn" : "bad"}
			pulse
			title={chipTitle(state, countdown, snap.reconnectAttempts, pollSeconds)}
			data-testid="sse-status-chip"
			data-state={state}
			role="status"
			aria-live="polite"
		>
			{chipShortLabel(state, countdown)}
			<span className="sr-only"> — {fullLabel}</span>
		</StatusPill>
	);
}

export function resolveState(
	snap: {
		connected: boolean;
		reconnectAttempts: number;
		lastErrorAt: number | null;
		outageStartAt?: number | null;
		reexecLineage?: boolean;
	},
	now: number,
): "connected" | "reconnecting" | "disconnected" {
	if (snap.connected) return "connected";
	if (
		isQuietReconnect(
			{
				connected: snap.connected,
				outageStartAt: snap.outageStartAt ?? null,
				reexecLineage: snap.reexecLineage ?? false,
			},
			now,
		)
	) {
		return "connected";
	}
	if (snap.reconnectAttempts > 0 || snap.lastErrorAt !== null)
		return "reconnecting";
	return "disconnected";
}
