import type {TagPillTone} from "../ui/tag-pill";
import type {Evidence} from "./auto-client";
import {categoryTitle, type InboxKind, type InboxRisk, type InboxStats} from "./triage-model";

export interface PillSpec {
	label: string;
	tone: TagPillTone;
	title?: string;
}

export interface PillSource {
	category: string;
	risk: InboxRisk;
	kind: InboxKind | null;
	preview: {decisions: string[]} | null;
	stats: InboxStats | null;
}

const DECISION_WORDS: Readonly<Record<string, string>> = {
	DENY: "Blocks it",
	ASK: "Asks first",
	LOG: "Logs only",
	ALLOW: "Allows it",
	AMBIENT: "Info only",
};

const KIND_WORDS: Readonly<Record<InboxKind, string>> = {
	add: "New rule",
	replace: "Changes a rule",
	mixed: "Adds and changes rules",
};

export function decisionWord(decision: string): string {
	return DECISION_WORDS[decision.toUpperCase()] ?? decision;
}

function statsPills(stats: InboxStats | null): PillSpec[] {
	if (stats === null) return [{label: "Stats unavailable", tone: "neutral"}];
	if (stats.asked === 0 && stats.blocked === 0 && stats.askedAll === 0 && stats.blockedAll === 0) {
		return [{label: "New — no history", tone: "neutral"}];
	}
	const title = `Last ${stats.days} days. All time: asked ${stats.askedAll}, blocked ${stats.blockedAll}.`;
	return [
		{label: `Asked ${stats.asked}×`, tone: "neutral", title},
		{label: `Blocked ${stats.blocked}×`, tone: "neutral", title},
	];
}

export function pillsOf(p: PillSource): PillSpec[] {
	const pills: PillSpec[] = [];
	if (p.risk.destructive) pills.push({label: "Destructive", tone: "danger", title: p.risk.why.join(" ")});
	pills.push({label: categoryTitle(p.category), tone: "neutral"});
	for (const d of p.preview?.decisions ?? []) pills.push({label: decisionWord(d), tone: "info"});
	if (p.kind !== null) pills.push({label: KIND_WORDS[p.kind], tone: "neutral"});
	return [...pills, ...statsPills(p.stats)];
}

export const NO_EVIDENCE_TEXT = "No evidence yet";

export function evidenceText(evidence: Evidence | null): string | null {
	if (evidence === null) return null;
	if (evidence.wouldFire === null) return NO_EVIDENCE_TEXT;
	const times = evidence.wouldFire === 1 ? "1 time" : `${evidence.wouldFire} times`;
	const days = evidence.windowDays === 1 ? "1 day" : `${evidence.windowDays} days`;
	return `Would have fired ${times} in ${days}`;
}

export const CLEAR_LABEL = "Clear installed and older";
