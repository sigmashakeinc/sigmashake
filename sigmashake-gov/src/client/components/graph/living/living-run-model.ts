import type { Decision } from "../../../core/types";
import { EMPTY_TITLE, type RunHeaderProps } from "../../run/RunHeader";
import {
	STATUS_ORDER,
	jobStatusOfDecision,
	type JobItem,
	type JobStatus,
} from "../../run/run-status";
import {
	BUBBLE_LINGER_MS,
	type LivingEdge,
	type LivingNode,
	type LivingNodeKind,
} from "./living-graph-model";

export const RUN_STEP_CAP = 12;
export const RUN_LIVE_WINDOW_MS = BUBBLE_LINGER_MS;
export const RUN_ID = "live";
export const RUN_MEMO_BUCKET_MS = 1000;

const FALLBACK_TITLE = "Live activity";
const FALLBACK_TRIGGER = "Governed agent activity";
const STEP_KINDS: ReadonlySet<LivingNodeKind> = new Set(["tool", "fs", "net", "rule"]);
const WALK_EDGE_KINDS: ReadonlySet<string> = new Set(["call", "touch", "reach", "governs"]);
export const NO_EDGES: readonly LivingEdge[] = Object.freeze([]);
export const NO_NODES: readonly LivingNode[] = Object.freeze([]);

export type StepItem = {
	id: string;
	nodeId: string;
	title: string;
	target: string;
	kind: LivingNodeKind;
	status: JobStatus;
	shared: boolean;
	decision: Decision | undefined;
	rule: string | undefined;
	count: number;
	firstSeenMs: number;
	lastSeenMs: number;
	durationMs: number;
};

export type LivingRun = {
	header: RunHeaderProps;
	jobs: JobItem[];
	stepsByJob: Map<string, StepItem[]>;
	hiddenByJob: Map<string, number>;
};

export type LivingRunBridge = {
	nodes: () => readonly LivingNode[];
	edges: () => readonly LivingEdge[];
	nowMs: () => number;
	focusNode: (id: string | null) => void;
};

const EMPTY_COUNTS = { failure: 0, waiting: 0, in_progress: 0, success: 0, queued: 0, neutral: 0 };

function rankOf(status: JobStatus): number {
	return STATUS_ORDER.indexOf(status);
}

function worseOf(a: JobStatus, b: JobStatus): JobStatus {
	return rankOf(b) < rankOf(a) ? b : a;
}

function isStepNode(n: LivingNode): boolean {
	if (!STEP_KINDS.has(n.kind)) return false;
	if (n.dormant === true) return false;
	if (n.tree === "repo" || n.tree === "dir") return false;
	if (n.tree === "file") return n.lastDecision !== undefined;
	return true;
}

function stepOf(n: LivingNode, rule: string | undefined): StepItem {
	return {
		id: n.id,
		nodeId: n.id,
		title: n.label,
		target: n.path ?? n.label,
		kind: n.kind,
		status: jobStatusOfDecision(n.lastDecision),
		shared: false,
		decision: n.lastDecision,
		rule,
		count: n.count,
		firstSeenMs: n.firstSeenMs,
		lastSeenMs: n.lastSeenMs,
		durationMs: Math.max(0, n.lastSeenMs - n.firstSeenMs),
	};
}

function worstThenFirstSeen(a: StepItem, b: StepItem): number {
	const byRank = rankOf(a.status) - rankOf(b.status);
	if (byRank !== 0) return byRank;
	return a.firstSeenMs - b.firstSeenMs || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
}

type Index = {
	byId: Map<string, LivingNode>;
	out: Map<string, string[]>;
	rule: Map<string, string>;
	agents: LivingNode[];
	bySession: Map<string, LivingNode[]>;
};

function pushTo(map: Map<string, string[]>, key: string, value: string): void {
	const list = map.get(key);
	if (list) list.push(value);
	else map.set(key, [value]);
}

