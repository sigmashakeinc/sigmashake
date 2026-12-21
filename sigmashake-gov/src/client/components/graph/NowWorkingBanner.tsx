import { useMemo, useRef } from "react";
import type { EvalBurst } from "../../core/eval-burst";
import { useEvalBurstBuffer, useEvalBurstSeq } from "../../hooks/useEvalBurst";
import { cn } from "../../lib/utils";
import { ElectricBorder, ShinyText } from "../bits";
import { clientGlyph } from "./effects";
import { sessionKeyOf } from "./types";
import { DECISION_COLOR, type DecisionId, toneTextStyle } from "../ui/tone";

const WINDOW_MS = 30_000;
const RULES_WINDOW_MS = 60_000;
const IDLE_MS = 5_000;

interface BannerDerived {
	idle: boolean;
	client: string;
	tool: string;
	ruleId: string | null;
	decision: string;
	evalsPerSec: string;
	allowPct: number;
	agents: number;
	topRules: string[];
}

function deriveStats(
	buffer: ReadonlyArray<EvalBurst>,
	sessionKey?: string,
): BannerDerived {
	const scoped = sessionKey
		? buffer.filter((b) => sessionKeyOf(b) === sessionKey)
		: buffer;
	const now = Date.now();
	const latest = scoped.length > 0 ? scoped[scoped.length - 1] : null;
	const idle = !latest || now - latest.ts_ms > IDLE_MS;

	if (idle || !latest) {
		return {
			idle: true,
			client: "",
			tool: "",
			ruleId: null,
			decision: "",
			evalsPerSec: "0.0",
			allowPct: 0,
			agents: 0,
			topRules: [],
		};
	}

	const recent = scoped.filter((b) => now - b.ts_ms <= WINDOW_MS);
	const allowCount = recent.filter((b) => b.decision === "allow").length;
	const allowPct =
		recent.length > 0 ? Math.round((allowCount / recent.length) * 100) : 0;
	const evalsPerSec = (recent.length / (WINDOW_MS / 1000)).toFixed(1);
	const agents = new Set(
		recent.map((b) => `${b.client}:${b.agent_id ?? "solo"}`),
	).size;

	const rulesWindow = scoped.filter(
		(b) => now - b.ts_ms <= RULES_WINDOW_MS && b.rule_id,
	);
	const freq = new Map<string, number>();
	for (const b of rulesWindow) {
		const rid = b.rule_id;
		if (rid) freq.set(rid, (freq.get(rid) ?? 0) + 1);
	}
	const topRules = [...freq.entries()]
		.sort((a, b) => b[1] - a[1])
		.slice(0, 4)
		.map(([id]) => id);

	return {
		idle: false,
		client: latest.client,
		tool: latest.tool,
		ruleId: latest.rule_id,
		decision: latest.decision,
		evalsPerSec,
		allowPct,
		agents,
		topRules,
	};
}

const DECISION_LABELS: Record<string, string> = {
	allow: "ALLOW",
	block: "BLOCK",
	ask: "ASK",
	log: "LOG",
	force: "FORCE",
	shadow: "SHADOW",
};

interface NowWorkingBannerProps {
	className?: string;
	sessionKey?: string;
	compact?: boolean;
}

interface BannerViewProps {
	derived: BannerDerived;
	decisionColor: string;
	decisionLabel: string;
	className: string | undefined;
}

function CompactBanner({
	derived,
	decisionColor,
	decisionLabel,
	className,
}: BannerViewProps): React.ReactElement {
	if (derived.idle) {
		return (
			<div
				className={cn(
					"pointer-events-none select-none",
					"flex items-center gap-1.5",
					"px-2 py-0.5",
					"bg-[var(--ds-material-popover)]",
					"font-mono text-[10px]",
					className,
				)}
			>
				<span className="status-dot bg-[var(--color-fg-4)] opacity-60" />
				<span className="uppercase tracking-wider text-[var(--color-fg-4)]">
					idle
				</span>
			</div>
		);
	}
	return (
		<div
			className={cn(
				"pointer-events-none select-none",
				"flex items-center gap-1.5 min-w-0",
				"px-2 py-0.5",
				"bg-[var(--ds-material-popover)]",
				"font-mono text-[10px]",
				className,
			)}
		>
			<span className="status-dot bg-[var(--ds-decision-allow)] pulse-soft shrink-0" />
			<span
				className="shrink-0 font-bold uppercase tracking-widest"
				style={toneTextStyle(decisionColor)}
			>
				{decisionLabel}
			</span>
			<span className="text-[var(--color-fg-4)] shrink-0">·</span>
			<span className="text-[var(--ds-text-secondary)] shrink-0">{derived.client}</span>
			<span className="text-[var(--color-fg-4)] shrink-0">·</span>
			<span className="text-[var(--color-fg-1)] truncate min-w-0">
				{derived.tool}
			</span>
		</div>
	);
}

