import type { EvalTrace } from "../../core/trace-types";
import { explainToolCall, friendlyToolVerb } from "../../lib/tool-explainer";
import {
	AVERTED_HARM_CATEGORY_META,
	resolveAvertedHarm,
} from "../../data/avertedHarm";
import { ElectricBorder, SpotlightCard } from "../bits";
import { DECISION_COLOR, toneTextStyle } from "../ui/tone";
import { Eyebrow } from "../ui/section-header";

interface VerdictMeta {
	label: string;
	verb: string;
	textClass: string;
	bgClass: string;
	borderClass: string;
	icon: string;
}

const VERDICT_META: Record<string, VerdictMeta> = {
	block: {
		label: "SSG blocked it",
		verb: "blocked",
		textClass: "text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2",
		bgClass: "bg-[color-mix(in_srgb,var(--ds-decision-block)_5%,transparent)]",
		borderClass: "border-[color:color-mix(in_srgb,var(--ds-decision-block)_30%,transparent)]",
		icon: "✕",
	},
	ask: {
		label: "SSG paused and asked you",
		verb: "paused",
		textClass: "text-[var(--ds-decision-ask)]",
		bgClass: "bg-[color-mix(in_srgb,var(--ds-decision-ask)_5%,transparent)]",
		borderClass: "border-[color:color-mix(in_srgb,var(--ds-decision-ask)_30%,transparent)]",
		icon: "?",
	},
	force: {
		label: "A rule explicitly allowed it",
		verb: "force-allowed",
		textClass: "text-[var(--ds-decision-log)]",
		bgClass: "bg-[color-mix(in_srgb,var(--ds-decision-log)_5%,transparent)]",
		borderClass: "border-[color:color-mix(in_srgb,var(--ds-decision-log)_30%,transparent)]",
		icon: "→",
	},
	allow: {
		label: "SSG allowed it",
		verb: "allowed",
		textClass: "text-[var(--ds-decision-allow)]",
		bgClass: "bg-[color-mix(in_srgb,var(--ds-decision-allow)_5%,transparent)]",
		borderClass: "border-[color:color-mix(in_srgb,var(--ds-decision-allow)_30%,transparent)]",
		icon: "✓",
	},
	log: {
		label: "SSG allowed it and logged it",
		verb: "logged",
		textClass: "text-[var(--ds-decision-force)]",
		bgClass: "bg-[color-mix(in_srgb,var(--ds-decision-force)_5%,transparent)]",
		borderClass: "border-[color:color-mix(in_srgb,var(--ds-decision-force)_30%,transparent)]",
		icon: "≡",
	},
};

function verdictMeta(decision: string): VerdictMeta {
	return (
		VERDICT_META[decision] ?? {
			label: `SSG decided: ${decision}`,
			verb: decision,
			textClass: "text-[var(--color-fg-1)]",
			bgClass: "bg-[var(--color-surface-1)]",
			borderClass: "border-[var(--color-line-1)]",
			icon: "·",
		}
	);
}

function winnerCategory(trace: EvalTrace): string | null {
	const winner = (trace.steps ?? []).find((s) => s.outcome === "winner");
	if (!winner) return null;
	const maybe = winner as unknown as { category?: unknown };
	return typeof maybe.category === "string" ? maybe.category : null;
}

function Rail({ severed }: { severed?: boolean }): React.ReactElement {
	return (
		<div className="flex justify-center py-0.5" aria-hidden>
			<div
				className="w-px h-5"
				style={
					severed
						? {
								borderLeft: "2px dashed var(--color-line-1)",
								opacity: 0.5,
							}
						: { background: "var(--color-line-1)" }
				}
			/>
		</div>
	);
}

function MacroNode({
	children,
	className,
}: {
	children: React.ReactNode;
	className?: string;
}): React.ReactElement {
	return (
		<div
			className={`rounded-[var(--ss-radius-md)] border border-[var(--color-line-1)] bg-[var(--color-surface-1)] p-4 ${className ?? ""}`}
		>
			{children}
		</div>
	);
}

function NodeLabel({
	children,
}: {
	children: React.ReactNode;
}): React.ReactElement {
	return (
		<Eyebrow className="mb-2">
			{children}
		</Eyebrow>
	);
}

function TriedBeat({
	call,
}: {
	call?: { tool: string; input: Record<string, unknown> };
}): React.ReactElement {
	const tool = call?.tool ?? "";
	const headline = friendlyToolVerb(tool);
	const detail = call
		? explainToolCall(tool, safeJson(call.input)).detail
		: `${headline}.`;

	return (
		<MacroNode>
			<NodeLabel>What the AI tried</NodeLabel>
			<div className="flex items-start gap-3">
				<span className="text-[20px] leading-none shrink-0 mt-0.5" aria-hidden>
					🤖
				</span>
				<div className="min-w-0">
					<p className="text-[14px] font-semibold text-[var(--color-fg-0)] leading-snug">
						{headline}
					</p>
					<p className="text-[12px] text-[var(--color-fg-2)] leading-relaxed mt-0.5">
						{detail}
					</p>
				</div>
			</div>
		</MacroNode>
	);
}

