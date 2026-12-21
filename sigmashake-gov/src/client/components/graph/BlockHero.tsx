import { useEffect, useRef, useState } from "react";
import type { EvalBurst } from "../../core/eval-burst";
import { useEvalBurst, useEvalBurstSeq } from "../../hooks/useEvalBurst";
import { shouldReduceMotion } from "../../lib/anima";
import { after } from "../../lib/timers";
import { CountUp, ElectricBorder } from "../bits";
import { sessionKeyOf } from "./types";
import { DECISION_COLOR, toneTextStyle } from "../ui/tone";

const VISIBLE_MS = 900;
const FADE_IN_MS = 180;
const FADE_OUT_MS = 320;
const COLLAPSE_WINDOW_MS = 800;
const MAX_QUEUE_DEPTH = 4;

interface QueuedBlock {
	seq: number;
	burst: EvalBurst;
	extra: number;
}

type Phase = "in" | "visible" | "out" | "idle";

interface BlockHeroProps {
	sessionKey?: string;
	compact?: boolean;
}

function isHeroBurst(burst: EvalBurst, sessionKey: string | undefined): boolean {
	if (burst.decision !== "block" && burst.decision !== "force") return false;
	if (sessionKey && sessionKeyOf(burst) !== sessionKey) return false;
	return true;
}

function pushHeroBurst(
	queue: QueuedBlock[],
	lastEnqueuedTsRef: { current: number },
	burst: EvalBurst,
	seq: number,
): boolean {
	const nowTs = Date.now();
	const head = queue[0];
	if (head && nowTs - lastEnqueuedTsRef.current < COLLAPSE_WINDOW_MS) {
		head.extra += 1;
		head.burst = burst;
		head.seq = seq;
		lastEnqueuedTsRef.current = nowTs;
		return false;
	}
	if (queue.length >= MAX_QUEUE_DEPTH) queue.shift();
	queue.push({ seq, burst, extra: 0 });
	lastEnqueuedTsRef.current = nowTs;
	return true;
}

function startPhaseTimer(
	phase: Phase,
	setPhase: (next: Phase) => void,
	onOutDone: () => void,
): (() => void) | null {
	if (phase === "in") return after(FADE_IN_MS, () => setPhase("visible"));
	if (phase === "visible") return after(VISIBLE_MS, () => setPhase("out"));
	if (phase === "out") return after(FADE_OUT_MS, onOutDone);
	return null;
}

function showNextOrIdle(
	queue: QueuedBlock[],
	setActive: (next: QueuedBlock | null) => void,
	setPhase: (next: Phase) => void,
): void {
	const next = queue.shift() ?? null;
	if (next) {
		setActive(next);
		setPhase("in");
	} else {
		setActive(null);
		setPhase("idle");
	}
}

interface BlockCardProps {
	active: QueuedBlock;
	phase: Phase;
	sessionKey: string | undefined;
	compact: boolean;
}

function cardStyle(reduced: boolean, phase: Phase): React.CSSProperties {
	const opacity = phase === "in" || phase === "visible" ? 1 : 0;
	const translateY = reduced || phase === "in" || phase === "visible" ? 0 : -8;
	const scale = 1;
	return {
		transform: `translateX(-50%) translateY(${translateY}px) scale(${scale})`,
		opacity,
		transition: reduced
			? `opacity ${FADE_IN_MS}ms ease-out`
			: `opacity ${FADE_IN_MS}ms ease-out, transform ${FADE_IN_MS}ms cubic-bezier(0.34, 1.56, 0.64, 1)`,
	};
}

function BlockText({
	burst: b,
	extra,
	color,
	compact,
}: {
	burst: EvalBurst;
	extra: number;
	color: string;
	compact: boolean;
}): React.ReactElement {
	const ruleLabel = b.rule_id ?? "rule";
	const verb = b.decision === "block" ? "BLOCKED" : "FORCED";
	return (
		<div className="flex flex-col gap-0.5 min-w-0">
			<div
				className={`${compact ? "text-[10px]" : "text-[11px]"} font-mono uppercase tracking-[0.18em]`}
				style={toneTextStyle(color)}
			>
				{verb} BY SSG
			</div>
			<div
				className={`${compact ? "text-[12px] max-w-[280px]" : "text-[14px] max-w-[420px]"} font-mono text-[var(--color-fg-1)] truncate`}
			>
				{ruleLabel}
			</div>
			<div
				className={`${compact ? "text-[10px] max-w-[280px]" : "text-[11px] max-w-[420px]"} font-mono text-[var(--color-fg-3)] truncate`}
			>
				{extra > 0 ? (
					<>
						{b.tool} · +<CountUp to={extra} duration={0.3} /> more in
						this burst
					</>
				) : (
					`${b.tool}  ·  ${b.client}${b.agent_id ? `:${b.agent_id}` : ""}`
				)}
			</div>
		</div>
	);
}

