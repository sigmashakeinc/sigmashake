import { useMemo } from "react";
import type { EvalBurst } from "../../core/eval-burst";
import { agentRoster } from "./agents";
import {
	LIVING_ICON_LABELS,
	LIVING_ICON_PATHS,
	type LivingIconKind,
} from "./living/icons";
import { Eyebrow } from "../ui/section-header";
import { DECISION_COLOR } from "../ui/tone";

const LIVING_LEGEND_KINDS: readonly LivingIconKind[] = Object.freeze([
	"agent",
	"tool",
	"dir",
	"file",
	"net",
	"rule",
] as const);

interface LegendProps {
	bursts: readonly EvalBurst[];
	allBursts?: readonly EvalBurst[];
	showLivingKey?: boolean;
}

type AgentCount = ReturnType<typeof agentRoster>[number];

interface RuleCount {
	id: string;
	count: number;
	decisions: Set<string>;
}

interface LegendCounts {
	toolCounts: [string, number][];
	decisionCounts: [string, number][];
	ruleCounts: RuleCount[];
	unmatchedCount: number;
}

function tallyRule(
	rules: Map<string, { count: number; decisions: Set<string> }>,
	b: EvalBurst,
): boolean {
	if (!b.rule_id) return false;
	const prev = rules.get(b.rule_id);
	if (prev) {
		prev.count += 1;
		prev.decisions.add(b.decision);
	} else {
		rules.set(b.rule_id, {
			count: 1,
			decisions: new Set([b.decision]),
		});
	}
	return true;
}

function summarizeBursts(bursts: readonly EvalBurst[]): LegendCounts {
	const tools = new Map<string, number>();
	const decisions = new Map<string, number>();
	const rules = new Map<string, { count: number; decisions: Set<string> }>();
	let unmatched = 0;
	for (const b of bursts) {
		tools.set(b.tool, (tools.get(b.tool) ?? 0) + 1);
		decisions.set(b.decision, (decisions.get(b.decision) ?? 0) + 1);
		if (!tallyRule(rules, b)) unmatched += 1;
	}
	return {
		toolCounts: Array.from(tools.entries()).sort((a, b) => b[1] - a[1]),
		decisionCounts: Array.from(decisions.entries()),
		ruleCounts: Array.from(rules.entries())
			.map(([id, v]) => ({ id, count: v.count, decisions: v.decisions }))
			.sort((a, b) => b.count - a.count),
		unmatchedCount: unmatched,
	};
}

const RULE_COLOR_ORDER: Array<keyof typeof DECISION_COLOR> = [
	"block",
	"ask",
	"force",
	"log",
	"allow",
	"shadow",
];

function ruleColorFor(decisions: Set<string>): string {
	for (const d of RULE_COLOR_ORDER) {
		if (decisions.has(d)) return DECISION_COLOR[d];
	}
	return "var(--ds-decision-shadow)";
}

function LivingKey(): React.ReactElement {
	return (
		<div>
			<Eyebrow as="div" className="mb-1">
				living · node classes
			</Eyebrow>
			<ul className="grid grid-cols-2 gap-x-2 gap-y-1">
				{LIVING_LEGEND_KINDS.map((kind) => (
					<li
						key={kind}
						className="flex items-center gap-1.5 min-w-0 text-[var(--color-fg-2)]"
					>
						<svg
							width={12}
							height={12}
							viewBox="0 0 24 24"
							fill="none"
							stroke="currentColor"
							strokeWidth={2}
							strokeLinecap="round"
							strokeLinejoin="round"
							className="shrink-0 text-[var(--color-fg-3)]"
							aria-hidden="true"
						>
							{LIVING_ICON_PATHS[kind].map((d) => (
								<path key={d} d={d} />
							))}
						</svg>
						<span className="truncate">{LIVING_ICON_LABELS[kind]}</span>
					</li>
				))}
			</ul>
			<p className="mt-1.5 text-[10px] text-[var(--color-fg-4)] leading-relaxed">
				Glowing organisms are live tool calls travelling agent → tool →
				target; their hue is the ssg decision that governed the call.
			</p>
		</div>
	);
}