function buildIndex(nodes: readonly LivingNode[], edges: readonly LivingEdge[]): Index {
	const byId = new Map<string, LivingNode>();
	const agents: LivingNode[] = [];
	const bySession = new Map<string, LivingNode[]>();
	for (const n of nodes) {
		byId.set(n.id, n);
		if (n.kind === "agent") agents.push(n);
		else if (n.sessionKey !== undefined && isStepNode(n)) {
			const list = bySession.get(n.sessionKey);
			if (list) list.push(n);
			else bySession.set(n.sessionKey, [n]);
		}
	}
	const out = new Map<string, string[]>();
	const rule = new Map<string, string>();
	for (const e of edges) {
		if (!WALK_EDGE_KINDS.has(e.kind)) continue;
		pushTo(out, e.from, e.to);
		if (e.kind !== "governs") continue;
		const target = byId.get(e.to);
		if (target && !rule.has(e.from)) rule.set(e.from, target.label);
	}
	return { byId, out, rule, agents, bySession };
}

function collectSteps(agent: LivingNode, ix: Index, hasEdges: boolean): StepItem[] {
	const seen = new Set<string>();
	const steps: StepItem[] = [];
	const add = (n: LivingNode | undefined): void => {
		if (!n || seen.has(n.id) || !isStepNode(n)) return;
		seen.add(n.id);
		steps.push(stepOf(n, ix.rule.get(n.id)));
	};
	if (hasEdges) {
		const first = ix.out.get(agent.id);
		for (let i = 0; first && i < first.length; i++) {
			const mid = ix.byId.get(first[i] as string);
			add(mid);
			const second = ix.out.get(first[i] as string);
			for (let j = 0; second && j < second.length; j++) add(ix.byId.get(second[j] as string));
		}
	}
	const own = agent.sessionKey === undefined ? undefined : ix.bySession.get(agent.sessionKey);
	for (let i = 0; own && i < own.length; i++) add(own[i]);
	return steps.sort(worstThenFirstSeen);
}

function jobStatusOf(
	agent: LivingNode,
	steps: readonly StepItem[],
	nowMs: number,
): JobStatus {
	let status: JobStatus = jobStatusOfDecision(agent.lastDecision);
	for (const s of steps) status = worseOf(status, s.status);
	if (nowMs - agent.lastSeenMs <= RUN_LIVE_WINDOW_MS) status = worseOf(status, "in_progress");
	return status;
}

function topOf(tally: Map<string, number>): string | undefined {
	let best: string | undefined;
	let bestCount = 0;
	for (const [key, count] of tally) {
		if (count > bestCount) {
			best = key;
			bestCount = count;
		}
	}
	return best;
}

function tallyOne(tally: Map<string, number>, key: string | undefined): void {
	if (key === undefined || key === "") return;
	tally.set(key, (tally.get(key) ?? 0) + 1);
}

function titleOf(nodes: readonly LivingNode[]): string {
	const projects = new Map<string, number>();
	const hosts = new Map<string, number>();
	for (const n of nodes) {
		tallyOne(projects, n.project);
		if (n.kind === "host") tallyOne(hosts, n.label);
	}
	return topOf(projects) ?? (hosts.size === 1 ? topOf(hosts) : undefined) ?? FALLBACK_TITLE;
}

function triggerOf(agents: readonly LivingNode[]): string {
	const harnesses = new Set<string>();
	for (const a of agents) if (a.harness) harnesses.add(a.harness);
	return harnesses.size === 0 ? FALLBACK_TRIGGER : Array.from(harnesses).sort().join(", ");
}

function capOf(sorted: readonly StepItem[]): number {
	let urgent = 0;
	for (const s of sorted) if (s.status === "failure" || s.status === "waiting") urgent += 1;
	return Math.max(RUN_STEP_CAP, urgent);
}

type RunCounts = typeof EMPTY_COUNTS;

function bumpCount(counts: RunCounts, status: JobStatus): void {
	counts[status] += 1;
}