function BlockCard({
	active,
	phase,
	sessionKey,
	compact,
}: BlockCardProps): React.ReactElement {
	const { burst: b, extra } = active;
	const color = DECISION_COLOR[b.decision] ?? "var(--ds-decision-block)";
	const reduced = shouldReduceMotion();

	const isBlock = b.decision === "block";

	const posClass = sessionKey
		? "pointer-events-none absolute top-2 left-1/2 z-30 select-none"
		: "pointer-events-none fixed top-20 left-1/2 z-40 select-none";

	return (
		<div
			className={posClass}
			style={cardStyle(reduced, phase)}
			aria-live="polite"
			aria-atomic="true"
		>
			<ElectricBorderWhenBlock active={isBlock} color={color}>
				<div
					className={`flex items-center rounded-md border bg-[var(--ds-material-popover)] shadow-[var(--ds-shadow-high)] ${
						compact ? "gap-2 px-3 py-1.5" : "gap-3 px-5 py-3"
					}`}
					style={{ borderColor: color }}
				>
					<div
						className={`${compact ? "w-2 h-2" : "w-2.5 h-2.5"} rounded-full shrink-0`}
						style={{ background: color }}
					/>
					<BlockText burst={b} extra={extra} color={color} compact={compact} />
				</div>
			</ElectricBorderWhenBlock>
		</div>
	);
}

interface HeroState {
	burst: EvalBurst | null;
	seq: number;
	sessionKey: string | undefined;
	phase: Phase;
	active: QueuedBlock | null;
	queueRef: { current: QueuedBlock[] };
	lastSeqRef: { current: number };
	lastEnqueuedTsRef: { current: number };
	setActive(next: QueuedBlock | null): void;
	setPhase(next: Phase): void;
}

function useHeroEnqueue(h: HeroState): void {
	const { burst, seq, sessionKey, phase, active } = h;
	useEffect(() => {
		if (!burst) return;
		if (seq === h.lastSeqRef.current) return;
		h.lastSeqRef.current = seq;
		if (!isHeroBurst(burst, sessionKey)) return;

		const queue = h.queueRef.current;
		if (!pushHeroBurst(queue, h.lastEnqueuedTsRef, burst, seq)) return;

		if (phase === "idle" && !active) {
			const next = queue.shift() ?? null;
			if (next) {
				h.setActive(next);
				h.setPhase("in");
			}
		}
		// eslint-disable-next-line react-hooks/exhaustive-deps
	}, [seq, burst, sessionKey, phase, active]);
}

function useHeroPhaseMachine(
	h: HeroState,
	timerRef: { current: (() => void) | null },
): void {
	const { phase } = h;
	useEffect(() => {
		if (phase === "idle") return;
		const timer = startPhaseTimer(phase, h.setPhase, () =>
			showNextOrIdle(h.queueRef.current, h.setActive, h.setPhase),
		);
		timerRef.current = timer;
		return () => {
			if (timer) timer();
		};
		// eslint-disable-next-line react-hooks/exhaustive-deps
	}, [phase]);
}

export function BlockHero({
	sessionKey,
	compact = false,
}: BlockHeroProps = {}): React.ReactElement | null {
	const burst = useEvalBurst();
	const seq = useEvalBurstSeq();
	const [active, setActive] = useState<QueuedBlock | null>(null);
	const [phase, setPhase] = useState<Phase>("idle");

	const queueRef = useRef<QueuedBlock[]>([]);
	const lastSeqRef = useRef<number>(-1);
	const lastEnqueuedTsRef = useRef<number>(0);
	const timerRef = useRef<(() => void) | null>(null);

	const hero: HeroState = {
		burst,
		seq,
		sessionKey,
		phase,
		active,
		queueRef,
		lastSeqRef,
		lastEnqueuedTsRef,
		setActive,
		setPhase,
	};
	useHeroEnqueue(hero);
	useHeroPhaseMachine(hero, timerRef);

	if (!active) return null;

	return (
		<BlockCard
			active={active}
			phase={phase}
			sessionKey={sessionKey}
			compact={compact}
		/>
	);
}

function ElectricBorderWhenBlock({
	active,
	color,
	children,
}: {
	active: boolean;
	color: string;
	children: React.ReactNode;
}): React.ReactElement {
	if (!active) return <>{children}</>;
	return (
		<ElectricBorder color={color} borderRadius={8}>
			{children}
		</ElectricBorder>
	);
}
