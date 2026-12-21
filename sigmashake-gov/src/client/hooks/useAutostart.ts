import { useCallback, useEffect, useState } from "react";
import { csrfHeaders } from "../lib/csrf";
import { after } from "../lib/timers";
import { readJsonBody } from "../lib/utils";
import { useCan } from "../lib/whoami";
import { decide } from "../pages/approvals-model";
import { useFetch } from "./useFetch";

export type AskMode = "native" | "tty" | "dashboard";
export type AutostartMechanism =
	| "launchd"
	| "systemd"
	| "schtasks"
	| "registry-run"
	| "unsupported";
export type AutostartHealth =
	| "healthy"
	| "degraded"
	| "disabled"
	| "unsupported";
export type AutostartAction = "enable" | "disable" | "repair";

export interface AutostartStatus {
	enabled: boolean;
	loaded: boolean;
	running: boolean;
	unitPath: string;
	message: string;
	platform: string;
	mechanism: AutostartMechanism;
	referencedBinary: string;
	resolvedBinary: string;
	drift: boolean;
	health: AutostartHealth;
	askMode: AskMode;
}

interface AskEnvelope {
	ok: true;
	status: "ask";
	askMode: AskMode;
	action: AutostartAction;
	prompt: string;
	ruleId: string;
	current: AutostartStatus;
}

export type AutostartFlow =
	| { kind: "idle" }
	| { kind: "native-confirm"; env: AskEnvelope }
	| { kind: "dashboard-pending"; env: AskEnvelope; id: string };

const CHANGED_EVENT = "ssg:autostart-changed";

function firstError(decideError: string | null, fetchError: string | null) {
	return decideError ?? fetchError;
}

export interface DashboardDecideOutcome {
	next: "apply" | "cancel" | "stay";
	error: string | null;
}

export async function submitDashboardDecision(
	id: string,
	decision: "allow" | "block",
): Promise<DashboardDecideOutcome> {
	const r = await decide(id, decision);
	if (r.ok) {
		return { next: decision === "allow" ? "apply" : "cancel", error: null };
	}
	return { next: r.gone ? "cancel" : "stay", error: r.error ?? null };
}

export async function postAutostart(
	body: Record<string, unknown>,
): Promise<Record<string, unknown>> {
	const res = await fetch("/api/json/autostart", {
		method: "POST",
		headers: { "Content-Type": "application/json", ...csrfHeaders() },
		body: JSON.stringify(body),
	});
	return (
		(await readJsonBody<Record<string, unknown>>(res)) ?? {
			status: "error",
			error: `HTTP ${res.status}`,
		}
	);
}

async function queueDashboardApproval(
	ask: AskEnvelope,
	action: AutostartAction,
): Promise<AutostartFlow> {
	const res = await fetch("/api/pending", {
		method: "POST",
		headers: { "Content-Type": "application/json", ...csrfHeaders() },
		body: JSON.stringify({
			toolCall: { tool: "ssg.autostart", input: { action } },
			ruleId: ask.ruleId,
			ruleMessage: ask.prompt,
			prompt: ask.prompt,
		}),
	});
	const j = (await readJsonBody<{ id?: string }>(res)) ?? {};
	if (j.id) return { kind: "dashboard-pending", env: ask, id: j.id };
	return { kind: "native-confirm", env: ask };
}

async function requestAutostartApproval(
	action: AutostartAction,
): Promise<AutostartFlow | null> {
	const env = (await postAutostart({ action })) as
		| AskEnvelope
		| { status: string };
	if (!env || (env as AskEnvelope).status !== "ask") return null;
	const ask = env as AskEnvelope;
	if (ask.askMode === "dashboard") return queueDashboardApproval(ask, action);
	return { kind: "native-confirm", env: ask };
}

const APPROVAL_POLL_MS = 1500;

