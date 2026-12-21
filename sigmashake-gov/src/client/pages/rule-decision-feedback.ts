import { useEffect, useState, useSyncExternalStore } from "react";
import { after } from "../lib/timers";

export const DECISION_TIMEOUT_MESSAGE =
	"The daemon did not answer the decision change.";

export const FORCE_NEEDS_SUBSTITUTE =
	"FORCE needs a SUBSTITUTE line; add one in the rule first";

export const FORCE_OPTION_LABEL = "force (needs SUBSTITUTE)";

export const decisionTimeout = { ms: 35_000 };

export const confirmHold = { ms: 15_000 };

export async function bounded<T>(
	run: (signal: AbortSignal) => Promise<T>,
	onTimeout: T,
): Promise<T> {
	const controller = new AbortController();
	let cancel = () => {};
	const expired = new Promise<T>((resolve) => {
		cancel = after(decisionTimeout.ms, () => {
			resolve(onTimeout);
			controller.abort();
		});
	});
	try {
		return await Promise.race([run(controller.signal), expired]);
	} finally {
		cancel();
	}
}

export function withDecisionTimeout(
	run: (signal: AbortSignal) => Promise<string | null>,
): Promise<string | null> {
	return bounded(run, DECISION_TIMEOUT_MESSAGE);
}

export function forceBlocked(rule: {
	substitute?: string | null;
}): boolean {
	if (rule.substitute === undefined) return false;
	return rule.substitute === null || rule.substitute.trim() === "";
}

export function stillReads(seen: string): string {
	return `The change was accepted, but the rule still reads ${seen}.`;
}

interface ListedRule {
	id?: string;
	decision?: string;
}

interface ListedRules {
	rulesets?: Array<{ file?: string; rules?: ListedRule[] }>;
}

function listedDecision(
	data: ListedRules,
	file: string,
	ruleId: string,
): string | null {
	const set = data.rulesets?.find((s) => s.file === file);
	const rule = set?.rules?.find((r) => r.id === ruleId);
	return typeof rule?.decision === "string" ? rule.decision : null;
}

async function readListedDecision(
	file: string,
	ruleId: string,
	signal: AbortSignal,
): Promise<string | null> {
	const res = await fetch("/api/json/rules", { cache: "no-store", signal });
	if (!res.ok) return null;
	return listedDecision(
		JSON.parse(await res.text()) as ListedRules,
		file,
		ruleId,
	);
}

export async function verifyDecision(
	file: string,
	ruleId: string,
	requested: string,
): Promise<string | null> {
	const seen = await bounded<string | null>(async (signal) => {
		try {
			return await readListedDecision(file, ruleId, signal);
		} catch {
			return null;
		}
	}, null);
	if (seen === null || seen === requested) return null;
	return stillReads(seen);
}

interface Entry {
	pending: string | null;
	error: string | null;
	requested: string | null;
	from: string | null;
	holdUntil: number;
}

export interface DecisionFeedback {
	pending: string | null;
	error: string | null;
	shown: string;
}

const IDLE: Entry = Object.freeze({
	pending: null,
	error: null,
	requested: null,
	from: null,
	holdUntil: 0,
});
const entries = new Map<string, Entry>();
const listeners = new Set<() => void>();

function notifyAll(): void {
	for (const notify of [...listeners]) notify();
}

function publish(key: string, next: Entry): void {
	entries.set(key, next);
	notifyAll();
}

function clearEntry(key: string): void {
	if (entries.delete(key)) notifyAll();
}

function subscribe(listener: () => void): () => void {
	listeners.add(listener);
	return () => {
		listeners.delete(listener);
	};
}

export function resetDecisionFeedback(): void {
	entries.clear();
	notifyAll();
}

export function decisionKey(file: string, ruleId: string): string {
	return `${file}\u0000${ruleId}`;
}

function reachedRequested(e: Entry, listed: string): boolean {
	return (
		e.pending === null &&
		e.requested !== null &&
		e.from !== e.requested &&
		listed === e.requested
	);
}

interface Derived {
	reached: boolean;
	holding: boolean;
	shown: string;
	error: string | null;
}

type HoldPhase = "idle" | "holding" | "lapsed";

function holdPhase(e: Entry, reached: boolean, now: number): HoldPhase {
	const confirmed = e.pending === null && e.error === null && !reached;
	if (!confirmed || e.requested === null || e.holdUntil === 0) return "idle";
	return e.holdUntil > now ? "holding" : "lapsed";
}

function derive(e: Entry, listed: string, now: number): Derived {
	const reached = reachedRequested(e, listed);
	const phase = holdPhase(e, reached, now);
	const stored = reached || e.pending !== null ? null : e.error;
	return {
		reached,
		holding: phase === "holding",
		shown: e.pending ?? (phase === "holding" ? e.requested : null) ?? listed,
		error: phase === "lapsed" ? stillReads(listed) : stored,
	};
}

export function useDecisionFeedback(
	key: string,
	listed: string,
): DecisionFeedback {
	const e = useSyncExternalStore(
		subscribe,
		() => entries.get(key) ?? IDLE,
		() => IDLE,
	);
	const [, tick] = useState(0);
	const { reached, holding, shown, error } = derive(e, listed, Date.now());
	useEffect(() => {
		if (reached) clearEntry(key);
	}, [reached, key]);
	useEffect(() => {
		if (!holding) return;
		return after(Math.max(0, e.holdUntil - Date.now()) + 5, () =>
			tick((n) => n + 1),
		);
	}, [holding, e.holdUntil]);
	return { pending: e.pending, error, shown };
}

export interface DecisionChange {
	key: string;
	from: string;
	requested: string;
	submit: () => Promise<string | null>;
	verify: () => Promise<string | null>;
	onChanged: () => void;
}

export async function runDecisionChange(change: DecisionChange): Promise<void> {
	const { key, requested, from } = change;
	if (entries.get(key)?.pending != null) return;
	publish(key, {
		pending: requested,
		error: null,
		requested,
		from,
		holdUntil: 0,
	});
	let error: string | null;
	try {
		error = (await change.submit()) ?? (await change.verify());
	} catch {
		error = DECISION_TIMEOUT_MESSAGE;
	}
	const holdUntil = error === null ? Date.now() + confirmHold.ms : 0;
	publish(key, { pending: null, error, requested, from, holdUntil });
	change.onChanged();
}
