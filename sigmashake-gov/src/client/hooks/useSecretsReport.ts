import { useCallback, useEffect, useState } from "react";
import { loadSecretsReport, type SecretsFailure } from "../lib/secrets-api";
import { badgeCount, type SecretsSnapshot } from "../lib/secrets-model";
import { MIN_DEBOUNCE_MS, useLiveRefetch } from "./useLiveRefetch";

export const SECRETS_FALLBACK_MS = 5 * 60_000;

export const SCAN_EVENTS: string[] = ["scan-updated"];

export type SecretsState =
	| { status: "loading" }
	| { status: "error"; message: string }
	| { status: "ready"; snapshot: SecretsSnapshot };

function stateOfFailure(failure: SecretsFailure): SecretsState {
	return { status: "error", message: failure.message };
}

export interface SecretsReportHandle {
	state: SecretsState;
	refresh: () => void;
}

export function useSecretsReport(): SecretsReportHandle {
	const [state, setState] = useState<SecretsState>({ status: "loading" });
	const [manual, setManual] = useState(0);
	const [fallback, setFallback] = useState(0);
	const eventTick = useLiveRefetch(SCAN_EVENTS, MIN_DEBOUNCE_MS);

	useEffect(() => {
		const timer = setInterval(() => {
			if (
				typeof document !== "undefined" &&
				document.visibilityState === "hidden"
			)
				return;
			setFallback((n) => n + 1);
		}, SECRETS_FALLBACK_MS);
		return () => clearInterval(timer);
	}, []);

	// biome-ignore lint/correctness/useExhaustiveDependencies: eventTick, manual and fallback only trigger the read
	useEffect(() => {
		const controller = new AbortController();
		loadSecretsReport(controller.signal)
			.then((result) => {
				if (controller.signal.aborted) return;
				if (result.ok) {
					setState({ status: "ready", snapshot: result.value });
					return;
				}
				const next = stateOfFailure(result.failure);
				setState((prev) =>
					prev.status === "ready" && next.status === "error" ? prev : next,
				);
			})
			.catch(() => {
			});
		return () => controller.abort();
	}, [eventTick, manual, fallback]);

	const refresh = useCallback(() => setManual((n) => n + 1), []);
	return { state, refresh };
}

export function useSecretsBadgeCount(): number {
	const { state } = useSecretsReport();
	return state.status === "ready" ? badgeCount(state.snapshot) : 0;
}
