import { useCallback, useEffect, useState } from "react";
import { csrfHeaders } from "../lib/csrf";
import { useCan } from "../lib/whoami";
import { useFetch } from "./useFetch";
import { useSseEvents } from "./useSseEvents";

export interface SleepModeLayers {
	rules: boolean;
	selfProtection: boolean;
	failClosed: boolean;
	hooks: boolean;
	instructionFiles: number;
	memory: boolean;
	watch: boolean;
}

export interface SleepModeStatus {
	active: boolean;
	activatedAt?: number;
	rearmAt?: number;
	generatedRulesCount: number;
	layers: SleepModeLayers;
	failClosedPresent?: boolean;
	coveredCategories?: string[];
	bundleRuleCount?: number;
}

const EMPTY_LAYERS: SleepModeLayers = {
	rules: false,
	selfProtection: false,
	failClosed: false,
	hooks: false,
	instructionFiles: 0,
	memory: false,
	watch: false,
};

const CHANGED_EVENT = "ssg:sleep-mode-changed";

function sleepModeHeadline(
	data: SleepModeStatus | null | undefined,
): Pick<
	SleepModeStatus,
	"active" | "layers" | "generatedRulesCount" | "coveredCategories"
> & { coveredCategories: string[] } {
	return {
		active: data?.active ?? false,
		layers: data?.layers ?? EMPTY_LAYERS,
		generatedRulesCount: data?.generatedRulesCount ?? 0,
		coveredCategories: data?.coveredCategories ?? [],
	};
}

function sleepModeTiming(data: SleepModeStatus | null | undefined) {
	return {
		bundleRuleCount: data?.bundleRuleCount ?? 0,
		rearmAt: data?.rearmAt,
		activatedAt: data?.activatedAt,
	};
}

export function useSleepMode() {
	const sse = useSseEvents(["sleep-mode-changed", "rules-changed"]);
	const { data, loading, refetch } = useFetch<SleepModeStatus>(
		"/api/json/sleep-mode",
		[sse["sleep-mode-changed"], sse["rules-changed"]],
	);
	const [saving, setSaving] = useState(false);
	const locked = !useCan("config_admin");

	useEffect(() => {
		const onChange = () => refetch();
		window.addEventListener(CHANGED_EVENT, onChange);
		return () => window.removeEventListener(CHANGED_EVENT, onChange);
	}, [refetch]);

	const setEnabled = useCallback(async (next: boolean, forMs?: number) => {
		setSaving(true);
		try {
			await fetch("/api/json/sleep-mode", {
				method: "POST",
				headers: { "Content-Type": "application/json", ...csrfHeaders() },
				body: JSON.stringify(
					forMs ? { enabled: next, forMs } : { enabled: next },
				),
			});
			window.dispatchEvent(new Event(CHANGED_EVENT));
		} finally {
			setSaving(false);
		}
	}, []);

	return {
		...sleepModeHeadline(data),
		...sleepModeTiming(data),
		loading,
		saving,
		locked,
		setEnabled,
		refetch,
	};
}
