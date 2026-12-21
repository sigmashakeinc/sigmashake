import { useEffect, useState } from "react";
import { useFetch } from "./useFetch";
import {
	MIN_DEBOUNCE_MS,
	SLOW_REFETCH_GAP_MS,
	useLiveRefetch,
} from "./useLiveRefetch";

export interface DaemonHibernationInfo {
	nextRetryAt: number;
	attempt: number;
	reason?: string;
}

export interface DaemonStatusData {
	status: "starting" | "running" | "error" | "stopped" | "degraded";
	pid: number | null;
	logTail: string[];
	hibernation: DaemonHibernationInfo | null;
}

export const DAEMON_STATUS_POLL_MS = 10_000;

const STATUS_EVENTS = ["counters-updated", "runtime-tick"];

function useVisiblePollTick(pollMs: number): number {
	const [tick, setTick] = useState(0);
	useEffect(() => {
		if (typeof document === "undefined") return;
		let timer: ReturnType<typeof setInterval> | null = null;
		const bump = () => setTick((t) => t + 1);
		const start = () => {
			if (timer === null) timer = setInterval(bump, pollMs);
		};
		const stop = () => {
			if (timer !== null) {
				clearInterval(timer);
				timer = null;
			}
		};
		const onVisibility = () => {
			if (document.visibilityState === "visible") {
				bump();
				start();
			} else {
				stop();
			}
		};
		if (document.visibilityState === "visible") start();
		document.addEventListener("visibilitychange", onVisibility);
		return () => {
			stop();
			document.removeEventListener("visibilitychange", onVisibility);
		};
	}, [pollMs]);
	return tick;
}

export function useDaemonStatus(pollMs: number = DAEMON_STATUS_POLL_MS) {
	const liveTick = useLiveRefetch(
		STATUS_EVENTS,
		MIN_DEBOUNCE_MS,
		SLOW_REFETCH_GAP_MS,
	);
	const pollTick = useVisiblePollTick(pollMs);
	return useFetch<DaemonStatusData>("/api/json/daemon-status", [
		liveTick,
		pollTick,
	]);
}
