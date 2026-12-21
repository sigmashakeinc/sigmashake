import type { Decision } from "../../../core/types";
import type { EvalBurst } from "../../../core/eval-burst";
import { isInternalTool } from "../../../lib/tool-explainer";
import { burstSelectionId } from "../selection";
import { agentDisplayLabel, sessionKeyOf } from "../types";

export function isHookNoiseSession(
	sessionKey: string,
	bursts: readonly EvalBurst[],
): boolean {
	if (!sessionKey.endsWith(":solo")) return false;
	let saw = false;
	for (const b of bursts) {
		if (isInternalTool(b.tool)) continue;
		if (sessionKeyOf(b) !== sessionKey) continue;
		saw = true;
		if (b.tool !== "Bash") return false;
	}
	return saw;
}

export type LivingNodeKind = "agent" | "tool" | "fs" | "net" | "rule" | "host";

export type LivingGraphMode = "layered" | "organic";

export type LivingTreeRole = "repo" | "dir" | "file";

export interface LivingNode {
	id: string;
	kind: LivingNodeKind;
	label: string;
	parentId?: string | undefined;
	depth?: number | undefined;
	heat: number;
	count: number;
	firstSeenMs: number;
	lastSeenMs: number;
	lastDecision?: Decision | undefined;
	lastBurstKey?: string | undefined;
	sessionKey?: string | undefined;
	host?: string | undefined;
	os?: string | undefined;
	harness?: string | undefined;
	tree?: LivingTreeRole | undefined;
	project?: string | undefined;
	path?: string | undefined;
	dormant?: boolean | undefined;
	linesAdded?: number | undefined;
	linesRemoved?: number | undefined;
	meta?: Record<string, string> | undefined;
	model?: string | undefined;
}

export type LivingNodeInit = Pick<
	LivingNode,
	"id" | "kind" | "label" | "heat" | "count" | "firstSeenMs" | "lastSeenMs"
> &
	Partial<Omit<LivingNode, "id" | "kind" | "label" | "heat" | "count" | "firstSeenMs" | "lastSeenMs">>;

export function createLivingNode(init: LivingNodeInit): LivingNode {
	return {
		id: init.id,
		kind: init.kind,
		label: init.label,
		parentId: init.parentId,
		depth: init.depth,
		heat: init.heat,
		count: init.count,
		firstSeenMs: init.firstSeenMs,
		lastSeenMs: init.lastSeenMs,
		lastDecision: init.lastDecision,
		lastBurstKey: init.lastBurstKey,
		sessionKey: init.sessionKey,
		host: init.host,
		os: init.os,
		harness: init.harness,
		tree: init.tree,
		project: init.project,
		path: init.path,
		dormant: init.dormant,
		linesAdded: init.linesAdded,
		linesRemoved: init.linesRemoved,
		meta: init.meta,
		model: init.model,
	};
}

export type LivingEdgeKind = "call" | "touch" | "reach" | "governs" | "contains";

export interface LivingEdge {
	id: string;
	from: string;
	to: string;
	kind: LivingEdgeKind;
	weight: number;
	lastSeenMs: number;
}

export interface SpawnEvent {
	atMs: number;
	path: string[];
	decision: Decision;
	hue?: number;
	sessionKey: string;
	host?: string;
	os?: string;
	harness?: string;
}

export interface LivingGraphCaps {
	agents: number;
	tools: number;
	fs: number;
	net: number;
	rules: number;
	hosts: number;
	total: number;
	filesPerDir: number;
	staleMs: number;
	repos: number;
	treeNodes: number;
	treeDepth: number;
}

export const DEFAULT_LIVING_CAPS: Readonly<LivingGraphCaps> = Object.freeze({
	agents: 12,
	tools: 24,
	fs: 80,
	net: 24,
	rules: 12,
	hosts: 8,
	total: 160,
	filesPerDir: 24,
	staleMs: 10 * 60_000,
	repos: 6,
	treeNodes: 3000,
	treeDepth: 6,
});

export const BUBBLE_LINGER_MS = 4_000;

export const LINE_DELTA_RING_MAX = 256;

export const SEEN_BURST_KEYS_MAX = 8192;

const SEEN_BURST_PURGE_EVERY_MS = 1_000;

export const DEFAULT_STATS_FILE_LIMIT = 12;

export const EDITOR_TOOLS: ReadonlySet<string> = new Set([
	"Edit",
	"Write",
	"MultiEdit",
	"NotebookEdit",
]);

export interface LineDeltaEvent {
	readonly fileId: string;
	readonly path: string;
	readonly added: number;
	readonly removed: number;
	readonly atMs: number;
	readonly agentKey: string;
}

export interface AgentExpression {
	readonly agentId: string;
	readonly sessionKey: string;
	readonly tool: string;
	readonly toolLabel: string;
	readonly decision: Decision;
	readonly targetId?: string;
	readonly sinceMs: number;
	readonly activeUntilMs: number;
	readonly host: string;
	readonly os?: string;
	readonly harness?: string;
}

export interface LivingToolStat {
	readonly tool: string;
	readonly count: number;
	readonly blocks: number;
}

export interface LivingFileStat {
	readonly fileId: string;
	readonly path: string;
	readonly touches: number;
	readonly added: number;
	readonly removed: number;
}

export interface LivingModelMix {
	readonly grok45: number;
	readonly grok46: number;
	readonly other: number;
	readonly unknown: number;
}

export interface LivingStats {
	readonly tools: readonly LivingToolStat[];
	readonly files: readonly LivingFileStat[];
	readonly totals: {
		readonly calls: number;
		readonly added: number;
		readonly removed: number;
		readonly blocks: number;
	};
	readonly models: LivingModelMix;
}

export interface SeedTreeResult {
	readonly repoId: string;
	readonly files: number;
	readonly dirs: number;
	readonly truncated: boolean;
}

export interface LivingGraphModelOpts extends Partial<LivingGraphCaps> {
	mode?: LivingGraphMode;
}

export const MAX_EXTRACT_TARGETS = 4;

const DELEGATED_MODEL_TOOLS = new Set(["task", "agent", "spawn_subagent"]);

const DELEGATED_MODEL_ID_MAX = 64;

export function delegatedModelOf(
	burst: Pick<EvalBurst, "model" | "tool" | "input_preview">,
): string | undefined {
	const direct = burst.model?.trim();
	if (direct) return direct;
	const tool = burst.tool?.toLowerCase();
	if (!tool || !DELEGATED_MODEL_TOOLS.has(tool)) return undefined;
	const preview = burst.input_preview;
	if (!preview) return undefined;
	try {
		return modelFromJson(JSON.parse(preview));
	} catch {
	}
	return undefined;
}

function modelFromJson(parsed: unknown): string | undefined {
	if (
		!parsed ||
		typeof parsed !== "object" ||
		Array.isArray(parsed) ||
		!("model" in parsed)
	) {
		return undefined;
	}
	const raw = (parsed as {model?: unknown}).model;
	if (typeof raw !== "string") return undefined;
	const m = raw.trim();
	if (!m || m.length > DELEGATED_MODEL_ID_MAX) return undefined;
	if (/[\s\n\r]/.test(m)) return undefined;
	return m;
}

export function classifyDelegatedModel(
	model: string | undefined,
): keyof LivingModelMix {
	if (!model) return "unknown";
	if (model.includes("grok-4.5")) return "grok45";
	if (model.includes("grok-4.6")) return "grok46";
	return "other";
}

export const MAX_HOST_CAP_SCALE = 3;

const FS_MAX_DIR_DEPTH = 3;

const HEAT_HALF_LIFE_MS = 4_000;
const HEAT_FLOOR = 0.02;
const HEAT_SPAWN = 0.55;
const HEAT_BUMP = 0.4;

const DECISION_HUE: Readonly<Record<Decision, number>> = Object.freeze({
	allow: 142,
	block: 4,
	ask: 38,
	log: 217,
	force: 271,
	shadow: 220,
});

export function decisionHue(decision: Decision): number {
	return DECISION_HUE[decision] ?? 0;
}