async function fetchApprovalStatus(
	id: string,
): Promise<{ status?: string; decision?: string }> {
	const r = await fetch(`/api/pending/${encodeURIComponent(id)}/status`);
	const j = await readJsonBody<{ status?: string; decision?: string }>(r);
	if (!r.ok || !j) throw new Error("poll failed");
	return j;
}

function pollApprovalDecision(
	id: string,
	onDecided: (allowed: boolean) => void,
): () => void {
	let stopped = false;
	let cancelTimer: (() => void) | null = null;
	const poll = async () => {
		let j: { status?: string; decision?: string } | null = null;
		try {
			j = await fetchApprovalStatus(id);
		} catch {
		}
		if (stopped) return;
		if (j?.status === "decided") {
			onDecided(j.decision === "allow");
			return;
		}
		cancelTimer = after(APPROVAL_POLL_MS, poll);
	};
	cancelTimer = after(APPROVAL_POLL_MS, poll);
	return () => {
		stopped = true;
		if (cancelTimer) cancelTimer();
	};
}

interface AutostartSetters {
	setSaving: (saving: boolean) => void;
	setFlow: (flow: AutostartFlow) => void;
	setDecideError: (error: string | null) => void;
}

async function applyAutostart(
	action: AutostartAction,
	set: Pick<AutostartSetters, "setSaving" | "setFlow">,
): Promise<void> {
	set.setSaving(true);
	try {
		await postAutostart({ action, confirm: true });
	} finally {
		set.setSaving(false);
		set.setFlow({ kind: "idle" });
		window.dispatchEvent(new Event(CHANGED_EVENT));
	}
}

async function beginAutostart(
	action: AutostartAction,
	set: AutostartSetters,
): Promise<void> {
	set.setSaving(true);
	set.setDecideError(null);
	try {
		const next = await requestAutostartApproval(action);
		if (next === null) {
			window.dispatchEvent(new Event(CHANGED_EVENT));
			return;
		}
		set.setFlow(next);
	} finally {
		set.setSaving(false);
	}
}

export function useAutostart() {
	const { data, loading, error, refetch } =
		useFetch<AutostartStatus>("/api/json/autostart");
	const [saving, setSaving] = useState(false);
	const [flow, setFlow] = useState<AutostartFlow>({ kind: "idle" });
	const [decideError, setDecideError] = useState<string | null>(null);
	const locked = !useCan("config_admin");

	useEffect(() => {
		const onChange = () => refetch();
		window.addEventListener(CHANGED_EVENT, onChange);
		return () => window.removeEventListener(CHANGED_EVENT, onChange);
	}, [refetch]);

	const cancel = useCallback(() => setFlow({ kind: "idle" }), []);

	const apply = useCallback(
		(action: AutostartAction) =>
			applyAutostart(action, { setSaving, setFlow }),
		[],
	);

	const begin = useCallback(
		(action: AutostartAction) =>
			beginAutostart(action, { setSaving, setFlow, setDecideError }),
		[],
	);

	const confirmNative = useCallback(() => {
		if (flow.kind !== "native-confirm") return;
		void apply(flow.env.action);
	}, [flow, apply]);

	const decideDashboard = useCallback(
		async (decision: "allow" | "block") => {
			if (flow.kind !== "dashboard-pending") return;
			const out = await submitDashboardDecision(flow.id, decision);
			setDecideError(out.error);
			if (out.next === "stay") return;
			if (out.next === "apply") await apply(flow.env.action);
			else cancel();
		},
		[flow, apply, cancel],
	);

	useEffect(() => {
		if (flow.kind !== "dashboard-pending") return;
		const action = flow.env.action;
		return pollApprovalDecision(flow.id, (allowed) => {
			if (allowed) void apply(action);
			else cancel();
		});
	}, [flow, apply, cancel]);

	return {
		status: data,
		loading,
		error: firstError(decideError, error),
		saving,
		locked,
		flow,
		begin,
		confirmNative,
		approveDashboard: () => decideDashboard("allow"),
		denyDashboard: () => decideDashboard("block"),
		cancel,
		refetch,
	};
}