function RuleRow({
	rule: r,
	topRule,
}: {
	rule: RuleCount;
	topRule: number;
}): React.ReactElement {
	const pct = topRule > 0 ? (r.count / topRule) * 100 : 0;
	const color = ruleColorFor(r.decisions);
	return (
		<li
			className="grid grid-cols-[1fr_auto] items-center gap-2"
			title={`${r.id} — decisions: ${Array.from(r.decisions).join(", ")}`}
		>
			<div className="flex items-center gap-2 min-w-0">
				<span
					className="w-2 h-2 rounded-full shrink-0"
					style={{ background: color }}
					aria-hidden
				/>
				<a
					href={`/rules#${encodeURIComponent(r.id)}`}
					className="truncate text-[var(--color-fg-2)] hover:text-[var(--color-fg-1)]"
				>
					{r.id}
				</a>
				<div className="flex-1 h-1 bg-[var(--color-surface-1)] rounded-sm overflow-hidden">
					<div
						className="h-full"
						style={{
							background: color,
							width: `${pct}%`,
							opacity: 0.6,
						}}
					/>
				</div>
			</div>
			<span className="tabular-nums text-[var(--color-fg-4)]">{r.count}</span>
		</li>
	);
}

function RulesSection({
	ruleCounts,
	unmatchedCount,
}: {
	ruleCounts: readonly RuleCount[];
	unmatchedCount: number;
}): React.ReactElement {
	const topRule = ruleCounts[0]?.count ?? 0;
	return (
		<div>
			<Eyebrow as="div" className="mb-1">
				rules · {ruleCounts.length} matched
				{unmatchedCount > 0 && (
					<span className="ml-2 text-[var(--color-fg-4)] normal-case tracking-normal">
						{unmatchedCount} unmatched
					</span>
				)}
			</Eyebrow>
			{ruleCounts.length === 0 ? (
				<p className="text-[var(--color-fg-4)]">no rules matched in window</p>
			) : (
				<ul className="space-y-0.5">
					{ruleCounts.slice(0, 6).map((r) => (
						<RuleRow key={r.id} rule={r} topRule={topRule} />
					))}
				</ul>
			)}
		</div>
	);
}

function DecisionsSection({
	decisionCounts,
}: {
	decisionCounts: readonly [string, number][];
}): React.ReactElement {
	return (
		<div>
			<Eyebrow as="div" className="mb-1">decisions</Eyebrow>
			<div className="flex flex-wrap gap-x-3 gap-y-1">
				{(["allow", "block", "ask", "log", "force", "shadow"] as const).map(
					(d) => {
						const count = decisionCounts.find(([k]) => k === d)?.[1] ?? 0;
						return (
							<div key={d} className="flex items-center gap-1.5">
								<span
									className="w-2 h-2 rounded-full shrink-0"
									style={{ background: DECISION_COLOR[d] }}
									aria-hidden
								/>
								<span className="text-[var(--color-fg-2)] uppercase tracking-wider">
									{d}
								</span>
								<span className="text-[var(--color-fg-4)] tabular-nums">
									{count}
								</span>
							</div>
						);
					},
				)}
			</div>
		</div>
	);
}

function AgentRow({
	agent: a,
	topAgent,
}: {
	agent: AgentCount;
	topAgent: number;
}): React.ReactElement {
	const pct = topAgent > 0 ? (a.count / topAgent) * 100 : 0;
	const id = `${a.client}:${a.agent_id}`;
	const ageMs = Date.now() - a.newest_ts_ms;
	const isLive = ageMs < 5_000;
	return (
		<li
			className="grid grid-cols-[1fr_auto] items-center gap-2"
			title={`${id} — last eval ${Math.max(0, Math.round(ageMs / 1000))}s ago`}
		>
			<div className="flex items-center gap-2 min-w-0">
				{isLive ? (
					<span
						className="status-dot bg-[var(--ds-decision-allow)] pulse-soft shrink-0"
						aria-hidden
					/>
				) : (
					<span
						className="w-1.5 h-1.5 rounded-full shrink-0 bg-[var(--color-fg-4)]/40"
						aria-hidden
					/>
				)}
				<span className="truncate text-[var(--color-fg-2)]">
					{a.client}
					<span className="text-[var(--color-fg-4)]">:{a.agent_id}</span>
				</span>
				<div className="flex-1 h-1 bg-[var(--color-surface-1)] rounded-sm overflow-hidden">
					<div
						className="h-full bg-[color-mix(in_srgb,var(--ds-decision-log)_60%,transparent)]"
						style={{ width: `${pct}%` }}
					/>
				</div>
			</div>
			<span className="tabular-nums text-[var(--color-fg-4)]">{a.count}</span>
		</li>
	);
}

