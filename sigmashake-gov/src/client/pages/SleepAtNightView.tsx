import { toneTextStyle } from "../components/ui/tone";
import { useEffect, useMemo, useState } from "react";
import {
	getCategoryMeta,
	RULE_CATEGORIES,
} from "../core/categories";
import { ClickSpark, CountUp, ElectricBorder, GradientText } from "../components/bits";
import { useEvalBurstBuffer } from "../hooks/useEvalBurst";
import { useFetch } from "../hooks/useFetch";
import { useSleepMode } from "../hooks/useSleepMode";
import { roleLimit } from "../lib/whoami";
import { hydrateRingNow } from "../hooks/sseStore";
import { useSseEvents } from "../hooks/useSseEvents";

interface CountersData {
	evals_today?: number;
	blocked_today?: number;
	asked_today?: number;
	total_evals?: number;
}

interface RuleLite {
	id: string;
	category?: string;
	decision?: string;
	enabled?: boolean;
}
interface RulesData {
	rules: RuleLite[];
}

const DECISION_COLOR: Record<string, string> = {
	block: "var(--ss-decision-block)",
	ask: "var(--ss-decision-ask)",
	log: "var(--ss-decision-log)",
	allow: "var(--ss-decision-allow)",
	force: "var(--ss-decision-force)",
	shadow: "var(--ss-decision-shadow)",
};

function decisionVerb(d: string): string {
	switch (d) {
		case "block":
			return "BLOCKED";
		case "ask":
			return "HELD";
		case "force":
			return "REWROTE";
		case "log":
			return "logged";
		case "allow":
			return "allowed";
		default:
			return d;
	}
}

function clockString(ts: number): string {
	const d = new Date(ts);
	const hh = String(d.getHours()).padStart(2, "0");
	const mm = String(d.getMinutes()).padStart(2, "0");
	const ss = String(d.getSeconds()).padStart(2, "0");
	return `${hh}:${mm}:${ss}`;
}

function shortTime(ts: number): string {
	const d = new Date(ts);
	return `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}:${String(d.getSeconds()).padStart(2, "0")}`;
}

const TITLE_COLORS = ["var(--ds-text-primary)", "var(--ds-decision-log)", "var(--ds-text-primary)"];

const SECURITY_CATEGORIES = RULE_CATEGORIES.filter((c) => c.security);

type Burst = ReturnType<typeof useEvalBurstBuffer>[number];
type Sleep = ReturnType<typeof useSleepMode>;

interface AgentSummary {
	key: string;
	client: string;
	lastTool: string;
	lastTs: number;
	lastDecision: string;
}

function countDecision(bursts: readonly Burst[], decision: string): number {
	return bursts.filter((b) => b.decision === decision).length;
}

function summarizeAgents(bursts: readonly Burst[]): AgentSummary[] {
	const map = new Map<string, AgentSummary>();
	for (const b of bursts) {
		const key = `${b.client}:${b.agent_id ?? "solo"}`;
		const prev = map.get(key);
		if (!prev || b.ts_ms >= prev.lastTs) {
			map.set(key, {
				key,
				client: b.client || "agent",
				lastTool: b.tool,
				lastTs: b.ts_ms,
				lastDecision: b.decision,
			});
		}
	}
	return [...map.values()].sort((a, b) => b.lastTs - a.lastTs).slice(0, 8);
}

function countByCategory(bursts: readonly Burst[], ruleCategory: Map<string, string>): Map<string, number> {
	const counts = new Map<string, number>();
	for (const b of bursts) {
		if (b.decision !== "block" && b.decision !== "ask") continue;
		const cat = b.rule_id ? ruleCategory.get(b.rule_id) : undefined;
		if (!cat) continue;
		counts.set(cat, (counts.get(cat) ?? 0) + 1);
	}
	return counts;
}

function countCovered(rules: RuleLite[], declaredCount: number): number {
	const enabledCats = new Set<string>();
	for (const r of rules) {
		if (r.enabled !== false && r.category) enabledCats.add(r.category);
	}
	if (enabledCats.size === 0 && declaredCount > 0) {
		return Math.min(declaredCount, SECURITY_CATEGORIES.length);
	}
	return SECURITY_CATEGORIES.filter((c) => enabledCats.has(c.id)).length;
}

