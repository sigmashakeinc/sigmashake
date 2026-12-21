import { useState } from "react";
import type {
	EvalTrace,
	TraceStep,
	TraceConditionGroup,
	TraceCondition,
} from "../../core/trace-types";
import { ListRowButton } from "../ui/card";
import { DECISION_COLOR, toneTextStyle } from "../ui/tone";
import { Eyebrow } from "../ui/section-header";
import { ElectricBorder, ShinyText, StarBorder } from "../bits";

function CallGlyph(): React.ReactElement {
	return (
		<svg
			width="13"
			height="13"
			viewBox="0 0 24 24"
			fill="none"
			stroke="currentColor"
			strokeWidth={2.25}
			strokeLinecap="round"
			strokeLinejoin="round"
			aria-hidden
		>
			<path d="M4 6l6 6-6 6M12 18h8" />
		</svg>
	);
}

function RulesGlyph(): React.ReactElement {
	return (
		<svg
			width="13"
			height="13"
			viewBox="0 0 24 24"
			fill="none"
			stroke="currentColor"
			strokeWidth={2.25}
			strokeLinecap="round"
			strokeLinejoin="round"
			aria-hidden
		>
			<path d="M12 2 4 5v6c0 5 3.5 8.5 8 9 4.5-.5 8-4 8-9V5zM9 12l2 2 4-4" />
		</svg>
	);
}

function DecisionGlyph(): React.ReactElement {
	return (
		<svg
			width="13"
			height="13"
			viewBox="0 0 24 24"
			fill="none"
			stroke="currentColor"
			strokeWidth={2.25}
			strokeLinecap="round"
			strokeLinejoin="round"
			aria-hidden
		>
			<path d="M5 3v18M5 4h11l-2 4 2 4H5" />
		</svg>
	);
}

const LIVING_STYLES = `
@keyframes ssg-living-travel {
  0%   { top: 0%;   opacity: 1;    transform: translateX(0); }
  2%   { top: 14%;  opacity: 1;    transform: translateX(-3px); }
  4%   { top: 30%;  opacity: 1;    transform: translateX(3px); }
  6%   { top: 48%;  opacity: 1;    transform: translateX(-2px); }
  8%   { top: 66%;  opacity: 1;    transform: translateX(2px); }
  10%  { top: 84%;  opacity: 1;    transform: translateX(-1px); }
  12%  { top: 100%; opacity: .9;   transform: translateX(0); }
  20%  { top: 100%; opacity: .35;  transform: translateX(1.5px); }
  40%  { top: 100%; opacity: .2;   transform: translateX(-1.5px); }
  60%  { top: 100%; opacity: .35;  transform: translateX(1.5px); }
  80%  { top: 100%; opacity: .2;   transform: translateX(-1px); }
  100% { top: 100%; opacity: .28;  transform: translateX(0); }
}
.ssg-living-dot {
  animation-name: ssg-living-travel;
  animation-timing-function: cubic-bezier(0.4, 0, 0.2, 1);
  animation-iteration-count: infinite;
}
@keyframes ssg-chip-reveal {
  from { opacity: 0; transform: translateY(4px); }
  to   { opacity: 1; transform: translateY(0); }
}
.ssg-chip-reveal {
  animation: ssg-chip-reveal 240ms ease-out both;
}
@media (prefers-reduced-motion: reduce) {
  .ssg-living-dot {
    animation: none !important;
    top: var(--dot-static-top, 50%) !important;
    opacity: .45 !important;
    transform: none !important;
  }
  .ssg-chip-reveal {
    animation: none !important;
    opacity: 1 !important;
    transform: none !important;
  }
}
`;

interface DecisionMeta {
	label: string;
	textClass: string;
	bgClass: string;
	borderClass: string;
	icon: string;
}