function DidBeat({ trace }: { trace: EvalTrace }): React.ReactElement {
	const meta = verdictMeta(trace.decision);
	const color =
		DECISION_COLOR[trace.decision as keyof typeof DECISION_COLOR] ??
		"var(--ds-decision-shadow)";
	const modeDowngraded =
		trace.rawDecision !== trace.decision
			? `Downgraded from ${trace.rawDecision} by ${trace.mode} mode`
			: null;

	return (
		<MacroNode className={`${meta.bgClass} ${meta.borderClass}`}>
			<NodeLabel>What SSG did</NodeLabel>
			<div className="flex items-center gap-3 mb-2.5">
				<span
					className={`flex items-center justify-center w-9 h-9 rounded-full text-lg font-bold border ${meta.bgClass} ${meta.borderClass}`}
					style={{ ...toneTextStyle(color), borderColor: color + "55" }}
					aria-hidden
				>
					{meta.icon}
				</span>
				<p
					className={`text-[15px] font-semibold ${meta.textClass}`}
					style={toneTextStyle(color)}
				>
					{meta.label}
				</p>
			</div>

			{trace.reason ? (
				<div className="rounded-[var(--ss-radius-md)] border border-[var(--color-line-0)] bg-[var(--color-surface-0)]/60 px-3 py-2">
					<Eyebrow className="mb-1">
						Why
					</Eyebrow>
					<p className="text-[12px] text-[var(--color-fg-1)] leading-relaxed">
						{trace.reason}
					</p>
				</div>
			) : (
				<p className="text-[11.5px] text-[var(--color-fg-3)] italic">
					No rule matched — SSG allows actions no rule covers.
				</p>
			)}

			{modeDowngraded && (
				<div className="flex items-start gap-2 rounded-[var(--ss-radius-md)] border border-[color:color-mix(in_srgb,var(--ds-decision-ask)_20%,transparent)] bg-[color-mix(in_srgb,var(--ds-decision-ask)_5%,transparent)] px-3 py-2 mt-2.5">
					<span className="text-[var(--ds-decision-ask)] text-[11px] shrink-0 mt-px" aria-hidden>
						⚠
					</span>
					<p className="text-[11px] text-[var(--ds-decision-ask)] leading-snug">
						{modeDowngraded}
					</p>
				</div>
			)}

			{trace.matchedRuleId && (
				<div className="pt-2.5 mt-2.5 border-t border-[var(--color-line-0)]/60 text-[10.5px] text-[var(--color-fg-3)]">
					rule&nbsp;
					<a
						href={`/rules?focus=${encodeURIComponent(trace.matchedRuleId)}`}
						className="font-mono text-[var(--color-brand-text)] hover:underline"
						title="Jump to the rule that decided this"
					>
						{trace.matchedRuleId}
					</a>
				</div>
			)}
		</MacroNode>
	);
}

function savedBeatLabel(blocked: boolean, asked: boolean): string {
	if (blocked) return "What it saved you from";
	if (asked) return "What you'd be confirming";
	return "What this would do";
}

function CutOffBadge({
	blocked,
	categoryLabel,
}: {
	blocked: boolean;
	categoryLabel: string | undefined;
}): React.ReactElement {
	const tone = blocked ? DECISION_COLOR.block : DECISION_COLOR.ask;
	return (
		<div className="flex items-center gap-2 mt-2">
			<span
				className="inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-[10px] font-semibold"
				style={{
					...toneTextStyle(tone),
					borderColor: `color-mix(in srgb, ${tone} 33%, transparent)`,
					background: `color-mix(in srgb, ${tone} 8%, transparent)`,
				}}
			>
				<span aria-hidden>✕</span>
				{blocked ? "Cut off by SSG" : "Held until you approve"}
			</span>
			<span className="text-[10.5px] text-[var(--color-fg-4)]">
				{categoryLabel ?? "averted"}
			</span>
		</div>
	);
}

function SavedBeat({
	trace,
	scenarioEffect,
}: {
	trace: EvalTrace;
	scenarioEffect?: string | null;
}): React.ReactElement | null {
	const harm = resolveAvertedHarm({
		ruleId: trace.matchedRuleId,
		category: winnerCategory(trace),
		ruleReason: trace.reason,
		scenarioEffect,
	});

	if (!harm) return null;

	const blocked = trace.decision === "block";
	const asked = trace.decision === "ask";
	const catMeta = AVERTED_HARM_CATEGORY_META[harm.category];

	const cutOff = blocked || asked;

	const beat = (
		<MacroNode
			className={
				cutOff
					? "border-[var(--color-line-2)] bg-[var(--color-surface-0)]/40"
					: undefined
			}
		>
			<NodeLabel>{savedBeatLabel(blocked, asked)}</NodeLabel>

			<div className="flex items-start gap-3">
				<span className="text-[20px] leading-none shrink-0 mt-0.5" aria-hidden>
					{harm.emoji}
				</span>
				<div className="min-w-0 flex-1">
					<p
						className={`text-[13px] leading-relaxed ${
							cutOff
								? "text-[var(--color-fg-3)] line-through decoration-red-400/60 decoration-2"
								: "text-[var(--color-fg-1)]"
						}`}
					>
						{harm.consequence}
					</p>

					{cutOff && (
						<CutOffBadge blocked={blocked} categoryLabel={catMeta?.label} />
					)}
				</div>
			</div>
		</MacroNode>
	);

	if (!blocked) return beat;
	return (
		<ElectricBorder color={DECISION_COLOR.block} borderRadius={8}>
			{beat}
		</ElectricBorder>
	);
}

export function AvertedHarmView(props: {
	trace: EvalTrace;
	call?: { tool: string; input: Record<string, unknown> };
	scenarioEffect?: string | null;
}): React.ReactElement {
	const { trace, call, scenarioEffect } = props;
	const cutOff = trace.decision === "block" || trace.decision === "ask";

	return (
		<SpotlightCard bare className="space-y-0">
			<TriedBeat call={call} />
			<Rail />
			<DidBeat trace={trace} />
			<Rail severed={cutOff} />
			<SavedBeat trace={trace} scenarioEffect={scenarioEffect} />
		</SpotlightCard>
	);
}

function safeJson(input: Record<string, unknown> | undefined): string {
	if (!input) return "{}";
	try {
		return JSON.stringify(input);
	} catch {
		return "{}";
	}
}
