import type { AutoState, Evidence, InstalledBy } from "./auto-client";
import type { ThreadSummary } from "./thread-model";
import type { InboxBucket, InboxKind, InboxPreview, InboxRisk, InboxStats } from "./triage-model";

export type InboxChange = "add" | "replace";
export type InboxStatus = "pending" | "invalid" | "needs-target" | "applied" | "superseded";

export type OlderKind = "installed" | "superseded";

export interface InstallOpts {
	target?: string;
	confirmRevert?: boolean;
}

export interface InboxBlock {
	ruleId: string;
	change: InboxChange;
	oldText?: string;
	newText: string;
}

export interface InboxProposal {
	id: string;
	sha: string;
	planSha: string;
	source: string;
	target: string;
	targetRel: string;
	status: InboxStatus;
	summary: string;
	blocks: InboxBlock[];
	error?: string;
	kind: InboxKind | null;
	bulkSafe: boolean;
	reviewRequired: boolean;
	supersededBy: string | null;
	bucket: InboxBucket;
	targetHint: string | null;
	preview: InboxPreview | null;
	category: string;
	risk: InboxRisk;
	stats: InboxStats | null;
	bulkWhy: string | null;
	newTarget: boolean;
	thread: ThreadSummary | null;
	olderKind: OlderKind | null;
	targetCandidates: string[];
	auto: AutoState | null;
	evidence: Evidence | null;
	installedBy: InstalledBy | null;
	read: boolean;
	readAt: string;
	createdAt: string;
	author: string;
}

export type CardState =
	| { kind: "idle" }
	| { kind: "busy" }
	| { kind: "error"; message: string }
	| { kind: "revert"; ruleIds: string[]; newerId: string; target: string | null }
	| {
			kind: "installed";
			installId: string;
			ruleIds: string[];
			target: string;
			undoing: boolean;
			undoError: string | null;
	  };

export function cardKey(id: string, sha: string): string {
	return `${id}:${sha}`;
}

export interface Row {
	key: string;
	proposal: InboxProposal | null;
	ruleIds: string[];
	state: CardState;
}
