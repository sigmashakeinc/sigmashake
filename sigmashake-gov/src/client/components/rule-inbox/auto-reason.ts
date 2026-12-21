import type { AutoState } from "./auto-client";
import type { InboxProposal, Row } from "./inbox-types";

export const REASON_TEXT: Readonly<Record<string, string>> = {
	eligible: "installs soon",
	"low-evidence": "low evidence",
	"no-evidence": "no evidence yet",
	ask: "asks (review)",
	kernel: "kernel rule (review)",
	"loosens-guard": "loosens a guard",
	destructive: "destructive",
	"not-bulk-safe": "needs review",
	"review-required": "needs review",
	"knowledge-only": "knowledge only",
	"on-hold": "on hold",
	"already-attempted": "tried once",
	"attempt-limit": "attempt limit",
	"would-revert": "would revert",
};

export interface AutoRowUndo {
	undoing: boolean;
	error: string | null;
}

export const WAITING_REASONS: readonly string[] = ["eligible", "in-grace"];

const MINUTE_MS = 60_000;

function graceText(installAt: string | null, nowMs: number): string {
	const at = installAt === null ? Number.NaN : Date.parse(installAt);
	if (Number.isNaN(at)) return "installs soon";
	const minutes = Math.ceil((at - nowMs) / MINUTE_MS);
	return minutes <= 0 ? "installs soon" : `installs in ${minutes} min`;
}

export function autoReasonText(auto: AutoState | null, nowMs: number): string | null {
	if (auto === null) return null;
	if (auto.reason === "in-grace") return graceText(auto.installAt, nowMs);
	return REASON_TEXT[auto.reason] ?? null;
}

export const NOT_HELD_REASONS: readonly string[] = [...WAITING_REASONS, "toggle-off", "paused", "not-install"];

export function isHeldReason(auto: AutoState): boolean {
	return !NOT_HELD_REASONS.includes(auto.reason);
}

export function autoReasonChipOf(proposal: InboxProposal | null, nowMs: number): string | null {
	if (proposal === null || proposal.status !== "pending") return null;
	return autoReasonText(proposal.auto, nowMs);
}

export function heldProposalCount(proposals: readonly InboxProposal[]): number {
	return proposals.filter((p) => p.status === "pending" && p.auto !== null && isHeldReason(p.auto)).length;
}

export function heldCountOf(rows: readonly Row[]): number {
	return heldProposalCount(rows.flatMap((r) => (r.proposal === null ? [] : [r.proposal])));
}

export function isAutoInstalledProposal(proposal: InboxProposal | null): boolean {
	return proposal !== null && proposal.installedBy === "auto" && proposal.auto?.installId !== undefined;
}
