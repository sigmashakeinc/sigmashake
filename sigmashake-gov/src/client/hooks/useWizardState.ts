import {
	type Dispatch,
	type SetStateAction,
	useCallback,
	useEffect,
	useState,
} from "react";
import { csrfHeaders } from "../lib/csrf";
import { noteWrite, sharedGetResponse } from "../lib/shared-get";
import { useCan } from "../lib/whoami";

export interface WizardState {
	profile: string | null;
	authCompleted: boolean;
	setupCompleted: boolean;
	dataHome: string | null;
}

export interface WizardStateFetchState {
	data: WizardState | null;
	loading: boolean;
	error: string | null;
}

export interface UseWizardState extends WizardStateFetchState {
	patch: (update: Record<string, unknown>) => Promise<boolean>;
	refetch: () => void;
}

function loadWizardState(
	controller: AbortController,
	setState: Dispatch<SetStateAction<WizardStateFetchState>>,
	shared: boolean,
): void {
	setState((prev) => ({ ...prev, loading: true, error: null }));

	(shared
		? sharedGetResponse("/api/json/wizard-state", "mount", undefined, controller.signal)
		: fetch("/api/json/wizard-state", { signal: controller.signal })
	)
		.then(async (res) => {
			if (!res.ok) throw new Error(`HTTP ${res.status}`);
			return res.json() as Promise<WizardState>;
		})
		.then((data) => {
			if (!controller.signal.aborted) {
				setState({ data, loading: false, error: null });
			}
		})
		.catch((err: unknown) => {
			if (controller.signal.aborted) return;
			const msg = err instanceof Error ? err.message : String(err);
			setState((prev) => ({ ...prev, loading: false, error: msg }));
		});
}

async function postWizardPatch(
	update: Record<string, unknown>,
): Promise<boolean> {
	try {
		const res = await fetch("/api/json/wizard-state", {
			method: "POST",
			headers: {
				"Content-Type": "application/json",
				...csrfHeaders(),
			},
			body: JSON.stringify(update),
		});
		noteWrite("POST", res.ok);
		return res.ok;
	} catch {
		return false;
	}
}

export function useWizardState(): UseWizardState {
	const [state, setState] = useState<WizardStateFetchState>({
		data: null,
		loading: true,
		error: null,
	});
	const [tick, setTick] = useState(0);

	const refetch = useCallback(() => {
		setTick((t) => t + 1);
	}, []);

	// biome-ignore lint/correctness/useExhaustiveDependencies: tick is the explicit refetch trigger
	useEffect(() => {
		const controller = new AbortController();
		loadWizardState(controller, setState, tick === 0);

		return () => {
			controller.abort();
		};
	}, [tick]);

	const canAdmin = useCan("config_admin");
	const patch = useCallback(
		async (update: Record<string, unknown>) => {
			if (!canAdmin) return false;
			const ok = await postWizardPatch(update);
			if (ok) setTick((t) => t + 1);
			return ok;
		},
		[canAdmin],
	);

	return { ...state, patch, refetch };
}

export function wizardGateRequired(state: WizardState | null): boolean {
	if (!state) return false;
	return !state.setupCompleted;
}
