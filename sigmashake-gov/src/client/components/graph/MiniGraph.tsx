import { memo, useMemo, useRef, useState } from "react";
import type { EvalBurst } from "../../core/eval-burst";
import { useEvalBurstBuffer, useEvalBurstSeq } from "../../hooks/useEvalBurst";
import { selectActiveSessions } from "../../hooks/useGraphStream";
import { useSessionLifecycle } from "../../hooks/useSessionLifecycle";
import { GraphCanvas } from "./GraphCanvas";
import { NowWorkingBanner } from "./NowWorkingBanner";
import { PANEL_SPIRAL_CAP, sessionKeyOf } from "./types";
import { Badge } from "../ui/badge";
import { Eyebrow } from "../ui/section-header";
import { DECISION_COLOR } from "../ui/tone";

interface SessionTileProps {
	sessionKey: string;
	bursts: readonly EvalBurst[];
	activePanelCount: number;
	selectedId: string | null;
	onSelect(id: string | null): void;
}

function splitSessionKey(sessionKey: string): {
	client: string;
	agentId: string;
} {
	const colonIdx = sessionKey.indexOf(":");
	return {
		client: colonIdx >= 0 ? sessionKey.slice(0, colonIdx) : sessionKey,
		agentId: colonIdx >= 0 ? sessionKey.slice(colonIdx + 1) : "",
	};
}

function TileHeader({
	sessionKey,
	bursts,
}: {
	sessionKey: string;
	bursts: readonly EvalBurst[];
}): React.ReactElement {
	const { client, agentId } = splitSessionKey(sessionKey);
	const showAgent = agentId !== "" && agentId !== "solo";
	const latest = bursts[bursts.length - 1];
	const latestColor = latest
		? (DECISION_COLOR[latest.decision] ?? "var(--ds-decision-shadow)")
		: "var(--ds-decision-shadow)";
	return (
		<div className="flex items-center gap-1.5 px-2 py-1 border-b border-[var(--color-line-1)] text-[10px] font-mono shrink-0">
			<span
				className="w-1.5 h-1.5 rounded-full shrink-0"
				style={{ background: latestColor }}
				title={latest ? `latest decision: ${latest.decision}` : ""}
			/>
			<span className="text-[var(--color-fg-2)] uppercase tracking-wider truncate">
				{client}
			</span>
			{showAgent && (
				<>
					<span className="text-[var(--color-fg-4)]">·</span>
					<span className="text-[var(--color-fg-3)] truncate">{agentId}</span>
				</>
			)}
			<span className="ml-auto text-[var(--color-fg-4)] tabular-nums shrink-0">
				{bursts.length}n
			</span>
		</div>
	);
}

const SessionTile = memo(function SessionTile({
	sessionKey,
	bursts,
	activePanelCount,
	selectedId,
	onSelect,
}: SessionTileProps): React.ReactElement {
	const localSeq =
		bursts.length > 0 ? (bursts[bursts.length - 1]?.ts_ms ?? 0) : 0;

	const visibleBursts = useMemo(
		() =>
			bursts.length > PANEL_SPIRAL_CAP
				? bursts.slice(bursts.length - PANEL_SPIRAL_CAP)
				: bursts,
		[bursts],
	);

	return (
		<div className="flex flex-col min-h-0 min-w-0 rounded-sm border border-[var(--color-line-1)] bg-[var(--ds-bg-subtle)] overflow-hidden">
			<TileHeader sessionKey={sessionKey} bursts={bursts} />
			<div className="flex-1 min-h-0 relative">
				<GraphCanvas
					bursts={visibleBursts}
					paused={false}
					selectedId={selectedId}
					onSelect={onSelect}
					burstSeq={localSeq}
					compact
					activePanelCount={activePanelCount}
				/>
			</div>
		</div>
	);
});

function gridCols(n: number): number {
	if (n <= 1) return 1;
	if (n <= 4) return 2;
	return 3;
}

function partitionSessions(
	visible: readonly EvalBurst[],
	prev: Map<string, EvalBurst[]>,
): { map: Map<string, EvalBurst[]>; sorted: [string, EvalBurst[]][] } {
	const m = new Map<string, EvalBurst[]>();
	for (const b of visible) {
		const key = sessionKeyOf(b);
		const list = m.get(key);
		if (list) list.push(b);
		else m.set(key, [b]);
	}
	for (const [key, next] of m) {
		const old = prev.get(key);
		if (
			old &&
			old.length === next.length &&
			old[old.length - 1] === next[next.length - 1]
		) {
			m.set(key, old);
		}
	}
	const sorted = Array.from(m.entries()).sort((a, b) => {
		const aLast = a[1][a[1].length - 1]?.ts_ms ?? 0;
		const bLast = b[1][b[1].length - 1]?.ts_ms ?? 0;
		return bLast - aLast;
	});
	return { map: m, sorted };
}

function countAgents(
	visible: readonly EvalBurst[],
): Map<string, { client: string; count: number }> {
	const agents = new Map<string, { client: string; count: number }>();
	for (const b of visible) {
		const key = `${b.client}:${b.agent_id ?? "solo"}`;
		const prev = agents.get(key);
		if (prev) prev.count += 1;
		else agents.set(key, { client: b.client, count: 1 });
	}
	return agents;
}

function countDecisions(visible: readonly EvalBurst[]): {
	allow: number;
	block: number;
	ask: number;
	other: number;
} {
	const c = { allow: 0, block: 0, ask: 0, other: 0 };
	for (const b of visible) {
		if (b.decision === "allow") c.allow++;
		else if (b.decision === "block" || b.decision === "force") c.block++;
		else if (b.decision === "ask") c.ask++;
		else c.other++;
	}
	return c;
}