const DECISION_META: Record<string, DecisionMeta> = {
	allow: {
		label: "Allowed",
		textClass: "text-[var(--ds-decision-allow)]",
		bgClass: "bg-[color-mix(in_srgb,var(--ds-decision-allow)_5%,transparent)]",
		borderClass: "border-[color:color-mix(in_srgb,var(--ds-decision-allow)_30%,transparent)]",
		icon: "✓",
	},
	block: {
		label: "Blocked",
		textClass: "text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2",
		bgClass: "bg-[color-mix(in_srgb,var(--ds-decision-block)_5%,transparent)]",
		borderClass: "border-[color:color-mix(in_srgb,var(--ds-decision-block)_30%,transparent)]",
		icon: "✕",
	},
	ask: {
		label: "Ask first",
		textClass: "text-[var(--ds-decision-ask)]",
		bgClass: "bg-[color-mix(in_srgb,var(--ds-decision-ask)_5%,transparent)]",
		borderClass: "border-[color:color-mix(in_srgb,var(--ds-decision-ask)_30%,transparent)]",
		icon: "?",
	},
	log: {
		label: "Logged",
		textClass: "text-[var(--ds-decision-force)]",
		bgClass: "bg-[color-mix(in_srgb,var(--ds-decision-force)_5%,transparent)]",
		borderClass: "border-[color:color-mix(in_srgb,var(--ds-decision-force)_30%,transparent)]",
		icon: "≡",
	},
	force: {
		label: "Force-allow",
		textClass: "text-[var(--ds-decision-log)]",
		bgClass: "bg-[color-mix(in_srgb,var(--ds-decision-log)_5%,transparent)]",
		borderClass: "border-[color:color-mix(in_srgb,var(--ds-decision-log)_30%,transparent)]",
		icon: "→",
	},
	shadow: {
		label: "Shadow",
		textClass: "text-[var(--ds-decision-shadow)]",
		bgClass: "bg-[color-mix(in_srgb,var(--ds-decision-shadow)_5%,transparent)]",
		borderClass: "border-[color:color-mix(in_srgb,var(--ds-decision-shadow)_30%,transparent)]",
		icon: "◌",
	},
};

function decisionMeta(decision: string): DecisionMeta {
	return (
		DECISION_META[decision] ?? {
			label: decision,
			textClass: "text-[var(--color-fg-1)]",
			bgClass: "bg-[var(--color-surface-1)]",
			borderClass: "border-[var(--color-line-1)]",
			icon: "·",
		}
	);
}

function truncate(s: string, max: number): string {
	if (s.length <= max) return s;
	return s.slice(0, max - 1) + "…";
}

function primaryInputValue(
	input: Record<string, unknown> | undefined,
): string {
	if (!input) return "";
	const v =
		input["command"] ??
		input["file_path"] ??
		input["path"] ??
		input["url"];
	if (v !== undefined && v !== null) {
		return truncate(String(v), 140);
	}
	return truncate(JSON.stringify(input), 140);
}

function durationLabel(ns: number): string {
	const us = ns / 1000;
	if (us < 1000) return `${Math.round(us)}µs`;
	return `${(us / 1000).toFixed(2)}ms`;
}

const LIVING_DOT_COUNT = 3;
const LIVING_DOT_CYCLE_S = 42;

function LivingRail({
	color,
	runKey,
}: {
	color: string;
	runKey: string;
}): React.ReactElement {
	return (
		<div className="relative flex justify-center py-0.5 h-5" aria-hidden>
			<div className="w-px h-full bg-[var(--color-line-1)]" />
			<div
				key={runKey}
				className="absolute inset-0"
				style={{ mixBlendMode: "screen" }}
			>
				{Array.from({ length: LIVING_DOT_COUNT }, (_, i) => (
					<span
						key={i}
						className="ssg-living-dot absolute left-1/2 w-[5px] h-[5px] -ml-[2.5px] rounded-full"
						style={
							{
								background: color,
								animationDuration: `${LIVING_DOT_CYCLE_S}s`,
								animationDelay: `${-(i * (LIVING_DOT_CYCLE_S / (LIVING_DOT_COUNT + 1)))}s`,
								"--dot-static-top": `${(i / (LIVING_DOT_COUNT - 1)) * 100}%`,
							} as React.CSSProperties
						}
					/>
				))}
			</div>
		</div>
	);
}