function rearmLabelOf(rearmAt: number | null | undefined): string {
	return rearmAt
		? `until ${new Date(rearmAt).toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" })}`
		: "until you stand down";
}

function categoryByRule(rules: RuleLite[]): Map<string, string> {
	const m = new Map<string, string>();
	for (const r of rules) {
		if (r.category) m.set(r.id, r.category);
	}
	return m;
}

function tonightCounts(bursts: readonly Burst[], counters: CountersData | null) {
	const c: CountersData = counters ?? {};
	return {
		blockedTonight: countDecision(bursts, "block") || c.blocked_today || 0,
		heldTonight: countDecision(bursts, "ask") || c.asked_today || 0,
		watching: c.total_evals ?? c.evals_today ?? 0,
	};
}

function useNightWatchData(sleep: Sleep) {
	const bursts = useEvalBurstBuffer();
	const sse = useSseEvents(["counters-updated", "rules-changed"]);
	const { data: counters } = useFetch<CountersData>("/api/state/counters", [
		sse["counters-updated"],
	]);
	const { data: rulesData } = useFetch<RulesData>("/api/json/rules", [
		sse["rules-changed"],
	]);

	useEffect(() => {
		hydrateRingNow();
	}, []);

	const [now, setNow] = useState(() => Date.now());
	useEffect(() => {
		const id = setInterval(() => setNow(Date.now()), 1000);
		return () => clearInterval(id);
	}, []);

	const ruleCategory = useMemo(() => categoryByRule(rulesData?.rules ?? []), [rulesData]);

	const categoryCounts = useMemo(
		() => countByCategory(bursts, ruleCategory),
		[bursts, ruleCategory],
	);

	const coveredCount = useMemo(
		() => countCovered(rulesData?.rules ?? [], sleep.coveredCategories.length),
		[rulesData, sleep.coveredCategories],
	);

	const agents = useMemo(() => summarizeAgents(bursts), [bursts]);

	const feed = useMemo(() => bursts.slice(-80).reverse(), [bursts]);

	const { blockedTonight, heldTonight, watching } = tonightCounts(bursts, counters);

	return {
		now,
		feed,
		agents,
		categoryCounts,
		coveredCount,
		blockedTonight,
		heldTonight,
		watching,
	};
}

type NightWatch = ReturnType<typeof useNightWatchData>;

function SleepHeaderStats({ sleep, watch }: { sleep: Sleep; watch: NightWatch }) {
	const { blockedTonight } = watch;
	return (
		<div className="ss-sleep-stat-row">
			{blockedTonight > 0 ? (
				<ElectricBorder borderRadius={8} color="var(--ss-decision-block)">
					<Stat n={blockedTonight} label="blocked" color="var(--ss-decision-block)" />
				</ElectricBorder>
			) : (
				<Stat n={blockedTonight} label="blocked" color="var(--ss-decision-block)" />
			)}
			<Stat n={watch.heldTonight} label="held" color="var(--ss-decision-ask)" />
			<Stat n={watch.agents.length} label="agents" color="var(--ss-decision-force)" />
			<Stat
				n={`${watch.coveredCount}/${SECURITY_CATEGORIES.length}`}
				label="covered"
				color="var(--ss-decision-allow)"
			/>
			<Stat
				n={sleep.generatedRulesCount}
				label="auto-rules"
				color="var(--ss-decision-log)"
			/>
		</div>
	);
}

