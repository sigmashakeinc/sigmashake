import { useCallback, useEffect, useRef, useState } from "react";
import { fmtLocalTime } from "../components/anomalies/anomalyModel";
import { ALL_PROJECTS } from "../hooks/useActiveProject";

export const DECISIONS = ["", "allow", "block", "force", "ask", "log"];
export const CLIENTS = [
	"",
	"claude-code",
	"antigravity",
	"cursor",
	"copilot",
	"codex",
	"pi",
	"generic",
];

const DECISION_OPTION_LABEL: Record<string, string> = {
	"": "All decisions",
	allow: "Allowed",
	block: "Blocked",
	force: "Forced",
	ask: "Held",
};

const CLIENT_OPTION_LABEL: Record<string, string> = {
	"": "All AI agents",
	"claude-code": "Claude Code",
	copilot: "GitHub Copilot",
	codex: "OpenAI Codex",
};

export function decisionOptionLabel(decision: string): string {
	return DECISION_OPTION_LABEL[decision] ?? "Logged";
}

export function clientOptionLabel(client: string): string {
	return CLIENT_OPTION_LABEL[client] ?? client.charAt(0).toUpperCase() + client.slice(1);
}

export function withClientOption(client: string): string[] {
	return CLIENTS.includes(client) ? CLIENTS : [...CLIENTS, client];
}

export function auditDecisionFromSearch(search: string): string {
	const requested = new URLSearchParams(search).get("decision");
	return DECISIONS.some((decision) => decision !== "" && decision === requested)
		? requested ?? ""
		: "";
}

export interface AuditUrlFilters {
	since: number | null;
	until: number | null;
	rule: string;
	client: string;
	tool: string;
	decision: string;
}

function timeBound(v: string | null): number | null {
	return v !== null && /^\d{1,16}$/.test(v) ? Number(v) : null;
}

export function auditFiltersFromSearch(search: string): AuditUrlFilters {
	const q = new URLSearchParams(search);
	return {
		since: timeBound(q.get("since")),
		until: timeBound(q.get("until")),
		rule: q.get("rule") ?? "",
		client: q.get("client") ?? "",
		tool: q.get("tool") ?? "",
		decision: auditDecisionFromSearch(search),
	};
}

export function timeFilterText(since: number | null, until: number | null): string {
	if (since !== null && until !== null) {
		return `Showing events from ${fmtLocalTime(since)} to ${fmtLocalTime(until)}`;
	}
	return since !== null
		? `Showing events from ${fmtLocalTime(since)}`
		: `Showing events up to ${fmtLocalTime(until ?? 0)}`;
}

export function auditQueryString(
	f: AuditUrlFilters,
	pageSize: number,
	offset: number,
	activeProject: string,
): string {
	const params = new URLSearchParams();
	if (f.decision) params.set("decision", f.decision);
	if (f.tool) params.set("tool", f.tool);
	if (f.client) params.set("client", f.client);
	if (f.rule) params.set("rule", f.rule);
	if (f.since !== null) params.set("since", String(f.since));
	if (f.until !== null) params.set("until", String(f.until));
	params.set("limit", String(pageSize));
	params.set("offset", String(offset));
	params.set("envelope", "1");
	if (activeProject && activeProject !== ALL_PROJECTS) params.set("project", activeProject);
	return params.toString();
}

function currentSearch(): string {
	return typeof window === "undefined" ? "" : window.location.search;
}

function removeUrlParams(names: ReadonlyArray<string>, own: { current: boolean }): void {
	if (typeof window === "undefined") return;
	const q = new URLSearchParams(window.location.search);
	for (const n of names) q.delete(n);
	const qs = q.toString();
	window.history.replaceState(
		window.history.state,
		"",
		`${window.location.pathname}${qs === "" ? "" : `?${qs}`}${window.location.hash}`,
	);
	own.current = true;
	window.dispatchEvent(new Event("popstate"));
	own.current = false;
}

function makePopHandler(
	own: { current: boolean },
	apply: (f: AuditUrlFilters) => void,
	resetOffset: () => void,
): () => void {
	return () => {
		if (own.current) return;
		apply(auditFiltersFromSearch(window.location.search));
		resetOffset();
	};
}

export interface AuditUrlFilterState extends AuditUrlFilters {
	setDecision: (v: string) => void;
	setTool: (v: string) => void;
	setClient: (v: string) => void;
	clearTimeWindow: () => void;
	clearRule: () => void;
}

export function useAuditUrlFilters(setOffset: (offset: number) => void): AuditUrlFilterState {
	const [filters, setFilters] = useState(() => auditFiltersFromSearch(currentSearch()));
	const ownChange = useRef(false);

	useEffect(() => {
		const onPop = makePopHandler(ownChange, setFilters, () => setOffset(0));
		window.addEventListener("popstate", onPop);
		return () => window.removeEventListener("popstate", onPop);
	}, [setOffset]);

	const setDecision = useCallback(
		(decision: string) => setFilters((f) => ({ ...f, decision })),
		[],
	);
	const setTool = useCallback((tool: string) => setFilters((f) => ({ ...f, tool })), []);
	const setClient = useCallback((client: string) => setFilters((f) => ({ ...f, client })), []);

	const clearTimeWindow = useCallback(() => {
		setFilters((f) => ({ ...f, since: null, until: null }));
		setOffset(0);
		removeUrlParams(["since", "until"], ownChange);
	}, [setOffset]);

	const clearRule = useCallback(() => {
		setFilters((f) => ({ ...f, rule: "" }));
		setOffset(0);
		removeUrlParams(["rule"], ownChange);
	}, [setOffset]);

	return { ...filters, setDecision, setTool, setClient, clearTimeWindow, clearRule };
}