function ConditionRow({
	cond,
}: {
	cond: TraceCondition;
}): React.ReactElement {
	const marker = cond.matched ? (
		<span className="text-[var(--ds-decision-allow)] shrink-0">✓</span>
	) : (
		<span className="text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2 shrink-0">✗</span>
	);

	const expr = `${cond.negate ? "NOT " : ""}${cond.field} ${cond.operator} "${cond.value}"`;

	return (
		<div className="space-y-0.5">
			<div className="flex items-start gap-1.5 font-mono text-[10.5px]">
				{marker}
				<span
					className={
						cond.matched
							? "text-[var(--color-fg-1)]"
							: "text-[var(--color-fg-3)]"
					}
				>
					{expr}
				</span>
			</div>
			{cond.haystack !== "" && (
				<p className="pl-4 text-[10px] text-[var(--color-fg-4)] font-mono truncate">
					value seen:{" "}
					{cond.truncated
						? cond.haystack + "…"
						: cond.haystack}
				</p>
			)}
		</div>
	);
}

function ConditionGroups({
	groups,
}: {
	groups: TraceConditionGroup[];
}): React.ReactElement {
	if (groups.length === 0) {
		return (
			<p className="text-[10.5px] text-[var(--color-fg-4)] italic">
				No conditions (ambient or universal rule)
			</p>
		);
	}

	return (
		<div className="space-y-2">
			{groups.map((grp, gi) => (
				<div key={gi}>
					{gi > 0 && (
						<div className="flex items-center gap-2 my-1.5">
							<div className="flex-1 h-px bg-[var(--color-line-0)]" />
							<span className="text-[9.5px] font-semibold text-[var(--color-fg-4)] uppercase tracking-wide">
								OR
							</span>
							<div className="flex-1 h-px bg-[var(--color-line-0)]" />
						</div>
					)}
					<div
						className={`rounded-md border px-2.5 py-2 space-y-1.5 ${
							grp.matched
								? "border-[color:color-mix(in_srgb,var(--ds-decision-allow)_20%,transparent)] bg-[color-mix(in_srgb,var(--ds-decision-allow)_3%,transparent)]"
								: "border-[var(--color-line-0)] bg-[var(--color-surface-0)]/40"
						}`}
					>
						<div className="flex items-center gap-1.5 mb-1">
							<span
								className={`text-[9px] uppercase tracking-wide font-semibold ${
									grp.matched
										? "text-[var(--ds-decision-allow)]"
										: "text-[var(--color-fg-4)]"
								}`}
							>
								{grp.matched ? "group matched" : "group missed"}
							</span>
						</div>
						{grp.conditions.map((c, ci) => (
							<div key={ci}>
								{ci > 0 && (
									<div className="text-[9px] text-[var(--color-fg-4)] pl-4 mb-0.5 font-semibold uppercase tracking-wide">
										AND
									</div>
								)}
								<ConditionRow cond={c} />
							</div>
						))}
					</div>
				</div>
			))}
		</div>
	);
}

type StepMeta = ReturnType<typeof decisionMeta>;

function StepDecisionPill({
	meta,
	color,
	matched,
}: {
	meta: StepMeta;
	color: string;
	matched: boolean | undefined;
}): React.ReactElement {
	if (matched) {
		return (
			<StarBorder
				as="span"
				color={color}
				className="rounded-full"
				innerClassName="!bg-transparent !border-transparent !py-0 !px-1.5 !text-[9.5px] !font-semibold !rounded-full"
			>
				<span style={toneTextStyle(color)}>{meta.label}</span>
			</StarBorder>
		);
	}
	return (
		<span
			className={`inline-block rounded-full border px-1.5 py-0 text-[9.5px] font-semibold ${meta.textClass} ${meta.borderClass}`}
			style={{ borderColor: color + "44", ...toneTextStyle(color) }}
		>
			{meta.label}
		</span>
	);
}

