import { useEffect, useRef, useState } from "react";
import {
	useEvalBurst,
	useEvalBurstBuffer,
	useEvalBurstSeq,
} from "../../hooks/useEvalBurst";
import type { EvalBurst } from "../../core/eval-burst";
import { shouldReduceMotion } from "../../lib/anima";
import { after } from "../../lib/timers";
import { cn } from "../../lib/utils";
import { GradientText } from "../bits";
import { LiveCounter } from "../ui/live-counter";
import { registerRAF } from "./raf-coordinator";

const MILESTONES = [100, 500, 1_000, 5_000, 10_000, 100_000];

function formatMilestone(n: number): string {
	if (n >= 100_000) return `${(n / 1000) | 0}k`;
	if (n >= 1_000) return `${(n / 1000) | 0}k`;
	return String(n);
}

interface DopamineHUDProps {
	className?: string;
	onMilestone?: () => void;
	onRecord?: () => void;
}

function formatUptime(ms: number): string {
	const totalDs = Math.floor(ms / 100);
	const minutes = Math.floor(totalDs / 600);
	const seconds = Math.floor((totalDs % 600) / 10);
	const ds = totalDs % 10;
	const mm = String(minutes).padStart(2, "0");
	const ss = String(seconds).padStart(2, "0");
	return `${mm}:${ss}.${ds}`;
}

function formatSeconds(ms: number): string {
	const tenths = Math.floor(ms / 100);
	const whole = Math.floor(tenths / 10);
	return `${whole}.${tenths % 10}s`;
}

type TextRef = { current: HTMLSpanElement | null };

function writeChronometers(
	uptimeSpan: TextRef,
	sinceBlockSpan: TextRef,
	now: number,
	start: number,
	blockResetAt: number,
): void {
	if (uptimeSpan.current) {
		uptimeSpan.current.textContent = formatUptime(now - start);
	}
	if (sinceBlockSpan.current) {
		sinceBlockSpan.current.textContent = formatSeconds(now - blockResetAt);
	}
}

function useChronometers(
	uptimeSpanRef: TextRef,
	sinceBlockSpanRef: TextRef,
	blockResetAtRef: { current: number },
): void {
	useEffect(() => {
		const start = performance.now();
		const reduced = shouldReduceMotion();

		if (reduced) {
			const id = setInterval(() => {
				writeChronometers(
					uptimeSpanRef,
					sinceBlockSpanRef,
					performance.now(),
					start,
					blockResetAtRef.current,
				);
			}, 1000);
			return () => clearInterval(id);
		}

		const [unregister] = registerRAF(() => {
			writeChronometers(
				uptimeSpanRef,
				sinceBlockSpanRef,
				performance.now(),
				start,
				blockResetAtRef.current,
			);
		});
		return unregister;
		// eslint-disable-next-line react-hooks/exhaustive-deps
	}, []);
}

function useSeedRulesCount(
	burstBuffer: ReadonlyArray<EvalBurst>,
	ruleSetRef: { current: Set<string> },
	setRulesCount: (n: number) => void,
): void {
	useEffect(() => {
		for (const b of burstBuffer) {
			if (b.rule_id) ruleSetRef.current.add(b.rule_id);
		}
		setRulesCount(ruleSetRef.current.size);
		// eslint-disable-next-line react-hooks/exhaustive-deps
	}, []);
}

function useAgentsOnline(
	burstBuffer: ReadonlyArray<EvalBurst>,
	setAgentsOnline: (n: number) => void,
): void {
	useEffect(() => {
		const recompute = () => {
			const nowMs = Date.now();
			const recent60 = burstBuffer.filter((b) => nowMs - b.ts_ms <= 60_000);
			const size = new Set(
				recent60.map((b) => `${b.client}:${b.agent_id ?? "solo"}`),
			).size;
			setAgentsOnline(size);
		};
		recompute();
		const id = setInterval(recompute, 1000);
		return () => clearInterval(id);
	}, [burstBuffer, setAgentsOnline]);
}

interface BurstCounterCtx {
	burst: EvalBurst | null;
	burstSeq: number;
	onMilestone: (() => void) | undefined;
	onRecord: (() => void) | undefined;
	initialSeqRef: { current: number | null };
	lastSeenSeqRef: { current: number };
	streakRef: { current: number };
	recordRef: { current: number };
	lastMilestoneRef: { current: number };
	ruleSetRef: { current: Set<string> };
	blockResetAtRef: { current: number };
	setStreak(n: number): void;
	setRecord(n: number): void;
	setEvalsCount(update: (prev: number) => number): void;
	setRulesCount(n: number): void;
	setMilestoneLabel(label: string): void;
	setRecordFlash(on: boolean): void;
	setShowMilestoneRing(on: boolean): void;
}

function bumpEvalsCount(c: BurstCounterCtx, prev: number, newBursts: number): number {
	const next = prev + newBursts;
	const hit = MILESTONES.find((m) => m > c.lastMilestoneRef.current && next >= m);
	if (hit) {
		c.lastMilestoneRef.current = hit;
		c.setMilestoneLabel(formatMilestone(hit));
		c.setShowMilestoneRing(true);
		c.onMilestone?.();
		after(700, () => {
			c.setMilestoneLabel("");
			c.setShowMilestoneRing(false);
		});
	}
	return next;
}

function updateStreak(c: BurstCounterCtx, burst: EvalBurst, newBursts: number): void {
	if (burst.decision === "block") {
		c.streakRef.current = 0;
		c.setStreak(0);
		c.blockResetAtRef.current = performance.now();
		return;
	}
	c.streakRef.current += newBursts;
	if (c.streakRef.current > c.recordRef.current) {
		c.recordRef.current = c.streakRef.current;
		c.setRecord(c.recordRef.current);
		c.setRecordFlash(true);
		c.onRecord?.();
		after(450, () => c.setRecordFlash(false));
	}
	c.setStreak(c.streakRef.current);
}