function AgentsSection({
	agentCounts,
	showRosterNote,
}: {
	agentCounts: readonly AgentCount[];
	showRosterNote: boolean;
}): React.ReactElement {
	const topAgent = agentCounts[0]?.count ?? 0;
	return (
		<div>
			<Eyebrow as="div" className="mb-1">
				agents · {agentCounts.length} active
				{showRosterNote && (
					<span className="ml-2 text-[var(--color-fg-4)] normal-case tracking-normal">
						roster: today
					</span>
				)}
			</Eyebrow>
			{agentCounts.length === 0 ? (
				<p className="text-[var(--color-fg-4)]">no agents in window</p>
			) : (
				<ul className="space-y-0.5">
					{agentCounts.slice(0, 8).map((a) => (
						<AgentRow
							key={`${a.client}:${a.agent_id}`}
							agent={a}
							topAgent={topAgent}
						/>
					))}
				</ul>
			)}
		</div>
	);
}

function ToolsSection({
	toolCounts,
	burstCount,
}: {
	toolCounts: readonly [string, number][];
	burstCount: number;
}): React.ReactElement {
	const topTool = toolCounts[0]?.[1] ?? 0;
	return (
		<div>
			<Eyebrow as="div" className="mb-1">
				tools · {burstCount} in window
			</Eyebrow>
			{toolCounts.length === 0 ? (
				<p className="text-[var(--color-fg-4)]">no tool activity</p>
			) : (
				<ul className="space-y-0.5">
					{toolCounts.slice(0, 8).map(([tool, count]) => {
						const pct = topTool > 0 ? (count / topTool) * 100 : 0;
						return (
							<li
								key={tool}
								className="grid grid-cols-[1fr_auto] items-center gap-2"
							>
								<div className="flex items-center gap-2 min-w-0">
									<span className="truncate text-[var(--color-fg-2)]">
										{tool}
									</span>
									<div className="flex-1 h-1 bg-[var(--color-surface-1)] rounded-sm overflow-hidden">
										<div
											className="h-full bg-[color-mix(in_srgb,var(--ds-decision-force)_60%,transparent)]"
											style={{ width: `${pct}%` }}
										/>
									</div>
								</div>
								<span className="tabular-nums text-[var(--color-fg-4)]">
									{count}
								</span>
							</li>
						);
					})}
				</ul>
			)}
		</div>
	);
}

export function Legend(props: LegendProps): React.ReactElement {
	const { bursts, allBursts, showLivingKey } = props;
	const rosterSource = allBursts ?? bursts;

	const { toolCounts, decisionCounts, ruleCounts, unmatchedCount } = useMemo(
		() => summarizeBursts(bursts),
		[bursts],
	);

	const agentCounts = useMemo(() => agentRoster(rosterSource), [rosterSource]);

	return (
		<div className="flex flex-col gap-3 text-[11px] font-mono">
			<div className="rounded-sm border border-[var(--color-line-0)] bg-[var(--color-surface-0)] p-2 text-[10px] text-[var(--color-fg-3)] leading-relaxed">
				Each dot is one tool call by an AI agent. Color encodes the ssg rule
				decision; lines link calls from the same agent in time order.
			</div>

			{showLivingKey && <LivingKey />}

			<RulesSection ruleCounts={ruleCounts} unmatchedCount={unmatchedCount} />
			<DecisionsSection decisionCounts={decisionCounts} />
			<AgentsSection
				agentCounts={agentCounts}
				showRosterNote={Boolean(allBursts && allBursts !== bursts)}
			/>
			<ToolsSection toolCounts={toolCounts} burstCount={bursts.length} />
		</div>
	);
}