function StepExceptionRow({
	exception,
}: {
	exception: NonNullable<TraceStep["exception"]>;
}): React.ReactElement {
	return (
		<>
			<dt className="text-[var(--color-fg-4)]">exception</dt>
			<dd className="text-[var(--ds-decision-ask)] text-[10px]">
				{exception.exception_id} · {exception.reason}
				{exception.expires_at
					? ` · expires ${new Date(exception.expires_at).toLocaleDateString()}`
					: ""}
			</dd>
		</>
	);
}

function StepMetaList({ step }: { step: TraceStep }): React.ReactElement {
	return (
		<dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-0.5 text-[10.5px]">
			<dt className="text-[var(--color-fg-4)]">priority</dt>
			<dd className="text-[var(--color-fg-2)] font-mono">{step.priority}</dd>

			<dt className="text-[var(--color-fg-4)]">target</dt>
			<dd className="text-[var(--color-fg-2)] font-mono">{step.target}</dd>

			{step.message && (
				<>
					<dt className="text-[var(--color-fg-4)]">message</dt>
					<dd className="text-[var(--color-fg-2)] break-words">{step.message}</dd>
				</>
			)}

			{step.source_file && (
				<>
					<dt className="text-[var(--color-fg-4)]">source</dt>
					<dd className="text-[var(--color-fg-2)] font-mono text-[10px] break-all">
						{step.source_file}
					</dd>
				</>
			)}

			{step.exception && <StepExceptionRow exception={step.exception} />}
		</dl>
	);
}

function StepRow({
	step,
	defaultOpen,
	matched,
}: {
	step: TraceStep;
	defaultOpen?: boolean;
	matched?: boolean;
}): React.ReactElement {
	const [open, setOpen] = useState(defaultOpen ?? false);
	const color = DECISION_COLOR[step.decision as keyof typeof DECISION_COLOR] ?? "var(--ds-decision-shadow)";
	const meta = decisionMeta(step.decision);

	return (
		<div
			className={`rounded-[var(--ss-radius-md)] border transition-colors ${
				open
					? "border-[var(--color-line-2)] bg-[var(--color-surface-1)]"
					: "border-[var(--color-line-0)] bg-[var(--color-surface-0)]/60 hover:border-[var(--color-line-1)]"
			}`}
		>
			<ListRowButton
				variant="bare"
				role="button"
				onClick={() => setOpen((v) => !v)}
				className="items-start px-3 py-2 hover:bg-transparent"
				aria-expanded={open}
				title={`${open ? "Collapse" : "Expand"} rule detail for ${step.rule_id}`}
			>
				<span
					className="mt-0.5 w-1.5 h-1.5 rounded-full shrink-0"
					style={{ background: color, marginTop: "5px" }}
					aria-hidden
				/>
				<div className="flex-1 min-w-0 space-y-0.5">
					<div className="flex items-center gap-2 flex-wrap">
						<span className="font-mono text-[11px] text-[var(--color-fg-1)] truncate max-w-[220px]">
							{step.rule_id}
						</span>
						<StepDecisionPill meta={meta} color={color} matched={matched} />
					</div>
					<p className="text-[10.5px] text-[var(--color-fg-3)] truncate">
						{step.explain}
					</p>
				</div>
				<span
					className="shrink-0 text-[var(--color-fg-4)] text-[10px] mt-0.5 ml-1"
					aria-hidden
				>
					{open ? "▲" : "▼"}
				</span>
			</ListRowButton>

			{open && (
				<div className="px-3 pb-3 pt-1 border-t border-[var(--color-line-0)] space-y-2">
					<StepMetaList step={step} />

					<div>
						<Eyebrow className="mb-1.5">
							Conditions
						</Eyebrow>
						<ConditionGroups groups={step.groups} />
					</div>
				</div>
			)}
		</div>
	);
}

interface SummaryRowProps {
	label: string;
	steps: TraceStep[];
}

