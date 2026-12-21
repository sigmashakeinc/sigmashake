import { suggestEntries } from "../lib/allowlist-suggest";
import { csrfHeaders } from "../lib/csrf";
import { extractCommand } from "../lib/utils";

export interface PendingItem {
	id: string;
	ruleId: string;
	ruleMessage: string;
	prompt: string | null;
	toolCall: { tool: string; input: unknown };
}

export interface ApprovalRow {
	id: string;
	tool: string;
	input: string;
	rule_id: string;
	rule_message: string;
	prompt: string | null;
	decision: string;
	source: string | null;
	created_at: number;
	resolved_at: number | null;
}

export const SOURCE_LABEL: Record<string, string> = {
	dashboard: "dashboard",
	native: "native",
	tty: "tty",
	cli: "cli",
};

export const DECISION_VARIANT: Record<
	string,
	"green" | "red" | "amber" | "blue" | "gray"
> = {
	allow: "green",
	block: "red",
	force: "amber",
	ask: "blue",
	log: "gray",
};

export function formatTs(epochSec: number) {
	return new Date(epochSec * 1000).toLocaleString();
}

export function formatDelta(created: number, resolved: number | null): string {
	if (!resolved) return "";
	const s = resolved - created;
	if (s < 60) return `${s}s`;
	return `${Math.round(s / 60)}m`;
}

export interface DecideResult {
	ok: boolean;
	gone?: boolean;
	error?: string;
}

function decideFailureText(status: number): string {
	if (status === 404 || status === 410) {
		return "This call is no longer waiting. It timed out or was decided somewhere else.";
	}
	if (status === 401 || status === 403) {
		return `The daemon refused the decision (HTTP ${status}). Reload the dashboard to renew the session token, then try again.`;
	}
	return `The daemon could not save the decision (HTTP ${status}). The call is still waiting. Try again.`;
}

export async function decide(
	id: string,
	decision: "allow" | "block",
): Promise<DecideResult> {
	try {
		const res = await fetch(`/api/decide/${id}?decision=${decision}`, {
			method: "POST",
			headers: csrfHeaders(),
		});
		if (res.ok) return { ok: true };
		return {
			ok: false,
			gone: res.status === 404 || res.status === 410,
			error: decideFailureText(res.status),
		};
	} catch (e) {
		return {
			ok: false,
			error: `The daemon is not reachable (${e instanceof Error ? e.message : String(e)}). The call is still waiting. Try again.`,
		};
	}
}

export type RuleAction = "allow" | "ask" | "block" | "disable";

export async function resolveWaitingCall(
	pendingId: string,
	action: RuleAction,
): Promise<DecideResult | null> {
	if (action === "ask") return null;
	return decide(pendingId, action === "allow" ? "allow" : "block");
}

export interface SweepScope {
	ruleId: string;
	entryKeys: string[] | null;
}

export function ruleSweepScope(ruleId: string): SweepScope {
	return { ruleId, entryKeys: null };
}

export function allowCommitSweepScope(
	ruleId: string,
	results: AllowBatchResult[],
): SweepScope | null {
	const keys = results
		.filter(
			(r) =>
				(r.status === "created" || r.status === "updated") &&
				r.synced !== false,
		)
		.flatMap((r) => (r.entry ? [entryKey(r.entry)] : []));
	return keys.length > 0 ? { ruleId, entryKeys: keys } : null;
}

function entryKey(entry: { kind?: string; value?: string }): string {
	return `${entry.kind ?? ""}:${entry.value ?? ""}`;
}

function callMatchesEntries(item: PendingItem, keys: string[]): boolean {
	const input = item.toolCall.input;
	if (typeof input !== "object" || input === null) return false;
	const suggested = suggestEntries({
		tool: item.toolCall.tool,
		input: input as Record<string, unknown>,
	});
	return suggested.some((e) => keys.includes(entryKey(e)));
}

export function matchingPending(
	pending: PendingItem[],
	scope: SweepScope,
): PendingItem[] {
	if (!scope.ruleId) return [];
	return pending.filter(
		(p) =>
			p.ruleId === scope.ruleId &&
			(scope.entryKeys === null || callMatchesEntries(p, scope.entryKeys)),
	);
}

export interface SweepResult {
	approved: number;
	gone: number;
	failed: number;
}

export async function approveAll(items: PendingItem[]): Promise<SweepResult> {
	const out: SweepResult = { approved: 0, gone: 0, failed: 0 };
	for (const item of items) {
		const res = await decide(item.id, "allow");
		if (res.ok) out.approved += 1;
		else if (res.gone) out.gone += 1;
		else out.failed += 1;
	}
	return out;
}

export function sweepOfferText(n: number): string {
	return `${n} more pending ${n === 1 ? "call matches" : "calls match"} this rule.`;
}

export function sweepResultText(r: SweepResult): string {
	return `${r.approved} approved, ${r.gone} already gone, ${r.failed} failed.`;
}

export function ruleChangeStatus(
	ruleId: string,
	end: { decision: string; enabled: boolean },
): string {
	return end.enabled
		? `${ruleId} is active and set to ${end.decision}.`
		: `${ruleId} is switched off.`;
}

export interface AllowBatchResult {
	entry?: { kind?: string; value?: string };
	ruleId: string;
	status: string;
	error?: string;
	synced?: boolean;
	warning?: string;
	priority?: number;
	outranks?: string;
}

export interface Outcome {
	tone: "success" | "error";
	text: string;
}

function allowResultProblem(r: AllowBatchResult): string | null {
	if (r.status === "error") return r.error || "The daemon refused the entry.";
	if (r.synced === false) {
		return r.warning || "The rule is saved but not active yet.";
	}
	return null;
}

export function summarizeAllowCommit(
	results: AllowBatchResult[],
	resolved: boolean,
): Outcome {
	const live = results.filter(
		(r) => (r.status === "created" || r.status === "updated") && r.synced !== false,
	);
	const problems = results.flatMap((r) => {
		const p = allowResultProblem(r);
		return p ? [`${r.entry?.value ?? r.ruleId}: ${p}`] : [];
	});
	const liveText = live
		.map((r) => {
			const rank =
				r.priority !== undefined
					? r.outranks
						? ` (priority ${r.priority}, above ${r.outranks})`
						: ` (priority ${r.priority})`
					: "";
			return `${r.ruleId}${rank}`;
		})
		.join(", ");
	const waiting = resolved
		? "The waiting call was approved."
		: "The waiting call was already gone.";
	if (problems.length === 0) {
		return {
			tone: "success",
			text: `Allow rule created and active: ${liveText}. ${waiting}`,
		};
	}
	const head = live.length > 0 ? `Active: ${liveText}. ` : "";
	return {
		tone: "error",
		text: `${head}Not active: ${problems.join(" | ")}`,
	};
}

export function getCommandSnippet(inputJson: string): string {
	try {
		const outer = JSON.parse(inputJson) as { tool?: string; input?: unknown };
		const inner = outer.input;
		if (inner && typeof inner === "object") {
			return extractCommand(
				"",
				JSON.stringify(inner as Record<string, unknown>),
			);
		}
		return extractCommand("", inputJson);
	} catch {
		return inputJson.slice(0, 80);
	}
}

export function getInputPretty(inputJson: string): string {
	try {
		const outer = JSON.parse(inputJson) as { tool?: string; input?: unknown };
		if (outer.input !== undefined) {
			return JSON.stringify(outer.input, null, 2);
		}
		return JSON.stringify(JSON.parse(inputJson), null, 2);
	} catch {
		return inputJson;
	}
}
