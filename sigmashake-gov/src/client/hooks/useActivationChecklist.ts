import { useEffect, useState } from "react";
import {
	MIN_DEBOUNCE_MS,
	SLOW_REFETCH_GAP_MS,
	useLiveRefetch,
} from "./useLiveRefetch";

export type ActivationMilestoneId =
	| "install-pack"
	| "deny-decision"
	| "ask-decision"
	| "force-decision";

export interface ActivationMilestone {
	id: ActivationMilestoneId;
	label: string;
	done: boolean;
}

export interface ActivationObserved {
	installPack: boolean;
	deny: boolean;
	ask: boolean;
	force: boolean;
}

export interface ActivationChecklistState {
	milestones: ActivationMilestone[];
	allDone: boolean;
	loading: boolean;
	dismissed: boolean;
	dismiss: () => void;
}

const DISMISS_KEY = "ssg.activation-checklist.dismissed.v1";
const OBSERVED_KEY = "ssg.activation-checklist.observed.v1";

const MILESTONE_LABELS: Record<ActivationMilestoneId, string> = {
	"install-pack": "Install a rule pack from Hub",
	"deny-decision": "See a real DENY decision",
	"ask-decision": "See a real ASK decision",
	"force-decision": "See a real FORCE decision",
};

function readDismissed(): boolean {
	try {
		return localStorage.getItem(DISMISS_KEY) === "1";
	} catch {
		return false;
	}
}

function writeDismissed(): void {
	try {
		localStorage.setItem(DISMISS_KEY, "1");
	} catch {
	}
}

function readObserved(): ActivationObserved | null {
	try {
		const parsed: unknown = JSON.parse(
			localStorage.getItem(OBSERVED_KEY) ?? "null",
		);
		if (typeof parsed !== "object" || parsed === null) return null;
		const { installPack, deny, ask, force } = parsed as Partial<
			Record<keyof ActivationObserved, unknown>
		>;
		if (
			typeof installPack === "boolean" &&
			typeof deny === "boolean" &&
			typeof ask === "boolean" &&
			typeof force === "boolean"
		) {
			return { installPack, deny, ask, force };
		}
		return null;
	} catch {
		return null;
	}
}

function writeObserved(observed: ActivationObserved): void {
	try {
		localStorage.setItem(OBSERVED_KEY, JSON.stringify(observed));
	} catch {
	}
}

type KnownObserved = { [K in keyof ActivationObserved]?: boolean | undefined };

function completeObserved(known: KnownObserved): ActivationObserved | null {
	const { installPack, deny, ask, force } = known;
	if (
		installPack === undefined ||
		deny === undefined ||
		ask === undefined ||
		force === undefined
	) {
		return null;
	}
	return { installPack, deny, ask, force };
}

interface InstalledResponse {
	installed?: string[];
}

interface ActivityEnvelope {
	total?: number;
	rows?: unknown[];
}

async function hasDecision(
	decision: "block" | "ask" | "force",
	signal: AbortSignal,
): Promise<boolean> {
	const params = new URLSearchParams({ decision, limit: "1", envelope: "1" });
	const res = await fetch(`/api/state/activity?${params.toString()}`, {
		signal,
	});
	if (!res.ok) throw new Error(`activity ${decision}: HTTP ${res.status}`);
	const data = (await res.json()) as ActivityEnvelope;
	if (typeof data.total === "number") return data.total > 0;
	return Array.isArray(data.rows) && data.rows.length > 0;
}

async function hasInstalledPack(signal: AbortSignal): Promise<boolean> {
	const res = await fetch("/api/json/hub/installed", { signal });
	if (!res.ok) throw new Error(`hub installed: HTTP ${res.status}`);
	const data = (await res.json()) as InstalledResponse;
	return Array.isArray(data.installed) && data.installed.length > 0;
}

export function buildActivationMilestones(
	observed: ActivationObserved,
): ActivationMilestone[] {
	return [
		{
			id: "install-pack",
			label: MILESTONE_LABELS["install-pack"],
			done: observed.installPack,
		},
		{
			id: "deny-decision",
			label: MILESTONE_LABELS["deny-decision"],
			done: observed.deny,
		},
		{
			id: "ask-decision",
			label: MILESTONE_LABELS["ask-decision"],
			done: observed.ask,
		},
		{
			id: "force-decision",
			label: MILESTONE_LABELS["force-decision"],
			done: observed.force,
		},
	];
}

function mergeRead(
	previous: boolean | undefined,
	result: PromiseSettledResult<boolean>,
): boolean | undefined {
	if (result.status === "rejected") return previous;
	return previous === true || result.value;
}

export function useActivationChecklist(
	enabled = true,
): ActivationChecklistState {
	const [known, setKnown] = useState<KnownObserved>(() => readObserved() ?? {});
	const [dismissed, setDismissedState] = useState<boolean>(() =>
		readDismissed(),
	);

	const liveTick = useLiveRefetch(
		["rules-changed", "activity-updated"],
		MIN_DEBOUNCE_MS,
		SLOW_REFETCH_GAP_MS,
	);

	// biome-ignore lint/correctness/useExhaustiveDependencies: liveTick is the explicit refetch trigger
	useEffect(() => {
		if (dismissed || !enabled) return;
		const controller = new AbortController();
		void Promise.allSettled([
			hasInstalledPack(controller.signal),
			hasDecision("block", controller.signal),
			hasDecision("ask", controller.signal),
			hasDecision("force", controller.signal),
		]).then(([installPack, deny, ask, force]) => {
			if (controller.signal.aborted) return;
			setKnown((prev) => ({
				installPack: mergeRead(prev.installPack, installPack),
				deny: mergeRead(prev.deny, deny),
				ask: mergeRead(prev.ask, ask),
				force: mergeRead(prev.force, force),
			}));
		});
		return () => controller.abort();
	}, [dismissed, enabled, liveTick]);

	useEffect(() => {
		const complete = completeObserved(known);
		if (complete !== null) writeObserved(complete);
	}, [known]);

	function dismiss(): void {
		setDismissedState(true);
		writeDismissed();
	}

	const loading = completeObserved(known) === null;
	const milestones = buildActivationMilestones({
		installPack: known.installPack === true,
		deny: known.deny === true,
		ask: known.ask === true,
		force: known.force === true,
	});
	const allDone = milestones.every((m) => m.done);

	return { milestones, allDone, loading, dismissed, dismiss };
}