function SummaryRow({ label, steps }: SummaryRowProps): React.ReactElement {
	const [open, setOpen] = useState(false);

	return (
		<div className="rounded-[var(--ss-radius-md)] border border-[var(--color-line-0)] bg-[var(--color-surface-0)]/40">
			<ListRowButton
				variant="bare"
				role="button"
				onClick={() => setOpen((v) => !v)}
				className="rounded-[var(--ss-radius-md)]"
				aria-expanded={open}
				title={`${open ? "Collapse" : "Expand"} ${label}`}
			>
				<span className="flex-1 text-[11px] text-[var(--color-fg-3)]">
					{label}
				</span>
				<span
					className="text-[var(--color-fg-4)] text-[10px]"
					aria-hidden
				>
					{open ? "▲" : "▼"}
				</span>
			</ListRowButton>

			{open && (
				<div
					className="max-h-[240px] overflow-y-auto px-2 pb-2 space-y-1 border-t border-[var(--color-line-0)]"
					style={{ paddingTop: "6px" }}
				>
					{steps.map((step, i) => (
						<div
							key={i}
							className="flex items-start gap-2 px-2 py-1.5 rounded-md bg-[var(--color-surface-0)]/60"
						>
							<span
								className="w-1.5 h-1.5 rounded-full shrink-0 mt-1"
								style={{
									background:
										DECISION_COLOR[step.decision as keyof typeof DECISION_COLOR] ?? "var(--ds-decision-shadow)",
								}}
								aria-hidden
							/>
							<div className="min-w-0 flex-1">
								<p className="font-mono text-[10.5px] text-[var(--color-fg-2)] truncate">
									{step.rule_id}
								</p>
								<p className="text-[10px] text-[var(--color-fg-4)] truncate">
									{step.explain}
								</p>
							</div>
						</div>
					))}
				</div>
			)}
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
	icon,
	shinyText,
}: {
	children?: React.ReactNode;
	icon?: React.ReactNode;
	shinyText?: string;
}): React.ReactElement {
	return (
		<Eyebrow className="flex items-center gap-1.5 mb-2">
			{icon && (
				<span className="shrink-0 opacity-80 text-[var(--color-fg-3)]" aria-hidden>
					{icon}
				</span>
			)}
			{shinyText ? (
				<ShinyText
					text={shinyText}
					speed={3}
					className="text-[9.5px] uppercase tracking-wide font-semibold"
				/>
			) : (
				children
			)}
		</Eyebrow>
	);
}

function CallNode({
	trace,
	call,
}: {
	trace: EvalTrace;
	call?: { tool: string; input: Record<string, unknown> };
}): React.ReactElement {
	const inputDisplay = primaryInputValue(call?.input);

	return (
		<MacroNode>
			<NodeLabel icon={<CallGlyph />}>Call</NodeLabel>
			<div className="space-y-2">
				<div className="flex items-center gap-2 flex-wrap">
					{call?.tool && (
						<span className="font-mono text-[13px] font-semibold text-[var(--color-fg-0)]">
							{call.tool}
						</span>
					)}
					<span className="inline-block rounded-full border border-[var(--color-brand)]/30 bg-[var(--color-brand)]/10 text-[var(--color-brand-text)] text-[10px] font-semibold px-2 py-0.5">
						capability: {trace.callCapability}
					</span>
				</div>
				{inputDisplay && (
					<div className="rounded-[var(--ss-radius-md)] border border-[var(--color-line-0)] bg-[var(--color-surface-0)] px-3 py-2">
						<Eyebrow className="mb-1">
							Primary input
						</Eyebrow>
						<code className="font-mono text-[11.5px] text-[var(--color-fg-1)] break-all">
							{inputDisplay}
						</code>
					</div>
				)}
			</div>
		</MacroNode>
	);
}