function SleepHeader({ sleep, watch, onMinimize }: { sleep: Sleep; watch: NightWatch; onMinimize: () => void }) {
	return (
		<header className="ss-sleep-header">
			<div className="ss-sleep-brand">
				<span className="ss-sleep-moon" aria-hidden="true">🌙</span>
				<div>
					<div className="ss-sleep-title">
						<GradientText colors={TITLE_COLORS}>
							SLEEP AT NIGHT
						</GradientText>
					</div>
					<div className="ss-sleep-sub">
						Watching {rearmLabelOf(sleep.rearmAt)} · {clockString(watch.now)}
					</div>
				</div>
			</div>
			<SleepHeaderStats sleep={sleep} watch={watch} />
			<div className="ss-sleep-actions">
				<span className="inline-block shrink-0">
					<ClickSpark sparkColor="var(--color-fg-2)">
						<button
							type="button"
							className="ss-sleep-btn ss-sleep-btn-ghost"
							onClick={onMinimize}
							title="Hide the night-watch and show the classic dashboard (Sleep at Night stays ON)"
						>
							Classic view
						</button>
					</ClickSpark>
				</span>
				<span className="inline-block shrink-0">
					<ClickSpark sparkColor="var(--ss-decision-ask)">
						<button
							type="button"
							className="ss-sleep-btn ss-sleep-btn-wake"
							disabled={sleep.saving || sleep.locked}
							onClick={() => void sleep.setEnabled(false)}
							title={roleLimit("config_admin", "Stand down — disarm Sleep at Night and remove its guardrails")}
						>
							{sleep.saving ? "Standing down…" : "Wake — stand down"}
						</button>
					</ClickSpark>
				</span>
			</div>
		</header>
	);
}

function FeedRow({ b }: { b: Burst }) {
	const color = DECISION_COLOR[b.decision] ?? "var(--color-fg-2)";
	const loud = b.decision === "block" || b.decision === "ask";
	return (
		<div
			className="ss-sleep-feed-row"
			data-loud={loud ? "true" : "false"}
		>
			<span className="ss-sleep-feed-time">{shortTime(b.ts_ms)}</span>
			<span
				className="ss-sleep-feed-dot"
				style={{ background: color }}
			/>
			<span className="ss-sleep-feed-verb" style={toneTextStyle(color)}>
				{decisionVerb(b.decision)}
			</span>
			<span className="ss-sleep-feed-tool">{b.tool}</span>
			<span className="ss-sleep-feed-detail" title={b.message ?? b.input_preview}>
				{b.input_preview || b.message || ""}
			</span>
			<span className="ss-sleep-feed-client">{b.client}</span>
		</div>
	);
}

function LiveFeedPanel({ feed }: { feed: Burst[] }) {
	return (
		<section className="ss-sleep-panel ss-sleep-feed">
			<h2 className="ss-sleep-panel-title">Live feed</h2>
			<div className="ss-sleep-feed-list">
				{feed.length === 0 && (
					<div className="ss-sleep-empty">
						All quiet. Every tool call your agents make appears here the
						instant SSG rules on it.
					</div>
				)}
				{feed.map((b, i) => (
					<FeedRow key={`${b.ts_ms}-${b.tool}-${i}`} b={b} />
				))}
			</div>
		</section>
	);
}

function CoverageCell({ id, count }: { id: string; count: number }) {
	const meta = getCategoryMeta(id);
	return (
		<div
			className="ss-sleep-cell"
			data-hot={count > 0 ? "true" : "false"}
			style={{ ["--cat" as string]: meta.color }}
			title={`${meta.title} — ${meta.description}`}
		>
			<span className="ss-sleep-cell-icon">{meta.icon}</span>
			<span className="ss-sleep-cell-name">{meta.title}</span>
			<span className="ss-sleep-cell-count">{count}</span>
			<span className="ss-sleep-cell-attack">
				{meta.attack ? meta.attack.id : ""}
			</span>
		</div>
	);
}

function CoveragePanel({ sleep, categoryCounts }: { sleep: Sleep; categoryCounts: Map<string, number> }) {
	return (
		<section className="ss-sleep-panel ss-sleep-coverage">
			<h2 className="ss-sleep-panel-title">Threat coverage</h2>
			<div className="ss-sleep-matrix">
				{SECURITY_CATEGORIES.map((c) => (
					<CoverageCell key={c.id} id={c.id} count={categoryCounts.get(c.id) ?? 0} />
				))}
			</div>

			<h2 className="ss-sleep-panel-title ss-sleep-layers-title">
				What SSG set up for you
			</h2>
			<div className="ss-sleep-layers">
				<Layer on={sleep.layers.rules} label="Protective rule bundle" />
				<Layer on={sleep.layers.selfProtection} label="Self-protection (agent can't remove SSG)" />
				<Layer on={sleep.layers.failClosed} label="Fail-closed (daemon down ⇒ block)" />
				<Layer on={sleep.layers.hooks} label="Agent-host hooks wired" />
				<Layer
					on={sleep.layers.instructionFiles > 0}
					label={`Instruction files (${sleep.layers.instructionFiles} guarded)`}
				/>
				<Layer on={sleep.layers.memory} label="Protective memory note" />
				<Layer on={sleep.layers.watch} label="Continuous watch & auto-protect" />
			</div>
		</section>
	);
}