function useBurstCounters(c: BurstCounterCtx): void {
	const { burstSeq, burst, onMilestone, onRecord } = c;
	useEffect(() => {
		if (c.initialSeqRef.current === null) {
			c.initialSeqRef.current = burstSeq;
			c.lastSeenSeqRef.current = burstSeq;
			return;
		}
		if (burstSeq <= c.lastSeenSeqRef.current) return;
		const newBursts = burstSeq - c.lastSeenSeqRef.current;
		c.lastSeenSeqRef.current = burstSeq;
		c.setEvalsCount((prev) => bumpEvalsCount(c, prev, newBursts));

		if (burst?.rule_id) c.ruleSetRef.current.add(burst.rule_id);
		c.setRulesCount(c.ruleSetRef.current.size);

		if (!burst) return;
		updateStreak(c, burst, newBursts);
	}, [burstSeq, burst, onMilestone, onRecord]);
}

export function DopamineHUD({
	className,
	onMilestone,
	onRecord,
}: DopamineHUDProps): React.ReactElement {
	const uptimeSpanRef = useRef<HTMLSpanElement>(null);
	const sinceBlockSpanRef = useRef<HTMLSpanElement>(null);

	const [streak, setStreak] = useState(0);
	const [record, setRecord] = useState(0);
	const [evalsCount, setEvalsCount] = useState(0);
	const [agentsOnline, setAgentsOnline] = useState(0);
	const [rulesCount, setRulesCount] = useState(0);
	const [milestoneLabel, setMilestoneLabel] = useState("");
	const [recordFlash, setRecordFlash] = useState(false);
	const [showMilestoneRing, setShowMilestoneRing] = useState(false);

	const burst = useEvalBurst();
	const burstSeq = useEvalBurstSeq();
	const burstBuffer = useEvalBurstBuffer();

	const initialSeqRef = useRef<number | null>(null);
	const lastSeenSeqRef = useRef(0);
	const streakRef = useRef(0);
	const recordRef = useRef(0);
	const lastMilestoneRef = useRef(0);
	const ruleSetRef = useRef(new Set<string>());

	const blockResetAtRef = useRef<number>(performance.now());

	useChronometers(uptimeSpanRef, sinceBlockSpanRef, blockResetAtRef);
	useSeedRulesCount(burstBuffer, ruleSetRef, setRulesCount);
	useAgentsOnline(burstBuffer, setAgentsOnline);
	useBurstCounters({
		burst,
		burstSeq,
		onMilestone,
		onRecord,
		initialSeqRef,
		lastSeenSeqRef,
		streakRef,
		recordRef,
		lastMilestoneRef,
		ruleSetRef,
		blockResetAtRef,
		setStreak,
		setRecord,
		setEvalsCount,
		setRulesCount,
		setMilestoneLabel,
		setRecordFlash,
		setShowMilestoneRing,
	});

	return (
		<div
			className={cn(
				"pointer-events-none select-none",
				"flex flex-col gap-2 p-3 rounded-md",
				"bg-[var(--color-surface-3)]",
				"border border-[var(--color-line-1)]",
				"shadow-[var(--ds-shadow-mid)]",
				"min-w-[180px] font-mono text-[11px]",
				"text-[var(--color-fg-2)]",
				showMilestoneRing && "milestone-ring",
				className,
			)}
			aria-label="Live engagement counters"
		>
			<Row label="uptime">
				<span
					ref={uptimeSpanRef}
					className="tabular-nums text-[var(--color-fg-0)] text-[15px] tracking-tight"
				>
					00:00.0
				</span>
			</Row>
			<Row label="evals">
				<span className="flex items-center gap-1.5">
					<LiveCounter
						value={evalsCount}
						className="text-[var(--color-fg-0)] text-[15px]"
					/>
					{milestoneLabel && (
						<GradientText
							className="text-[10px] uppercase tracking-wide"
							colors={["var(--ds-decision-allow)", "var(--ds-text-primary)", "var(--ds-decision-allow)"]}
							animationSpeed={3}
						>
							+{milestoneLabel}
						</GradientText>
					)}
				</span>
			</Row>
			<Row label="since block">
				<span
					ref={sinceBlockSpanRef}
					className="tabular-nums text-[var(--ds-decision-allow)] text-[15px]"
				>
					0.0s
				</span>
			</Row>
			<Row label="streak / best">
				<span
					className={cn(
						"tabular-nums text-[15px]",
						recordFlash ? "record-beat" : "text-[var(--color-fg-0)]",
					)}
				>
					<LiveCounter value={streak} curve="spring" />
					<span className="text-[var(--color-fg-4)] mx-1">/</span>
					<LiveCounter value={record} />
				</span>
			</Row>
			<Row label="agents">
				<LiveCounter
					value={agentsOnline}
					className="text-[var(--color-fg-0)] text-[15px]"
				/>
			</Row>
			<Row label="rules">
				<LiveCounter
					value={rulesCount}
					className="text-[var(--color-fg-0)] text-[15px]"
				/>
			</Row>
		</div>
	);
}

interface RowProps {
	label: string;
	children: React.ReactNode;
}
function Row({ label, children }: RowProps): React.ReactElement {
	return (
		<div className="flex items-baseline justify-between gap-3">
			<span className="uppercase tracking-wider text-[10px] text-[var(--color-fg-4)]">
				{label}
			</span>
			{children}
		</div>
	);
}