function RulesRegion({
	trace,
}: {
	trace: EvalTrace;
}): React.ReactElement {
	const steps = trace.steps ?? [];

	if (steps.length === 0) {
		return (
			<MacroNode>
				<NodeLabel icon={<RulesGlyph />}>Rules</NodeLabel>
				<p className="text-[12px] text-[var(--color-fg-3)] text-center py-4">
					No rule steps recorded — engine may be in off mode.
				</p>
			</MacroNode>
		);
	}

	const winner = steps.filter((s) => s.outcome === "winner");
	const contested = steps.filter(
		(s) => s.outcome === "superseded" || s.outcome === "suppressed",
	);
	const noMatch = steps.filter((s) => s.outcome === "no-match");
	const targetSkip = steps.filter((s) => s.outcome === "target-skip");
	const disabled = steps.filter((s) => s.outcome === "disabled");
	const ambient = steps.filter((s) => s.outcome === "ambient");

	let revealIdx = 0;

	return (
		<MacroNode>
			<NodeLabel icon={<RulesGlyph />}>
				Rules · {trace.rulesEvaluated} of {trace.rulesTotal} evaluated
			</NodeLabel>

			<div className="max-h-[420px] overflow-y-auto space-y-2 pr-0.5">
				{winner.length > 0 ? (
					winner.map((step, i) => (
						<div
							key={i}
							className="rounded-[var(--ss-radius-md)] border-l-2 border border-[var(--color-line-1)] ssg-chip-reveal"
							style={{
								borderLeftColor:
									DECISION_COLOR[step.decision as keyof typeof DECISION_COLOR] ??
									"var(--ds-decision-shadow)",
								background: "color-mix(in oklab, var(--color-surface-1), transparent 20%)",
								animationDelay: `${revealIdx++ * 40}ms`,
							}}
						>
							<StepRow step={step} defaultOpen={true} matched />
						</div>
					))
				) : (
					<div className="rounded-[var(--ss-radius-md)] border border-[var(--color-line-0)] bg-[var(--color-surface-0)]/40 px-3 py-2.5">
						<p className="text-[11px] text-[var(--color-fg-3)] italic">
							No rule matched — default allow applies
						</p>
					</div>
				)}

				{contested.length > 0 && (
					<div className="space-y-1.5">
						<Eyebrow className="px-1">
							Also matched · did not decide
						</Eyebrow>
						{contested.map((step, i) => (
							<div
								key={i}
								className="ssg-chip-reveal"
								style={{ animationDelay: `${revealIdx++ * 40}ms` }}
							>
								<StepRow step={step} defaultOpen={false} />
							</div>
						))}
					</div>
				)}

				{noMatch.length > 0 && (
					<div className="ssg-chip-reveal" style={{ animationDelay: `${revealIdx++ * 40}ms` }}>
						<SummaryRow
							label={`${noMatch.length} checked · no match`}
							steps={noMatch}
						/>
					</div>
				)}
				{targetSkip.length > 0 && (
					<div className="ssg-chip-reveal" style={{ animationDelay: `${revealIdx++ * 40}ms` }}>
						<SummaryRow
							label={`${targetSkip.length} skipped · wrong target`}
							steps={targetSkip}
						/>
					</div>
				)}
				{disabled.length > 0 && (
					<div className="ssg-chip-reveal" style={{ animationDelay: `${revealIdx++ * 40}ms` }}>
						<SummaryRow
							label={`${disabled.length} disabled`}
							steps={disabled}
						/>
					</div>
				)}
				{ambient.length > 0 && (
					<div className="ssg-chip-reveal" style={{ animationDelay: `${revealIdx++ * 40}ms` }}>
						<SummaryRow
							label={`${ambient.length} ambient`}
							steps={ambient}
						/>
					</div>
				)}
			</div>
		</MacroNode>
	);
}

function DecisionFooter({ trace }: { trace: EvalTrace }): React.ReactElement {
	return (
		<div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[10.5px] text-[var(--color-fg-3)] pt-1 border-t border-[var(--color-line-0)]/60">
			<span>
				{trace.rulesEvaluated} of {trace.rulesTotal} rules evaluated
			</span>
			<span className="text-[var(--color-fg-4)]">·</span>
			<span>{durationLabel(trace.durationNs)}</span>
			{trace.matchedRuleId && (
				<>
					<span className="text-[var(--color-fg-4)]">·</span>
					<a
						href={`/rules?focus=${encodeURIComponent(trace.matchedRuleId)}`}
						className="font-mono text-[var(--color-brand-text)] hover:underline"
						title="Jump to matched rule"
					>
						{trace.matchedRuleId}
					</a>
				</>
			)}
		</div>
	);
}

