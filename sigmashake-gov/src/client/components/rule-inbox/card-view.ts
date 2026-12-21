import type { CardState, InboxProposal } from "./inbox-types";
import { sanitize } from "./untrusted-text";

export function baseName(path: string): string {
	return path.split(/[\\/]/).filter((part) => part !== "").pop() ?? "";
}

export function labelOf(proposal: InboxProposal | null, ruleIds: readonly string[]): string {
	const ids = ruleIds.join(", ");
	if (ids !== "") return sanitize(ids);
	return sanitize(proposal === null ? "" : baseName(proposal.source)) || "SSG rule";
}

export interface CardView {
	busy: boolean;
	installed: boolean;
	reviewable: boolean;
	resultOnly: boolean;
	showBody: boolean;
	showClosedInstall: boolean;
	showIgnore: boolean;
	showRestore: boolean;
	candidates: readonly string[];
}

const NO_FILES: readonly string[] = [];

export function canPickTarget(p: InboxProposal): boolean {
	return p.status === "needs-target" && p.targetCandidates.length > 0 && p.planSha !== "";
}

export function isReviewable(p: InboxProposal): boolean {
	return p.status === "pending" || canPickTarget(p);
}

function closedInstallOf(proposal: InboxProposal | null, reviewable: boolean, open: boolean): boolean {
	return reviewable && !open && proposal?.bulkSafe === true;
}

function candidatesOf(proposal: InboxProposal | null, reviewable: boolean): readonly string[] {
	return reviewable && proposal !== null && proposal.status === "needs-target" ? proposal.targetCandidates : NO_FILES;
}

export function viewOf(proposal: InboxProposal | null, state: CardState, open: boolean): CardView {
	const installed = state.kind === "installed";
	const reviewable = proposal !== null && isReviewable(proposal) && !installed;
	const older = proposal !== null && proposal.olderKind !== null;
	return {
		busy: state.kind === "busy",
		installed,
		reviewable,
		resultOnly: proposal === null && installed,
		showBody: reviewable && open,
		showClosedInstall: closedInstallOf(proposal, reviewable, open),
		showIgnore: proposal !== null && !installed && !older,
		showRestore: older && !installed,
		candidates: candidatesOf(proposal, reviewable),
	};
}