function markShared(collected: readonly StepItem[][]): StepItem[][] {
	const owners = new Map<string, number>();
	for (const steps of collected) {
		for (const s of steps) owners.set(s.nodeId, (owners.get(s.nodeId) ?? 0) + 1);
	}
	return collected.map((steps) =>
		steps.map((s) => ((owners.get(s.nodeId) ?? 0) > 1 ? { ...s, shared: true } : s)),
	);
}

function emptyRun(): LivingRun {
	return {
		header: {
			title: EMPTY_TITLE,
			trigger: "",
			status: "neutral",
			durationMs: 0,
			counts: { ...EMPTY_COUNTS },
		},
		jobs: [],
		stepsByJob: new Map(),
		hiddenByJob: new Map(),
	};
}

export function deriveLivingRun(
	nodes: readonly LivingNode[],
	nowMs: number,
	edges: readonly LivingEdge[] = NO_EDGES,
): LivingRun {
	const ix = buildIndex(nodes, edges);
	if (ix.agents.length === 0) return emptyRun();
	const jobs: JobItem[] = [];
	const stepsByJob = new Map<string, StepItem[]>();
	const hiddenByJob = new Map<string, number>();
	const counts = { ...EMPTY_COUNTS };
	let overall: JobStatus | null = null;
	let first = Infinity;
	let last = -Infinity;
	const hasEdges = edges.length > 0;
	const collected = markShared(ix.agents.map((agent) => collectSteps(agent, ix, hasEdges)));
	for (let i = 0; i < ix.agents.length; i++) {
		const agent = ix.agents[i] as LivingNode;
		const all = collected[i] as StepItem[];
		const status = jobStatusOf(agent, all, nowMs);
		jobs.push({
			id: agent.id,
			label: agent.label,
			status,
			durationMs: Math.max(0, agent.lastSeenMs - agent.firstSeenMs),
			...(agent.host !== undefined ? { group: agent.host } : {}),
		});
		const cap = capOf(all);
		stepsByJob.set(agent.id, all.length > cap ? all.slice(0, cap) : all);
		if (all.length > cap) hiddenByJob.set(agent.id, all.length - cap);
		bumpCount(counts, status);
		overall = overall === null ? status : worseOf(overall, status);
		if (agent.firstSeenMs < first) first = agent.firstSeenMs;
		if (agent.lastSeenMs > last) last = agent.lastSeenMs;
	}
	return {
		header: {
			title: titleOf(nodes),
			trigger: triggerOf(ix.agents),
			status: overall ?? "neutral",
			durationMs: Math.max(0, last - first),
			counts,
		},
		jobs,
		stepsByJob,
		hiddenByJob,
	};
}

export type LivingRunMemo = (
	nodes: readonly LivingNode[],
	edges: readonly LivingEdge[],
	nowMs: number,
) => LivingRun;

export function createLivingRunMemo(): LivingRunMemo {
	let lastNodes: readonly LivingNode[] | null = null;
	let lastEdges: readonly LivingEdge[] | null = null;
	let lastBucket = Number.NaN;
	let lastRun: LivingRun | null = null;
	return (nodes, edges, nowMs) => {
		const bucket = Math.floor(nowMs / RUN_MEMO_BUCKET_MS);
		if (lastRun && nodes === lastNodes && edges === lastEdges && bucket === lastBucket) {
			return lastRun;
		}
		lastNodes = nodes;
		lastEdges = edges;
		lastBucket = bucket;
		lastRun = deriveLivingRun(nodes, nowMs, edges);
		return lastRun;
	};
}

export function jobIdOfNode(run: LivingRun, nodeId: string, preferJobId?: string | null): string | null {
	if (run.stepsByJob.has(nodeId)) return nodeId;
	if (preferJobId && run.stepsByJob.get(preferJobId)?.some((s) => s.nodeId === nodeId)) {
		return preferJobId;
	}
	for (const [jobId, steps] of run.stepsByJob) {
		if (steps.some((s) => s.nodeId === nodeId)) return jobId;
	}
	return null;
}