function downgradeNote(trace: EvalTrace): string | null {
	return trace.rawDecision !== trace.decision
		? `Downgraded from ${trace.rawDecision} by ${trace.mode} mode`
		: null;
}

function DecisionNode({
	trace,
}: {
	trace: EvalTrace;
}): React.ReactElement {
	const meta = decisionMeta(trace.decision);
	const color =
		DECISION_COLOR[trace.decision as keyof typeof DECISION_COLOR] ?? "var(--ds-decision-shadow)";
	const isDefaultAllow = !trace.matchedRuleId && trace.decision === "allow";
	const modeDowngraded = downgradeNote(trace);
	const electric = trace.decision === "block" || trace.decision === "ask";

	const node = (
		<MacroNode className={`${meta.bgClass} ${meta.borderClass}`}>
			<NodeLabel icon={<DecisionGlyph />} shinyText="Decision" />

			<div className="flex items-center gap-3 mb-3">
				<span
					className={`flex items-center justify-center w-9 h-9 rounded-full text-lg font-bold border ${meta.bgClass} ${meta.borderClass} ${meta.textClass}`}
				>
					{meta.icon}
				</span>
				<div>
					<p
						className={`text-[15px] font-semibold ${meta.textClass}`}
						style={toneTextStyle(color)}
					>
						{meta.label}
					</p>
					{isDefaultAllow && (
						<p className="text-[11px] text-[var(--color-fg-3)] mt-0.5">
							No rule matched — default allow
						</p>
					)}
				</div>
			</div>

			{trace.reason && (
				<div className="rounded-[var(--ss-radius-md)] border border-[var(--color-line-0)] bg-[var(--color-surface-0)]/60 px-3 py-2 mb-3">
					<Eyebrow className="mb-1">
						Why
					</Eyebrow>
					<p className="text-[12px] text-[var(--color-fg-1)] leading-relaxed">
						{trace.reason}
					</p>
				</div>
			)}

			{modeDowngraded && (
				<div className="flex items-start gap-2 rounded-[var(--ss-radius-md)] border border-[color:color-mix(in_srgb,var(--ds-decision-ask)_20%,transparent)] bg-[color-mix(in_srgb,var(--ds-decision-ask)_5%,transparent)] px-3 py-2 mb-3">
					<span className="text-[var(--ds-decision-ask)] text-[11px] shrink-0 mt-px">⚠</span>
					<p className="text-[11px] text-[var(--ds-decision-ask)] leading-snug">{modeDowngraded}</p>
				</div>
			)}

			{trace.matchedPattern && (
				<div className="mb-3">
					<Eyebrow className="mb-1">
						Matched pattern
					</Eyebrow>
					<code className="font-mono text-[10.5px] text-[var(--color-fg-2)] break-all">
						{trace.matchedPattern}
					</code>
				</div>
			)}

			<DecisionFooter trace={trace} />
		</MacroNode>
	);

	if (!electric) return node;

	return (
		<ElectricBorder color={color} borderRadius={8} chaos={0.08}>
			{node}
		</ElectricBorder>
	);
}

export function GraphInspector(props: {
	trace: EvalTrace;
	call?: { tool: string; input: Record<string, unknown> };
}): React.ReactElement {
	const { trace, call } = props;
	const railColor =
		DECISION_COLOR[trace.decision as keyof typeof DECISION_COLOR] ?? "var(--ds-decision-shadow)";
	const runKey = `${trace.matchedRuleId ?? "-"}:${trace.decision}:${trace.durationNs}`;

	return (
		<div className="space-y-0">
			<style>{LIVING_STYLES}</style>
			<CallNode trace={trace} call={call} />
			<LivingRail color={railColor} runKey={runKey} />
			<RulesRegion trace={trace} />
			<LivingRail color={railColor} runKey={runKey} />
			<DecisionNode trace={trace} />
		</div>
	);
}