function AgentRow({ a, now }: { a: AgentSummary; now: number }) {
	const idle = now - a.lastTs > 30_000;
	return (
		<div className="ss-sleep-agent-row">
			<span
				className="ss-sleep-agent-dot"
				data-idle={idle ? "true" : "false"}
			/>
			<span className="ss-sleep-agent-name">{a.client}</span>
			<span className="ss-sleep-agent-act">
				{idle ? "idle" : a.lastTool}
			</span>
		</div>
	);
}

function AgentsPanel({ agents, now, watching }: { agents: AgentSummary[]; now: number; watching: number }) {
	return (
		<section className="ss-sleep-panel ss-sleep-agents">
			<h2 className="ss-sleep-panel-title">Agents</h2>
			<div className="ss-sleep-agent-list">
				{agents.length === 0 && (
					<div className="ss-sleep-empty">
						No agent activity yet. When an AI agent makes a tool call, it
						shows up here.
					</div>
				)}
				{agents.map((a) => (
					<AgentRow key={a.key} a={a} now={now} />
				))}
			</div>
			<div className="ss-sleep-bigstat">
				<div className="ss-sleep-bigstat-n">
				<CountUp to={watching} duration={0.8} separator="," />
			</div>
				<div className="ss-sleep-bigstat-l">tool calls watched</div>
			</div>
			<div className="ss-sleep-reassure">
				You can sleep. SSG is holding the line — every block is reversible
				in the morning.
			</div>
		</section>
	);
}

export function SleepAtNightView({
	onMinimize,
}: {
	onMinimize: () => void;
}) {
	const sleep = useSleepMode();
	const watch = useNightWatchData(sleep);

	return (
		<div className="ss-sleep-overlay" data-theme="dark" role="region" aria-label="Sleep at Night night-watch">
			<SleepHeader sleep={sleep} watch={watch} onMinimize={onMinimize} />

			<div className="ss-sleep-grid">
				<LiveFeedPanel feed={watch.feed} />
				<CoveragePanel sleep={sleep} categoryCounts={watch.categoryCounts} />
				<AgentsPanel agents={watch.agents} now={watch.now} watching={watch.watching} />
			</div>
		</div>
	);
}

function Stat({
	n,
	label,
	color,
}: {
	n: number | string;
	label: string;
	color: string;
}) {
	return (
		<div className="ss-sleep-stat">
			<span className="ss-sleep-stat-n" style={toneTextStyle(color)}>
				{typeof n === "number" ? <CountUp to={n} duration={0.6} separator="," /> : n}
			</span>
			<span className="ss-sleep-stat-l">{label}</span>
		</div>
	);
}

function Layer({ on, label }: { on: boolean; label: string }) {
	return (
		<div className="ss-sleep-layer" data-on={on ? "true" : "false"}>
			<span className="ss-sleep-layer-mark" aria-hidden="true">
				{on ? "✓" : "○"}
			</span>
			<span className="ss-sleep-layer-label">{label}</span>
		</div>
	);
}

export function SleepActiveBanner({ onOpen }: { onOpen: () => void }) {
	return (
		<div className="ss-sleep-active-banner">
			<span className="ss-sleep-moon" aria-hidden="true">🌙</span>
			<span>Sleep at Night is ON — SSG is autonomously guarding this machine.</span>
			<button
				type="button"
				className="ss-sleep-btn ss-sleep-btn-ghost"
				onClick={onOpen}
				title="Open the Sleep at Night night-watch surface"
			>
				Open night-watch
			</button>
		</div>
	);
}