function RuleChips({ topRules }: { topRules: readonly string[] }): React.ReactElement | null {
	if (topRules.length === 0) return null;
	return (
		<div className="flex items-center gap-1.5 text-[10px] text-[var(--color-fg-4)]">
			<span className="uppercase tracking-wider text-[9px]">rules</span>
			{topRules.map((r) => (
				<span
					key={r}
					className="px-1 py-0.5 rounded-sm bg-[var(--color-surface-2)] text-[var(--color-fg-3)]"
				>
					{r}
				</span>
			))}
		</div>
	);
}

function FullBannerBody({
	derived,
	decisionColor,
	decisionLabel,
	className,
	sessionKey,
}: BannerViewProps & { sessionKey: string | undefined }): React.ReactElement {
	const glyph = derived.client ? clientGlyph(derived.client) : "";
	return (
		<div
			className={cn(
				"pointer-events-none select-none",
				"flex flex-col gap-1 px-4 py-2.5 rounded-sm",
				"bg-[var(--ds-bg-surface)]",
				"border border-[var(--color-line-1)]",
				"font-mono",
				!sessionKey && "min-w-[280px] max-w-[460px]",
				className,
			)}
		>
			<div className="flex items-center gap-2 text-[10px] uppercase tracking-widest text-[var(--color-fg-4)]">
				<span className="status-dot bg-[var(--ds-decision-allow)] pulse-soft" />
				<span>now evaluating</span>
				<span className="ml-auto tabular-nums">
					{derived.evalsPerSec}/s · {derived.allowPct}% allow ·{" "}
					{derived.agents} {derived.agents === 1 ? "agent" : "agents"}
				</span>
			</div>

			<div className="flex items-center gap-2 text-[14px] text-[var(--color-fg-0)] tracking-tight">
				<span className="text-[var(--color-fg-3)] text-[11px] tabular-nums">
					[{glyph}]
				</span>
				<span className="text-[var(--ds-text-secondary)]">{derived.client}</span>
				<span className="text-[var(--color-fg-3)]">·</span>
				<ShinyText
					text={derived.tool}
					color="var(--color-fg-0)"
					shineColor="var(--ds-text-primary)"
					className="font-semibold truncate"
				/>
				{derived.ruleId && (
					<>
						<span className="text-[var(--color-fg-3)]">-&gt;</span>
						<span className="text-[var(--color-fg-2)] text-[12px]">
							{derived.ruleId}
						</span>
					</>
				)}
				<span
					className="ml-auto text-[13px] font-bold tabular-nums"
					style={toneTextStyle(decisionColor)}
				>
					{decisionLabel}
				</span>
			</div>

			<RuleChips topRules={derived.topRules} />
		</div>
	);
}

function FullBanner(
	props: BannerViewProps & { sessionKey: string | undefined },
): React.ReactElement {
	const { derived, decisionColor, className } = props;
	if (derived.idle) {
		return (
			<div
				className={cn(
					"pointer-events-none select-none",
					"flex items-center justify-center gap-2",
					"px-4 py-2 rounded-sm",
					"bg-[var(--ds-bg-surface)]",
					"border border-[var(--color-line-1)]",
					"font-mono text-[11px] text-[var(--color-fg-4)]",
					className,
				)}
			>
				<span className="status-dot bg-[var(--color-fg-4)] pulse-soft" />
				<span className="uppercase tracking-wider">waiting for activity</span>
			</div>
		);
	}

	return (
		<ElectricBorder color={decisionColor} borderRadius={6} chaos={0.08}>
			<FullBannerBody {...props} />
		</ElectricBorder>
	);
}

export function NowWorkingBanner({
	className,
	sessionKey,
	compact = false,
}: NowWorkingBannerProps): React.ReactElement {
	const buffer = useEvalBurstBuffer();
	const burstSeq = useEvalBurstSeq();
	const lastSeqRef = useRef(-1);
	const derivedRef = useRef<BannerDerived | null>(null);

	const derived = useMemo(() => {
		if (lastSeqRef.current === burstSeq && derivedRef.current) {
			return derivedRef.current;
		}
		lastSeqRef.current = burstSeq;
		const next = deriveStats(buffer, sessionKey);
		derivedRef.current = next;
		return next;
	}, [buffer, burstSeq, sessionKey]);

	const decisionColor = derived.decision
		? (DECISION_COLOR[derived.decision as DecisionId] ?? "var(--ds-decision-shadow)")
		: "var(--ds-decision-shadow)";
	const decisionLabel = derived.decision
		? (DECISION_LABELS[derived.decision] ?? derived.decision)
		: "";

	if (compact) {
		return (
			<CompactBanner
				derived={derived}
				decisionColor={decisionColor}
				decisionLabel={decisionLabel}
				className={className}
			/>
		);
	}
	return (
		<FullBanner
			derived={derived}
			decisionColor={decisionColor}
			decisionLabel={decisionLabel}
			className={className}
			sessionKey={sessionKey}
		/>
	);
}