function countRules(visible: readonly EvalBurst[]): {
	distinct: number;
	matched: number;
	topRule: string | undefined;
} {
	const rules = new Set<string>();
	let matched = 0;
	for (const b of visible) {
		if (b.rule_id) {
			rules.add(b.rule_id);
			matched += 1;
		}
	}
	return {
		distinct: rules.size,
		matched,
		topRule: rules.values().next().value,
	};
}

function DecisionDots({
	counts,
}: {
	counts: { allow: number; block: number; ask: number };
}): React.ReactElement {
	return (
		<span className="flex items-center gap-1.5 text-[10px] font-mono">
			<span
				className="w-1.5 h-1.5 rounded-full"
				style={{ background: DECISION_COLOR.allow }}
			/>
			<span className="text-[var(--color-fg-3)] tabular-nums">
				{counts.allow}
			</span>
			<span
				className="w-1.5 h-1.5 rounded-full ml-1"
				style={{ background: DECISION_COLOR.block }}
			/>
			<span className="text-[var(--color-fg-3)] tabular-nums">
				{counts.block}
			</span>
			<span
				className="w-1.5 h-1.5 rounded-full ml-1"
				style={{ background: DECISION_COLOR.ask }}
			/>
			<span className="text-[var(--color-fg-3)] tabular-nums">{counts.ask}</span>
		</span>
	);
}

function agentsTitle(
	agentStats: ReadonlyMap<string, { client: string; count: number }>,
): string {
	if (agentStats.size === 0) return "no active agents";
	return Array.from(agentStats.entries())
		.map(([k, v]) => `${k}: ${v.count}`)
		.join("\n");
}

interface MiniHeaderProps {
	visibleCount: number;
	decisionCounts: { allow: number; block: number; ask: number };
	ruleStats: { distinct: number; matched: number };
	agentStats: ReadonlyMap<string, { client: string; count: number }>;
}

function MiniHeader({
	visibleCount,
	decisionCounts,
	ruleStats,
	agentStats,
}: MiniHeaderProps): React.ReactElement {
	return (
		<header className="flex items-center gap-2 px-3 py-1.5 border-b border-[var(--color-line-1)]">
			<Eyebrow as="span">graph · live</Eyebrow>
			<span className="flex items-center gap-1 text-[10px] font-mono text-[var(--color-fg-4)]">
				<span className="status-dot bg-[var(--ds-decision-allow)] pulse-soft" />
				{visibleCount}
			</span>
			<DecisionDots counts={decisionCounts} />
			<span className="flex-1" />
			<Badge variant="purple" title={`${ruleStats.matched} tool calls matched ${ruleStats.distinct} ssg ${
					ruleStats.distinct === 1 ? "rule" : "rules"
				} in active sessions`}>
				{ruleStats.distinct} {ruleStats.distinct === 1 ? "rule" : "rules"}
			</Badge>
			<Badge variant="outline" title={agentsTitle(agentStats)}>
				{agentStats.size} {agentStats.size === 1 ? "agent" : "agents"}
			</Badge>
			<a
				href="/graph"
				className="text-xs font-mono uppercase tracking-wider text-[var(--ds-link)] hover:underline focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)]"
				title="Open full /graph page"
			>
				expand ↗
			</a>
		</header>
	);
}

export function MiniGraph(): React.ReactElement {
	const ring = useEvalBurstBuffer();
	const burstSeq = useEvalBurstSeq();
	const [selectedId, setSelectedId] = useState<string | null>(null);

	const { isBurstActive } = useSessionLifecycle();

	const visible = useMemo(
		() => selectActiveSessions(ring, isBurstActive, Date.now()),
		// eslint-disable-next-line react-hooks/exhaustive-deps
		[ring, isBurstActive],
	);

	const prevSessionsRef = useRef<Map<string, EvalBurst[]>>(new Map());
	const sessions = useMemo(() => {
		const { map, sorted } = partitionSessions(visible, prevSessionsRef.current);
		prevSessionsRef.current = map;
		return sorted;
	}, [visible]);

	const agentStats = useMemo(() => countAgents(visible), [visible]);

	const decisionCounts = useMemo(() => countDecisions(visible), [visible]);

	const ruleStats = useMemo(() => countRules(visible), [visible]);

	const cols = gridCols(sessions.length);

	return (
		<div className="flex flex-col h-full min-h-0 rounded-sm border border-[var(--color-line-1)] bg-[var(--color-surface-1)]">
			<MiniHeader
				visibleCount={visible.length}
				decisionCounts={decisionCounts}
				ruleStats={ruleStats}
				agentStats={agentStats}
			/>
			<div className="flex-1 min-h-0 relative">
				{sessions.length === 0 ? (
					<GraphCanvas
						bursts={visible}
						paused={false}
						selectedId={selectedId}
						onSelect={setSelectedId}
						burstSeq={burstSeq}
					/>
				) : (
					<div
						className="absolute inset-0 grid gap-1 p-1"
						style={{
							gridTemplateColumns: `repeat(${cols}, minmax(0, 1fr))`,
							gridAutoRows: "1fr",
						}}
					>
						{sessions.map(([key, bursts]) => (
							<SessionTile
								key={key}
								sessionKey={key}
								bursts={bursts}
								activePanelCount={sessions.length}
								selectedId={selectedId}
								onSelect={setSelectedId}
							/>
						))}
					</div>
				)}
				<NowWorkingBanner className="absolute bottom-2 left-2 z-10 max-w-[calc(100%-1rem)]" />
			</div>
		</div>
	);
}