const ARG_PATH_KEYS = ["file_path", "path", "notebook_path", "cwd"] as const;

function jsonStringKeyRe(key: string): RegExp {
	return new RegExp(`"${key}"\\s*:\\s*"([^"]*)"`);
}

const URL_RE = /https?:\/\/[^\s"')]+/g;
const WIN_PATH_RE = /[A-Za-z]:\\(?:[^\s"'\\]+\\)*[^\s"'\\]*/g;
const HOME_PATH_RE = /~\/[\w.@+/-]*/g;
const ABS_POSIX_RE = /\/[\w.@+~-]+(?:\/[\w.@+~-]+)+/g;
const REL_PATH_RE = /(?:\.\/[\w./-]+|[A-Za-z_][\w-]*(?:\/[\w.-]+)+)/g;
const BARE_HOST_PORT_RE =
	/\b(?:[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+[a-zA-Z]{2,}:\d{2,5}\b/g;

function hostFromUrl(raw: string): string | null {
	try {
		const u = new URL(raw);
		if (!u.hostname) return null;
		return u.port ? `${u.hostname}:${u.port}` : u.hostname;
	} catch {
		const m = raw.match(/^[a-z][\w+.-]*:\/\/([^/\s:]+)(?::(\d+))?/i);
		if (!m?.[1]) return null;
		return m[2] ? `${m[1]}:${m[2]}` : m[1];
	}
}

function dropTruncationTail(preview: string): string {
	let scan = preview;
	const ellipsisIdx = scan.indexOf("\u2026");
	if (ellipsisIdx >= 0) {
		scan = scan.slice(0, ellipsisIdx);
		const cut = Math.max(
			scan.lastIndexOf(" "),
			scan.lastIndexOf('"'),
			scan.lastIndexOf(","),
			scan.lastIndexOf("/"),
		);
		if (cut > 0) scan = scan.slice(0, cut);
	}
	return scan;
}

class TargetCollector {
	readonly paths: string[] = [];
	readonly hosts: string[] = [];

	private budgetLeft(): boolean {
		return this.paths.length + this.hosts.length < MAX_EXTRACT_TARGETS;
	}

	private static isUsable(v: string): boolean {
		return v.length > 0 && !v.includes("***") && !v.includes("\u2026");
	}

	pushPath(raw: string): void {
		if (!this.budgetLeft()) return;
		const v = raw.trim();
		if (!TargetCollector.isUsable(v) || this.paths.includes(v)) return;
		this.paths.push(v);
	}

	pushHost(raw: string): void {
		if (!this.budgetLeft()) return;
		const v = raw.trim();
		if (!TargetCollector.isUsable(v) || this.hosts.includes(v)) return;
		this.hosts.push(v);
	}
}

function collectKeyedTargets(scan: string, c: TargetCollector): void {
	for (const key of ARG_PATH_KEYS) {
		const m = scan.match(jsonStringKeyRe(key));
		if (m?.[1]) c.pushPath(m[1].replace(/\\\\/g, "\\"));
	}
	const urlKeyMatch = scan.match(jsonStringKeyRe("url"));
	if (urlKeyMatch?.[1]) {
		const host = hostFromUrl(urlKeyMatch[1]);
		if (host) c.pushHost(host);
	}
}

function pushAndBlankPaths(text: string, re: RegExp, c: TargetCollector): string {
	let out = text;
	for (const m of text.matchAll(re)) {
		c.pushPath(m[0]);
		out = out.replace(m[0], " ".repeat(m[0].length));
	}
	return out;
}

function collectScannedTargets(scan: string, tool: string, c: TargetCollector): void {
	let scanForPaths = scan;
	for (const m of scan.matchAll(URL_RE)) {
		const host = hostFromUrl(m[0]);
		if (host) c.pushHost(host);
		scanForPaths = scanForPaths.replace(m[0], " ".repeat(m[0].length));
	}
	scanForPaths = scanForPaths.replace(/\\\\/g, "\\");
	scanForPaths = pushAndBlankPaths(scanForPaths, WIN_PATH_RE, c);
	scanForPaths = pushAndBlankPaths(scanForPaths, HOME_PATH_RE, c);
	scanForPaths = pushAndBlankPaths(scanForPaths, ABS_POSIX_RE, c);
	for (const m of scanForPaths.matchAll(REL_PATH_RE)) c.pushPath(m[0]);

	if (tool === "Bash") {
		for (const m of scanForPaths.matchAll(BARE_HOST_PORT_RE)) c.pushHost(m[0]);
	}
}

export function extractTargets(
	preview: string | undefined,
	tool: string,
): { paths: string[]; hosts: string[] } {
	const c = new TargetCollector();
	if (!preview) return { paths: c.paths, hosts: c.hosts };

	const scan = dropTruncationTail(preview);
	collectKeyedTargets(scan, c);
	collectScannedTargets(scan, tool, c);
	return { paths: c.paths, hosts: c.hosts };
}

const FS_TOOLS = new Set([
	"Read",
	"Glob",
	"Grep",
	"Edit",
	"Write",
	"MultiEdit",
	"NotebookEdit",
]);
const NET_TOOLS = new Set(["WebFetch", "WebSearch"]);
const NET_TOOL_RE = /^(curl|wget|fetch)$/i;

type ToolFamily = "fs" | "net" | "both" | "mcp" | "other";

function toolFamily(tool: string): ToolFamily {
	if (tool.startsWith("mcp__")) return "mcp";
	if (tool === "Bash") return "both";
	if (FS_TOOLS.has(tool)) return "fs";
	if (NET_TOOLS.has(tool) || NET_TOOL_RE.test(tool)) return "net";
	return "other";
}

function shortToolLabel(tool: string): string {
	if (!tool.startsWith("mcp__")) return tool;
	const parts = tool.split("__").filter(Boolean);
	if (parts.length >= 3) return `${parts[1]}:${parts.slice(2).join("_")}`;
	if (parts.length === 2) return parts[1] ?? tool;
	return tool;
}

function agentNodeId(sessionKey: string): string {
	return `agent:${sessionKey}`;
}
export function hostNodeId(host: string): string {
	return `host:${host}`;
}
export function toolNodeId(host: string, tool: string): string {
	return `tool:${host}/${tool}`;
}
export function netNodeId(host: string, remote: string): string {
	return `net:${host}/${remote}`;
}
export function ruleNodeId(host: string, ruleId: string): string {
	return `rule:${host}/${ruleId}`;
}
export function fsRootNodeId(host: string): string {
	return `fs:${host}/`;
}
export function fsNodeId(host: string, relPath: string): string {
	return `fs:${host}/${relPath}`;
}
export function repoNodeId(projectId: string): string {
	return `repo:${projectId}`;
}
export function treeNodeId(projectId: string, relPath: string): string {
	return `fs:${projectId}/${relPath}`;
}
export function otherProjectId(host: string): string {
	return `other@${host}`;
}
function edgeId(kind: LivingEdgeKind, from: string, to: string): string {
	return `${kind}:${from}->${to}`;
}

function splitPathSegments(p: string): string[] {
	return p
		.replace(/\\/g, "/")
		.split("/")
		.filter((s) => s.length > 0 && s !== ".");
}

const FILE_EXT_RE = /\.[A-Za-z0-9]{1,8}$/;

const BARE_FILENAME_RE = /^[\w@+-]*[A-Za-z][\w@+.-]*\.[A-Za-z][A-Za-z0-9]{0,7}$/;

function extractBareFilenames(preview: string | undefined): string[] {
	if (!preview) return [];
	const out: string[] = [];
	for (const token of preview.split(/[^\w.@+/\\-]+/)) {
		if (out.length >= MAX_EXTRACT_TARGETS) break;
		if (token.includes("/") || token.includes("\\")) continue;
		if (!BARE_FILENAME_RE.test(token)) continue;
		if (out.includes(token)) continue;
		out.push(token);
	}
	return out;
}

const SEEDED_META_KEY = "seeded";

const STATS_REBUILD_INTERVAL_MS = 1_000;

function commonSuffixLength(a: readonly string[], b: readonly string[]): number {
	let n = 0;
	while (
		n < a.length &&
		n < b.length &&
		a[a.length - 1 - n] === b[b.length - 1 - n]
	) {
		n++;
	}
	return n;
}

function isSegmentPrefix(
	prefix: readonly string[],
	segments: readonly string[],
): boolean {
	if (prefix.length === 0 || prefix.length > segments.length) return false;
	for (let i = 0; i < prefix.length; i++) {
		if (prefix[i] !== segments[i]) return false;
	}
	return true;
}

interface RepoState {
	projectId: string;
	label: string;
	rootSegments: string[];
	nodeId: string;
	host?: string;
	files: number;
	dirs: number;
}

interface TreeFileRef {
	projectId: string;
	relPath: string;
	fileId: string;
	lowerSegments: string[];
}

interface MutableExpression {
	agentId: string;
	sessionKey: string;
	tool: string;
	toolLabel: string;
	decision: Decision;
	targetId?: string | undefined;
	sinceMs: number;
	activeUntilMs: number;
	host: string;
	os?: string | undefined;
	harness?: string | undefined;
}

interface ToolStatEntry {
	count: number;
	blocks: number;
	lastMs: number;
}

interface FileStatEntry {
	path: string;
	touches: number;
	added: number;
	removed: number;
	lastMs: number;
}

type BurstEnvelope = EvalBurst & {
	host?: string;
	os?: string;
	lines_added?: number;
	lines_removed?: number;
};

interface LayeredBurstCtx {
	sessionKey: string;
	burstKey: string;
	originHost: string;
	nowMs: number;
	hookNoise: boolean;
}

function osField(b: BurstEnvelope): { os?: string } {
	return b.os !== undefined ? { os: b.os } : {};
}

function makeSpawn(
	b: BurstEnvelope,
	ctx: LayeredBurstCtx,
	path: string[],
): SpawnEvent {
	return {
		atMs: b.ts_ms,
		path,
		decision: b.decision,
		hue: decisionHue(b.decision),
		sessionKey: ctx.sessionKey,
		host: ctx.originHost,
		...osField(b),
		harness: b.client,
	};
}

function isStaleExempt(n: LivingNode): boolean {
	if (n.dormant) return true;
	if (n.tree === "repo") return true;
	return n.tree !== undefined && n.meta?.[SEEDED_META_KEY] === "1";
}

function burstKeyField(burstKey: string | undefined): { lastBurstKey?: string } {
	return burstKey !== undefined ? { lastBurstKey: burstKey } : {};
}

interface TouchNodeOpts {
	parentId?: string;
	depth?: number;
	sessionKey?: string;
	lastDecision?: Decision;
	lastBurstKey?: string;
	meta?: Record<string, string>;
	host?: string;
	os?: string;
	harness?: string;
	model?: string;
}

function refreshNodeFields(existing: LivingNode, o: TouchNodeOpts): void {
	if (o.lastDecision) existing.lastDecision = o.lastDecision;
	if (o.lastBurstKey) existing.lastBurstKey = o.lastBurstKey;
	if (o.sessionKey && !existing.sessionKey) existing.sessionKey = o.sessionKey;
	refreshNodeOrigin(existing, o);
}

function refreshNodeOrigin(existing: LivingNode, o: TouchNodeOpts): void {
	if (o.host) existing.host = o.host;
	if (o.os) existing.os = o.os;
	if (o.harness) existing.harness = o.harness;
	if (o.model) existing.model = o.model;
	if (o.meta) existing.meta = { ...(existing.meta ?? {}), ...o.meta };
}

function olderOf(
	current: LivingNode | undefined,
	n: LivingNode,
): LivingNode {
	return current === undefined || olderThan(n, current) ? n : current;
}

function isChildlessTreeNode(n: LivingNode, hasChild: ReadonlySet<string>): boolean {
	if (n.tree !== "dir" && n.tree !== "file") return false;
	return !hasChild.has(n.id);
}

export class LivingGraphModel {
	private readonly caps: LivingGraphCaps;
	private readonly nodesMap = new Map<string, LivingNode>();
	private readonly edgesMap = new Map<string, LivingEdge>();
	private readonly kindCounts = new Map<LivingNodeKind, number>();
	private readonly seenBurstKeys = new Map<string, number>();
	private burstPurgeAtMs = Number.NEGATIVE_INFINITY;
	private readonly dirFileCounts = new Map<string, number>();

	private readonly fsRootByHost = new Map<string, string[]>();

	private nodesCache: readonly LivingNode[] | null = null;
	private edgesCache: readonly LivingEdge[] | null = null;

	private graphMode: LivingGraphMode;
	private readonly seeds = new Map<
		string,
		{ label: string; files: readonly string[]; atMs: number; root?: string }
	>();
	private readonly repos = new Map<string, RepoState>();
	private readonly fileIndex = new Map<string, TreeFileRef[]>();
	private treeNodeCount = 0;
	private readonly expressions = new Map<string, MutableExpression>();
	private lineDeltas: LineDeltaEvent[] = [];
	private readonly toolStats = new Map<string, ToolStatEntry>();
	private readonly fileStats = new Map<string, FileStatEntry>();
	private statsCache: LivingStats | null = null;
	private statsCacheBucket = -1;
	private statsCacheLimit = -1;

	constructor(opts?: LivingGraphModelOpts) {
		const { mode, ...capOverrides } = opts ?? {};
		this.caps = { ...DEFAULT_LIVING_CAPS, ...capOverrides };
		this.graphMode = mode ?? "layered";
	}

	mode(): LivingGraphMode {
		return this.graphMode;
	}

	setMode(mode: LivingGraphMode): void {
		if (mode === this.graphMode) return;
		this.graphMode = mode;
		this.reset();
	}

	nodes(): readonly LivingNode[] {
		if (!this.nodesCache) this.nodesCache = Array.from(this.nodesMap.values());
		return this.nodesCache;
	}

	edges(): readonly LivingEdge[] {
		if (!this.edgesCache) this.edgesCache = Array.from(this.edgesMap.values());
		return this.edgesCache;
	}

	nodeById(id: string): LivingNode | undefined {
		return this.nodesMap.get(id);
	}

	ingest(bursts: readonly EvalBurst[], nowMs: number): SpawnEvent[] {
		const spawns: SpawnEvent[] = [];
		const noiseCache = new Map<string, boolean>();
		const sessionIsNoise = (key: string): boolean => {
			const cached = noiseCache.get(key);
			if (cached !== undefined) return cached;
			const next = isHookNoiseSession(key, bursts);
			noiseCache.set(key, next);
			return next;
		};
		for (const b of bursts) {
			if (isInternalTool(b.tool)) continue;
			const sessionKey = sessionKeyOf(b);
			if (!this.markBurstSeen(b, sessionKey)) continue;
			const burstKey = burstSelectionId(b);
			const envelope = b as BurstEnvelope;
			const originHost = envelope.host ?? "local";
			const hookNoise = sessionIsNoise(sessionKey);

			if (this.graphMode === "organic") {
				this.ingestOrganicBurst(
					envelope,
					sessionKey,
					burstKey,
					originHost,
					nowMs,
					spawns,
					hookNoise,
				);
				continue;
			}
			this.ingestLayeredBurst(
				envelope,
				{ sessionKey, burstKey, originHost, nowMs, hookNoise },
				spawns,
			);
		}
		return spawns;
	}

	private markBurstSeen(b: EvalBurst, sessionKey: string): boolean {
		const dedupeKey = b.audit_id ?? `${b.ts_ms}:${b.tool}:${sessionKey}`;
		if (this.seenBurstKeys.has(dedupeKey)) return false;
		this.seenBurstKeys.set(dedupeKey, b.ts_ms);
		if (this.seenBurstKeys.size > SEEN_BURST_KEYS_MAX) {
			for (const oldest of this.seenBurstKeys.keys()) {
				this.seenBurstKeys.delete(oldest);
				break;
			}
		}
		return true;
	}

	private ingestLayeredBurst(
		b: BurstEnvelope,
		ctx: LayeredBurstCtx,
		spawns: SpawnEvent[],
	): void {
		const { sessionKey, burstKey, originHost, nowMs, hookNoise } = ctx;
		const hostNode = this.touchNode(
			hostNodeId(originHost),
			"host",
			originHost,
			nowMs,
			{
				host: originHost,
				...osField(b),
				lastDecision: b.decision,
				lastBurstKey: burstKey,
			},
		);

		const agent = hookNoise ? null : this.touchAgentNode(b, ctx);
		const tool = this.touchNode(
			toolNodeId(originHost, b.tool),
			"tool",
			shortToolLabel(b.tool),
			nowMs,
			{
				sessionKey,
				lastDecision: b.decision,
				lastBurstKey: burstKey,
				host: originHost,
			},
		);
		if (agent) this.touchEdge("call", agent.id, tool.id, nowMs);
		this.touchEdge("contains", hostNode.id, tool.id, nowMs);

		const ruleNode = this.touchRuleNode(b, ctx, hostNode, tool);
		const targetNodeIds = this.touchTargetNodes(b, ctx, hostNode, tool);

		if (!agent) return;
		const lastId = ruleNode ? [ruleNode.id] : targetNodeIds;
		if (lastId.length === 0) {
			spawns.push(makeSpawn(b, ctx, [agent.id, tool.id]));
			return;
		}
		for (const targetId of lastId) {
			spawns.push(makeSpawn(b, ctx, [agent.id, tool.id, targetId]));
		}
	}

	private touchAgentNode(b: BurstEnvelope, ctx: LayeredBurstCtx): LivingNode {
		const { sessionKey, burstKey, originHost, nowMs } = ctx;
		const delegatedModel = delegatedModelOf(b);
		return this.touchNode(
			agentNodeId(sessionKey),
			"agent",
			agentDisplayLabel(sessionKey),
			nowMs,
			{
				sessionKey,
				lastDecision: b.decision,
				lastBurstKey: burstKey,
				host: originHost,
				...osField(b),
				harness: b.client,
				...(delegatedModel !== undefined ? { model: delegatedModel } : {}),
			},
		);
	}

	private touchRuleNode(
		b: BurstEnvelope,
		ctx: LayeredBurstCtx,
		hostNode: LivingNode,
		tool: LivingNode,
	): LivingNode | null {
		if (b.decision === "allow" || !b.rule_id) return null;
		const { burstKey, originHost, nowMs } = ctx;
		const ruleNode = this.touchNode(
			ruleNodeId(originHost, b.rule_id),
			"rule",
			b.rule_id,
			nowMs,
			{
				lastDecision: b.decision,
				lastBurstKey: burstKey,
				host: originHost,
			},
		);
		this.touchEdge("contains", hostNode.id, ruleNode.id, nowMs);
		this.touchEdge("governs", tool.id, ruleNode.id, nowMs);
		return ruleNode;
	}

	private touchTargetNodes(
		b: BurstEnvelope,
		ctx: LayeredBurstCtx,
		hostNode: LivingNode,
		tool: LivingNode,
	): string[] {
		const { burstKey, originHost, nowMs } = ctx;
		const targetNodeIds: string[] = [];
		const family = toolFamily(b.tool);
		if (family === "other") return targetNodeIds;
		const { paths, hosts } = extractTargets(b.input_preview, b.tool);
		if (family !== "net") {
			for (const p of paths) {
				const fsNode = this.touchFsPath(
					originHost,
					hostNode.id,
					p,
					nowMs,
					b.decision,
					burstKey,
				);
				if (fsNode) {
					this.touchEdge("touch", tool.id, fsNode.id, nowMs);
					targetNodeIds.push(fsNode.id);
				}
			}
		}
		if (family !== "fs") {
			for (const h of hosts) {
				const netNode = this.touchNode(
					netNodeId(originHost, h),
					"net",
					h,
					nowMs,
					{
						lastDecision: b.decision,
						lastBurstKey: burstKey,
						host: originHost,
					},
				);
				this.touchEdge("contains", hostNode.id, netNode.id, nowMs);
				this.touchEdge("reach", tool.id, netNode.id, nowMs);
				targetNodeIds.push(netNode.id);
			}
		}
		return targetNodeIds;
	}

	reconcileLiveAgents(presentBurstKeys: ReadonlySet<string>): boolean {
		const drop: string[] = [];
		for (const n of this.nodesMap.values()) {
			if (n.kind !== "agent") continue;
			if (!n.lastBurstKey || !presentBurstKeys.has(n.lastBurstKey)) {
				drop.push(n.id);
			}
		}
		if (drop.length === 0) return false;
		for (const id of drop) {
			this.expressions.delete(id);
			this.evictNode(id);
		}
		return true;
	}

	tick(nowMs: number): void {
		this.decayHeat(nowMs);

		const staleThreshold = nowMs - this.caps.staleMs;
		const staleIds: string[] = [];
		for (const n of this.nodesMap.values()) {
			if (isStaleExempt(n)) continue;
			if (n.lastSeenMs < staleThreshold) staleIds.push(n.id);
		}
		for (const id of staleIds) this.evictNode(id);

		for (const [id, exp] of this.expressions) {
			if (nowMs > exp.activeUntilMs && !this.nodesMap.has(id)) {
				this.expressions.delete(id);
			}
		}

		this.purgeSeenBursts(nowMs);
	}

	private decayHeat(nowMs: number): void {
		for (const n of this.nodesMap.values()) {
			const idleMs = Math.max(0, nowMs - n.lastSeenMs);
			const decayed =
				n.heat > 0
					? n.heat * Math.pow(0.5, idleMs / HEAT_HALF_LIFE_MS)
					: 0;
			n.heat = decayed < HEAT_FLOOR ? 0 : decayed;
		}
	}

	private purgeSeenBursts(nowMs: number): void {
		const due =
			nowMs - this.burstPurgeAtMs >= SEEN_BURST_PURGE_EVERY_MS ||
			nowMs < this.burstPurgeAtMs;
		if (!due) return;
		this.burstPurgeAtMs = nowMs;
		const burstStaleThreshold = nowMs - this.caps.staleMs;
		for (const [key, ts] of this.seenBurstKeys) {
			if (ts < burstStaleThreshold) this.seenBurstKeys.delete(key);
		}
		this.pruneStats(nowMs);
	}

	private pruneStats(nowMs: number): void {
		const cutoff = nowMs - this.caps.staleMs;
		for (const [tool, s] of this.toolStats) {
			if (s.lastMs < cutoff) this.toolStats.delete(tool);
		}
		for (const [fileId, s] of this.fileStats) {
			if (s.lastMs < cutoff) this.fileStats.delete(fileId);
		}
	}

	reset(opts?: { dropSeeds?: boolean }): void {
		this.nodesMap.clear();
		this.edgesMap.clear();
		this.kindCounts.clear();
		this.seenBurstKeys.clear();
		this.burstPurgeAtMs = Number.NEGATIVE_INFINITY;
		this.dirFileCounts.clear();
		this.fsRootByHost.clear();
		this.repos.clear();
		this.fileIndex.clear();
		this.treeNodeCount = 0;
		this.expressions.clear();
		this.lineDeltas = [];
		this.toolStats.clear();
		this.fileStats.clear();
		this.statsCache = null;
		this.statsCacheBucket = -1;
		this.statsCacheLimit = -1;
		if (opts?.dropSeeds) this.seeds.clear();
		this.markDirty();
		if (this.graphMode === "organic" && this.seeds.size > 0) {
			for (const [projectId, spec] of Array.from(this.seeds)) {
				this.materialiseSeed(projectId, spec);
			}
		}
	}

	private markDirty(): void {
		this.nodesCache = null;
		this.edgesCache = null;
	}

	private kindCount(kind: LivingNodeKind): number {
		return this.kindCounts.get(kind) ?? 0;
	}

	private touchNode(
		id: string,
		kind: LivingNodeKind,
		label: string,
		nowMs: number,
		opts?: TouchNodeOpts,
	): LivingNode {
		const existing = this.nodesMap.get(id);
		if (existing) {
			existing.count += 1;
			existing.lastSeenMs = nowMs;
			existing.heat = Math.min(1, existing.heat + HEAT_BUMP);
			refreshNodeFields(existing, opts ?? {});
			return existing;
		}

		this.enforceKindCap(kind);
		const o = opts ?? {};
		const node = createLivingNode({
			id,
			kind,
			label,
			heat: HEAT_SPAWN,
			count: 1,
			firstSeenMs: nowMs,
			lastSeenMs: nowMs,
			parentId: o.parentId,
			depth: o.depth,
			sessionKey: o.sessionKey,
			lastDecision: o.lastDecision,
			lastBurstKey: o.lastBurstKey,
			host: o.host,
			os: o.os,
			harness: o.harness,
			model: o.model,
			meta: o.meta,
		});

		this.nodesMap.set(id, node);
		this.kindCounts.set(kind, this.kindCount(kind) + 1);
		this.markDirty();
		this.enforceTotalCap();
		return node;
	}

	private touchEdge(
		kind: LivingEdgeKind,
		from: string,
		to: string,
		nowMs: number,
	): void {
		const id = edgeId(kind, from, to);
		const existing = this.edgesMap.get(id);
		if (existing) {
			existing.weight += 1;
			existing.lastSeenMs = nowMs;
			return;
		}
		this.edgesMap.set(id, { id, from, to, kind, weight: 1, lastSeenMs: nowMs });
		this.markDirty();
	}

	private removeEdgesTouching(nodeId: string): void {
		let removedAny = false;
		for (const [id, e] of this.edgesMap) {
			if (e.from === nodeId || e.to === nodeId) {
				this.edgesMap.delete(id);
				removedAny = true;
			}
		}
		if (removedAny) this.markDirty();
	}

	private evictNode(id: string): void {
		const n = this.nodesMap.get(id);
		if (!n) return;
		if (n.kind === "host" && n.host !== undefined) this.evictHostSubtree(n.host);
		if (n.kind === "fs") this.evictFsChildren(n);
		this.releaseTreeBookkeeping(n);
		this.nodesMap.delete(id);
		this.kindCounts.set(n.kind, Math.max(0, this.kindCount(n.kind) - 1));
		this.removeEdgesTouching(id);
		this.markDirty();
	}

	private evictHostSubtree(host: string): void {
		const owned: string[] = [];
		for (const other of this.nodesMap.values()) {
			if (other.kind === "host" || other.kind === "agent") continue;
			if (other.host === host) owned.push(other.id);
		}
		for (const ownedId of owned) this.evictNode(ownedId);
	}

	private evictFsChildren(n: LivingNode): void {
		const children: string[] = [];
		for (const other of this.nodesMap.values()) {
			if (other.parentId === n.id) children.push(other.id);
		}
		for (const childId of children) this.evictNode(childId);
		this.dirFileCounts.delete(n.id);
		const dirKey = n.meta?.["dirKey"];
		if (!dirKey) return;
		const cur = this.dirFileCounts.get(dirKey);
		if (cur === undefined) return;
		if (cur > 1) this.dirFileCounts.set(dirKey, cur - 1);
		else this.dirFileCounts.delete(dirKey);
	}

	private releaseTreeBookkeeping(n: LivingNode): void {
		if (n.tree === "dir" || n.tree === "file") {
			this.treeNodeCount = Math.max(0, this.treeNodeCount - 1);
			const repo = n.project ? this.repos.get(n.project) : undefined;
			if (repo) {
				if (n.tree === "file") repo.files = Math.max(0, repo.files - 1);
				else repo.dirs = Math.max(0, repo.dirs - 1);
			}
			if (n.tree === "file") this.unindexTreeFile(n);
		} else if (n.tree === "repo" && n.project) {
			this.repos.delete(n.project);
		}
	}

	private enforceKindCap(kind: LivingNodeKind): void {
		const cap = this.capFor(kind);
		if (this.liveKindCount(kind) < cap) return;
		let lruId: string | null = null;
		let lruTs = Infinity;
		for (const n of this.nodesMap.values()) {
			if (n.kind !== kind || n.tree !== undefined) continue;
			if (n.lastSeenMs < lruTs) {
				lruTs = n.lastSeenMs;
				lruId = n.id;
			}
		}
		if (lruId) this.evictNode(lruId);
	}

	private liveKindCount(kind: LivingNodeKind): number {
		if (kind !== "fs") return this.kindCount(kind);
		return Math.max(
			0,
			this.kindCount("fs") - this.treeNodeCount - this.repos.size,
		);
	}

	private hostCapScale(): number {
		return Math.min(MAX_HOST_CAP_SCALE, Math.max(1, this.kindCount("host")));
	}

	private enforceTotalCap(): void {
		const total = this.caps.total * this.hostCapScale();
		const treeNodes = this.treeNodeCount + this.repos.size;
		while (this.nodesMap.size - treeNodes > total) {
			let lruId: string | null = null;
			let lruTs = Infinity;
			for (const n of this.nodesMap.values()) {
				if (n.tree !== undefined) continue;
				if (n.lastSeenMs < lruTs) {
					lruTs = n.lastSeenMs;
					lruId = n.id;
				}
			}
			if (!lruId) break;
			this.evictNode(lruId);
		}
	}

	private capFor(kind: LivingNodeKind): number {
		switch (kind) {
			case "agent":
				return this.caps.agents;
			case "tool":
				return this.caps.tools * this.hostCapScale();
			case "fs":
				return this.caps.fs * this.hostCapScale();
			case "net":
				return this.caps.net * this.hostCapScale();
			case "rule":
				return this.caps.rules * this.hostCapScale();
			case "host":
				return this.caps.hosts;
		}
	}

	private touchFsPath(
		host: string,
		hostId: string,
		rawPath: string,
		nowMs: number,
		decision: Decision,
		burstKey?: string,
	): LivingNode | null {
		const segments = splitPathSegments(rawPath);
		if (segments.length === 0) return null;

		this.narrowFsRoot(host, segments);
		const rootSegments = this.fsRootByHost.get(host);
		const rootLabel = rootSegments?.length
			? (rawPath.startsWith("/") ? "/" : "") + rootSegments.join("/")
			: "/";
		const rootDepth = rootSegments?.length ?? 0;

		const root = this.touchNode(fsRootNodeId(host), "fs", rootLabel, nowMs, {
			depth: 0,
			host,
			lastDecision: decision,
			...burstKeyField(burstKey),
		});
		root.label = rootLabel;
		this.touchEdge("contains", hostId, root.id, nowMs);

		const relSegments = segments.slice(rootDepth);
		if (relSegments.length === 0) return root;

		const fileName = relSegments[relSegments.length - 1] ?? "";
		const dirSegments = relSegments.slice(0, -1).slice(0, FS_MAX_DIR_DEPTH);

		const { parent, relPath } = this.touchDirChain(
			host,
			root,
			dirSegments,
			nowMs,
			decision,
			burstKey,
		);
		if (!fileName) return parent;
		return this.touchFileLeaf(
			host,
			parent,
			relPath,
			fileName,
			nowMs,
			decision,
			burstKey,
		);
	}

	private touchDirChain(
		host: string,
		root: LivingNode,
		dirSegments: readonly string[],
		nowMs: number,
		decision: Decision,
		burstKey: string | undefined,
	): { parent: LivingNode; relPath: string } {
		let parent = root;
		let relPath = "";
		for (let i = 0; i < dirSegments.length; i++) {
			const seg = dirSegments[i];
			if (!seg) continue;
			relPath = relPath ? `${relPath}/${seg}` : seg;
			const dirId = fsNodeId(host, relPath);
			const parentId = parent.id;
			parent = this.touchNode(dirId, "fs", seg, nowMs, {
				parentId,
				depth: i + 1,
				host,
				lastDecision: decision,
				...burstKeyField(burstKey),
			});
			this.touchEdge("contains", parentId, dirId, nowMs);
		}
		return { parent, relPath };
	}

	private touchFileLeaf(
		host: string,
		parent: LivingNode,
		relPath: string,
		fileName: string,
		nowMs: number,
		decision: Decision,
		burstKey: string | undefined,
	): LivingNode {
		const dirKey = parent.id;
		const usedInDir = this.dirFileCounts.get(dirKey) ?? 0;
		const fileId = fsNodeId(
			host,
			relPath ? `${relPath}/${fileName}` : fileName,
		);
		const alreadyExists = this.nodesMap.has(fileId);

		if (!alreadyExists && usedInDir >= this.caps.filesPerDir) {
			const moreId = `${dirKey}:more`;
			const moreNode = this.touchNode(moreId, "fs", "+more", nowMs, {
				parentId: parent.id,
				depth: (parent.depth ?? 0) + 1,
				host,
				lastDecision: decision,
				meta: { dirKey, kind: "overflow" },
				...burstKeyField(burstKey),
			});
			moreNode.label = `+${moreNode.count} more`;
			this.touchEdge("contains", dirKey, moreId, nowMs);
			return moreNode;
		}

		if (!alreadyExists) this.dirFileCounts.set(dirKey, usedInDir + 1);
		const fileNode = this.touchNode(fileId, "fs", fileName, nowMs, {
			parentId: parent.id,
			depth: (parent.depth ?? 0) + 1,
			host,
			lastDecision: decision,
			meta: { dirKey },
			...burstKeyField(burstKey),
		});
		this.touchEdge("contains", dirKey, fileId, nowMs);
		return fileNode;
	}

	private narrowFsRoot(host: string, segments: string[]): void {
		const dirSegments = segments.slice(0, -1);
		const current = this.fsRootByHost.get(host);
		if (current === undefined) {
			this.fsRootByHost.set(host, dirSegments.slice());
			return;
		}
		let i = 0;
		const max = Math.min(current.length, dirSegments.length);
		while (i < max && current[i] === dirSegments[i]) i++;
		if (i < current.length) this.fsRootByHost.set(host, current.slice(0, i));
	}

	seedTree(
		projectId: string,
		label: string,
		files: readonly string[],
		nowMs: number,
		opts?: { root?: string },
	): SeedTreeResult {
		const spec = {
			label,
			files: files.slice(),
			atMs: nowMs,
			...(opts?.root !== undefined ? { root: opts.root } : {}),
		};
		this.seeds.set(projectId, spec);
		if (this.graphMode !== "organic") {
			return { repoId: repoNodeId(projectId), files: 0, dirs: 0, truncated: false };
		}
		return this.materialiseSeed(projectId, spec);
	}

	seededProjects(): readonly string[] {
		return Array.from(this.seeds.keys());
	}

	agentExpression(agentId: string, nowMs: number): AgentExpression | undefined {
		const e = this.expressions.get(agentId);
		if (!e || nowMs > e.activeUntilMs) return undefined;
		return freezeExpression(e);
	}

	agentExpressions(nowMs: number): readonly AgentExpression[] {
		const out: AgentExpression[] = [];
		for (const e of this.expressions.values()) {
			if (nowMs > e.activeUntilMs) continue;
			out.push(freezeExpression(e));
		}
		out.sort((a, b) => (a.agentId < b.agentId ? -1 : a.agentId > b.agentId ? 1 : 0));
		return out;
	}

	drainLineDeltas(): LineDeltaEvent[] {
		if (this.lineDeltas.length === 0) return [];
		const out = this.lineDeltas;
		this.lineDeltas = [];
		return out;
	}

	stats(nowMs: number, limit: number = DEFAULT_STATS_FILE_LIMIT): LivingStats {
		const bucket = Math.floor(nowMs / STATS_REBUILD_INTERVAL_MS);
		if (
			this.statsCache !== null &&
			this.statsCacheBucket === bucket &&
			this.statsCacheLimit === limit
		) {
			return this.statsCache;
		}

		this.pruneStats(nowMs);
		const cutoff = nowMs - this.caps.staleMs;
		const { tools, calls, blocks } = this.summarizeTools();
		const { files, added, removed } = this.summarizeFiles();
		const models = this.summarizeModels(cutoff);

		const out: LivingStats = {
			tools,
			files: files.slice(0, Math.max(0, Math.floor(limit))),
			totals: { calls, added, removed, blocks },
			models,
		};
		this.statsCache = out;
		this.statsCacheBucket = bucket;
		this.statsCacheLimit = limit;
		return out;
	}

	private summarizeTools(): {
		tools: LivingToolStat[];
		calls: number;
		blocks: number;
	} {
		const tools: LivingToolStat[] = [];
		let calls = 0;
		let blocks = 0;
		for (const [tool, s] of this.toolStats) {
			tools.push({ tool, count: s.count, blocks: s.blocks });
			calls += s.count;
			blocks += s.blocks;
		}
		tools.sort((a, b) => b.count - a.count || compareStr(a.tool, b.tool));
		return { tools, calls, blocks };
	}

	private summarizeFiles(): {
		files: LivingFileStat[];
		added: number;
		removed: number;
	} {
		const files: LivingFileStat[] = [];
		let added = 0;
		let removed = 0;
		for (const [fileId, s] of this.fileStats) {
			files.push({
				fileId,
				path: s.path,
				touches: s.touches,
				added: s.added,
				removed: s.removed,
			});
			added += s.added;
			removed += s.removed;
		}
		files.sort((a, b) => b.touches - a.touches || compareStr(a.path, b.path));
		return { files, added, removed };
	}

	private summarizeModels(cutoff: number): LivingModelMix {
		const models: Record<keyof LivingModelMix, number> = {
			grok45: 0,
			grok46: 0,
			other: 0,
			unknown: 0,
		};
		for (const n of this.nodesMap.values()) {
			if (n.kind !== "agent") continue;
			if (n.lastSeenMs < cutoff) continue;
			models[classifyDelegatedModel(n.model)] += 1;
		}
		return models;
	}

	private materialiseSeed(
		projectId: string,
		spec: { label: string; files: readonly string[]; atMs: number; root?: string },
	): SeedTreeResult {
		const repoId = repoNodeId(projectId);
		const repo = this.ensureRepo(
			projectId,
			spec.label,
			spec.root !== undefined ? splitPathSegments(spec.root) : [],
			spec.atMs,
		);
		if (!repo) return { repoId, files: 0, dirs: 0, truncated: true };

		let truncated = false;
		for (const raw of spec.files) {
			if (this.treeNodeCount >= this.caps.treeNodes) {
				truncated = true;
				break;
			}
			this.ensureTreeFile(repo, raw, spec.atMs, false, true);
		}
		return { repoId, files: repo.files, dirs: repo.dirs, truncated };
	}

	private ensureRepo(
		projectId: string,
		label: string,
		rootSegments: readonly string[],
		atMs: number,
		host?: string,
	): RepoState | null {
		const existing = this.repos.get(projectId);
		if (existing) {
			if (rootSegments.length > 0) existing.rootSegments = rootSegments.slice();
			if (label.length > 0 && existing.label !== label) {
				existing.label = label;
				const node = this.nodesMap.get(existing.nodeId);
				if (node) node.label = label;
			}
			return existing;
		}
		if (this.repos.size >= this.caps.repos && !this.evictLruRepo()) return null;

		const id = repoNodeId(projectId);
		const node = createLivingNode({
			id,
			kind: "fs",
			label,
			depth: 0,
			heat: 0,
			count: 0,
			firstSeenMs: atMs,
			lastSeenMs: atMs,
			tree: "repo",
			project: projectId,
			path: "",
			dormant: true,
			meta: { [SEEDED_META_KEY]: "1" },
			host,
		});
		this.nodesMap.set(id, node);
		this.kindCounts.set("fs", this.kindCount("fs") + 1);
		const state: RepoState = {
			projectId,
			label,
			rootSegments: rootSegments.slice(),
			nodeId: id,
			files: 0,
			dirs: 0,
			...(host !== undefined ? { host } : {}),
		};
		this.repos.set(projectId, state);
		this.markDirty();
		return state;
	}

	private evictLruRepo(): boolean {
		let victim: LivingNode | undefined;
		for (const state of this.repos.values()) {
			const node = this.nodesMap.get(state.nodeId);
			if (!node) continue;
			if (
				victim === undefined ||
				node.lastSeenMs < victim.lastSeenMs ||
				(node.lastSeenMs === victim.lastSeenMs && node.id < victim.id)
			) {
				victim = node;
			}
		}
		if (!victim) return false;
		this.evictNode(victim.id);
		return true;
	}

	private ensureTreeDirs(
		repo: RepoState,
		dirSegments: readonly string[],
		atMs: number,
		evict: boolean,
	): LivingNode | null {
		let parent = this.nodesMap.get(repo.nodeId);
		if (!parent) return null;
		let rel = "";
		const depth = Math.min(dirSegments.length, this.caps.treeDepth);
		for (let i = 0; i < depth; i++) {
			const seg = dirSegments[i];
			if (seg === undefined || seg.length === 0) continue;
			rel = rel.length > 0 ? `${rel}/${seg}` : seg;
			const id = treeNodeId(repo.projectId, rel);
			const existing = this.nodesMap.get(id);
			if (existing) {
				parent = existing;
				continue;
			}
			if (!this.reserveTreeSlot(evict)) return parent;
			const parentId = parent.id;
			const node = createLivingNode({
				id,
				kind: "fs",
				label: seg,
				parentId,
				depth: i + 1,
				heat: 0,
				count: 0,
				firstSeenMs: atMs,
				lastSeenMs: atMs,
				tree: "dir",
				project: repo.projectId,
				path: rel,
				dormant: true,
				meta: { [SEEDED_META_KEY]: "1" },
				host: repo.host,
			});
			this.nodesMap.set(id, node);
			this.kindCounts.set("fs", this.kindCount("fs") + 1);
			this.treeNodeCount += 1;
			repo.dirs += 1;
			this.touchEdge("contains", parentId, id, atMs);
			this.markDirty();
			parent = node;
		}
		return parent;
	}

	private ensureTreeFile(
		repo: RepoState,
		relPath: string,
		atMs: number,
		evict: boolean,
		dormant: boolean,
	): LivingNode | null {
		const segments = splitPathSegments(relPath);
		const fileName = segments[segments.length - 1];
		if (fileName === undefined) return null;
		const normalised = segments.join("/");
		const id = treeNodeId(repo.projectId, normalised);
		const existing = this.nodesMap.get(id);
		if (existing) return existing;

		const parent = this.ensureTreeDirs(repo, segments.slice(0, -1), atMs, evict);
		if (!parent) return null;
		if (!this.reserveTreeSlot(evict)) return null;

		const node = createLivingNode({
			id,
			kind: "fs",
			label: fileName,
			parentId: parent.id,
			depth: (parent.depth ?? 0) + 1,
			heat: 0,
			count: 0,
			firstSeenMs: atMs,
			lastSeenMs: atMs,
			tree: "file",
			project: repo.projectId,
			path: normalised,
			dormant,
			meta: dormant ? { [SEEDED_META_KEY]: "1" } : undefined,
			host: repo.host,
		});
		this.nodesMap.set(id, node);
		this.kindCounts.set("fs", this.kindCount("fs") + 1);
		this.treeNodeCount += 1;
		repo.files += 1;
		this.touchEdge("contains", parent.id, id, atMs);
		this.indexTreeFile(repo.projectId, normalised, id);
		this.markDirty();
		return node;
	}

	private reserveTreeSlot(evict: boolean): boolean {
		if (this.treeNodeCount < this.caps.treeNodes) return true;
		if (!evict) return false;

		const victim = this.pickTreeVictim();
		if (!victim) return false;
		this.evictNode(victim.id);
		return this.treeNodeCount < this.caps.treeNodes;
	}

	private pickTreeVictim(): LivingNode | undefined {
		const hasChild = new Set<string>();
		for (const n of this.nodesMap.values()) {
			if (n.parentId !== undefined) hasChild.add(n.parentId);
		}
		let touched: LivingNode | undefined;
		let dormant: LivingNode | undefined;
		for (const n of this.nodesMap.values()) {
			if (!isChildlessTreeNode(n, hasChild)) continue;
			if (n.dormant === true) dormant = olderOf(dormant, n);
			else touched = olderOf(touched, n);
		}
		return touched ?? dormant;
	}

	private indexTreeFile(projectId: string, relPath: string, fileId: string): void {
		const segments = splitPathSegments(relPath);
		const base = segments[segments.length - 1];
		if (base === undefined) return;
		const key = base.toLowerCase();
		const ref: TreeFileRef = {
			projectId,
			relPath,
			fileId,
			lowerSegments: segments.map((s) => s.toLowerCase()),
		};
		const bucket = this.fileIndex.get(key);
		if (bucket) bucket.push(ref);
		else this.fileIndex.set(key, [ref]);
	}

	private unindexTreeFile(node: LivingNode): void {
		const segments = splitPathSegments(node.path ?? "");
		const base = segments[segments.length - 1];
		if (base === undefined) return;
		const key = base.toLowerCase();
		const bucket = this.fileIndex.get(key);
		if (!bucket) return;
		const next = bucket.filter((r) => r.fileId !== node.id);
		if (next.length === 0) this.fileIndex.delete(key);
		else this.fileIndex.set(key, next);
	}

	private ingestOrganicBurst(
		b: BurstEnvelope,
		sessionKey: string,
		burstKey: string,
		originHost: string,
		nowMs: number,
		spawns: SpawnEvent[],
		hookNoise: boolean,
	): void {
		const target = this.resolveBurstTarget(b, originHost, nowMs, burstKey);
		this.recordBurstStats(b, target, sessionKey, nowMs);

		if (hookNoise) return;

		const delegatedModel = delegatedModelOf(b);
		const agent = this.touchNode(
			agentNodeId(sessionKey),
			"agent",
			agentDisplayLabel(sessionKey),
			nowMs,
			{
				sessionKey,
				lastDecision: b.decision,
				lastBurstKey: burstKey,
				host: originHost,
				...(b.os !== undefined ? { os: b.os } : {}),
				harness: b.client,
				...(delegatedModel !== undefined ? { model: delegatedModel } : {}),
			},
		);

		if (target) this.touchEdge("touch", agent.id, target.id, nowMs);

		this.expressions.set(agent.id, {
			agentId: agent.id,
			sessionKey,
			tool: b.tool,
			toolLabel: shortToolLabel(b.tool),
			decision: b.decision,
			targetId: target?.id,
			sinceMs: b.ts_ms,
			activeUntilMs: b.ts_ms + BUBBLE_LINGER_MS,
			host: originHost,
			os: b.os,
			harness: b.client,
		});

		spawns.push({
			atMs: b.ts_ms,
			path: target ? [agent.id, target.id] : [agent.id],
			decision: b.decision,
			hue: decisionHue(b.decision),
			sessionKey,
			host: originHost,
			...(b.os !== undefined ? { os: b.os } : {}),
			harness: b.client,
		});
	}

	private resolveBurstTarget(
		b: BurstEnvelope,
		originHost: string,
		nowMs: number,
		burstKey: string,
	): LivingNode | null {
		const family = toolFamily(b.tool);
		if (family === "net") return null;
		const { paths } = extractTargets(b.input_preview, b.tool);

		const candidates = pathCandidates(paths, extractBareFilenames(b.input_preview));
		if (candidates.length === 0) return null;

		const matched = this.matchSeededCandidate(candidates);
		if (matched) {
			this.touchTreeNode(matched, nowMs, b.decision, burstKey);
			return matched;
		}

		for (const segments of candidates) {
			const last = segments[segments.length - 1];
			if (last === undefined) continue;
			if (family !== "fs" && !FILE_EXT_RE.test(last)) continue;
			const node = this.placeUnmatchedPath(segments, originHost, nowMs);
			if (!node) continue;
			this.touchTreeNode(node, nowMs, b.decision, burstKey);
			return node;
		}
		return null;
	}

	private matchSeededCandidate(candidates: readonly string[][]): LivingNode | null {
		for (const segments of candidates) {
			const ref = this.matchSeededFile(segments);
			if (!ref) continue;
			const node = this.nodesMap.get(ref.fileId);
			if (node) return node;
		}
		return null;
	}

	private matchSeededFile(segments: readonly string[]): TreeFileRef | undefined {
		const base = segments[segments.length - 1];
		if (base === undefined) return undefined;
		const bucket = this.fileIndex.get(base.toLowerCase());
		if (!bucket || bucket.length === 0) return undefined;
		const lower = segments.map((s) => s.toLowerCase());
		let best: TreeFileRef | undefined;
		let bestScore = 0;
		let bestTies = 0;
		for (const ref of bucket) {
			const score = fullSuffixScore(lower, ref.lowerSegments);
			if (score === 0) continue;
			if (best === undefined || score > bestScore) {
				best = ref;
				bestScore = score;
				bestTies = 1;
			} else if (score === bestScore) {
				bestTies += 1;
			}
		}
		return bestTies === 1 ? best : undefined;
	}

	private placeUnmatchedPath(
		segments: readonly string[],
		originHost: string,
		nowMs: number,
	): LivingNode | null {
		let repo: RepoState | null = null;
		let rel: string[] = [];

		const byRoot = this.repoByRootPrefix(segments);
		if (byRoot) {
			repo = byRoot.repo;
			rel = segments.slice(byRoot.prefixLen);
		}

		if (!repo) {
			const byLabel = this.repoByLabelSegment(segments);
			if (byLabel) {
				repo = byLabel.repo;
				rel = segments.slice(byLabel.idx + 1);
			}
		}

		if (!repo || rel.length === 0) {
			const projectId = otherProjectId(originHost);
			repo = this.ensureRepo(projectId, projectId, [], nowMs, originHost);
			rel = segments.slice();
		}
		if (!repo || rel.length === 0) return null;
		return this.ensureTreeFile(repo, rel.join("/"), nowMs, true, false);
	}

	private repoByRootPrefix(
		segments: readonly string[],
	): { repo: RepoState; prefixLen: number } | null {
		let repo: RepoState | null = null;
		let prefixLen = 0;
		for (const state of this.repos.values()) {
			if (state.rootSegments.length <= prefixLen) continue;
			if (!isSegmentPrefix(state.rootSegments, segments)) continue;
			repo = state;
			prefixLen = state.rootSegments.length;
		}
		return repo ? { repo, prefixLen } : null;
	}

	private repoByLabelSegment(
		segments: readonly string[],
	): { repo: RepoState; idx: number } | null {
		let repo: RepoState | null = null;
		let bestIdx = -1;
		for (const state of this.repos.values()) {
			const idx = labelSegmentIndex(state, segments);
			if (idx < 0) continue;
			if (idx > bestIdx || (idx === bestIdx && repo !== null && state.projectId < repo.projectId)) {
				repo = state;
				bestIdx = idx;
			}
		}
		return repo && bestIdx >= 0 ? { repo, idx: bestIdx } : null;
	}

	private touchTreeNode(
		node: LivingNode,
		nowMs: number,
		decision: Decision,
		burstKey: string,
	): void {
		node.count += 1;
		node.lastSeenMs = nowMs;
		node.heat = Math.min(1, node.heat + HEAT_BUMP);
		node.lastDecision = decision;
		node.lastBurstKey = burstKey;
		if (node.dormant === true) node.dormant = false;

		let parentId = node.parentId;
		for (let guard = 0; parentId !== undefined && guard < 32; guard++) {
			const parent: LivingNode | undefined = this.nodesMap.get(parentId);
			if (!parent) break;
			parent.lastSeenMs = nowMs;
			parent.heat = Math.min(1, parent.heat + HEAT_BUMP * 0.5);
			parent.lastDecision = decision;
			parentId = parent.parentId;
		}
		this.markDirty();
	}

	private recordBurstStats(
		b: BurstEnvelope,
		target: LivingNode | null,
		sessionKey: string,
		nowMs: number,
	): void {
		const toolEntry = this.toolStats.get(b.tool);
		if (toolEntry) {
			toolEntry.count += 1;
			toolEntry.lastMs = nowMs;
			if (b.decision === "block") toolEntry.blocks += 1;
		} else {
			this.toolStats.set(b.tool, {
				count: 1,
				blocks: b.decision === "block" ? 1 : 0,
				lastMs: nowMs,
			});
		}

		if (target) {
			const path = target.path ?? target.label;
			const fileEntry = this.fileStats.get(target.id);
			if (fileEntry) {
				fileEntry.touches += 1;
				fileEntry.lastMs = nowMs;
				fileEntry.path = path;
			} else {
				this.fileStats.set(target.id, {
					path,
					touches: 1,
					added: 0,
					removed: 0,
					lastMs: nowMs,
				});
			}
			this.recordLineDelta(b, target, sessionKey);
		}
		this.statsCache = null;
	}

	private recordLineDelta(
		b: BurstEnvelope,
		target: LivingNode,
		sessionKey: string,
	): void {
		const delta = editedLines(b);
		if (!delta) return;
		const { added, removed } = delta;

		target.linesAdded = (target.linesAdded ?? 0) + added;
		target.linesRemoved = (target.linesRemoved ?? 0) + removed;
		const fileEntry = this.fileStats.get(target.id);
		if (fileEntry) {
			fileEntry.added += added;
			fileEntry.removed += removed;
		}
		this.lineDeltas.push({
			fileId: target.id,
			path: target.path ?? target.label,
			added,
			removed,
			atMs: b.ts_ms,
			agentKey: sessionKey,
		});
		if (this.lineDeltas.length > LINE_DELTA_RING_MAX) {
			this.lineDeltas.splice(0, this.lineDeltas.length - LINE_DELTA_RING_MAX);
		}
	}
}

function labelSegmentIndex(state: RepoState, segments: readonly string[]): number {
	if (state.host !== undefined) return -1;
	const idx = segments.lastIndexOf(state.label);
	return idx < 0 || idx >= segments.length - 1 ? -1 : idx;
}


function pathCandidates(
	paths: readonly string[],
	bareNames: readonly string[],
): string[][] {
	const candidates: string[][] = [];
	const seen = new Set<string>();
	const pushCandidate = (raw: string): void => {
		const segments = splitPathSegments(raw);
		if (segments.length === 0) return;
		const key = segments.join("/");
		if (seen.has(key)) return;
		seen.add(key);
		candidates.push(segments);
	};
	for (const p of paths) pushCandidate(p);
	for (const name of bareNames) pushCandidate(name);
	return candidates;
}

function fullSuffixScore(
	lower: readonly string[],
	refLower: readonly string[],
): number {
	const score = commonSuffixLength(lower, refLower);
	if (score === 0) return 0;
	if (score < Math.min(lower.length, refLower.length)) return 0;
	return score;
}

function editedLines(
	b: BurstEnvelope,
): { added: number; removed: number } | null {
	if (!EDITOR_TOOLS.has(b.tool)) return null;
	if (b.decision === "block" || b.decision === "ask") return null;
	const added = safeLineCount(b.lines_added);
	const removed = safeLineCount(b.lines_removed);
	if (added === 0 && removed === 0) return null;
	return { added, removed };
}


function compareStr(a: string, b: string): number {
	return a < b ? -1 : a > b ? 1 : 0;
}

function olderThan(a: LivingNode, b: LivingNode): boolean {
	if (a.lastSeenMs !== b.lastSeenMs) return a.lastSeenMs < b.lastSeenMs;
	return a.id < b.id;
}

function safeLineCount(v: number | undefined): number {
	if (v === undefined || !Number.isFinite(v)) return 0;
	return Math.max(0, Math.trunc(v));
}

function freezeExpression(e: MutableExpression): AgentExpression {
	return {
		agentId: e.agentId,
		sessionKey: e.sessionKey,
		tool: e.tool,
		toolLabel: e.toolLabel,
		decision: e.decision,
		...(e.targetId !== undefined ? { targetId: e.targetId } : {}),
		sinceMs: e.sinceMs,
		activeUntilMs: e.activeUntilMs,
		host: e.host,
		...(e.os !== undefined ? { os: e.os } : {}),
		...(e.harness !== undefined ? { harness: e.harness } : {}),
	};
}
